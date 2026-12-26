// The record is read by the node that writes it and by the page that reads it, so this
// file has no build tag.

package web

import "time"

// periodLength is how long a node shows one certificate. A certificate is valid for a
// little longer on each side, and browsers refuse one that lasts more than two weeks
// (WebTransport, serverCertificateHashes).
const periodLength = 12 * 24 * time.Hour

// Record is how a page finds a node and recognises it.
type Record struct {
	Address      string   `json:"address"`      // Address is the public host and port of the entry
	First        uint64   `json:"first"`        // First is the period of the first fingerprint
	Fingerprints []string `json:"fingerprints"` // Fingerprints holds one hexadecimal SHA-256 per period
}

// Expires returns the end of the last period of the record. After it, a page recognises no
// certificate of the node.
func (r Record) Expires() time.Time {
	periods := r.First + uint64(len(r.Fingerprints))

	return time.Unix(int64(periods)*int64(periodLength/time.Second), 0).UTC()
}
