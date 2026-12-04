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

package v1

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/stretchr/testify/require"

	kitcrypto "github.com/dapr/kit/crypto"
)

const (
	keyAES128 = "aes128"
	keyAES256 = "aes256"
)

// These tests wrap the file key for real with kit/crypto, the same way the Dapr crypto components do.

func kitWrapFns(keys map[string]jwk.Key) (WrapKeyFn, UnwrapKeyFn) {
	wrap := func(plaintextKey []byte, algorithm, keyName string, nonce []byte) ([]byte, []byte, error) {
		return kitcrypto.Encrypt(plaintextKey, algorithm, keys[keyName], nonce, nil)
	}
	unwrap := func(wrappedKey []byte, algorithm, keyName string, nonce, tag []byte) ([]byte, error) {
		key, ok := keys[keyName]
		if !ok {
			return nil, errors.New("key not found")
		}

		return kitcrypto.Decrypt(wrappedKey, algorithm, key, nonce, tag, nil)
	}

	return wrap, unwrap
}

func keyWrapTestKeys(t *testing.T) map[string]jwk.Key {
	t.Helper()

	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}

	keys := map[string]jwk.Key{}

	var err error

	keys[keyAES128], err = jwk.Import(raw[:16])
	require.NoError(t, err)
	keys["aes192"], err = jwk.Import(raw[:24])
	require.NoError(t, err)
	keys[keyAES256], err = jwk.Import(raw)
	require.NoError(t, err)

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	keys["rsa"], err = jwk.Import(rsaKey)
	require.NoError(t, err)

	for _, alg := range kitcrypto.SupportedKEMAlgorithms() {
		for _, name := range []string{alg, alg + "-other"} {
			privPEM, pubPEM, err := kitcrypto.GenerateKEMKey(alg)
			require.NoError(t, err)
			keys[name], err = kitcrypto.ParseKey(privPEM, "")
			require.NoError(t, err)
			keys[name+"-public"], err = kitcrypto.ParseKey(pubPEM, "")
			require.NoError(t, err)
		}
	}

	return keys
}

func TestKeyWrapRoundTrip(t *testing.T) {
	keys := keyWrapTestKeys(t)
	wrapKeyFn, unwrapKeyFn := kitWrapFns(keys)

	tests := []struct {
		algorithm KeyAlgorithm
		keyName   string
		// Key used to encrypt, if not keyName
		encryptKey string
		wrongKey   string
		wfkSize    int
	}{
		{algorithm: KeyAlgorithmAES256KW, keyName: keyAES256, wrongKey: keyAES128},
		{algorithm: KeyAlgorithmAES128CBC, keyName: keyAES128, wrongKey: keyAES256},
		{algorithm: KeyAlgorithmAES192CBC, keyName: "aes192", wrongKey: keyAES256},
		{algorithm: KeyAlgorithmAES256CBC, keyName: keyAES256, wrongKey: keyAES128},
		{algorithm: KeyAlgorithmAES256CBCAlias, keyName: keyAES256, wrongKey: keyAES128},
		{algorithm: KeyAlgorithmRSAOAEP256, keyName: "rsa", wrongKey: keyAES256},
		{algorithm: KeyAlgorithmMLKEM768X25519, keyName: "MLKEM768-X25519", wrongKey: "MLKEM768-X25519-other", wfkSize: 1168},
		{algorithm: KeyAlgorithmMLKEM768X25519, keyName: "MLKEM768-X25519", encryptKey: "MLKEM768-X25519-public", wrongKey: "MLKEM768-X25519-public"},
		{algorithm: KeyAlgorithmMLKEM768X25519, keyName: "MLKEM768-X25519", wrongKey: "MLKEM1024-P384"},
		{algorithm: KeyAlgorithmMLKEM1024P384, keyName: "MLKEM1024-P384", wrongKey: "MLKEM1024-P384-other", wfkSize: 1713},
		{algorithm: KeyAlgorithmMLKEM1024P384, keyName: "MLKEM1024-P384", encryptKey: "MLKEM1024-P384-public", wrongKey: keyAES256},
	}
	for _, tt := range tests {
		if tt.encryptKey == "" {
			tt.encryptKey = tt.keyName
		}

		t.Run(string(tt.algorithm)+" "+tt.encryptKey+" "+tt.wrongKey, func(t *testing.T) {
			enc, err := Encrypt(bytes.NewReader([]byte("hello world")), EncryptOptions{
				WrapKeyFn:         wrapKeyFn,
				KeyName:           tt.encryptKey,
				DecryptionKeyName: tt.keyName,
				Algorithm:         tt.algorithm,
			})
			require.NoError(t, err)
			encData, err := io.ReadAll(enc)
			require.NoError(t, err)

			dec, err := Decrypt(bytes.NewReader(encData), DecryptOptions{UnwrapKeyFn: unwrapKeyFn})
			require.NoError(t, err)
			decData, err := io.ReadAll(dec)
			require.NoError(t, err)
			require.Equal(t, "hello world", string(decData))

			_, err = Decrypt(bytes.NewReader(encData), DecryptOptions{UnwrapKeyFn: unwrapKeyFn, KeyName: tt.wrongKey})
			require.ErrorIs(t, err, ErrDecryptionSignature)

			// A tampered wrapped file key must fail the same way
			parts := bytes.SplitN(encData, []byte{'\n'}, 3)

			var manifest Manifest
			require.NoError(t, json.Unmarshal(parts[1], &manifest))

			if tt.wfkSize != 0 {
				require.Len(t, manifest.WFK, tt.wfkSize)
			}

			manifest.WFK[0] ^= 0x01
			parts[1], err = json.Marshal(&manifest)
			require.NoError(t, err)
			_, err = Decrypt(bytes.NewReader(bytes.Join(parts, []byte{'\n'})), DecryptOptions{UnwrapKeyFn: unwrapKeyFn})
			require.ErrorIs(t, err, ErrDecryptionSignature)
		})
	}
}

// The A256KW file was produced on 03/12/2026 from kit commit ddd3e6d, before any change to the key-wrap code.
// The CBC files pin the all-zero IV.
// There are no golden files for the asymmetric algorithms: they would need a private key in the repository.
func TestKeyWrapGolden(t *testing.T) {
	keys := keyWrapTestKeys(t)
	_, unwrapKeyFn := kitWrapFns(keys)

	for fileName, keyName := range map[string]string{
		"keywrap-A256KW.enc":        keyAES256,
		"keywrap-A128CBC-NOPAD.enc": keyAES128,
		"keywrap-A192CBC-NOPAD.enc": "aes192",
		"keywrap-A256CBC-NOPAD.enc": keyAES256,
	} {
		t.Run(fileName, func(t *testing.T) {
			f, err := os.Open(filepath.Join("testdata", fileName))
			require.NoError(t, err)

			defer f.Close()

			dec, err := Decrypt(f, DecryptOptions{UnwrapKeyFn: unwrapKeyFn, KeyName: keyName})
			require.NoError(t, err)
			decData, err := io.ReadAll(dec)
			require.NoError(t, err)
			require.Equal(t, "hello world", string(decData))
		})
	}
}

func TestDecryptUnknownKeyWrapAlgorithm(t *testing.T) {
	// A reader that does not know a key-wrap algorithm ID must reject the document before calling UnwrapKeyFn.
	doc := "dapr.io/enc/v1\n" +
		`{"k":"mykey","kw":99,"wfk":"p8GMln9VhA01d2JZr4/vXePfK5krSy2rIZvjoIiC/tC1X1K3TdM1cQ==","cph":1,"np":"XF9v1FQhhg=="}` + "\n" +
		"pBDKLrhAWL7IAvDKBV/v7lmbTG6AEZbf3srUN0Pnn30=\n"
	_, err := Decrypt(bytes.NewReader([]byte(doc)), DecryptOptions{
		UnwrapKeyFn: func([]byte, string, string, []byte, []byte) ([]byte, error) {
			t.Fatal("UnwrapKeyFn must not be called")
			return nil, nil
		},
	})
	require.EqualError(t, err, "invalid header: invalid manifest")
}
