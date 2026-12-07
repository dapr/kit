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
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_KeyAlgorithm_values(t *testing.T) {
	// The numeric values are relied on by callers built against older
	// versions, they must never change.
	assert.Equal(t, 0, int(KeyAlgorithmEd25519))
	assert.Equal(t, 1, int(KeyAlgorithmRSA))
	assert.Equal(t, 2, int(KeyAlgorithmECDSA))
	assert.Equal(t, 3, int(KeyAlgorithmECDSAP384))
	assert.Equal(t, 4, int(KeyAlgorithmRSA3072))
	assert.Equal(t, 5, int(KeyAlgorithmRSA4096))
	assert.Equal(t, 6, int(KeyAlgorithmMLDSA65))
	assert.Equal(t, 7, int(KeyAlgorithmMLDSA87))
}

func Test_ParseKeyAlgorithm(t *testing.T) {
	tests := map[string]struct {
		exp       KeyAlgorithm
		canonical string
	}{
		"ed25519":    {KeyAlgorithmEd25519, "ed25519"},
		"ED25519":    {KeyAlgorithmEd25519, "ed25519"},
		"ecdsa":      {KeyAlgorithmECDSA, "ecdsa-p256"},
		"ecdsa-p256": {KeyAlgorithmECDSA, "ecdsa-p256"},
		"ECDSA-P384": {KeyAlgorithmECDSAP384, "ecdsa-p384"},
		"rsa":        {KeyAlgorithmRSA, "rsa-2048"},
		"rsa-2048":   {KeyAlgorithmRSA, "rsa-2048"},
		"rsa-3072":   {KeyAlgorithmRSA3072, "rsa-3072"},
		"RSA-4096":   {KeyAlgorithmRSA4096, "rsa-4096"},
		"mldsa65":    {KeyAlgorithmMLDSA65, "mldsa65"},
		"ML-DSA-65":  {KeyAlgorithmMLDSA65, "mldsa65"},
		"MLDSA87":    {KeyAlgorithmMLDSA87, "mldsa87"},
		"ml-dsa-87":  {KeyAlgorithmMLDSA87, "mldsa87"},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			alg, err := ParseKeyAlgorithm(name)
			require.NoError(t, err)
			assert.Equal(t, tc.exp, alg)
			assert.Equal(t, tc.canonical, alg.String())
		})
	}

	for _, name := range []string{"", "rsa-1024", "ecdsa-p521", "ed448", " ed25519", "mldsa44", "ml-dsa-44", "mldsa"} {
		t.Run("invalid "+name, func(t *testing.T) {
			_, err := ParseKeyAlgorithm(name)
			require.ErrorContains(t, err, "unsupported key algorithm")
		})
	}
}

func Test_GenerateKey(t *testing.T) {
	for alg := range keyAlgorithms {
		t.Run(KeyAlgorithm(alg).String(), func(t *testing.T) {
			key, err := GenerateKey(KeyAlgorithm(alg))
			require.NoError(t, err)
			require.NoError(t, ValidatePublicKey(key.Public()))

			parsed, err := ParseKeyAlgorithm(KeyAlgorithm(alg).String())
			require.NoError(t, err)
			assert.Equal(t, KeyAlgorithm(alg), parsed)
		})
	}

	for _, alg := range []KeyAlgorithm{-1, KeyAlgorithm(len(keyAlgorithms))} {
		_, err := GenerateKey(alg)
		require.ErrorContains(t, err, "unsupported key algorithm")
		assert.Contains(t, alg.String(), "unknown")
	}
}

func Test_GenerateKey_MLDSA(t *testing.T) {
	for alg, params := range map[KeyAlgorithm]mldsa.Parameters{
		KeyAlgorithmMLDSA65: mldsa.MLDSA65(),
		KeyAlgorithmMLDSA87: mldsa.MLDSA87(),
	} {
		key, err := GenerateKey(alg)
		require.NoError(t, err)

		pub, ok := key.Public().(*mldsa.PublicKey)
		require.True(t, ok, "expected *mldsa.PublicKey, got %T", key.Public())
		assert.Equal(t, params, pub.Parameters())
	}
}

func Test_ValidatePublicKey(t *testing.T) {
	ec := func(curve elliptic.Curve) crypto.PublicKey {
		key, err := ecdsa.GenerateKey(curve, rand.Reader)
		require.NoError(t, err)

		return key.Public()
	}
	// Only the modulus size is checked, so avoid generating large RSA keys.
	rsaBits := func(bits int) crypto.PublicKey {
		return &rsa.PublicKey{N: new(big.Int).Lsh(big.NewInt(1), uint(bits-1)), E: 65537}
	}
	x25519, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)

	mldsaKey := func(params mldsa.Parameters) crypto.PublicKey {
		key, kerr := mldsa.GenerateKey(params)
		require.NoError(t, kerr)

		return key.Public()
	}

	tests := map[string]struct {
		key    crypto.PublicKey
		expErr string
	}{
		"ECDSA P-224": {ec(elliptic.P224()), "unsupported ECDSA curve P-224"},
		"ECDSA P-256": {ec(elliptic.P256()), ""},
		"ECDSA P-384": {ec(elliptic.P384()), ""},
		"ECDSA P-521": {ec(elliptic.P521()), ""},
		"RSA 1024":    {rsaBits(1024), "unsupported RSA key size 1024"},
		"RSA 2047":    {rsaBits(2047), "unsupported RSA key size 2047"},
		"RSA 2048":    {rsaBits(2048), ""},
		"RSA 8192":    {rsaBits(8192), ""},
		"RSA 8193":    {rsaBits(8193), "unsupported RSA key size 8193"},
		"ML-DSA-44":   {mldsaKey(mldsa.MLDSA44()), "unsupported ML-DSA parameter set ML-DSA-44"},
		"ML-DSA-65":   {mldsaKey(mldsa.MLDSA65()), ""},
		"ML-DSA-87":   {mldsaKey(mldsa.MLDSA87()), ""},
		"X25519":      {x25519.Public(), "unsupported public key type"},
		"nil":         {nil, "unsupported public key type"},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := ValidatePublicKey(tc.key)
			if tc.expErr == "" {
				require.NoError(t, err)
				return
			}

			require.ErrorContains(t, err, tc.expErr)
		})
	}
}
