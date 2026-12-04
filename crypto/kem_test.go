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
	"encoding/json"
	"encoding/pem"
	"testing"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/stretchr/testify/require"
)

func generateKEMTestKeys(t *testing.T, algorithm string) (priv jwk.Key, pub jwk.Key) {
	t.Helper()

	privPEM, pubPEM, err := GenerateKEMKey(algorithm)
	require.NoError(t, err)
	priv, err = ParseKey(privPEM, "application/x-pem-file")
	require.NoError(t, err)
	pub, err = ParseKey(pubPEM, "")
	require.NoError(t, err)

	return priv, pub
}

func TestKEMKeys(t *testing.T) {
	sizes := map[string]int{
		Algorithm_MLKEM768_X25519: 1216,
		Algorithm_MLKEM1024_P384:  1665,
	}

	for _, algorithm := range SupportedKEMAlgorithms() {
		t.Run(algorithm, func(t *testing.T) {
			privPEM, pubPEM, err := GenerateKEMKey(algorithm)
			require.NoError(t, err)

			privBlock, _ := pem.Decode(privPEM)
			require.Equal(t, algorithm+" PRIVATE KEY", privBlock.Type)
			require.Len(t, privBlock.Bytes, 32)

			pubBlock, _ := pem.Decode(pubPEM)
			require.Equal(t, algorithm+" PUBLIC KEY", pubBlock.Type)
			require.Len(t, pubBlock.Bytes, sizes[algorithm])

			for _, contentType := range []string{"", "application/x-pem-file", "application/pkcs8", "Opaque"} {
				priv, err := ParseKey(privPEM, contentType)
				require.NoError(t, err)
				require.Equal(t, jwa.OctetSeq(), priv.KeyType())
				require.Equal(t, algorithm, KEMKeyAlgorithm(priv))
				require.True(t, isKEMPrivateKey(priv))

				pub, err := ParseKey(pubPEM, contentType)
				require.NoError(t, err)
				require.Equal(t, algorithm, KEMKeyAlgorithm(pub))
				require.False(t, isKEMPrivateKey(pub))
			}

			t.Run("leading and trailing whitespace", func(t *testing.T) {
				// Common in Kubernetes secret values and in files edited by hand
				for _, contentType := range []string{"", "Opaque", "application/x-pem-file"} {
					priv, err := ParseKey(append([]byte("\n \t\r\n"), privPEM...), contentType)
					require.NoError(t, err, contentType)
					require.Equal(t, algorithm, KEMKeyAlgorithm(priv))
					require.True(t, isKEMPrivateKey(priv))

					pub, err := ParseKey(append([]byte("\n\n"), append(pubPEM, " \n\n"...)...), contentType)
					require.NoError(t, err, contentType)
					require.Equal(t, algorithm, KEMKeyAlgorithm(pub))
					require.False(t, isKEMPrivateKey(pub))
				}
			})

			t.Run("trailing data is refused", func(t *testing.T) {
				_, err := ParseKey(append(append([]byte{}, privPEM...), "garbage"...), "")
				require.ErrorContains(t, err, "unexpected data after the PEM block")
				// A second block, for example the public key in the same file
				_, err = ParseKey(append(append([]byte{}, privPEM...), pubPEM...), "")
				require.ErrorContains(t, err, "unexpected data after the PEM block")
			})

			t.Run("PEM headers are refused", func(t *testing.T) {
				withHeaders := pem.EncodeToMemory(&pem.Block{Type: privBlock.Type, Headers: map[string]string{"Proc-Type": "4,ENCRYPTED"}, Bytes: privBlock.Bytes})
				_, err := ParseKey(withHeaders, "")
				require.ErrorContains(t, err, "PEM headers are not supported")
			})

			t.Run("label and content must match", func(t *testing.T) {
				// A public key under a private label, and the reverse
				_, err := ParseKey(pem.EncodeToMemory(&pem.Block{Type: privBlock.Type, Bytes: pubBlock.Bytes}), "")
				require.Error(t, err)
				_, err = ParseKey(pem.EncodeToMemory(&pem.Block{Type: pubBlock.Type, Bytes: privBlock.Bytes}), "")
				require.Error(t, err)
			})

			t.Run("JWK with a KEM algorithm is refused", func(t *testing.T) {
				j, err := json.Marshal(map[string]any{"kty": "oct", "k": privBlock.Bytes, "alg": algorithm, "key_ops": []string{"unwrapKey"}})
				require.NoError(t, err)
				_, err = ParseKey(j, "application/json")
				require.Error(t, err)
				_, err = ParseKey(j, "")
				require.Error(t, err)
			})
		})
	}

	t.Run("unknown algorithm", func(t *testing.T) {
		_, _, err := GenerateKEMKey("MLKEM512-FOO")
		require.ErrorIs(t, err, ErrUnsupportedAlgorithm)
		_, err = ParseKey(pem.EncodeToMemory(&pem.Block{Type: "MLKEM512-FOO PRIVATE KEY", Bytes: make([]byte, 32)}), "")
		require.Error(t, err)
	})

	t.Run("not KEM keys", func(t *testing.T) {
		require.Empty(t, KEMKeyAlgorithm(nil))

		key, err := jwk.Import(make([]byte, 32))
		require.NoError(t, err)
		require.Empty(t, KEMKeyAlgorithm(key))
		require.NoError(t, key.Set(jwk.AlgorithmKey, Algorithm_A256KW))
		require.Empty(t, KEMKeyAlgorithm(key))
	})
}

//nolint:gosec // G407: the KEM algorithms take no nonce; nil is the intended value.
func TestKEMEncryptDecrypt(t *testing.T) {
	message := []byte("0123456789abcdef0123456789abcdef")

	for _, algorithm := range SupportedKEMAlgorithms() {
		t.Run(algorithm, func(t *testing.T) {
			priv, pub := generateKEMTestKeys(t, algorithm)

			for name, encKey := range map[string]jwk.Key{"public key": pub, "private key": priv} {
				t.Run("encrypt with "+name, func(t *testing.T) {
					ciphertext, tag, err := Encrypt(message, algorithm, encKey, nil, nil)
					require.NoError(t, err)
					require.Empty(t, tag)

					plaintext, err := Decrypt(ciphertext, algorithm, priv, nil, nil, nil)
					require.NoError(t, err)
					require.Equal(t, message, plaintext)
				})
			}

			ciphertext, _, err := Encrypt(message, algorithm, pub, nil, nil)
			require.NoError(t, err)

			t.Run("public key cannot decrypt", func(t *testing.T) {
				_, err := Decrypt(ciphertext, algorithm, pub, nil, nil, nil)
				require.ErrorIs(t, err, ErrKeyTypeMismatch)
			})

			t.Run("wrong private key fails", func(t *testing.T) {
				otherPriv, _ := generateKEMTestKeys(t, algorithm)
				_, err := Decrypt(ciphertext, algorithm, otherPriv, nil, nil, nil)
				require.Error(t, err)
			})

			t.Run("tampered ciphertext fails", func(t *testing.T) {
				// Flip one bit in the encapsulated key, and one in the AEAD ciphertext
				for _, i := range []int{0, len(ciphertext) - 1} {
					tampered := append([]byte{}, ciphertext...)
					tampered[i] ^= 0x01
					_, err := Decrypt(tampered, algorithm, priv, nil, nil, nil)
					require.Error(t, err)
				}

				_, err := Decrypt(ciphertext[:len(ciphertext)-1], algorithm, priv, nil, nil, nil)
				require.Error(t, err)
				_, err = Decrypt(nil, algorithm, priv, nil, nil, nil)
				require.Error(t, err)
			})
		})
	}
}

//nolint:gosec // G407: fixed nonces are passed on purpose to check they are refused.
func TestKEMRejectsExtraParameters(t *testing.T) {
	// The KEM algorithms have no use for a nonce, a tag or associated data. Ignoring them would let a caller believe the data is bound to the ciphertext.
	message := make([]byte, 32)

	for _, algorithm := range SupportedKEMAlgorithms() {
		t.Run(algorithm, func(t *testing.T) {
			priv, pub := generateKEMTestKeys(t, algorithm)
			ciphertext, _, err := Encrypt(message, algorithm, pub, nil, nil)
			require.NoError(t, err)

			// Empty, non-nil values are fine
			_, _, err = Encrypt(message, algorithm, pub, []byte{}, []byte{})
			require.NoError(t, err)
			_, err = Decrypt(ciphertext, algorithm, priv, []byte{}, []byte{}, []byte{})
			require.NoError(t, err)

			_, _, err = Encrypt(message, algorithm, pub, make([]byte, 12), nil)
			require.ErrorIs(t, err, ErrInvalidNonce)
			_, _, err = Encrypt(message, algorithm, pub, nil, []byte("aad"))
			require.ErrorIs(t, err, ErrUnsupportedAssociatedData)

			_, err = Decrypt(ciphertext, algorithm, priv, make([]byte, 12), nil, nil)
			require.ErrorIs(t, err, ErrInvalidNonce)
			_, err = Decrypt(ciphertext, algorithm, priv, nil, make([]byte, 16), nil)
			require.ErrorIs(t, err, ErrInvalidTag)
			_, err = Decrypt(ciphertext, algorithm, priv, nil, nil, []byte("aad"))
			require.ErrorIs(t, err, ErrUnsupportedAssociatedData)
		})
	}
}

// A KEM key holds a private seed in an "oct" JWK. These tests make sure the seed cannot be used as a key for any other algorithm, and that KEM algorithms take nothing but their own keys.
//
//nolint:gosec // G407: the KEM algorithms take no nonce; nil is the intended value.
func TestKEMKeyConfusion(t *testing.T) {
	message := make([]byte, 32)
	nonces := [][]byte{nil, make([]byte, 12), make([]byte, 16), make([]byte, 24)}

	otherAlgs := append(SupportedSymmetricAlgorithms(), SupportedAsymmetricAlgorithms()...)
	otherAlgs = append(otherAlgs,
		Algorithm_A128GCMKW, Algorithm_A192GCMKW, Algorithm_A256GCMKW,
		Algorithm_ECDH_ES, Algorithm_ECDH_ES_A128KW, Algorithm_ECDH_ES_A192KW, Algorithm_ECDH_ES_A256KW,
		"unknown",
	)

	for _, algorithm := range SupportedKEMAlgorithms() {
		priv, pub := generateKEMTestKeys(t, algorithm)

		t.Run(algorithm+" key is refused by every other algorithm", func(t *testing.T) {
			for _, key := range []jwk.Key{priv, pub} {
				for _, alg := range otherAlgs {
					for _, nonce := range nonces {
						_, _, err := Encrypt(message, alg, key, nonce, nil)
						require.Errorf(t, err, "Encrypt with %s", alg)
						_, err = Decrypt(message, alg, key, nonce, make([]byte, 16), nil)
						require.Errorf(t, err, "Decrypt with %s", alg)

						_, _, err = EncryptSymmetric(message, alg, key, nonce, nil)
						require.Errorf(t, err, "EncryptSymmetric with %s", alg)
						_, err = DecryptSymmetric(message, alg, key, nonce, make([]byte, 16), nil)
						require.Errorf(t, err, "DecryptSymmetric with %s", alg)
					}

					_, err := EncryptPublicKey(message, alg, key, nil)
					require.Errorf(t, err, "EncryptPublicKey with %s", alg)
					_, err = DecryptPrivateKey(message, alg, key, nil)
					require.Errorf(t, err, "DecryptPrivateKey with %s", alg)
				}

				for _, alg := range SupportedSignatureAlgorithms() {
					_, err := SignPrivateKey(message, alg, key)
					require.Errorf(t, err, "SignPrivateKey with %s", alg)
					_, err = VerifyPublicKey(message, message, alg, key)
					require.Errorf(t, err, "VerifyPublicKey with %s", alg)
				}
			}
		})

		t.Run(algorithm+" refuses keys that are not its own", func(t *testing.T) {
			ciphertext, _, err := Encrypt(message, algorithm, pub, nil, nil)
			require.NoError(t, err)

			// A plain 32-byte symmetric key, the same size as a KEM seed
			plainOct, err := jwk.Import(make([]byte, 32))
			require.NoError(t, err)

			// A symmetric key that is bound to another algorithm
			octOtherAlg, err := jwk.Import(make([]byte, 32))
			require.NoError(t, err)
			require.NoError(t, octOtherAlg.Set(jwk.AlgorithmKey, Algorithm_A256KW))

			rsaKey, err := ParseKey([]byte(privateKeyRSAPKCS8), "application/x-pem-file")
			require.NoError(t, err)

			// A key for the other KEM
			var otherAlg string

			for _, a := range SupportedKEMAlgorithms() {
				if a != algorithm {
					otherAlg = a
				}
			}

			otherPriv, otherPub := generateKEMTestKeys(t, otherAlg)

			for name, key := range map[string]jwk.Key{
				"plain oct":         plainOct,
				"oct for A256KW":    octOtherAlg,
				"RSA":               rsaKey,
				"other KEM private": otherPriv,
				"other KEM public":  otherPub,
			} {
				_, _, err = Encrypt(message, algorithm, key, nil, nil)
				require.ErrorIsf(t, err, ErrKeyTypeMismatch, "Encrypt with key %s", name)
				_, err = Decrypt(ciphertext, algorithm, key, nil, nil, nil)
				require.ErrorIsf(t, err, ErrKeyTypeMismatch, "Decrypt with key %s", name)
			}
		})
	}
}

//nolint:gosec // G407: the KEM algorithms take no nonce; nil is the intended value.
func TestKEMPublicKey(t *testing.T) {
	message := []byte("0123456789abcdef0123456789abcdef")

	for _, algorithm := range SupportedKEMAlgorithms() {
		t.Run(algorithm, func(t *testing.T) {
			priv, pub := generateKEMTestKeys(t, algorithm)

			var privRaw, pubRaw []byte
			require.NoError(t, jwk.Export(priv, &privRaw))
			require.NoError(t, jwk.Export(pub, &pubRaw))

			for name, key := range map[string]jwk.Key{"from the private key": priv, "from the public key": pub} {
				t.Run(name, func(t *testing.T) {
					got, err := KEMPublicKey(key)
					require.NoError(t, err)
					require.Equal(t, algorithm, KEMKeyAlgorithm(got))

					var gotRaw []byte
					require.NoError(t, jwk.Export(got, &gotRaw))
					require.Equal(t, pubRaw, gotRaw)
					require.NotEqual(t, privRaw, gotRaw)

					ciphertext, _, err := Encrypt(message, algorithm, got, nil, nil)
					require.NoError(t, err)
					plaintext, err := Decrypt(ciphertext, algorithm, priv, nil, nil, nil)
					require.NoError(t, err)
					require.Equal(t, message, plaintext)

					_, err = Decrypt(ciphertext, algorithm, got, nil, nil, nil)
					require.ErrorIs(t, err, ErrKeyTypeMismatch)
				})
			}

			// This is why KEMPublicKey exists: jwx copies an "oct" key, seed included.
			t.Run("the key's own PublicKey method keeps the private seed", func(t *testing.T) {
				copied, err := priv.PublicKey()
				require.NoError(t, err)

				var copiedRaw []byte
				require.NoError(t, jwk.Export(copied, &copiedRaw))
				require.Equal(t, privRaw, copiedRaw)
			})
		})
	}

	t.Run("not a KEM key", func(t *testing.T) {
		key, err := jwk.Import(make([]byte, 32))
		require.NoError(t, err)

		_, err = KEMPublicKey(key)
		require.ErrorIs(t, err, ErrKeyTypeMismatch)
	})
}
