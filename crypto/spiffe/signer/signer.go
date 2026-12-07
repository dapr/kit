/*
Copyright 2026 The Dapr Authors
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package signer

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	"github.com/spiffe/go-spiffe/v2/svid/x509svid"

	"github.com/dapr/kit/crypto/spiffe/trustanchors"
)

// Signer provides cryptographic signing and verification using the workload's
// X.509 identity and trust bundles. Callers use it for raw digest signing and
// certificate chain verification without needing direct access to SVID sources
// or trust anchors.
type Signer struct {
	svidSource   x509svid.Source
	trustAnchors trustanchors.Interface
}

// New creates a Signer from an SVID source and trust anchors.
// The svidSource may be nil for verify-only usage (Sign will return an error).
func New(svidSource x509svid.Source, trustAnchors trustanchors.Interface) *Signer {
	return &Signer{
		svidSource:   svidSource,
		trustAnchors: trustAnchors,
	}
}

// Sign signs the given digest using the current SVID's private key.
// Returns the signature bytes and the DER-encoded certificate chain (leaf +
// intermediates concatenated).
func (s *Signer) Sign(digest []byte) ([]byte, []byte, error) {
	svid, certChainDER, err := s.currentSVIDChain("signing")
	if err != nil {
		return nil, nil, err
	}

	sig, err := signWithKey(svid.PrivateKey, digest)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to sign: %w", err)
	}

	return sig, certChainDER, nil
}

// CertChainDER returns the DER-encoded certificate chain (leaf +
// intermediates concatenated) of the current SVID, without performing a
// signing operation. Callers that need to reference their own certificate
// before signing (e.g. to commit a cert digest into a signed payload)
// should use this rather than signing a throwaway digest.
func (s *Signer) CertChainDER() ([]byte, error) {
	_, certChainDER, err := s.currentSVIDChain("certificate chain")
	if err != nil {
		return nil, err
	}

	return certChainDER, nil
}

// VerifySignature verifies a cryptographic signature against the given digest
// using the public key from the provided DER-encoded certificate chain. This
// only checks the cryptographic signature; use VerifyCertChainOfTrust to
// validate the certificate chain against trust anchors.
func (s *Signer) VerifySignature(digest, sig, certChainDER []byte) error {
	leaf, err := parseLeafCert(certChainDER)
	if err != nil {
		return err
	}

	return verifyWithKey(leaf.PublicKey, digest, sig)
}

// VerifyCertChainOfTrust verifies that the given DER-encoded certificate chain
// is trusted by the current trust anchors. The trust domain is extracted from
// the leaf certificate's SPIFFE ID (URI SAN). The signingTime is used as the
// verification time, allowing validation of certificates that were valid at the
// time of signing even if they have since expired.
func (s *Signer) VerifyCertChainOfTrust(certChainDER []byte, signingTime time.Time) error {
	if s.trustAnchors == nil {
		return errors.New("chain-of-trust verification not available: no trust anchors configured")
	}

	certs, err := x509.ParseCertificates(certChainDER)
	if err != nil {
		return fmt.Errorf("failed to parse certificate chain: %w", err)
	}

	if len(certs) == 0 {
		return errors.New("certificate chain is empty")
	}

	leaf := certs[0]

	spiffeID, err := x509svid.IDFromCert(leaf)
	if err != nil {
		return fmt.Errorf("failed to extract SPIFFE ID from certificate: %w", err)
	}

	bundle, err := s.trustAnchors.GetX509BundleForTrustDomain(spiffeID.TrustDomain())
	if err != nil {
		return fmt.Errorf("failed to get trust bundle for trust domain %q: %w", spiffeID.TrustDomain(), err)
	}

	authorities := bundle.X509Authorities()
	if len(authorities) == 0 {
		return fmt.Errorf("trust bundle for trust domain %q has no X.509 authorities", spiffeID.TrustDomain())
	}

	roots := x509.NewCertPool()
	for _, anchor := range authorities {
		roots.AddCert(anchor)
	}

	intermediates := x509.NewCertPool()
	for _, c := range certs[1:] {
		intermediates.AddCert(c)
	}

	_, err = leaf.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: intermediates,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
		CurrentTime:   signingTime,
	})
	if err != nil {
		return fmt.Errorf("certificate chain-of-trust verification failed: %w", err)
	}

	return nil
}

// currentSVIDChain fetches the current SVID and returns it alongside the
// concatenated DER-encoded certificate chain (leaf first, intermediates
// concatenated). The op label is interpolated into the "<op> not
// available" error so callers see a context-appropriate message when the
// signer was configured without an SVID source.
func (s *Signer) currentSVIDChain(op string) (*x509svid.SVID, []byte, error) {
	if s.svidSource == nil {
		return nil, nil, fmt.Errorf("%s not available: no SVID source configured", op)
	}

	svid, err := s.svidSource.GetX509SVID()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get X.509 SVID: %w", err)
	}

	if len(svid.Certificates) == 0 {
		return nil, nil, errors.New("SVID has no certificates")
	}

	var certChainDER []byte
	for _, cert := range svid.Certificates {
		certChainDER = append(certChainDER, cert.Raw...)
	}

	return svid, certChainDER, nil
}

// Algorithm identifies how signWithKey and verifyWithKey use a key.
type Algorithm string

const (
	// AlgorithmEd25519 is pure Ed25519 over the digest.
	AlgorithmEd25519 Algorithm = "Ed25519"
	// AlgorithmECDSASHA256ASN1 is ECDSA over the digest, ASN.1 DER encoded.
	AlgorithmECDSASHA256ASN1 Algorithm = "ECDSA-SHA256-ASN1"
	// AlgorithmRSAPKCS1v15SHA256 is RSA PKCS#1 v1.5 with the digest as the
	// SHA-256 hash.
	AlgorithmRSAPKCS1v15SHA256 Algorithm = "RSA-PKCS1v15-SHA256"
	// AlgorithmMLDSA65 is pure ML-DSA-65 (FIPS 204) with the digest as the
	// message and an empty context string.
	AlgorithmMLDSA65 Algorithm = "ML-DSA-65"
	// AlgorithmMLDSA87 is AlgorithmMLDSA65 with the ML-DSA-87 parameter set.
	AlgorithmMLDSA87 Algorithm = "ML-DSA-87"
)

// AlgorithmOf returns the algorithm that Sign and VerifySignature use for a
// key of the given public key type. ML-DSA-44 keys are not supported.
func AlgorithmOf(pubKey crypto.PublicKey) (Algorithm, error) {
	switch k := pubKey.(type) {
	case ed25519.PublicKey:
		return AlgorithmEd25519, nil
	case *ecdsa.PublicKey:
		return AlgorithmECDSASHA256ASN1, nil
	case *rsa.PublicKey:
		return AlgorithmRSAPKCS1v15SHA256, nil
	case *mldsa.PublicKey:
		switch k.Parameters() {
		case mldsa.MLDSA65():
			return AlgorithmMLDSA65, nil
		case mldsa.MLDSA87():
			return AlgorithmMLDSA87, nil
		default:
			return "", fmt.Errorf("unsupported ML-DSA parameter set: %s", k.Parameters())
		}
	default:
		return "", fmt.Errorf("unsupported public key type: %T", pubKey)
	}
}

// signWithKey signs the given digest with the private key.
func signWithKey(key crypto.Signer, digest []byte) ([]byte, error) {
	switch k := key.(type) {
	case ed25519.PrivateKey:
		return ed25519.Sign(k, digest), nil
	case *ecdsa.PrivateKey:
		return ecdsa.SignASN1(rand.Reader, k, digest)
	case *rsa.PrivateKey:
		return rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, digest)
	case *mldsa.PrivateKey:
		_, err := AlgorithmOf(k.PublicKey())
		if err != nil {
			return nil, err
		}

		return k.Sign(nil, digest, nil)
	default:
		return nil, fmt.Errorf("unsupported key type: %T", key)
	}
}

// verifyWithKey verifies a signature against the given digest and public key.
func verifyWithKey(pubKey crypto.PublicKey, digest, sig []byte) error {
	switch k := pubKey.(type) {
	case ed25519.PublicKey:
		if !ed25519.Verify(k, digest, sig) {
			return errors.New("ed25519 signature verification failed")
		}

		return nil
	case *ecdsa.PublicKey:
		if !ecdsa.VerifyASN1(k, digest, sig) {
			return errors.New("ecdsa signature verification failed")
		}

		return nil
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(k, crypto.SHA256, digest, sig)
	case *mldsa.PublicKey:
		_, err := AlgorithmOf(k)
		if err != nil {
			return err
		}

		return mldsa.Verify(k, digest, sig, nil)
	default:
		return fmt.Errorf("unsupported public key type: %T", pubKey)
	}
}

// parseLeafCert parses a DER-encoded certificate chain and returns the leaf.
func parseLeafCert(chainDER []byte) (*x509.Certificate, error) {
	certs, err := x509.ParseCertificates(chainDER)
	if err != nil {
		return nil, fmt.Errorf("failed to parse certificate chain: %w", err)
	}

	if len(certs) == 0 {
		return nil, errors.New("certificate chain is empty")
	}

	return certs[0], nil
}
