package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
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

	// Listener indicates this node only follows the network, without registering
	// or producing.
	Listener bool

	// BootstrapAddr is the address of the node this one syncs from when it holds
	// nothing of its own.
	BootstrapAddr string

	// RegistrationAddr is the QUIC address to use for validator registration.
	// If empty, defaults to BootstrapAddr.
	RegistrationAddr string

	// Network is the network file the node was given: the founders, the starting
	// coins and every setting the nodes of a network must share.
	Network *genesis.Network

	// SystemPodPath is the path to the system pod WASM file.
	SystemPodPath string

	// SyncBufferSec is the sync buffer duration in seconds.
	// New nodes buffer vertices for this long before requesting a snapshot.
	SyncBufferSec int

	// GossipFanout is the number of peers to send each vertex to.
	// 0 means use default (40).
	GossipFanout int

	// LogMode forces line logs even on a terminal (no dashboard).
	LogMode bool

	// LogFormat selects the log handler: "text" (human readable) or "json"
	// (slog.JSONHandler at Debug level, the format the scenario harness consumes).
	LogFormat string

	// TestHooks enables the test-only QUIC surface (state-fingerprint and
	// partition-control messages). Production binaries never set this; without
	// it both messages return a typed refusal and change nothing.
	TestHooks bool

	// Faucet serves the faucet, which has the node sign transfers out of its own
	// starting coin for whoever asks.
	Faucet bool

	// TrustCheckpoint is the out-of-band trust root a syncing node pins its
	// verification to, as "<epoch>:<validator-root hex>" (the pair every node
	// publishes as epoch.validators.frozen). Empty, the founders of the network
	// file judge the join: see checkpoint.go for the chain either one anchors.
	TrustCheckpoint string
}

// parseFlags parses command-line flags into Config. It returns an error when no
// network file is named, or when a flag value fails validation.
func parseFlags() (*Config, error) {
	cfg := &Config{}
	networkPath := cfg.registerFlags(flag.CommandLine)
	flag.Parse()

	if err := cfg.loadNetwork(*networkPath); err != nil {
		return nil, err
	}

	if err := cfg.validateLogFormat(); err != nil {
		return nil, err
	}

	if err := cfg.validateTrustCheckpoint(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// registerFlags binds every flag to the config, except the network file: its path
// is returned, for loadNetwork to read once the flags are parsed.
func (c *Config) registerFlags(fs *flag.FlagSet) (networkPath *string) {
	networkPath = fs.String("network", "", "Network file naming the founders, starting coins and shared settings (required)")
	fs.StringVar(&c.DataPath, "data", "./data", "Data directory path")
	fs.StringVar(&c.QUICAddress, "quic", ":9000", "QUIC P2P address")
	fs.StringVar(&c.KeyPath, "key", "", "Ed25519 private key path (generates new if missing)")
	fs.BoolVar(&c.Listener, "listener", false, "Listener mode: follow the network and answer reads, without registering or producing")
	fs.StringVar(&c.BootstrapAddr, "bootstrap-addr", "", "Address of the node to sync from, used when the data directory holds no state of its own")
	fs.StringVar(&c.RegistrationAddr, "registration-addr", "", "Address for validator registration (defaults to bootstrap-addr)")
	fs.StringVar(&c.SystemPodPath, "system-pod", "./pods/pod-system/build/pod.wasm", "System pod WASM path")
	fs.IntVar(&c.SyncBufferSec, "sync-buffer", 12, "Sync buffer duration in seconds (time to buffer vertices before snapshot)")
	fs.IntVar(&c.GossipFanout, "gossip-fanout", 0, "Gossip fanout (peers per vertex, 0 = default 40)")
	fs.BoolVar(&c.LogMode, "log", false, "Force line logs instead of the dashboard, even on a terminal")
	fs.StringVar(&c.LogFormat, "log-format", "text", "Log output format: text or json (json disables the dashboard)")
	fs.BoolVar(&c.TestHooks, "test-hooks", false, "Enable the test-only QUIC surface (state fingerprint, partition control)")
	fs.BoolVar(&c.Faucet, "faucet", false, "Serve the faucet: grant any caller tokens out of this node's own starting coin (test networks only)")
	fs.StringVar(&c.TrustCheckpoint, "trust-checkpoint", "", "Trusted checkpoint pinning the validator set a join is verified against, as <epoch>:<validator-root hex> (default: the founders, while the network still holds its first epoch)")

	return networkPath
}

// loadNetwork reads the network file at path into the config.
func (c *Config) loadNetwork(path string) error {
	if path == "" {
		return errors.New("--network is required: the network file names the founders and the state every node starts from")
	}

	network, err := genesis.LoadNetwork(path)
	if err != nil {
		return fmt.Errorf("--network %s:\n%w", path, err)
	}

	c.Network = network
	return nil
}

// founder returns the entry the network file holds for this node's key, or nil when
// the node is not a founder.
func (c *Config) founder() *genesis.Founder {
	key := genesis.Hex32(deriveOwner(c.PrivateKey))

	for i := range c.Network.Founders {
		if c.Network.Founders[i].Key == key {
			return &c.Network.Founders[i]
		}
	}

	return nil
}

// validateTrustCheckpoint refuses a malformed checkpoint at once: the join would
// otherwise find out only at its end, after the buffering window. Whether one is
// needed depends on the snapshot the node will be served (see joinJudge).
func (c *Config) validateTrustCheckpoint() error {
	if c.TrustCheckpoint == "" {
		return nil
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
