package main

import (
	"crypto/ed25519"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zeebo/blake3"

	"BluePods/internal/aggregation"
	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/storage"
)

// systemPodPath is the pod the nodes of these tests run.
const systemPodPath = "../../pods/pod-system/build/pod.wasm"

// commitIn has the founder owning key commit a round over the database at path. Without
// its adoption record, what it leaves is exactly the residue of a REFUSED join: the sync
// path applies the source's snapshot to local storage and runs the commit loop over it
// before the verification gate decides anything, so committed state on disk is no
// evidence at all that the node owns it.
func commitIn(t *testing.T, path string, key ed25519.PrivateKey, adopted bool) {
	t.Helper()

	n, db := bootstrapTestNode(t, path, key)
	waitForCommit(t, n.dag, n.dag.LastCommittedRound(), 1)
	n.dag.Close()

	if !adopted {
		_ = db.Delete([]byte("m:adoptedNetwork"))
	}
	if _, ok := consensus.AdoptedNetwork(db); ok != adopted {
		t.Fatalf("fixture: adopted %v, want %v", ok, adopted)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close seeding session: %v", err)
	}
}

// contentOf returns every key and value of the database at path.
func contentOf(t *testing.T, path string) map[string]string {
	t.Helper()

	db, err := storage.New(path)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	defer db.Close()

	content := map[string]string{}
	_ = db.IteratePrefix(nil, func(key, value []byte) error {
		content[string(key)] = string(value)
		return nil
	})

	return content
}

// TestStartTable decides the start of a node for every directory, upstream and key it
// can have, as a validator then as a listener. Deciding changes nothing in the directory.
func TestStartTable(t *testing.T) {
	founder, other := testNodeKey(t), testNodeKey(t)
	own, empty, residue := t.TempDir(), t.TempDir(), t.TempDir()
	commitIn(t, own, founder, true)
	commitIn(t, residue, founder, false)

	for _, row := range []struct {
		name      string
		dir       string
		upstream  bool
		isFounder bool
		want      startMode
		refusal   error
	}{
		{"own state, no upstream, founder", own, false, true, startResume, nil},
		{"own state, no upstream, not a founder", own, false, false, startResume, nil},
		{"own state, upstream, founder", own, true, true, startResume, nil},
		{"own state, upstream, not a founder", own, true, false, startResume, nil},
		{"empty, upstream, founder", empty, true, true, startSync, nil},
		{"empty, upstream, not a founder", empty, true, false, startSync, nil},
		{"empty, no upstream, founder", empty, false, true, startFound, nil},
		{"empty, no upstream, not a founder", empty, false, false, 0, errNothingToStartFrom},
		{"unfinished sync, upstream, founder", residue, true, true, startSync, nil},
		{"unfinished sync, upstream, not a founder", residue, true, false, startSync, nil},
		{"unfinished sync, no upstream, founder", residue, false, true, 0, errUnadoptedState},
		{"unfinished sync, no upstream, not a founder", residue, false, false, 0, errUnadoptedState},
	} {
		for _, listener := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, listener=%v", row.name, listener), func(t *testing.T) {
				cfg := &Config{PrivateKey: other, Network: loneNetwork(t, founder), Listener: listener}
				if row.isFounder {
					cfg.PrivateKey = founder
				}
				if row.upstream {
					cfg.BootstrapAddr = "192.0.2.1:9000"
				}

				before := contentOf(t, row.dir)
				db, err := storage.New(row.dir)
				if err != nil {
					t.Fatalf("storage: %v", err)
				}
				got, err := (&Node{cfg: cfg, storage: db}).decideStart()
				db.Close()

				if err != row.refusal || (err == nil && got != row.want) {
					t.Errorf("start %v, %v, want %v, %v", got, err, row.want, row.refusal)
				}
				if !maps.Equal(before, contentOf(t, row.dir)) {
					t.Error("deciding changed the directory")
				}
			})
		}
	}
}

// launchConfig returns the configuration of a node on the given network, completed to
// run the real system pod, over a data directory of its own.
func launchConfig(t *testing.T, key ed25519.PrivateKey, described genesis.Network) *Config {
	t.Helper()

	wasm, err := os.ReadFile(systemPodPath)
	if err != nil {
		t.Skip("instrumented pod.wasm not found, run: cd pods/pod-system && make release")
	}
	described.SystemPod = blake3.Sum256(wasm)

	return &Config{
		DataPath:      filepath.Join(t.TempDir(), "data"),
		QUICAddress:   "127.0.0.1:0",
		PrivateKey:    key,
		Network:       fileNetwork(t, described),
		SystemPodPath: systemPodPath,
	}
}

// TestRefusedStarts refuses, when the node is created, every start that cannot be right.
// The message says what to do. The listen address of these nodes is not one, so a
// refusal that names anything else proves that no socket was opened before it.
func TestRefusedStarts(t *testing.T) {
	key := testNodeKey(t)
	founders := genesis.Network{Founders: []genesis.Founder{founderEntry(t, key, genesis.MinValidatorStake)}}

	impostor := founderEntry(t, testNodeKey(t), genesis.MinValidatorStake)
	foreignBLS := founders.Founders[0]
	foreignBLS.BLSKey, foreignBLS.BLSProof = blsOfAnotherKey(t, key)
	joining := func(c *Config) { c.BootstrapAddr = "192.0.2.1:9000" }

	for name, tc := range map[string]struct {
		network   genesis.Network   // network is the one of the file
		prepare   func(path string) // prepare fills the database beforehand, when it is not nil
		configure func(c *Config)   // configure changes the launch, when it is not nil
		says      []string          // says is what the operator must read
		unopened  bool              // unopened says the refusal needs nothing of the data directory, which must not even be created
	}{
		"another system pod": {founders, nil, func(c *Config) { c.Network.SystemPod[0] ^= 1 }, []string{"--system-pod"}, true},
		"another BLS key for a founder": {
			genesis.Network{Founders: []genesis.Founder{foreignBLS}}, nil, nil, []string{"BLS", "bpctl network founder"}, true,
		},
		"another BLS key for a founder that would sync": {
			genesis.Network{Founders: []genesis.Founder{foreignBLS}}, nil, joining, []string{"BLS", "bpctl network founder"}, true,
		},
		"state of another network": {
			founders, func(path string) { commitIn(t, path, key, true) }, nil, []string{"--network", "--data"}, false,
		},
		"state of another network, with an upstream": {
			founders, func(path string) { commitIn(t, path, key, true) }, joining, []string{"--network", "--data"}, false,
		},
		"state of an unfinished join, founder": {
			founders, func(path string) { commitIn(t, path, key, false) }, nil, []string{"--bootstrap-addr"}, false,
		},
		"state of an unfinished join, not a founder": {
			genesis.Network{Founders: []genesis.Founder{impostor}}, func(path string) { commitIn(t, path, key, false) }, nil, []string{"--bootstrap-addr"}, false,
		},
		"nothing, and not a founder": {
			genesis.Network{Founders: []genesis.Founder{impostor}}, nil, nil, []string{"--bootstrap-addr", "founder"}, false,
		},
	} {
		for _, listener := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, listener=%v", name, listener), func(t *testing.T) {
				cfg := launchConfig(t, key, tc.network)
				cfg.QUICAddress, cfg.Listener = "no address", listener
				if tc.configure != nil {
					tc.configure(cfg)
				}

				db := cfg.DataPath + "/db"
				before := map[string]string{}
				if tc.prepare != nil {
					if err := os.MkdirAll(cfg.DataPath, 0o755); err != nil {
						t.Fatal(err)
					}
					tc.prepare(db)
					before = contentOf(t, db)
				}

				n, err := NewNode(cfg)
				if err == nil {
					n.Close()
					t.Fatal("the node started")
				}
				if _, statErr := os.Stat(cfg.DataPath); tc.unopened && !os.IsNotExist(statErr) {
					t.Error("the refusal came after the data directory was created")
				}
				for _, want := range tc.says {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("refused with %q, want it to name %s", err, want)
					}
				}
				if !maps.Equal(before, contentOf(t, db)) {
					t.Error("the refusal changed the data directory")
				}
			})
		}
	}
}

// blsOfAnotherKey returns a BLS key that is not the one identity derives, with a valid
// proof that identity holds it. The network file accepts such an entry.
func blsOfAnotherKey(t *testing.T, identity ed25519.PrivateKey) (genesis.Hex48, genesis.Hex96) {
	t.Helper()

	other, err := aggregation.DeriveFromED25519(testNodeKey(t))
	if err != nil {
		t.Fatalf("derive BLS key: %v", err)
	}

	return genesis.Hex48(other.PublicKeyBytes()), genesis.Hex96(other.ProveKeyPossession(deriveOwner(identity)))
}
