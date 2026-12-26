package genesis

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"BluePods/internal/attest"
)

// MinValidatorStake is the protocol's minimum stake of a validator. It is a
// protocol constant and not a setting of a network.
const MinValidatorStake uint64 = 1_000_000

const (
	// maxHostNameLength is the longest DNS name in text form (RFC 1035).
	maxHostNameLength = 253

	// maxHostLabelLength is the longest label of a DNS name (RFC 1035).
	maxHostLabelLength = 63
)

// Founder is one founding validator of a network file.
type Founder struct {
	Key      Hex32  `json:"key"`       // Key is the validator's Ed25519 public key, its node key
	Owner    Hex32  `json:"owner"`     // Owner is the owner key, which the stake and the rewards belong to
	BLSKey   Hex48  `json:"bls_key"`   // BLSKey is its BLS public key, for attestations
	BLSProof Hex96  `json:"bls_proof"` // BLSProof proves Key holds the secret of BLSKey
	Address  string `json:"address"`   // Address is the host:port the other nodes dial
	Stake    uint64 `json:"stake"`     // Stake is the bonded self-stake it starts with
}

// NewFounder builds the entry of the validator whose node key is key and whose
// stake belongs to owner, with the BLS key the node derives from its node key and
// the proof that it holds it.
func NewFounder(key ed25519.PrivateKey, owner Hex32, address string, stake uint64) (Founder, error) {
	if len(key) != ed25519.PrivateKeySize {
		return Founder{}, fmt.Errorf("invalid private key size %d", len(key))
	}

	bls, err := attest.DeriveFromED25519(key)
	if err != nil {
		return Founder{}, fmt.Errorf("derive BLS key:\n%w", err)
	}

	f := Founder{Owner: owner, Address: address, Stake: stake}
	copy(f.Key[:], key.Public().(ed25519.PublicKey))
	copy(f.BLSKey[:], bls.PublicKeyBytes())
	copy(f.BLSProof[:], bls.ProveKeyPossession(f.Key))

	if err := f.check(); err != nil {
		return Founder{}, err
	}

	return f, nil
}

// ParseFounder reads one founder's entry, as strictly as a network file is read.
func ParseFounder(data []byte) (Founder, error) {
	var f Founder

	if err := strictUnmarshal(data, &f); err != nil {
		return Founder{}, fmt.Errorf("parse founder entry:\n%w", err)
	}

	if err := f.check(); err != nil {
		return Founder{}, err
	}

	return f, nil
}

// check refuses a founder that could not be one of any network.
func (f Founder) check() error {
	if err := f.checkOwner(); err != nil {
		return err
	}

	if err := checkAddress(f.Address); err != nil {
		return fmt.Errorf("address %q:\n%w", f.Address, err)
	}

	if f.Stake < MinValidatorStake {
		return fmt.Errorf("stake %d is below the minimum %d", f.Stake, MinValidatorStake)
	}

	if !attest.VerifyKeyPossession(f.BLSProof[:], f.Key, f.BLSKey[:]) {
		return errors.New("invalid proof of possession of the BLS key")
	}

	return nil
}

// checkOwner refuses a founder whose money the node key would hold: the node key
// stays on a machine that is always on.
func (f Founder) checkOwner() error {
	if f.Owner == (Hex32{}) {
		return errors.New("no owner key: the stake and the rewards need one")
	}

	if f.Owner == f.Key {
		return errors.New("the owner key is the node key: name a key kept away from the node's machine")
	}

	return nil
}

// checkAddress accepts a host:port that another machine can dial: an IP address
// or a DNS name, and a numeric port.
func checkAddress(address string) error {
	if len(address) > MaxAddressLength {
		return fmt.Errorf("longer than %d bytes", MaxAddressLength)
	}

	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("split host and port:\n%w", err)
	}

	if net.JoinHostPort(host, port) != address {
		return errors.New("brackets are for IPv6 addresses only")
	}

	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 || strconv.FormatUint(number, 10) != port {
		return fmt.Errorf("invalid port %q", port)
	}

	return checkHost(host)
}

// checkHost refuses a host that names no machine in particular, or one only
// meaningful where it was written.
func checkHost(host string) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.IsUnspecified() || ip.Zone() != "" {
			return fmt.Errorf("IP %q cannot be dialed from another machine", host)
		}

		return nil
	}

	if !isHostName(host) {
		return fmt.Errorf("invalid host %q", host)
	}

	return nil
}

// isHostName reports whether host has the syntax of a DNS name. A name ending in
// a number is refused: it is a mistyped IPv4 address.
func isHostName(host string) bool {
	if len(host) > maxHostNameLength {
		return false
	}

	labels := strings.Split(host, ".")

	for _, label := range labels {
		if !isHostLabel(label) {
			return false
		}
	}

	return strings.Trim(labels[len(labels)-1], "0123456789") != ""
}

// isHostLabel reports whether label is one dot-separated part of a DNS name.
// The underscore is accepted: container and service names use it.
func isHostLabel(label string) bool {
	if label == "" || len(label) > maxHostLabelLength {
		return false
	}

	if label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}

	return strings.Trim(label, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") == ""
}
