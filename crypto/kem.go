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

package crypto

import (
	"bytes"
	"crypto/hpke"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lestrrat-go/jwx/v3/jwk"
)

// Post-quantum hybrid key wrapping: HPKE (RFC 9180) in base mode with the hybrid KEMs of draft-ietf-hpke-pq.
//
// TODO: JWK has no settled key type for these KEMs and jwx has none, so this is a stopgap.
// Keys are read from PEM files with our own labels and carried as "oct" JWKs that hold the raw crypto/hpke bytes, with "alg" set to the KEM name and "key_ops" telling the private form from the public one.
// Move to the standard JWK key type (the "AKP" proposals in the IETF JOSE working group) once one is final and jwx supports it.

const (
	Algorithm_MLKEM768_X25519 = "MLKEM768-X25519" // Encryption: HPKE with ML-KEM-768 + X25519 (X-Wing), HKDF-SHA256, AES-256-GCM
	Algorithm_MLKEM1024_P384  = "MLKEM1024-P384"  // Encryption: HPKE with ML-KEM-1024 + P-384, HKDF-SHA384, AES-256-GCM
)

const (
	// kemInfo is the HPKE "info" value. It is part of the format: changing it makes existing ciphertexts undecryptable.
	kemInfo = "dapr.io/crypto/kem/v1"

	kemPEMPrivateSuffix = " PRIVATE KEY"
	kemPEMPublicSuffix  = " PUBLIC KEY"
)

type kemSuite struct {
	kem hpke.KEM
	kdf hpke.KDF
}

func getKEMSuite(algorithm string) (kemSuite, bool) {
	switch algorithm {
	case Algorithm_MLKEM768_X25519:
		return kemSuite{kem: hpke.MLKEM768X25519(), kdf: hpke.HKDFSHA256()}, true
	case Algorithm_MLKEM1024_P384:
		return kemSuite{kem: hpke.MLKEM1024P384(), kdf: hpke.HKDFSHA384()}, true
	default:
		return kemSuite{}, false
	}
}

// SupportedKEMAlgorithms returns the list of supported hybrid KEM key-wrap algorithms.
func SupportedKEMAlgorithms() []string {
	return []string{Algorithm_MLKEM768_X25519, Algorithm_MLKEM1024_P384}
}

// IsKEMAlgorithm returns true if the algorithm is one of the hybrid KEM key-wrap algorithms.
func IsKEMAlgorithm(algorithm string) bool {
	_, ok := getKEMSuite(algorithm)
	return ok
}

// KEMKeyAlgorithm returns the KEM algorithm a key is bound to, or an empty string if the key is not a KEM key.
// A KEM key must never be used with any other algorithm: its bytes are a private seed (or a public key), not a symmetric key.
func KEMKeyAlgorithm(key jwk.Key) string {
	if key == nil {
		return ""
	}

	alg, ok := key.Algorithm()
	if !ok || !IsKEMAlgorithm(alg.String()) {
		return ""
	}

	return alg.String()
}

// GenerateKEMKey generates a key pair for a hybrid KEM algorithm and returns it as two PEM files, in the format accepted by ParseKey.
//
// To write a key pair to disk:
//
//	priv, pub, err := crypto.GenerateKEMKey(crypto.Algorithm_MLKEM768_X25519)
//	if err != nil {
//		panic(err)
//	}
//	os.WriteFile("mykey.pem", priv, 0o600)
//	os.WriteFile("mykey.pub.pem", pub, 0o644)
func GenerateKEMKey(algorithm string) (privatePEM []byte, publicPEM []byte, err error) {
	suite, ok := getKEMSuite(algorithm)
	if !ok {
		return nil, nil, ErrUnsupportedAlgorithm
	}

	priv, err := suite.kem.GenerateKey()
	if err != nil {
		return nil, nil, err
	}

	seed, err := priv.Bytes()
	if err != nil {
		return nil, nil, err
	}

	privatePEM = pem.EncodeToMemory(&pem.Block{Type: algorithm + kemPEMPrivateSuffix, Bytes: seed})
	publicPEM = pem.EncodeToMemory(&pem.Block{Type: algorithm + kemPEMPublicSuffix, Bytes: priv.PublicKey().Bytes()})

	return privatePEM, publicPEM, nil
}

// parseKEMKeyPEM parses a PEM-encoded KEM key. The caller has removed any leading whitespace.
// The returned boolean is false if the data is not a PEM block with a KEM label, in which case the caller should try other formats.
func parseKEMKeyPEM(raw []byte) (jwk.Key, bool, error) {
	if !bytes.HasPrefix(raw, []byte("-----")) {
		return nil, false, nil
	}

	block, rest := pem.Decode(raw)
	if block == nil {
		return nil, false, nil
	}

	algorithm, private := strings.CutSuffix(block.Type, kemPEMPrivateSuffix)
	if !private {
		var public bool

		algorithm, public = strings.CutSuffix(block.Type, kemPEMPublicSuffix)
		if !public {
			return nil, false, nil
		}
	}

	suite, ok := getKEMSuite(algorithm)
	if !ok {
		return nil, false, nil
	}

	if len(bytes.TrimSpace(rest)) > 0 {
		return nil, true, fmt.Errorf("invalid %s key: unexpected data after the PEM block", algorithm)
	}

	if len(block.Headers) > 0 {
		return nil, true, fmt.Errorf("invalid %s key: PEM headers are not supported", algorithm)
	}

	// Validate the key now rather than on first use
	var err error
	if private {
		_, err = suite.kem.NewPrivateKey(block.Bytes)
	} else {
		_, err = suite.kem.NewPublicKey(block.Bytes)
	}

	if err != nil {
		return nil, true, fmt.Errorf("invalid %s key: %w", algorithm, err)
	}

	key, err := newKEMKey(algorithm, block.Bytes, private)
	if err != nil {
		return nil, true, err
	}

	return key, true, nil
}

// newKEMKey returns the JWK that carries the raw bytes of a KEM key.
func newKEMKey(algorithm string, raw []byte, private bool) (jwk.Key, error) {
	key, err := jwk.Import(raw)
	if err != nil {
		return nil, err
	}

	ops := jwk.KeyOperationList{jwk.KeyOpEncrypt, jwk.KeyOpWrapKey}
	if private {
		ops = append(ops, jwk.KeyOpDecrypt, jwk.KeyOpUnwrapKey)
	}

	err = errors.Join(
		key.Set(jwk.AlgorithmKey, algorithm),
		key.Set(jwk.KeyOpsKey, ops),
	)
	if err != nil {
		return nil, err
	}

	return key, nil
}

// KEMPublicKey returns the public key of a KEM key, which can wrap but not unwrap.
// Use it instead of the key's own PublicKey method: KEM keys are carried as "oct" JWKs, and for those jwx returns a copy of the key, private seed included.
// A key that is already public is returned as a new key with the same bytes.
func KEMPublicKey(key jwk.Key) (jwk.Key, error) {
	algorithm := KEMKeyAlgorithm(key)

	suite, raw, err := getKEMKey(algorithm, key)
	if err != nil {
		return nil, ErrKeyTypeMismatch
	}

	if isKEMPrivateKey(key) {
		priv, err := suite.kem.NewPrivateKey(raw)
		if err != nil {
			return nil, ErrKeyTypeMismatch
		}

		raw = priv.PublicKey().Bytes()
	}

	return newKEMKey(algorithm, raw, false)
}

// isKEMPrivateKey returns true if the KEM key holds the private seed rather than the public key.
func isKEMPrivateKey(key jwk.Key) bool {
	ops, _ := key.KeyOps()
	return slices.Contains(ops, jwk.KeyOpUnwrapKey)
}

// getKEMKey returns the suite and the raw bytes of a KEM key, after checking that the key is bound to the requested algorithm.
func getKEMKey(algorithm string, key jwk.Key) (suite kemSuite, raw []byte, err error) {
	suite, ok := getKEMSuite(algorithm)
	if !ok {
		return suite, nil, ErrUnsupportedAlgorithm
	}

	if KEMKeyAlgorithm(key) != algorithm || jwk.Export(key, &raw) != nil {
		return suite, nil, ErrKeyTypeMismatch
	}

	return suite, raw, nil
}

func checkKEMParams(nonce []byte, tag []byte, associatedData []byte) error {
	switch {
	case len(nonce) > 0:
		return ErrInvalidNonce
	case len(tag) > 0:
		return ErrInvalidTag
	case len(associatedData) > 0:
		return ErrUnsupportedAssociatedData
	default:
		return nil
	}
}

// encryptKEM seals a message to a KEM key. The result is the HPKE encapsulated key followed by the AES-256-GCM ciphertext.
// The KEM algorithms take no nonce and no associated data: passing either is an error rather than being silently ignored.
func encryptKEM(plaintext []byte, algorithm string, key jwk.Key, nonce []byte, associatedData []byte) ([]byte, error) {
	suite, raw, err := getKEMKey(algorithm, key)
	if err != nil {
		return nil, err
	}

	err = checkKEMParams(nonce, nil, associatedData)
	if err != nil {
		return nil, err
	}

	var pub hpke.PublicKey

	if isKEMPrivateKey(key) {
		var priv hpke.PrivateKey

		priv, err = suite.kem.NewPrivateKey(raw)
		if err != nil {
			return nil, ErrKeyTypeMismatch
		}

		pub = priv.PublicKey()
	} else {
		pub, err = suite.kem.NewPublicKey(raw)
		if err != nil {
			return nil, ErrKeyTypeMismatch
		}
	}

	return hpke.Seal(pub, suite.kdf, hpke.AES256GCM(), []byte(kemInfo), plaintext)
}

// decryptKEM opens a message produced by encryptKEM.
func decryptKEM(ciphertext []byte, algorithm string, key jwk.Key, nonce []byte, tag []byte, associatedData []byte) ([]byte, error) {
	suite, raw, err := getKEMKey(algorithm, key)
	if err != nil {
		return nil, err
	}

	err = checkKEMParams(nonce, tag, associatedData)
	if err != nil {
		return nil, err
	}

	if !isKEMPrivateKey(key) {
		return nil, ErrKeyTypeMismatch
	}

	priv, err := suite.kem.NewPrivateKey(raw)
	if err != nil {
		return nil, ErrKeyTypeMismatch
	}

	return hpke.Open(priv, suite.kdf, hpke.AES256GCM(), []byte(kemInfo), ciphertext)
}
