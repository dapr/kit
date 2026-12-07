/*
Copyright 2022 The Dapr Authors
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
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"slices"
	"testing"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/stretchr/testify/require"
)

func TestEmptyKey(t *testing.T) {
	key, err := ParseKey([]byte{}, "")
	require.Error(t, err)
	require.EqualError(t, err, "key is empty")
	require.Nil(t, key)
}

func TestPEMKeysWithLeadingWhitespace(t *testing.T) {
	// Without a content type, PEM is detected from the content. Leading whitespace must not turn a PEM file into a symmetric key holding the PEM text.
	for name, raw := range map[string]string{
		"RSA private PKCS#8": privateKeyRSAPKCS8,
		"RSA public PKIX":    publicKeyRSAPKIX,
		"Ed25519 private":    privateKeyEd25519PKCS8,
		"P-256 public":       publicKeyP256PKIX,
	} {
		t.Run(name, func(t *testing.T) {
			key, err := ParseKey([]byte("\n  \n"+raw), "")
			require.NoError(t, err)
			require.NotEqual(t, jwa.OctetSeq(), key.KeyType())
		})
	}

	t.Run("raw symmetric key is unchanged", func(t *testing.T) {
		raw := append([]byte(" \n"), make([]byte, 29)...)
		key, err := ParseKey(raw, "")
		require.NoError(t, err)

		var exported []byte
		require.NoError(t, jwk.Export(key, &exported))
		require.Equal(t, raw, exported)
	})
}

func TestSymmetricKeys(t *testing.T) {
	rawKey := make([]byte, 16)
	_, rawErr := io.ReadFull(rand.Reader, rawKey)
	require.NoError(t, rawErr)

	rawKeyJSON, _ := json.Marshal(map[string]any{
		"kty": "oct",
		"k":   rawKey,
	})

	testSymmetricKey := func(parse []byte, contentType string) func(t *testing.T) {
		return func(t *testing.T) {
			var (
				key      jwk.Key
				exported []byte
				err      error
			)

			t.Run("parse", func(t *testing.T) {
				key, err = ParseKey(parse, contentType)
				require.NoError(t, err)
				require.Equal(t, jwa.OctetSeq(), key.KeyType())

				err = jwk.Export(key, &exported)
				require.NoError(t, err)
				require.Equal(t, rawKey, exported)
			})

			t.Run("serialize", func(t *testing.T) {
				require.NotNil(t, key)
				exported, err = SerializeKey(key)
				require.NoError(t, err)
				require.Equal(t, rawKey, exported)
			})
		}
	}

	t.Run("raw bytes", testSymmetricKey(rawKey, ""))
	t.Run("base64 standard with padding", testSymmetricKey([]byte(base64.StdEncoding.EncodeToString(rawKey)), ""))
	t.Run("base64 standard without padding", testSymmetricKey([]byte(base64.RawStdEncoding.EncodeToString(rawKey)), ""))
	t.Run("base64 standard with padding and trailing newline", testSymmetricKey([]byte(base64.StdEncoding.EncodeToString(rawKey)+"\n"), ""))
	t.Run("base64 standard without padding and trailing newline", testSymmetricKey([]byte(base64.RawStdEncoding.EncodeToString(rawKey)+"\n"), ""))
	t.Run("base64 url with padding", testSymmetricKey([]byte(base64.URLEncoding.EncodeToString(rawKey)), ""))
	t.Run("base64 url without padding", testSymmetricKey([]byte(base64.RawURLEncoding.EncodeToString(rawKey)), ""))
	t.Run("base64 url with padding and trailing newline", testSymmetricKey([]byte(base64.URLEncoding.EncodeToString(rawKey)+"\n"), ""))
	t.Run("base64 url without padding and trailing newline", testSymmetricKey([]byte(base64.RawURLEncoding.EncodeToString(rawKey)+"\n"), ""))
	t.Run("JSON with content-type", testSymmetricKey(rawKeyJSON, "application/json"))
	t.Run("JSON without content-type", testSymmetricKey(rawKeyJSON, ""))
}

func TestPrivateKeysRSA(t *testing.T) {
	testPrivateKey := func(parse []byte, contentType string) func(t *testing.T) {
		return func(t *testing.T) {
			var (
				key      jwk.Key
				exported []byte
				err      error
			)

			t.Run("parse", func(t *testing.T) {
				key, err = ParseKey(parse, contentType)
				require.NoError(t, err)
				require.Equal(t, jwa.RSA(), key.KeyType())
			})

			t.Run("serialize", func(t *testing.T) {
				require.NotNil(t, key)
				exported, err = SerializeKey(key)
				require.NoError(t, err)
				require.NotEmpty(t, exported)
				exportedPEM := pem.EncodeToMemory(&pem.Block{
					Type:  "PRIVATE KEY",
					Bytes: exported,
				})
				require.Equal(t, privateKeyRSAPKCS8, string(exportedPEM))
			})
		}
	}

	t.Run("PEM PKCS#8 with content-type", testPrivateKey([]byte(privateKeyRSAPKCS8), "application/x-pem-file"))
	t.Run("PEM PKCS#8 with content-type 2", testPrivateKey([]byte(privateKeyRSAPKCS8), "application/pkcs8"))
	t.Run("PEM PKCS#8 without content-type", testPrivateKey([]byte(privateKeyRSAPKCS8), ""))
	t.Run("PEM PKCS#1 with content-type", testPrivateKey([]byte(privateKeyRSAPKCS1), "application/x-pem-file"))
	t.Run("PEM PKCS#1 without content-type", testPrivateKey([]byte(privateKeyRSAPKCS1), ""))
	t.Run("JSON with content-type", testPrivateKey([]byte(privateKeyRSAJSON), "application/json"))
	t.Run("JSON without content-type", testPrivateKey([]byte(privateKeyRSAJSON), ""))
}

func TestPublicKeysRSA(t *testing.T) {
	testPublicKey := func(parse []byte, contentType string) func(t *testing.T) {
		return func(t *testing.T) {
			var (
				key      jwk.Key
				exported []byte
				err      error
			)

			t.Run("parse", func(t *testing.T) {
				key, err = ParseKey(parse, contentType)
				require.NoError(t, err)
				require.Equal(t, jwa.RSA(), key.KeyType())
			})

			t.Run("serialize", func(t *testing.T) {
				require.NotNil(t, key)
				exported, err = SerializeKey(key)
				require.NoError(t, err)
				require.NotEmpty(t, exported)
				exportedPEM := pem.EncodeToMemory(&pem.Block{
					Type:  "PUBLIC KEY",
					Bytes: exported,
				})
				require.Equal(t, publicKeyRSAPKIX, string(exportedPEM))
			})
		}
	}

	t.Run("PEM PKIX with content-type", testPublicKey([]byte(publicKeyRSAPKIX), "application/x-pem-file"))
	t.Run("PEM PKIX without content-type", testPublicKey([]byte(publicKeyRSAPKIX), ""))
	t.Run("PEM PKCS#1 with content-type", testPublicKey([]byte(publicKeyRSAPKCS1), "application/x-pem-file"))
	t.Run("PEM PKCS#1 without content-type", testPublicKey([]byte(publicKeyRSAPKCS1), ""))
	t.Run("JSON with content-type", testPublicKey([]byte(publicKeyRSAJSON), "application/json"))
	t.Run("JSON without content-type", testPublicKey([]byte(publicKeyRSAJSON), ""))
}

func TestPrivateKeysEd25519(t *testing.T) {
	testPrivateKey := func(parse []byte, contentType string) func(t *testing.T) {
		return func(t *testing.T) {
			var (
				key      jwk.Key
				exported []byte
				err      error
			)

			t.Run("parse", func(t *testing.T) {
				key, err = ParseKey(parse, contentType)
				require.NoError(t, err)
				require.Equal(t, jwa.OKP(), key.KeyType())

				var crv jwa.EllipticCurveAlgorithm
				require.NoError(t, key.Get("crv", &crv))
				require.Equal(t, jwa.Ed25519(), crv)
			})

			t.Run("serialize", func(t *testing.T) {
				require.NotNil(t, key)
				exported, err = SerializeKey(key)
				require.NoError(t, err)
				require.NotEmpty(t, exported)
				exportedPEM := pem.EncodeToMemory(&pem.Block{
					Type:  "PRIVATE KEY",
					Bytes: exported,
				})
				require.Equal(t, privateKeyEd25519PKCS8, string(exportedPEM))
			})
		}
	}

	t.Run("PEM PKCS#8 with content-type", testPrivateKey([]byte(privateKeyEd25519PKCS8), "application/x-pem-file"))
	t.Run("PEM PKCS#8 with content-type 2", testPrivateKey([]byte(privateKeyEd25519PKCS8), "application/pkcs8"))
	t.Run("PEM PKCS#8 without content-type", testPrivateKey([]byte(privateKeyEd25519PKCS8), ""))
	t.Run("JSON with content-type", testPrivateKey([]byte(privateKeyEd25519JSON), "application/json"))
	t.Run("JSON without content-type", testPrivateKey([]byte(privateKeyEd25519JSON), ""))
}

func TestPublicKeysEd25519(t *testing.T) {
	testPublicKey := func(parse []byte, contentType string) func(t *testing.T) {
		return func(t *testing.T) {
			var (
				key      jwk.Key
				exported []byte
				err      error
			)

			t.Run("parse", func(t *testing.T) {
				key, err = ParseKey(parse, contentType)
				require.NoError(t, err)
				require.Equal(t, jwa.OKP(), key.KeyType())

				var crv jwa.EllipticCurveAlgorithm
				require.NoError(t, key.Get("crv", &crv))
				require.Equal(t, jwa.Ed25519(), crv)
			})

			t.Run("serialize", func(t *testing.T) {
				require.NotNil(t, key)
				exported, err = SerializeKey(key)
				require.NoError(t, err)
				require.NotEmpty(t, exported)
				exportedPEM := pem.EncodeToMemory(&pem.Block{
					Type:  "PUBLIC KEY",
					Bytes: exported,
				})
				require.Equal(t, publicKeyEd25519PKIX, string(exportedPEM))
			})
		}
	}

	t.Run("PEM PKIX with content-type", testPublicKey([]byte(publicKeyEd25519PKIX), "application/x-pem-file"))
	t.Run("PEM PKIX without content-type", testPublicKey([]byte(publicKeyEd25519PKIX), ""))
	t.Run("JSON with content-type", testPublicKey([]byte(publicKeyEd25519JSON), "application/json"))
	t.Run("JSON without content-type", testPublicKey([]byte(publicKeyEd25519JSON), ""))
}

func TestPrivateKeysP256(t *testing.T) {
	testPrivateKey := func(parse []byte, contentType string) func(t *testing.T) {
		return func(t *testing.T) {
			var (
				key      jwk.Key
				exported []byte
				err      error
			)

			t.Run("parse", func(t *testing.T) {
				key, err = ParseKey(parse, contentType)
				require.NoError(t, err)
				require.Equal(t, jwa.EC(), key.KeyType())

				var crv jwa.EllipticCurveAlgorithm
				require.NoError(t, key.Get("crv", &crv))
				require.Equal(t, jwa.P256(), crv)
			})

			t.Run("serialize", func(t *testing.T) {
				require.NotNil(t, key)
				exported, err = SerializeKey(key)
				require.NoError(t, err)
				require.NotEmpty(t, exported)
				exportedPEM := pem.EncodeToMemory(&pem.Block{
					Type:  "PRIVATE KEY",
					Bytes: exported,
				})
				require.Equal(t, privateKeyP256PKCS8, string(exportedPEM))
			})
		}
	}

	t.Run("PEM EC with content-type", testPrivateKey([]byte(privateKeyP256EC), "application/x-pem-file"))
	t.Run("PEM EC without content-type", testPrivateKey([]byte(privateKeyP256EC), ""))
	t.Run("PEM PKCS8 with content-type", testPrivateKey([]byte(privateKeyP256PKCS8), "application/x-pem-file"))
	t.Run("PEM PKCS8 without content-type", testPrivateKey([]byte(privateKeyP256PKCS8), ""))
	t.Run("JSON with content-type", testPrivateKey([]byte(privateKeyP256JSON), "application/json"))
	t.Run("JSON without content-type", testPrivateKey([]byte(privateKeyP256JSON), ""))
}

func TestPublicKeysP256(t *testing.T) {
	testPublicKey := func(parse []byte, contentType string) func(t *testing.T) {
		return func(t *testing.T) {
			var (
				key      jwk.Key
				exported []byte
				err      error
			)

			t.Run("parse", func(t *testing.T) {
				key, err = ParseKey(parse, contentType)
				require.NoError(t, err)
				require.Equal(t, jwa.EC(), key.KeyType())

				var crv jwa.EllipticCurveAlgorithm
				require.NoError(t, key.Get("crv", &crv))
				require.Equal(t, jwa.P256(), crv)
			})

			t.Run("serialize", func(t *testing.T) {
				require.NotNil(t, key)
				exported, err = SerializeKey(key)
				require.NoError(t, err)
				require.NotEmpty(t, exported)
				exportedPEM := pem.EncodeToMemory(&pem.Block{
					Type:  "PUBLIC KEY",
					Bytes: exported,
				})
				require.Equal(t, publicKeyP256PKIX, string(exportedPEM))
			})
		}
	}

	t.Run("PEM PKIX with content-type", testPublicKey([]byte(publicKeyP256PKIX), "application/x-pem-file"))
	t.Run("PEM PKIX without content-type", testPublicKey([]byte(publicKeyP256PKIX), ""))
	t.Run("JSON with content-type", testPublicKey([]byte(publicKeyP256JSON), "application/json"))
	t.Run("JSON without content-type", testPublicKey([]byte(publicKeyP256JSON), ""))
}

// jwx v3 fails to parse a JWK with an "alg" it does not know.
func TestJWKWithDaprAlgorithmNames(t *testing.T) {
	for _, alg := range slices.Concat(
		SupportedSymmetricAlgorithms(),
		SupportedAsymmetricAlgorithms(),
		SupportedSignatureAlgorithms(),
		SupportedKEMAlgorithms(),
	) {
		t.Run(alg, func(t *testing.T) {
			j, err := json.Marshal(map[string]any{"kty": "oct", "k": make([]byte, 32), "alg": alg})
			require.NoError(t, err)

			key, err := jwk.ParseKey(j)
			require.NoError(t, err)

			keyAlg, ok := key.Algorithm()
			require.True(t, ok)
			require.Equal(t, alg, keyAlg.String())

			set, err := jwk.Parse([]byte(`{"keys":[` + string(j) + `]}`))
			require.NoError(t, err)
			require.Equal(t, 1, set.Len())
		})
	}
}
