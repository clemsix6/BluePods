package genesis

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zeebo/blake3"

	"BluePods/internal/attest"
)

// testKey returns a deterministic node key.
func testKey(i int) ed25519.PrivateKey {
	seed := blake3.Sum256(fmt.Appendf(nil, "founder-%d", i))
	return ed25519.NewKeyFromSeed(seed[:])
}

// testBirth is the birth date of the networks of these tests.
const testBirth uint64 = 1_700_000_000_000

// testOwner returns the owner key of the founder of testKey(i), apart from its node key.
func testOwner(i int) Hex32 {
	return blake3.Sum256(fmt.Appendf(nil, "owner-%d", i))
}

// testNetwork returns a valid network of n founders, each with an owner that has a coin.
func testNetwork(t *testing.T, n int) *Network {
	t.Helper()

	network := &Network{Name: "test", BornAt: testBirth, EpochLength: 1000}

	for i := range n {
		f, err := NewFounder(testKey(i), testOwner(i), fmt.Sprintf("127.0.0.1:%d", 9000+i), MinValidatorStake)
		if err != nil {
			t.Fatalf("new founder: %v", err)
		}

		network.Founders = append(network.Founders, f)
		network.Coins = append(network.Coins, Coin{Owner: f.Owner, Amount: 10})
	}

	return network
}

// encode serializes a network the way the command line writes it.
func encode(t *testing.T, network *Network) []byte {
	t.Helper()

	data, err := json.Marshal(network)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	return data
}

func TestParseNetworkValid(t *testing.T) {
	for _, n := range []int{1, 4} {
		data := encode(t, testNetwork(t, n))

		network, err := ParseNetwork(data)
		if err != nil {
			t.Fatalf("%d founders: %v", n, err)
		}

		if network.ID() != blake3.Sum256(data) || len(network.Founders) != n {
			t.Fatalf("%d founders: wrong network", n)
		}
	}
}

func TestParseNetworkRules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(n *Network)
		ok     bool
	}{
		{"empty name", func(n *Network) { n.Name = "" }, false},
		{"no birth date", func(n *Network) { n.BornAt = 0 }, false},
		{"born at the first instant", func(n *Network) { n.BornAt = 1 }, true},
		{"shortest epoch", func(n *Network) { n.EpochLength = MinEpochLength }, true},
		{"epoch too short", func(n *Network) { n.EpochLength = MinEpochLength - 1 }, false},
		{"churn limit", func(n *Network) { n.MaxChurn = 1 }, true},
		{"negative churn", func(n *Network) { n.MaxChurn = -1 }, false},
		{"no founder", func(n *Network) { n.Founders = []Founder{} }, false},
		{"stake below minimum", func(n *Network) { n.Founders[0].Stake = MinValidatorStake - 1 }, false},
		{"supply at the bound", func(n *Network) { n.Coins[0].Amount = maxSupply - 2*MinValidatorStake - 10 }, true},
		{"supply past the bound", func(n *Network) { n.Coins[0].Amount = maxSupply - 2*MinValidatorStake - 9 }, false},
		{"supply wrapping 64 bits", func(n *Network) {
			n.Coins[0].Amount, n.Coins[1].Amount = 1<<64-1, 1<<64-1
		}, false},
		{"founder twice", func(n *Network) { n.Founders[1] = n.Founders[0] }, false},
		{"BLS key twice", func(n *Network) { n.Founders[1].BLSKey = n.Founders[0].BLSKey }, false},
		{"coin owner twice", func(n *Network) { n.Coins = append(n.Coins, n.Coins[0]) }, false},
		{"owner without coin", func(n *Network) { n.Coins = n.Coins[:1] }, false},
		{"coin of the node key and none of the owner", func(n *Network) { n.Coins[1].Owner = n.Founders[1].Key }, false},
		{"coin of the node key beside the owner's", func(n *Network) {
			n.Coins = append(n.Coins, Coin{Owner: n.Founders[0].Key, Amount: 1})
		}, true},
		{"no owner", func(n *Network) {
			n.Founders[0].Owner = Hex32{}
			n.Coins = append(n.Coins, Coin{})
		}, false},
		{"owner is the node key", func(n *Network) {
			n.Founders[0].Owner, n.Coins[0].Owner = n.Founders[0].Key, n.Founders[0].Key
		}, false},
		{"one owner for two founders", func(n *Network) {
			n.Founders[1].Owner, n.Coins = n.Founders[0].Owner, n.Coins[:1]
		}, true},
		{"coin of another owner", func(n *Network) { n.Coins = append(n.Coins, Coin{Amount: 0}) }, true},
		{"proof of another identity", func(n *Network) { n.Founders[0].BLSProof = n.Founders[1].BLSProof }, false},
		{"proof for another BLS key", func(n *Network) {
			other, _ := attest.DeriveFromED25519(testKey(7))
			copy(n.Founders[0].BLSProof[:], other.ProveKeyPossession(n.Founders[0].Key))
		}, false},
		{"bad address", func(n *Network) { n.Founders[0].Address = "127.0.0.1" }, false},
	}

	for _, c := range cases {
		network := testNetwork(t, 2)
		c.mutate(network)

		if _, err := ParseNetwork(encode(t, network)); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok = %v", c.name, err, c.ok)
		}
	}
}

func TestParseNetworkStrict(t *testing.T) {
	network := testNetwork(t, 1)
	valid := string(encode(t, network))
	key := fmt.Sprintf("%x", network.Founders[0].Key)
	proof := fmt.Sprintf("%x", network.Founders[0].BLSProof)

	cases := map[string][2]string{
		"unknown field":            {`"name"`, `"extra":1,"name"`},
		"unknown founder field":    {`"stake"`, `"extra":1,"stake"`},
		"repeated field":           {`"name"`, `"max_churn":0,"name"`},
		"repeated founder field":   {`"stake"`, `"stake":1000000,"stake"`},
		"repeated in another case": {`"name"`, `"Name":"x","name"`},
		"field in another case":    {`"name"`, `"Name"`},
		"missing max_churn":        {`"max_churn":0,`, ``},
		"missing born_at":          {fmt.Sprintf(`"born_at":%d,`, testBirth), ``},
		"negative born_at":         {fmt.Sprintf(`"born_at":%d`, testBirth), `"born_at":-1`},
		"missing epoch_length":     {`"epoch_length":1000,`, ``},
		"missing amount":           {`,"amount":10`, ``},
		"missing owner":            {fmt.Sprintf(`"owner":"%x",`, network.Founders[0].Owner), ``},
		"null field":               {`"max_churn":0`, `"max_churn":null`},
		"null coins":               {`"coins":[`, `"coins":null,"x":[`},
		"null coin":                {`"coins":[`, `"coins":[null,`},
		"number as string":         {`"max_churn":0`, `"max_churn":"0"`},
		"fraction":                 {`"max_churn":0`, `"max_churn":0.5`},
		"exponent":                 {`"epoch_length":1000`, `"epoch_length":1e3`},
		"negative amount":          {`"amount":10`, `"amount":-1`},
		"amount past 64 bits":      {`"amount":10`, `"amount":18446744073709551616`},
		"invalid UTF-8":            {`"test"`, "\"te\xffst\""},
		"lone surrogate":           {`"test"`, `"\ud800"`},
		"uppercase hex":            {key, strings.ToUpper(key)},
		"prefixed hex":             {key, "0x" + key},
		"truncated hex":            {key, key[:len(key)-2]},
		"long hex":                 {proof, proof + "00"},
		"trailing value":           {`]}`, `]}{}`},
		"trailing bytes":           {`]}`, `]}x`},
		"truncated file":           {`]}`, `]`},
		"byte order mark":          {`{"name"`, "\ufeff{\"name\""},
	}

	for name, c := range cases {
		data := strings.Replace(valid, c[0], c[1], 1)
		if name == "trailing value" || name == "trailing bytes" || name == "truncated file" {
			data = strings.TrimSuffix(valid, c[0]) + c[1]
		}

		if data == valid {
			t.Fatalf("%s: case changes nothing", name)
		}

		if _, err := ParseNetwork([]byte(data)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	for _, data := range []string{"", "null", "[]", `"x"`, "{}"} {
		if _, err := ParseNetwork([]byte(data)); err == nil {
			t.Errorf("%q accepted", data)
		}
	}
}

// TestBirthDateRefusalsSayWhy refuses a file without a birth date, or with a zero one,
// and names the field.
func TestBirthDateRefusalsSayWhy(t *testing.T) {
	valid := string(encode(t, testNetwork(t, 1)))
	field := fmt.Sprintf(`"born_at":%d,`, testBirth)

	for name, data := range map[string]string{
		"missing": strings.Replace(valid, field, ``, 1),
		"zero":    strings.Replace(valid, field, `"born_at":0,`, 1),
	} {
		if _, err := ParseNetwork([]byte(data)); err == nil || !strings.Contains(err.Error(), "born_at") {
			t.Errorf("%s: err = %v, want a refusal naming born_at", name, err)
		}
	}
}

func TestNetworkIdentityIsOfTheBytes(t *testing.T) {
	data := encode(t, testNetwork(t, 1))
	spaced := append(bytes.Clone(data), ' ')

	a, errA := ParseNetwork(data)
	b, errB := ParseNetwork(spaced)
	if errA != nil || errB != nil {
		t.Fatalf("parse: %v, %v", errA, errB)
	}

	if a.ID() == b.ID() {
		t.Fatal("two different files share an identity")
	}
}

func TestLoadNetwork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.json")

	if _, err := LoadNetwork(path); err == nil {
		t.Fatal("missing file accepted")
	}

	if err := os.WriteFile(path, encode(t, testNetwork(t, 1)), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	if _, err := LoadNetwork(path); err != nil {
		t.Fatalf("load: %v", err)
	}
}

func TestNetworkValidators(t *testing.T) {
	network := testNetwork(t, 4)
	set := network.Validators()

	if set.Len() != 4 {
		t.Fatalf("got %d validators", set.Len())
	}

	for _, f := range network.Founders {
		info := set.Get([32]byte(f.Key))
		if info == nil {
			t.Fatal("founder missing")
		}

		if info.RewardCoin != GenesisCoinID(f.Owner) || info.SelfStake != f.Stake ||
			info.QUICAddr != f.Address || info.BLSPubkey != f.BLSKey {
			t.Fatalf("founder lost a field: %+v", info)
		}
	}

	first := [32]byte(network.Founders[0].Key)
	set.SetSelfStake(first, 0)
	set.Remove([32]byte(network.Founders[1].Key))

	if other := network.Validators(); other.Len() != 4 || other.Get(first).SelfStake != MinValidatorStake {
		t.Fatal("two calls share state")
	}
}
