package main

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"time"

	"BluePods/internal/web"
)

// cmdWebEntry prints the record pages use to find and recognise the node whose key is at
// --key. It runs on the machine of the node and contacts nobody.
func cmdWebEntry(e *env, args []string) error {
	return writeWebEntry(os.Stdout, e.keyPath, args, time.Now())
}

// writeWebEntry writes to out the record of the node, as JSON.
func writeWebEntry(out io.Writer, keyPath string, args []string, now time.Time) error {
	if len(args) != 1 {
		return errors.New("usage: bpctl --key <path> web-entry <host:port>")
	}

	if err := checkPublicAddress(args[0]); err != nil {
		return err
	}

	key, err := readNodeKey(keyPath)
	if err != nil {
		return err
	}

	record, err := web.NewRecord(key, args[0], now)
	if err != nil {
		return fmt.Errorf("make the record:\n%w", err)
	}

	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(record); err != nil {
		return fmt.Errorf("write the record:\n%w", err)
	}

	return nil
}

// checkPublicAddress refuses an address a page could not connect to.
func checkPublicAddress(address string) error {
	const instead = "write the public name or IP of the node and the port of its web entry, such as node.example.org:4433"

	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("address %q is not host:port, %s:\n%w", address, instead, err)
	}

	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		return fmt.Errorf("address %q names no host a page can reach, %s", address, instead)
	}

	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
		return fmt.Errorf("address %q has no usable port, %s", address, instead)
	}

	return nil
}

// readNodeKey reads the key of a node. It never creates one: the record of a new key would
// describe no running node.
func readNodeKey(path string) (ed25519.PrivateKey, error) {
	if path == "" {
		return nil, errors.New("web-entry needs the key file of the node: --key <path>")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the key of the node:\n%w", err)
	}

	if len(data) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid key size: got %d, want %d", len(data), ed25519.PrivateKeySize)
	}

	return ed25519.PrivateKey(data), nil
}
