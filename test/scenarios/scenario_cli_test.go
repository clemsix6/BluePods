package scenarios

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"BluePods/test/harness"
)

const (
	// cliScenarioSize is the validator count for TestScenarioCLI.
	cliScenarioSize = 5

	// cliFunding is the amount each faucet command asks for.
	cliFunding = "50000000"

	// cliReplication is the number of holders of the objects this scenario creates.
	cliReplication = "3"

	// cliLeaseTerm is the rental term, in epochs, of the names it registers.
	cliLeaseTerm = "100"

	// cliPollInterval is how often a reading command is run again while a write
	// reaches the node it asks.
	cliPollInterval = 200 * time.Millisecond
)

// fullID matches the complete identifiers bpctl prints, never its shortened ones.
var fullID = regexp.MustCompile(`\b[0-9a-f]{64}\b`)

// bpctl runs the command-line client as a person does: one process per command,
// against one node, with one key file.
type bpctl struct {
	path string // path is the compiled program
	node string // node is the address of the node it asks
	key  string // key is the key file it signs with, created on first use
}

// TestScenarioCLI plays the commands of bpctl against a 5-node cluster. Writes go
// through one node and are read back through another, so a command that reports a
// success it did not obtain is caught.
func TestScenarioCLI(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, cliScenarioSize)

	alice := newBpctl(t, c.Node(0).QUICAddr)
	bob := bpctl{path: alice.path, node: alice.node, key: filepath.Join(t.TempDir(), "bob")}
	reader := bpctl{path: alice.path, node: c.Node(2).QUICAddr, key: alice.key}

	t.Run("network", func(t *testing.T) { testCLINetwork(t, c, alice) })

	gas := alice.faucet(t, reader)

	t.Run("coins", func(t *testing.T) { testCLICoins(t, alice, bob, reader) })
	t.Run("objects", func(t *testing.T) { testCLIObjects(t, alice, bob, reader, gas) })
	t.Run("domains", func(t *testing.T) { testCLIDomains(t, c, alice, bob, reader, gas) })
	t.Run("refusals", func(t *testing.T) { testCLIRefusals(t, alice, bob, reader, gas) })
}

// testCLINetwork checks that status and validators describe the running cluster.
func testCLINetwork(t *testing.T, c *harness.Cluster, alice bpctl) {
	alice.eventually(t, fmt.Sprintf("validators:  %d\n", cliScenarioSize), "status")

	out := alice.run(t, "validators")
	for _, n := range c.Nodes() {
		if !strings.Contains(out, n.QUICAddr) {
			t.Errorf("validators does not list %s:\n%s", n.QUICAddr, out)
		}
	}
}

// testCLICoins gives a coin away and checks who owns it afterwards.
func testCLICoins(t *testing.T, alice, bob, reader bpctl) {
	coin := alice.faucet(t, reader)

	alice.run(t, "coin", "transfer", coin, bob.pubkey(t))
	reader.eventually(t, "owner:       "+bob.pubkey(t), "object", "show", coin)
}

// testCLIObjects takes an object through its whole life.
func testCLIObjects(t *testing.T, alice, bob, reader bpctl, gas string) {
	parent := alice.createObject(t, reader, "the parent", gas)
	child := alice.createObject(t, reader, "first content", gas)

	reader.eventually(t, "content:     first content\n", "object", "show", child)
	reader.eventually(t, "actual holders: "+cliReplication+", expected holders: "+cliReplication, "object", "holders", child)
	reader.eventually(t, "parent (key): "+alice.pubkey(t), "object", "parent", child)

	alice.run(t, "object", "set", child, "second content", gas)
	reader.eventually(t, "content:     second content\n", "object", "show", child)

	alice.run(t, "object", "reparent", child, parent, gas)
	reader.eventually(t, "parent (object): "+parent, "object", "parent", child)
	reader.eventually(t, child, "objects", parent)
	reader.eventually(t, child, "objects")

	alice.run(t, "object", "delete", child, gas)
	reader.eventually(t, "none", "objects", parent)

	alice.run(t, "object", "transfer", parent, bob.pubkey(t), gas)
	reader.eventually(t, "parent (key): "+bob.pubkey(t), "object", "parent", parent)
}

// testCLIDomains takes a name through its whole life, then registers one together
// with a new object.
func testCLIDomains(t *testing.T, c *harness.Cluster, alice, bob, reader bpctl, gas string) {
	first := alice.createObject(t, reader, "first target", gas)
	second := alice.createObject(t, reader, "second target", gas)

	alice.run(t, "domain", "register", "--name", "shop", "--term", cliLeaseTerm, "--object", first, "--gas-coin", gas)
	reader.eventually(t, "shop -> "+first, "domain", "resolve", "shop")

	alice.run(t, "domain", "update", "shop", second, gas)
	reader.eventually(t, "shop -> "+second, "domain", "resolve", "shop")

	alice.run(t, "domain", "renew", "shop", cliLeaseTerm, gas)
	requireNoErr(t, c.WaitAll(stepCtx(t), "state.domain.renewed", harness.Attr("name", "shop")))

	alice.run(t, "domain", "delete", "shop", gas)
	reader.eventually(t, "shop: not registered", "domain", "resolve", "shop")

	out := alice.run(t, "domain", "register", "--name", "house", "--term", cliLeaseTerm,
		"--replication", cliReplication, "--content", "new target", "--gas-coin", gas)
	reader.eventually(t, "house -> "+onlyID(t, out), "domain", "resolve", "house")

	alice.run(t, "domain", "transfer", "house", bob.pubkey(t), gas)
	requireNoErr(t, c.WaitAll(stepCtx(t), "state.domain.transferred", harness.Attr("name", "house")))
}

// testCLIRefusals checks that a command that does nothing says so: it exits with an
// error and the reason, instead of announcing a success.
func testCLIRefusals(t *testing.T, alice, bob, reader bpctl, gas string) {
	notBobs := alice.createObject(t, reader, "not bob's", gas)
	bobsGas := bob.faucet(t, reader)
	bobsKey := bob.pubkey(t)

	const byNetwork = "refused by the network"
	refused := []struct {
		name   string   // name says what is wrong
		reason string   // reason is what the command must print
		args   []string // args is the command
	}{
		{"unknown command", "unknown command", []string{"nothing"}},
		{"missing argument", "usage:", []string{"object", "set", notBobs}},
		{"replication out of range", "at most", []string{"object", "create", "--replication", "65537", "--gas-coin", bobsGas}},
		{"coin of another", byNetwork, []string{"coin", "transfer", gas, bobsKey}},
		{"object of another, transferred", byNetwork, []string{"object", "transfer", notBobs, bobsKey, bobsGas}},
		{"object of another, changed", byNetwork, []string{"object", "set", notBobs, "stolen", bobsGas}},
		{"name nobody registered", byNetwork, []string{"domain", "renew", "nowhere", cliLeaseTerm, bobsGas}},
	}

	for _, r := range refused {
		t.Run(r.name, func(t *testing.T) {
			out, err := bob.output(stepCtx(t), r.args...)
			if err == nil || !strings.Contains(out, r.reason) {
				t.Errorf("bpctl %s: want an error saying %q, got (%v):\n%s", strings.Join(r.args, " "), r.reason, err, out)
			}
		})
	}

	reader.eventually(t, "content:     not bob's\n", "object", "show", notBobs)
}

// newBpctl compiles bpctl and returns it with a key file of its own.
func newBpctl(t *testing.T, node string) bpctl {
	t.Helper()

	path := filepath.Join(t.TempDir(), "bpctl")
	if out, err := exec.Command("go", "build", "-o", path, "BluePods/cmd/cli").CombinedOutput(); err != nil {
		t.Fatalf("build cmd/cli: %v\n%s", err, out)
	}

	return bpctl{path: path, node: node, key: filepath.Join(t.TempDir(), "alice")}
}

// output runs one command and returns what it printed on both streams.
func (b bpctl) output(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, b.path, append([]string{"--node", b.node, "--key", b.key}, args...)...).CombinedOutput()

	return string(out), err
}

// run runs one command that must succeed and returns what it printed.
func (b bpctl) run(t *testing.T, args ...string) string {
	t.Helper()

	out, err := b.output(stepCtx(t), args...)
	if err != nil {
		t.Fatalf("bpctl %s: %v\n%s", strings.Join(args, " "), err, out)
	}

	return out
}

// eventually runs a reading command until it prints want.
func (b bpctl) eventually(t *testing.T, want string, args ...string) {
	t.Helper()

	ctx := stepCtx(t)
	for {
		out, err := b.output(ctx, args...)
		if err == nil && strings.Contains(out, want) {
			return
		}

		select {
		case <-ctx.Done():
			t.Fatalf("bpctl %s never printed %q, last answer (%v):\n%s", strings.Join(args, " "), want, err, out)
		case <-time.After(cliPollInterval):
		}
	}
}

// pubkey returns the public key of b's key file, creating the file if needed.
func (b bpctl) pubkey(t *testing.T) string {
	t.Helper()

	key, err := os.ReadFile(b.key)
	if os.IsNotExist(err) {
		b.run(t, "objects")
		key, err = os.ReadFile(b.key)
	}
	requireNoErr(t, err)

	return hex.EncodeToString(ed25519.PrivateKey(key).Public().(ed25519.PublicKey))
}

// faucet asks for a coin and returns its ID once reader's node has it.
func (b bpctl) faucet(t *testing.T, reader bpctl) string {
	t.Helper()

	coin := onlyID(t, b.run(t, "coin", "faucet", b.pubkey(t), cliFunding))
	reader.eventually(t, "owner:       "+b.pubkey(t), "object", "show", coin)

	return coin
}

// createObject creates an object and returns its ID once reader's node can show it.
func (b bpctl) createObject(t *testing.T, reader bpctl, content, gas string) string {
	t.Helper()

	id := onlyID(t, b.run(t, "object", "create", "--replication", cliReplication, "--content", content, "--gas-coin", gas))
	reader.eventually(t, "content:     "+content, "object", "show", id)

	return id
}

// onlyID returns the one complete identifier a command printed.
func onlyID(t *testing.T, out string) string {
	t.Helper()

	ids := fullID.FindAllString(out, -1)
	if len(ids) != 1 {
		t.Fatalf("expected one identifier, got %d:\n%s", len(ids), out)
	}

	return ids[0]
}
