package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"flag"
	"fmt"
	"os"

	"BluePods/internal/genesis"
)

// Config holds the node configuration.
type Config struct {
	// DataPath is the directory for persistent storage.
	DataPath string

	// QUICAddress is the QUIC P2P listen address.
	QUICAddress string

	// KeyPath is the path to the Ed25519 private key file.
	KeyPath string

	// PrivateKey is the node's Ed25519 signing key.
	PrivateKey ed25519.PrivateKey

	// Bootstrap indicates this is the genesis validator.
	Bootstrap bool

	// Listener indicates this node only listens to the network without participating.
	Listener bool

	// BootstrapAddr is the address of a bootstrap node to connect to (for sync).
	BootstrapAddr string

	// RegistrationAddr is the QUIC address to use for validator registration.
	// If empty, defaults to BootstrapAddr. Useful when syncing from a non-bootstrap node.
	RegistrationAddr string

	// InitialMint is the amount of tokens to mint at genesis.
	InitialMint uint64

	// Network is the network file the node was given; nil without one.
	Network *genesis.Network

	// SystemPodPath is the path to the system pod WASM file.
	SystemPodPath string

	// MinValidators is the minimum number of validators before non-bootstrap nodes produce.
	// Bootstrap always produces. Others wait until this threshold is reached.
	MinValidators int

	// SyncBufferSec is the sync buffer duration in seconds.
	// New nodes buffer vertices for this long before requesting a snapshot.
	SyncBufferSec int

	// EpochLength is the number of rounds per epoch.
	// Object holding (Rendezvous) uses a frozen ValidatorSet snapshotted at epoch boundaries.
	// 0 means epochs are disabled.
	EpochLength uint64

	// MaxChurnPerEpoch is the maximum number of validator additions/removals per epoch.
	// 0 means unlimited churn.
	MaxChurnPerEpoch int

	// GossipFanout is the number of peers to send each vertex to.
	// 0 means use default (40).
	GossipFanout int

	// TransitionGrace is the number of grace rounds after minValidators is reached.
	// 0 means use default (20).
	TransitionGrace int

	// TransitionBuffer is the extra buffer rounds after the grace period.
	// 0 means use default (10).
	TransitionBuffer int

	// LogMode forces line logs even on a terminal (no dashboard).
	LogMode bool

	// LogFormat selects the log handler: "text" (human readable) or "json"
	// (slog.JSONHandler at Debug level, the format the scenario harness consumes).
	LogFormat string

	// TestHooks enables the test-only QUIC surface (state-fingerprint and
	// partition-control messages). Production binaries never set this; without
	// it both messages return a typed refusal and change nothing.
	TestHooks bool

	// TrustCheckpoint is the out-of-band trust root a syncing node pins its
	// verification to, as "<epoch>:<validator-root hex>" (the pair every node
	// publishes as epoch.validators.frozen). Mandatory for any non-genesis
	// join: see checkpoint.go for the chain it anchors.
	TrustCheckpoint string

	// InsecureBootstrap joins WITHOUT a trusted checkpoint, taking the
	// bootstrap's word for both the state and the validator set that judges
	// it. The escape hatch for provisioning a founding committee, never a
	// default.
	InsecureBootstrap bool
}

// parseFlags parses command-line flags into Config. It returns an error when a
// flag value fails validation (currently: --log-format).
func parseFlags() (*Config, error) {
	cfg := &Config{}

	flag.StringVar(&cfg.DataPath, "data", "./data", "Data directory path")
	flag.StringVar(&cfg.QUICAddress, "quic", ":9000", "QUIC P2P address")
	flag.StringVar(&cfg.KeyPath, "key", "", "Ed25519 private key path (generates new if missing)")
	networkPath := flag.String("network", "", "Network file naming the founders, starting coins and shared settings")
	flag.BoolVar(&cfg.Bootstrap, "bootstrap", false, "Bootstrap mode (genesis validator)")
	flag.BoolVar(&cfg.Listener, "listener", false, "Listener mode: follow the network and answer reads, without registering or producing (requires --bootstrap-addr)")
	flag.StringVar(&cfg.BootstrapAddr, "bootstrap-addr", "", "Bootstrap node address to connect to (for sync)")
	flag.StringVar(&cfg.RegistrationAddr, "registration-addr", "", "Address for validator registration (defaults to bootstrap-addr)")
	flag.Uint64Var(&cfg.InitialMint, "initial-mint", 1_000_000_000, "Initial token mint amount")
	flag.StringVar(&cfg.SystemPodPath, "system-pod", "./pods/pod-system/build/pod.wasm", "System pod WASM path")
	flag.IntVar(&cfg.MinValidators, "min-validators", 1, "Minimum validators before non-bootstrap nodes produce")
	flag.IntVar(&cfg.SyncBufferSec, "sync-buffer", 12, "Sync buffer duration in seconds (time to buffer vertices before snapshot)")
	flag.Uint64Var(&cfg.EpochLength, "epoch-length", 1000, "Rounds per epoch (0 = disabled)")
	flag.IntVar(&cfg.MaxChurnPerEpoch, "max-churn", 0, "Max validator changes per epoch (0 = unlimited)")
	flag.IntVar(&cfg.GossipFanout, "gossip-fanout", 0, "Gossip fanout (peers per vertex, 0 = default 40)")
	flag.IntVar(&cfg.TransitionGrace, "transition-grace", 0, "Grace rounds after minValidators reached (0 = default 20)")
	flag.IntVar(&cfg.TransitionBuffer, "transition-buffer", 0, "Buffer rounds after grace period (0 = default 10)")
	flag.BoolVar(&cfg.LogMode, "log", false, "Force line logs instead of the dashboard, even on a terminal")
	flag.StringVar(&cfg.LogFormat, "log-format", "text", "Log output format: text or json (json disables the dashboard)")
	flag.BoolVar(&cfg.TestHooks, "test-hooks", false, "Enable the test-only QUIC surface (state fingerprint, partition control)")
	flag.StringVar(&cfg.TrustCheckpoint, "trust-checkpoint", "", "Trusted checkpoint pinning the validator set a join is verified against, as <epoch>:<validator-root hex> (required to sync)")
	flag.BoolVar(&cfg.InsecureBootstrap, "insecure-bootstrap", false, "Join without a trusted checkpoint, trusting the bootstrap for both the state and its judge")
	flag.Parse()

	if err := cfg.loadNetwork(*networkPath); err != nil {
		return nil, err
	}

	if err := cfg.validateLogFormat(); err != nil {
		return nil, err
	}

	if err := cfg.validateListener(); err != nil {
		return nil, err
	}

	if err := cfg.validateTrustAnchor(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// loadNetwork reads the network file at path into the config, when one is named.
func (c *Config) loadNetwork(path string) error {
	if path == "" {
		return nil
	}

	network, err := genesis.LoadNetwork(path)
	if err != nil {
		return fmt.Errorf("--network %s:\n%w", path, err)
	}

	c.Network = network
	return nil
}

// validateListener requires a listener to have a network to follow. Without an
// upstream it would wait for ever, and a genesis it founded would never start,
// having no other producer.
func (c *Config) validateListener() error {
	if c.Listener && (c.Bootstrap || c.BootstrapAddr == "") {
		return fmt.Errorf("--listener follows an existing network: it requires --bootstrap-addr and excludes --bootstrap")
	}

	return nil
}

// validateTrustAnchor requires every syncing node to pin a trust anchor before
// it buffers a single vertex: a checkpoint, or the explicit insecure opt-out.
// A genesis bootstrap has no upstream to verify against and needs neither.
// Failing here rather than mid-sync means an operator learns about a malformed
// checkpoint immediately, not after the buffering window.
//
// Keyed on the SAME predicate the sync path itself branches on
// (!Bootstrap && BootstrapAddr != "", node.go) rather than BootstrapAddr != ""
// alone: a node passed both --bootstrap and --bootstrap-addr never takes the
// sync path (Bootstrap wins there), so requiring an anchor from it here would
// force an operator to supply one their node never uses.
func (c *Config) validateTrustAnchor() error {
	if c.Bootstrap || c.BootstrapAddr == "" {
		return nil
	}

	if c.InsecureBootstrap {
		if c.TrustCheckpoint != "" {
			return fmt.Errorf("--insecure-bootstrap and --trust-checkpoint are mutually exclusive: pick verified or unverified")
		}

		return nil
	}

	if c.TrustCheckpoint == "" {
		return errNoTrustAnchor
	}

	_, err := parseTrustCheckpoint(c.TrustCheckpoint)

	return err
}

// validateLogFormat rejects any --log-format value other than text or json.
func (c *Config) validateLogFormat() error {
	switch c.LogFormat {
	case "text", "json":
		return nil
	default:
		return fmt.Errorf("invalid --log-format %q: want text or json", c.LogFormat)
	}
}

// loadOrGenerateKey loads the private key from file or generates a new one.
func loadOrGenerateKey(keyPath string) (ed25519.PrivateKey, error) {
	if keyPath == "" {
		return generateNewKey()
	}

	data, err := os.ReadFile(keyPath)
	if os.IsNotExist(err) {
		return generateAndSaveKey(keyPath)
	}

	if err != nil {
		return nil, fmt.Errorf("read key file:\n%w", err)
	}

	if len(data) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid key size: got %d, want %d", len(data), ed25519.PrivateKeySize)
	}

	return ed25519.PrivateKey(data), nil
}

// generateNewKey creates a new Ed25519 private key.
func generateNewKey() (ed25519.PrivateKey, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate key:\n%w", err)
	}

	return priv, nil
}

// generateAndSaveKey creates a new key and saves it to the given path.
func generateAndSaveKey(path string) (ed25519.PrivateKey, error) {
	priv, err := generateNewKey()
	if err != nil {
		return nil, err
	}

	if err := os.WriteFile(path, priv, 0600); err != nil {
		return nil, fmt.Errorf("save key to %s:\n%w", path, err)
	}

	return priv, nil
}
