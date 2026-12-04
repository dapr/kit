/*
Copyright 2024 The Dapr Authors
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
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/svid/jwtsvid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clocktesting "k8s.io/utils/clock/testing"

	"github.com/dapr/kit/crypto/test"
	"github.com/dapr/kit/logger"
)

func Test_renewalTime(t *testing.T) {
	now := time.Now()
	assert.Equal(t, now, renewalTime(now, now))

	in1Min := now.Add(time.Minute)
	in30 := now.Add(time.Second * 30)
	assert.Equal(t, in30, renewalTime(now, in1Min))
}

func Test_calculateRenewalTime(t *testing.T) {
	now := time.Now()

	certShort := &x509.Certificate{
		NotBefore: now,
		NotAfter:  now.Add(10 * time.Hour),
	}

	certLong := &x509.Certificate{
		NotBefore: now,
		NotAfter:  now.Add(24 * time.Hour),
	}

	// Expected renewal times for certificates (50% of validity period)
	certShortRenewal := now.Add(5 * time.Hour)

	// Create JWT SVIDs with different expiry times
	jwtEarlier := &jwtsvid.SVID{
		Expiry: now.Add(8 * time.Hour),
	}

	jwtLater := &jwtsvid.SVID{
		Expiry: now.Add(30 * time.Hour),
	}

	// Expected JWT renewal time (50% of remaining time)
	jwtEarlierRenewal := now.Add(4 * time.Hour)

	tests := []struct {
		name     string
		cert     *x509.Certificate
		jwt      *jwtsvid.SVID
		expected time.Time
	}{
		{
			name:     "Certificate only",
			cert:     certShort,
			jwt:      nil,
			expected: certShortRenewal,
		},
		{
			name:     "Certificate and JWT, JWT earlier",
			cert:     certLong,
			jwt:      jwtEarlier,
			expected: jwtEarlierRenewal,
		},
		{
			name:     "Certificate and JWT, Certificate earlier",
			cert:     certShort,
			jwt:      jwtLater,
			expected: certShortRenewal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := calculateRenewalTime(now, tt.cert, tt.jwt)

			assert.WithinDuration(t, tt.expected, *actual, time.Millisecond,
				"Renewal time does not match expected value")
		})
	}
}

func Test_fetchIdentity_perAudienceParseError_includesAudience(t *testing.T) {
	pki := test.GenPKI(t, test.PKIOptions{
		LeafID: spiffeid.RequireFromString("spiffe://example.com/foo/bar"),
	})

	badToken := ""

	s := New(Options{
		Log: logger.NewLogger("test"),
		RequestSVIDFn: func(context.Context, []byte) (*SVIDResponse, error) {
			return &SVIDResponse{
				X509Certificates: []*x509.Certificate{pki.LeafCert},
				PerAudienceJWT: map[string]string{
					"bad-aud": badToken,
				},
			}, nil
		},
	})

	_, err := s.fetchIdentity(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), fmt.Sprintf("audience %q", "bad-aud"))
}

func Test_fetchIdentity_keyAlgorithm(t *testing.T) {
	pki := test.GenPKI(t, test.PKIOptions{
		LeafID: spiffeid.RequireFromString("spiffe://example.com/foo/bar"),
	})

	rsaAlg := KeyAlgorithmRSA
	edAlg := KeyAlgorithmEd25519
	ecdsaAlg := KeyAlgorithmECDSA
	ecdsaP384Alg := KeyAlgorithmECDSAP384
	rsa3072Alg := KeyAlgorithmRSA3072
	rsa4096Alg := KeyAlgorithmRSA4096
	mldsa65Alg := KeyAlgorithmMLDSA65
	mldsa87Alg := KeyAlgorithmMLDSA87

	assertMLDSA := func(params mldsa.Parameters) func(t *testing.T, key any) {
		return func(t *testing.T, key any) {
			mldsaKey, ok := key.(*mldsa.PrivateKey)
			require.True(t, ok, "expected *mldsa.PrivateKey, got %T", key)
			assert.Equal(t, params, mldsaKey.PublicKey().Parameters())
		}
	}

	assertRSA := func(bits int) func(t *testing.T, key any) {
		return func(t *testing.T, key any) {
			rsaKey, ok := key.(*rsa.PrivateKey)
			require.True(t, ok, "expected *rsa.PrivateKey, got %T", key)
			assert.Equal(t, bits, rsaKey.N.BitLen())
		}
	}

	tests := map[string]struct {
		alg    *KeyAlgorithm
		assert func(t *testing.T, key any)
	}{
		"nil defaults to ECDSA P-384": {
			alg: nil,
			assert: func(t *testing.T, key any) {
				ecKey, ok := key.(*ecdsa.PrivateKey)
				require.True(t, ok, "expected *ecdsa.PrivateKey, got %T", key)
				assert.Equal(t, elliptic.P384(), ecKey.Curve)
			},
		},
		"explicit Ed25519": {
			alg: &edAlg,
			assert: func(t *testing.T, key any) {
				assert.IsType(t, ed25519.PrivateKey{}, key)
			},
		},
		"RSA generates an RSA private key": {
			alg: &rsaAlg,
			assert: func(t *testing.T, key any) {
				rsaKey, ok := key.(*rsa.PrivateKey)
				require.True(t, ok, "expected *rsa.PrivateKey, got %T", key)
				assert.Equal(t, rsaKeyBits, rsaKey.N.BitLen())
			},
		},
		"ECDSA generates an ECDSA P-256 private key": {
			alg: &ecdsaAlg,
			assert: func(t *testing.T, key any) {
				ecKey, ok := key.(*ecdsa.PrivateKey)
				require.True(t, ok, "expected *ecdsa.PrivateKey, got %T", key)
				assert.Equal(t, elliptic.P256(), ecKey.Curve)
			},
		},
		"ECDSA P-384 generates an ECDSA P-384 private key": {
			alg: &ecdsaP384Alg,
			assert: func(t *testing.T, key any) {
				ecKey, ok := key.(*ecdsa.PrivateKey)
				require.True(t, ok, "expected *ecdsa.PrivateKey, got %T", key)
				assert.Equal(t, elliptic.P384(), ecKey.Curve)
			},
		},
		"RSA 3072 generates an RSA 3072 private key":   {alg: &rsa3072Alg, assert: assertRSA(3072)},
		"RSA 4096 generates an RSA 4096 private key":   {alg: &rsa4096Alg, assert: assertRSA(4096)},
		"ML-DSA-65 generates an ML-DSA-65 private key": {alg: &mldsa65Alg, assert: assertMLDSA(mldsa.MLDSA65())},
		"ML-DSA-87 generates an ML-DSA-87 private key": {alg: &mldsa87Alg, assert: assertMLDSA(mldsa.MLDSA87())},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			s := New(Options{
				Log:          logger.NewLogger("test"),
				KeyAlgorithm: tc.alg,
				RequestSVIDFn: func(context.Context, []byte) (*SVIDResponse, error) {
					return &SVIDResponse{
						X509Certificates: []*x509.Certificate{pki.LeafCert},
					}, nil
				},
			})

			identity, err := s.fetchIdentity(t.Context())
			require.NoError(t, err)
			require.NotNil(t, identity)
			require.NotNil(t, identity.X509SVID)
			tc.assert(t, identity.X509SVID.PrivateKey)
		})
	}
}

func Test_Run(t *testing.T) {
	t.Run("should return error multiple Runs are called", func(t *testing.T) {
		pki := test.GenPKI(t, test.PKIOptions{
			LeafID: spiffeid.RequireFromString("spiffe://example.com/foo/bar"),
		})
		ctx, cancel := context.WithCancel(t.Context())
		s := New(Options{
			Log: logger.NewLogger("test"),
			RequestSVIDFn: func(context.Context, []byte) (*SVIDResponse, error) {
				return &SVIDResponse{
					X509Certificates: []*x509.Certificate{pki.LeafCert},
				}, nil
			},
		})

		errCh := make(chan error)

		go func() {
			errCh <- s.Run(ctx)
		}()
		go func() {
			errCh <- s.Run(ctx)
		}()

		select {
		case err := <-errCh:
			require.Error(t, err)
		case <-time.After(time.Second):
			assert.Fail(t, "Expected error")
		}

		cancel()

		select {
		case err := <-errCh:
			require.NoError(t, err)
		case <-time.After(time.Second):
			assert.Fail(t, "First Run should have returned and returned no error ")
		}
	})

	t.Run("should return error if initial fetch errors", func(t *testing.T) {
		s := New(Options{
			Log: logger.NewLogger("test"),
			RequestSVIDFn: func(context.Context, []byte) (*SVIDResponse, error) {
				return nil, errors.New("this is an error")
			},
		})

		require.Error(t, s.Run(t.Context()))
	})

	t.Run("should renew certificate when it has expired", func(t *testing.T) {
		pki := test.GenPKI(t, test.PKIOptions{
			LeafID: spiffeid.RequireFromString("spiffe://example.com/foo/bar"),
		})

		var fetches atomic.Int32

		s := New(Options{
			Log: logger.NewLogger("test"),
			RequestSVIDFn: func(context.Context, []byte) (*SVIDResponse, error) {
				fetches.Add(1)

				return &SVIDResponse{
					X509Certificates: []*x509.Certificate{pki.LeafCert},
				}, nil
			},
		})
		now := time.Now()
		clock := clocktesting.NewFakeClock(now)
		s.clock = clock

		ctx, cancel := context.WithCancel(t.Context())
		errCh := make(chan error)

		go func() {
			select {
			case <-s.readyCh:
				assert.Fail(t, "readyCh should not be closed")
			default:
			}

			errCh <- s.Run(ctx)
		}()

		assert.Eventually(t, clock.HasWaiters, time.Second, time.Millisecond)
		assert.Equal(t, int32(1), fetches.Load())

		clock.Step(pki.LeafCert.NotAfter.Sub(now) / 2)
		assert.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Equal(c, int32(2), fetches.Load())
		}, time.Second, time.Millisecond)

		cancel()

		select {
		case err := <-errCh:
			require.NoError(t, err)
		case <-time.After(time.Second):
			assert.Fail(t, "First Run should have returned and returned no error ")
		}
	})

	t.Run("if renewal failed, should try again in 10 seconds", func(t *testing.T) {
		pki := test.GenPKI(t, test.PKIOptions{
			LeafID: spiffeid.RequireFromString("spiffe://example.com/foo/bar"),
		})

		respCert := []*x509.Certificate{pki.LeafCert}

		var respErr error

		var fetches atomic.Int32

		s := New(Options{
			Log: logger.NewLogger("test"),
			RequestSVIDFn: func(context.Context, []byte) (*SVIDResponse, error) {
				fetches.Add(1)

				return &SVIDResponse{
					X509Certificates: respCert,
				}, respErr
			},
		})
		now := time.Now()
		clock := clocktesting.NewFakeClock(now)
		s.clock = clock

		ctx, cancel := context.WithCancel(t.Context())
		errCh := make(chan error)

		go func() {
			select {
			case <-s.readyCh:
				assert.Fail(t, "readyCh should not be closed")
			default:
			}

			errCh <- s.Run(ctx)
		}()

		assert.Eventually(t, clock.HasWaiters, time.Second, time.Millisecond)
		assert.Equal(t, int32(1), fetches.Load())

		respCert = nil
		respErr = errors.New("this is an error")

		clock.Step(pki.LeafCert.NotAfter.Sub(now) / 2)
		assert.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Equal(c, int32(2), fetches.Load())
		}, time.Second, time.Millisecond)

		assert.Eventually(t, clock.HasWaiters, time.Second, time.Millisecond)
		clock.Step(time.Second * 5)
		assert.Eventually(t, clock.HasWaiters, time.Second, time.Millisecond)
		assert.Equal(t, int32(2), fetches.Load())

		clock.Step(time.Second * 5)
		assert.Eventually(t, clock.HasWaiters, time.Second, time.Millisecond)
		clock.Step(1)
		assert.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Equal(c, int32(3), fetches.Load())
		}, time.Second, time.Millisecond)

		cancel()

		select {
		case err := <-errCh:
			require.NoError(t, err)
		case <-time.After(time.Second):
			assert.Fail(t, "First Run should have returned and returned no error ")
		}
	})
}
