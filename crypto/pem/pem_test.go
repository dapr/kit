/*
Copyright 2023 The Dapr Authors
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

package pem

import (
	"bytes"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestEncodePrivateKey(t *testing.T) {
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("failed to generate ECDSA key: %v", err)
	}

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("failed to generate RSA key: %v", err)
	}

	_, ed25519Key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("failed to generate Ed25519 key: %v", err)
	}

	mldsa65Key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("failed to generate ML-DSA-65 key: %v", err)
	}

	mldsa87Key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		t.Fatalf("failed to generate ML-DSA-87 key: %v", err)
	}

	tests := []struct {
		name      string
		key       any
		wantErr   bool
		errSubstr string
	}{
		{
			name: "ML-DSA-65",
			key:  mldsa65Key,
		},
		{
			name: "ML-DSA-87",
			key:  mldsa87Key,
		},
		{
			name: "ECDSA P-256",
			key:  ecKey,
		},
		{
			name: "RSA 2048",
			key:  rsaKey,
		},
		{
			name: "Ed25519",
			key:  ed25519Key,
		},
		{
			name:      "unsupported type",
			key:       "not a key",
			wantErr:   true,
			errSubstr: "unknown key type",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			encoded, err := EncodePrivateKey(tt.key)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}

				if tt.errSubstr != "" && !strings.Contains(err.Error(), tt.errSubstr) {
					t.Fatalf("expected error containing %q, got %q", tt.errSubstr, err.Error())
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(encoded) == 0 {
				t.Fatal("encoded output is empty")
			}

			decoded, err := DecodePEMPrivateKey(encoded)
			if err != nil {
				t.Fatalf("roundtrip decode failed: %v", err)
			}

			if !keysEqual(t, tt.key, decoded) {
				t.Fatal("roundtrip key does not match original")
			}
		})
	}
}

func TestDecodePEMPrivateKeyNotSigner(t *testing.T) {
	x25519Key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("failed to generate X25519 key: %v", err)
	}

	der, err := x509.MarshalPKCS8PrivateKey(x25519Key)
	if err != nil {
		t.Fatalf("failed to marshal X25519 key: %v", err)
	}

	key, err := DecodePEMPrivateKey(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if err == nil {
		t.Fatalf("expected error, got key of type %T", key)
	}

	if !strings.Contains(err.Error(), "not a signing key") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// keysEqual compares the original key with the decoded signer using
// the key type's Equal method.
func keysEqual(t *testing.T, original any, decoded crypto.Signer) bool {
	t.Helper()

	orig, ok := original.(interface {
		Equal(x crypto.PrivateKey) bool
	})
	if !ok {
		t.Errorf("unknown key type %T", original)
		return false
	}

	return orig.Equal(decoded)
}

func TestPublicKeysEqual(t *testing.T) {
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	edPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	mldsa65Key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}

	mldsa65Other, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}

	mldsa87Key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		t.Fatal(err)
	}

	keys := []crypto.PublicKey{
		ecKey.Public(), rsaKey.Public(), edPub,
		mldsa65Key.Public(), mldsa65Other.Public(), mldsa87Key.Public(),
	}

	for i, a := range keys {
		for j, b := range keys {
			equal, eqErr := PublicKeysEqual(a, b)
			if eqErr != nil {
				t.Fatalf("unexpected error comparing %T and %T: %v", a, b, eqErr)
			}

			if equal != (i == j) {
				t.Fatalf("PublicKeysEqual(%T [%d], %T [%d]) = %v", a, i, b, j, equal)
			}
		}
	}

	_, err = PublicKeysEqual("not a key", edPub)
	if err == nil {
		t.Fatal("expected error for a non-key type")
	}
}

func TestDecodePEMCertificates(t *testing.T) {
	genCert := func(t *testing.T, cn string) (*x509.Certificate, []byte, []byte) {
		t.Helper()

		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("failed to generate key: %v", err)
		}

		tmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(1),
			Subject:               pkix.Name{CommonName: cn},
			NotBefore:             time.Now().Add(-time.Minute),
			NotAfter:              time.Now().Add(time.Hour),
			IsCA:                  true,
			BasicConstraintsValid: true,
		}

		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
		if err != nil {
			t.Fatalf("failed to create certificate: %v", err)
		}

		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatalf("failed to parse certificate: %v", err)
		}

		certPEM, err := EncodeX509(cert)
		if err != nil {
			t.Fatalf("failed to encode certificate: %v", err)
		}

		keyPEM, err := EncodePrivateKey(key)
		if err != nil {
			t.Fatalf("failed to encode key: %v", err)
		}

		return cert, certPEM, keyPEM
	}

	cert1, cert1PEM, key1PEM := genCert(t, "root1")
	cert2, cert2PEM, _ := genCert(t, "root2")

	join := func(blocks ...[]byte) []byte {
		return bytes.Join(blocks, nil)
	}

	tests := []struct {
		name    string
		input   []byte
		want    []*x509.Certificate
		wantErr bool
	}{
		{
			name:  "single certificate",
			input: cert1PEM,
			want:  []*x509.Certificate{cert1},
		},
		{
			name:  "multiple certificates",
			input: join(cert1PEM, cert2PEM),
			want:  []*x509.Certificate{cert1, cert2},
		},
		{
			name:  "non-certificate block before certificate",
			input: join(key1PEM, cert1PEM),
			want:  []*x509.Certificate{cert1},
		},
		{
			name:  "non-certificate block between certificates",
			input: join(cert1PEM, key1PEM, cert2PEM),
			want:  []*x509.Certificate{cert1, cert2},
		},
		{
			name:  "non-certificate block after certificates",
			input: join(cert1PEM, cert2PEM, key1PEM),
			want:  []*x509.Certificate{cert1, cert2},
		},
		{
			name:    "only non-certificate block",
			input:   key1PEM,
			wantErr: true,
		},
		{
			name:    "not PEM",
			input:   []byte("not a pem"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DecodePEMCertificates(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(got) != len(tt.want) {
				t.Fatalf("expected %d certificates, got %d", len(tt.want), len(got))
			}

			for i := range tt.want {
				if !got[i].Equal(tt.want[i]) {
					t.Fatalf("certificate %d: expected subject %q, got %q", i, tt.want[i].Subject, got[i].Subject)
				}
			}
		})
	}
}
