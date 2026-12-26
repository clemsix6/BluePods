package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/zeebo/blake3"

	"BluePods/internal/genesis"
)

// defaultEpochLength is the epoch length written into a network file when the
// command line names none. The file itself always states it.
const defaultEpochLength = 1000

// cmdNetwork dispatches the network subcommands. None of them talks to a node.
func cmdNetwork(e *env, args []string) error {
	if len(args) == 0 {
		return errors.New("network requires a subcommand: founder, new")
	}

	switch args[0] {
	case "founder":
		return cmdNetworkFounder(e, args[1:], os.Stdout)
	case "new":
		return cmdNetworkNew(args[1:], os.Stdout, os.Stderr)
	default:
		return fmt.Errorf("unknown network subcommand: %s", args[0])
	}
}

// cmdNetworkFounder prints the founder entry of a node key.
func cmdNetworkFounder(e *env, args []string, out io.Writer) error {
	founder, err := parseFounderFlags(e, args)
	if err != nil {
		return err
	}

	if err := json.NewEncoder(out).Encode(founder); err != nil {
		return fmt.Errorf("write founder entry:\n%w", err)
	}

	return nil
}

// parseFounderFlags builds the founder entry described on the command line.
func parseFounderFlags(e *env, args []string) (genesis.Founder, error) {
	var none genesis.Founder

	fs := flag.NewFlagSet("network founder", flag.ContinueOnError)
	keyPath := fs.String("key", e.keyPath, "node key file (generated if missing)")
	ownerHex := fs.String("owner", "", "owner key the stake and rewards belong to, as public key hex")
	address := fs.String("quic", "", "host:port the other nodes dial")
	stake := fs.Uint64("stake", 0, "bonded stake")

	if err := parseAll(fs, args); err != nil {
		return none, err
	}

	// An ephemeral key would found a network no node can join.
	if *keyPath == "" {
		return none, errors.New("--key is required")
	}

	owner, err := parseOwner(*ownerHex)
	if err != nil {
		return none, err
	}

	key, err := loadOrGenerateKey(*keyPath)
	if err != nil {
		return none, err
	}

	founder, err := genesis.NewFounder(key, owner, *address, *stake)
	if err != nil {
		return none, fmt.Errorf("build founder entry:\n%w", err)
	}

	return founder, nil
}

// parseOwner reads the owner key given to --owner. It has no default: the node key
// must not hold the money.
func parseOwner(value string) (genesis.Hex32, error) {
	var owner genesis.Hex32

	if value == "" {
		return owner, errors.New("--owner is required: the public key of the owner key, kept away from the node's machine")
	}

	if err := owner.UnmarshalText([]byte(value)); err != nil {
		return owner, fmt.Errorf("--owner:\n%w", err)
	}

	return owner, nil
}

// cmdPubkey prints the public key of the wallet of --key, without talking to a node:
// before a network exists, its coins and its owner keys are named by it.
func cmdPubkey(e *env, args []string, out io.Writer) error {
	if len(args) != 0 {
		return fmt.Errorf("unexpected argument %q", args[0])
	}

	// An ephemeral key would own coins nobody can spend.
	if e.keyPath == "" {
		return errors.New("--key is required")
	}

	key, err := loadOrGenerateKey(e.keyPath)
	if err != nil {
		return err
	}

	if _, err := fmt.Fprintf(out, "%x\n", key.Public()); err != nil {
		return fmt.Errorf("print public key:\n%w", err)
	}

	return nil
}

// cmdNetworkNew writes a checked network file to out and its fingerprint to info.
func cmdNetworkNew(args []string, out, info io.Writer) error {
	network, err := parseNetworkFlags(args)
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(network, "", "  ")
	if err != nil {
		return fmt.Errorf("encode network file:\n%w", err)
	}
	data = append(data, '\n')

	checked, err := genesis.ParseNetwork(data)
	if err != nil {
		return err
	}

	if _, err := out.Write(data); err != nil {
		return fmt.Errorf("write network file:\n%w", err)
	}

	if _, err := fmt.Fprintf(info, "fingerprint: %x\n", checked.ID()); err != nil {
		return fmt.Errorf("print fingerprint:\n%w", err)
	}

	return nil
}

// parseNetworkFlags assembles the network described on the command line.
func parseNetworkFlags(args []string) (*genesis.Network, error) {
	network := &genesis.Network{
		BornAt:   uint64(time.Now().UnixMilli()),
		Founders: []genesis.Founder{},
		Coins:    []genesis.Coin{},
	}

	fs := flag.NewFlagSet("network new", flag.ContinueOnError)
	fs.StringVar(&network.Name, "name", "", "network name")
	podPath := fs.String("system-pod", "", "system pod WASM file")
	fs.Func("born-at", "launch date, RFC 3339 (default: now)", func(value string) error {
		return setBirth(network, value)
	})
	fs.Uint64Var(&network.EpochLength, "epoch-length", defaultEpochLength, "rounds per epoch")
	fs.IntVar(&network.MaxChurn, "max-churn", 0, "validator changes per epoch (0 = unlimited)")
	fs.Func("founder", "founder entry file (repeatable)", func(path string) error {
		return addFounder(network, path)
	})
	fs.Func("coin", "starting coin as <pubkey-hex>=<amount> (repeatable)", func(value string) error {
		return addCoin(network, value)
	})

	if err := parseAll(fs, args); err != nil {
		return nil, err
	}

	wasm, err := os.ReadFile(*podPath)
	if err != nil {
		return nil, fmt.Errorf("read --system-pod:\n%w", err)
	}
	network.SystemPod = blake3.Sum256(wasm)

	return network, nil
}

// parseAll parses args and refuses any that no flag takes: parsing stops at the
// first one, so the flags after it would be ignored.
func parseAll(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}

	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	return nil
}

// setBirth sets the birth date written as an RFC 3339 date, which leaves no room to
// write one unit of time for another.
func setBirth(network *genesis.Network, value string) error {
	date, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return fmt.Errorf("want a date such as 2030-01-31T12:00:00Z:\n%w", err)
	}

	if date.Before(time.Unix(0, 0)) {
		return fmt.Errorf("%s is before 1970", value)
	}
	network.BornAt = uint64(date.UnixMilli())

	return nil
}

// addFounder appends the founder entry stored at path.
func addFounder(network *genesis.Network, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read founder entry:\n%w", err)
	}

	founder, err := genesis.ParseFounder(data)
	if err != nil {
		return err
	}

	network.Founders = append(network.Founders, founder)

	return nil
}

// addCoin appends the starting coin written as <pubkey-hex>=<amount>.
func addCoin(network *genesis.Network, value string) error {
	owner, amount, found := strings.Cut(value, "=")
	if !found {
		return errors.New("want <pubkey-hex>=<amount>")
	}

	var coin genesis.Coin

	if err := coin.Owner.UnmarshalText([]byte(owner)); err != nil {
		return fmt.Errorf("coin owner:\n%w", err)
	}

	parsed, err := strconv.ParseUint(amount, 10, 64)
	if err != nil {
		return fmt.Errorf("coin amount:\n%w", err)
	}
	coin.Amount = parsed

	network.Coins = append(network.Coins, coin)

	return nil
}
