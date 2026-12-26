//go:build !js

package web

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"testing"
	"time"
)

// pinnedFingerprint is the fingerprint of the certificate of period 1000 for the seed 00 to
// 1f. Pages hold such fingerprints for two years. A failure after a change of toolchain
// means that nodes now encode other certificates, which would lock those pages out of every
// node: fix what changed the bytes, never this constant.
const pinnedFingerprint = "63c908028f4b19c6d88831bf843ed9eaf174d724c7bf76cb6efd7162673afa40"

// testKey returns the key whose seed counts from 00 to 1f.
func testKey() ed25519.PrivateKey {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i)
	}

	return ed25519.NewKeyFromSeed(seed)
}

// parsed returns the certificate of a period, read back from its bytes.
func parsed(t *testing.T, period uint64) *x509.Certificate {
	t.Helper()

	certificate, err := Certificate(testKey(), period)
	if err != nil {
		t.Fatalf("certificate of period %d: %v", period, err)
	}

	read, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatalf("parse the certificate of period %d: %v", period, err)
	}

	return read
}

func TestCertificate_PinnedFingerprint(t *testing.T) {
	sum := sha256.Sum256(parsed(t, 1000).Raw)

	if got := hex.EncodeToString(sum[:]); got != pinnedFingerprint {
		t.Errorf("fingerprint %s, want %s", got, pinnedFingerprint)
	}
}

func TestCertificate_WithinWhatBrowsersAccept(t *testing.T) {
	for _, period := range []uint64{0, 1, 100_000} {
		certificate := parsed(t, period)

		public, ok := certificate.PublicKey.(*ecdsa.PublicKey)
		if !ok || public.Curve != elliptic.P256() {
			t.Errorf("period %d: the key is not P-256", period)
		}

		err := certificate.CheckSignature(certificate.SignatureAlgorithm, certificate.RawTBSCertificate, certificate.Signature)
		if err != nil || certificate.Issuer.String() != certificate.Subject.String() {
			t.Errorf("period %d: not self-signed: %v", period, err)
		}

		if got := certificate.NotAfter.Sub(certificate.NotBefore); got != 13*24*time.Hour {
			t.Errorf("period %d: valid %v, want 13 days", period, got)
		}
	}
}

func TestCertificate_ValidAcrossTheChange(t *testing.T) {
	const n = 1000

	change := time.Unix((n+1)*int64(periodLength/time.Second), 0)

	for _, at := range []time.Time{change.Add(-time.Second), change} {
		for _, period := range []uint64{n, n + 1} {
			certificate := parsed(t, period)
			if at.Before(certificate.NotBefore) || at.After(certificate.NotAfter) {
				t.Errorf("the certificate of period %d is not valid at %v", period, at.UTC())
			}
		}
	}
}

func TestPeriodAt(t *testing.T) {
	for unix, want := range map[int64]uint64{0: 0, 1_036_799: 0, 1_036_800: 1} {
		if got := PeriodAt(time.Unix(unix, 0)); got != want {
			t.Errorf("PeriodAt(%d) = %d, want %d", unix, got, want)
		}
	}
}
