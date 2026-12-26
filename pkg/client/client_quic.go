//go:build !js

package client

import (
	"fmt"

	"BluePods/pkg/daemon"
)

// NewClient creates a client connected to a node over QUIC. Transactions that touch
// replicated objects go through a daemon, which reads the validator set from the node and
// collects attestations from the holders themselves. The caller supplies the system pod ID.
func NewClient(nodeAddr string, systemPod [32]byte) (*Client, error) {
	d, err := daemon.New([]string{nodeAddr})
	if err != nil {
		return nil, fmt.Errorf("init daemon:\n%w", err)
	}

	transport := NewQUICTransport(nodeAddr)

	// Confirm the node is reachable and synced for status.
	if _, err := transport.Status(); err != nil {
		return nil, fmt.Errorf("get status:\n%w", err)
	}

	return &Client{systemPod: systemPod, transport: transport, submitter: d}, nil
}
