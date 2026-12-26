package main

import (
	"errors"
	"flag"
	"io"
	"strings"
	"testing"
)

// parseArgs parses a command line the way the node does, without exiting on a refusal.
func parseArgs(args ...string) (*Config, error) {
	cfg := &Config{}
	fs := flag.NewFlagSet("node", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfg.registerFlags(fs)

	return cfg, fs.Parse(args)
}

// TestSharedSettingsAreNoFlags refuses the options that let two nodes of a network run
// with different settings, or join on their source's word. Ignored, one would leave its
// operator believing it applies.
func TestSharedSettingsAreNoFlags(t *testing.T) {
	for _, name := range []string{
		"bootstrap", "initial-mint", "min-validators", "epoch-length", "max-churn",
		"transition-grace", "transition-buffer", "insecure-bootstrap",
	} {
		if _, err := parseArgs("--" + name + "=1"); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("--%s: %v, want it refused by name", name, err)
		}
	}
}

// TestFaucetIsItsOwnOption checks that the faucet is off unless asked for by name.
func TestFaucetIsItsOwnOption(t *testing.T) {
	for args, want := range map[string]struct{ faucet, hooks bool }{
		"":             {false, false},
		"--test-hooks": {false, true},
		"--faucet":     {true, false},
	} {
		cfg, err := parseArgs(strings.Fields(args)...)
		if err != nil || cfg.Faucet != want.faucet || cfg.TestHooks != want.hooks {
			t.Errorf("%q: faucet %v, test hooks %v (%v), want %+v", args, cfg.Faucet, cfg.TestHooks, err, want)
		}
	}
}

// TestValidateTrustCheckpoint accepts a well-formed checkpoint, and none at all: the
// founders then judge the join. A malformed one is refused before anything starts.
func TestValidateTrustCheckpoint(t *testing.T) {
	for value, want := range map[string]error{
		"":                              nil,
		"3:" + strings.Repeat("ab", 32): nil,
		"3:beef":                        errCheckpointFormat,
	} {
		cfg := &Config{BootstrapAddr: "192.0.2.1:9000", TrustCheckpoint: value}
		if err := cfg.validateTrustCheckpoint(); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", value, err, want)
		}
	}
}

// TestValidateLogFormat asserts only text and json are accepted, and any
// other value is rejected.
func TestValidateLogFormat(t *testing.T) {
	valid := []string{"text", "json"}
	for _, f := range valid {
		cfg := &Config{LogFormat: f}
		if err := cfg.validateLogFormat(); err != nil {
			t.Fatalf("want %q accepted, got error: %v", f, err)
		}
	}

	invalid := []string{"", "xml", "TEXT", "Json"}
	for _, f := range invalid {
		cfg := &Config{LogFormat: f}
		if err := cfg.validateLogFormat(); err == nil {
			t.Fatalf("want %q rejected, got nil error", f)
		}
	}
}
