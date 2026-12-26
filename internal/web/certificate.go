//go:build !js

// The certificates of a node are a pure function of its key and of the date: nothing is
// stored, and a page given their fingerprints recognises the node for as long as it keeps
// its key. A change to any byte of them locks those pages out.

package web

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"time"
)

const (
	// validity is how long a certificate is valid, centred on its period.
	validity = 13 * 24 * time.Hour

	// recordPeriods is how many periods ahead a record covers, the current one included.
	recordPeriods = 61

	// keyInfo separates the keys of the entry from anything else derived from a node's seed.
	keyInfo = "bluepods-web-entry"

	// privateKeySize is the size of a P-256 private key.
	privateKeySize = 32
)

// PeriodAt returns the number of the period that holds t, counted from the Unix epoch.
func PeriodAt(t time.Time) uint64 {
	return uint64(max(t.Unix(), 0)) / uint64(periodLength/time.Second)
}

// NewRecord returns the record of the node that holds key and listens at address, from the
// period that holds now.
func NewRecord(key ed25519.PrivateKey, address string, now time.Time) (Record, error) {
	record := Record{Address: address, First: PeriodAt(now)}

	for i := range uint64(recordPeriods) {
		certificate, err := Certificate(key, record.First+i)
		if err != nil {
			return Record{}, fmt.Errorf("period %d:\n%w", record.First+i, err)
		}

		sum := sha256.Sum256(certificate.Certificate[0])
		record.Fingerprints = append(record.Fingerprints, hex.EncodeToString(sum[:]))
	}

	return record, nil
}

// Certificate returns the certificate the node shows during a period.
func Certificate(key ed25519.PrivateKey, period uint64) (tls.Certificate, error) {
	private, err := periodKey(key.Seed(), period)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("derive the key:\n%w", err)
	}

	template := certificateTemplate(period)

	// Without a source of randomness, ECDSA signs as RFC 6979 says: the same bytes each time.
	der, err := x509.CreateCertificate(nil, template, template, private.Public(), private)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("create the certificate:\n%w", err)
	}

	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private}, nil
}

// certificateTemplate fills what a certificate says, all of it fixed by the period.
func certificateTemplate(period uint64) *x509.Certificate {
	start := time.Unix(int64(period)*int64(periodLength/time.Second), 0).UTC()
	notBefore := start.Add(-(validity - periodLength) / 2)

	return &x509.Certificate{
		// A serial number is positive (RFC 5280, section 4.1.2.2), and periods start at zero.
		SerialNumber: new(big.Int).Add(new(big.Int).SetUint64(period), big.NewInt(1)),
		Subject:      pkix.Name{CommonName: "bluepods-" + strconv.FormatUint(period, 10)},
		NotBefore:    notBefore,
		NotAfter:     notBefore.Add(validity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
}

// periodKey derives the P-256 key of a period from the seed of the node. A derivation that
// is not a key of the curve is left for the next one.
func periodKey(seed []byte, period uint64) (*ecdsa.PrivateKey, error) {
	info := binary.BigEndian.AppendUint64([]byte(keyInfo), period)

	for counter := range math.MaxUint8 + 1 {
		raw, err := hkdf.Key(sha256.New, seed, nil, string(append(info, byte(counter))), privateKeySize)
		if err != nil {
			return nil, fmt.Errorf("derive:\n%w", err)
		}

		if private, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw); err == nil {
			return private, nil
		}
	}

	return nil, errors.New("no derivation gives a key of the curve")
}
