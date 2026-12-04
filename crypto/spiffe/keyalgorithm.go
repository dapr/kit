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

package spiffe

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"fmt"
	"strings"
)

const (
	// rsaKeyBits is the size, in bits, of keys generated for KeyAlgorithmRSA.
	rsaKeyBits = 2048

	// minRSAKeyBits and maxRSAKeyBits bound the RSA public keys accepted by
	// ValidatePublicKey.
	minRSAKeyBits = 2048
	maxRSAKeyBits = 8192
)

// KeyAlgorithm selects the algorithm used to generate a private key, such as
// the workload's private key when requesting an SVID.
type KeyAlgorithm int

// The numeric values are part of the API: only append to this list.
const (
	// KeyAlgorithmEd25519 generates an Ed25519 private key. It is the zero
	// value of KeyAlgorithm for compatibility, not the default: see
	// DefaultKeyAlgorithm.
	KeyAlgorithmEd25519 KeyAlgorithm = iota

	// KeyAlgorithmRSA generates an RSA 2048 private key. Used by workloads
	// whose certificates are consumed by systems that do not accept Ed25519,
	// such as the Kubernetes API server when calling admission webhooks.
	KeyAlgorithmRSA

	// KeyAlgorithmECDSA generates an ECDSA P-256 private key. Used by workloads
	// whose certificates are consumed by systems that accept neither Ed25519
	// nor RSA-only paths and require ECDSA, such as AWS IAM Roles Anywhere.
	KeyAlgorithmECDSA

	// KeyAlgorithmECDSAP384 generates an ECDSA P-384 private key.
	KeyAlgorithmECDSAP384

	// KeyAlgorithmRSA3072 generates an RSA 3072 private key.
	KeyAlgorithmRSA3072

	// KeyAlgorithmRSA4096 generates an RSA 4096 private key.
	KeyAlgorithmRSA4096

	// KeyAlgorithmMLDSA65 generates an ML-DSA-65 (FIPS 204) private key.
	KeyAlgorithmMLDSA65

	// KeyAlgorithmMLDSA87 generates an ML-DSA-87 (FIPS 204) private key.
	KeyAlgorithmMLDSA87
)

// DefaultKeyAlgorithm is the algorithm used when none is specified.
const DefaultKeyAlgorithm = KeyAlgorithmECDSAP384

// keyAlgorithms is indexed by KeyAlgorithm. The first name is the canonical
// one, the others are aliases accepted by ParseKeyAlgorithm.
var keyAlgorithms = []struct {
	names    []string
	generate func() (crypto.Signer, error)
}{
	KeyAlgorithmEd25519: {
		names: []string{"ed25519"},
		generate: func() (crypto.Signer, error) {
			_, key, err := ed25519.GenerateKey(rand.Reader)
			return key, err
		},
	},
	KeyAlgorithmRSA:       {names: []string{"rsa-2048", "rsa"}, generate: generateRSA(rsaKeyBits)},
	KeyAlgorithmECDSA:     {names: []string{"ecdsa-p256", "ecdsa"}, generate: generateECDSA(elliptic.P256())},
	KeyAlgorithmECDSAP384: {names: []string{"ecdsa-p384"}, generate: generateECDSA(elliptic.P384())},
	KeyAlgorithmRSA3072:   {names: []string{"rsa-3072"}, generate: generateRSA(3072)},
	KeyAlgorithmRSA4096:   {names: []string{"rsa-4096"}, generate: generateRSA(4096)},
	KeyAlgorithmMLDSA65:   {names: []string{"mldsa65", "ml-dsa-65"}, generate: generateMLDSA(mldsa.MLDSA65())},
	KeyAlgorithmMLDSA87:   {names: []string{"mldsa87", "ml-dsa-87"}, generate: generateMLDSA(mldsa.MLDSA87())},
}

func generateMLDSA(params mldsa.Parameters) func() (crypto.Signer, error) {
	return func() (crypto.Signer, error) {
		return mldsa.GenerateKey(params)
	}
}

func generateRSA(bits int) func() (crypto.Signer, error) {
	return func() (crypto.Signer, error) {
		return rsa.GenerateKey(rand.Reader, bits)
	}
}

func generateECDSA(curve elliptic.Curve) func() (crypto.Signer, error) {
	return func() (crypto.Signer, error) {
		return ecdsa.GenerateKey(curve, rand.Reader)
	}
}

// String returns the canonical name of the algorithm, as accepted by
// ParseKeyAlgorithm.
func (a KeyAlgorithm) String() string {
	if !a.valid() {
		return fmt.Sprintf("unknown(%d)", int(a))
	}

	return keyAlgorithms[a].names[0]
}

// ParseKeyAlgorithm returns the KeyAlgorithm with the given name. Names are
// case-insensitive.
func ParseKeyAlgorithm(name string) (KeyAlgorithm, error) {
	canonical := make([]string, len(keyAlgorithms))
	for alg, a := range keyAlgorithms {
		for _, n := range a.names {
			if strings.EqualFold(name, n) {
				return KeyAlgorithm(alg), nil
			}
		}

		canonical[alg] = a.names[0]
	}

	return 0, fmt.Errorf("unsupported key algorithm %q: must be one of %s", name, strings.Join(canonical, ", "))
}

func (a KeyAlgorithm) valid() bool {
	return a >= 0 && int(a) < len(keyAlgorithms)
}

// GenerateKey returns a freshly generated private key for the algorithm.
func GenerateKey(alg KeyAlgorithm) (crypto.Signer, error) {
	if !alg.valid() {
		return nil, fmt.Errorf("unsupported key algorithm: %d", alg)
	}

	return keyAlgorithms[alg].generate()
}

// ValidatePublicKey returns an error if the public key is not of a type and
// size accepted in a certificate: Ed25519, ECDSA P-256, P-384 or P-521, RSA
// from 2048 to 8192 bits, or ML-DSA-65 or ML-DSA-87.
func ValidatePublicKey(pub crypto.PublicKey) error {
	switch k := pub.(type) {
	case ed25519.PublicKey:
		return nil
	case *mldsa.PublicKey:
		switch k.Parameters() {
		case mldsa.MLDSA65(), mldsa.MLDSA87():
			return nil
		}

		return fmt.Errorf("unsupported ML-DSA parameter set %s: must be ML-DSA-65 or ML-DSA-87", k.Parameters())
	case *ecdsa.PublicKey:
		switch k.Curve {
		case elliptic.P256(), elliptic.P384(), elliptic.P521():
			return nil
		}

		return fmt.Errorf("unsupported ECDSA curve %s: must be P-256, P-384 or P-521", k.Curve.Params().Name)
	case *rsa.PublicKey:
		if bits := k.N.BitLen(); bits < minRSAKeyBits || bits > maxRSAKeyBits {
			return fmt.Errorf("unsupported RSA key size %d: must be between %d and %d bits", bits, minRSAKeyBits, maxRSAKeyBits)
		}

		return nil
	default:
		return fmt.Errorf("unsupported public key type %T", pub)
	}
}
