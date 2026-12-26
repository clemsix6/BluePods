package client

import (
	"context"
	"errors"
	"fmt"

	"BluePods/pkg/daemon"
)

// ErrNeedsAttestations is returned for a transaction that touches an object only some validators keep.
var ErrNeedsAttestations = errors.New("the transaction needs attestations")

// NewClientOver creates a client that asks one node everything, through t. It speaks to no
// other node, so it does not collect attestations: it submits what touches only objects
// everyone holds, and refuses the rest with ErrNeedsAttestations.
func NewClientOver(t *Transport, systemPod [32]byte) *Client {
	return &Client{systemPod: systemPod, transport: t, submitter: &directSubmitter{transport: t}}
}

// directSubmitter submits through the one node its transport reaches.
type directSubmitter struct {
	transport *Transport // transport asks the node
}

// SubmitTransaction submits rawTx as it is, or returns ErrNeedsAttestations when that is not
// enough. The transport bounds each exchange by itself.
//
// TODO: gather the attestations through the node instead of refusing.
func (s *directSubmitter) SubmitTransaction(_ context.Context, rawTx []byte) ([]byte, error) {
	refs, err := daemon.ReplicatedRefs(rawTx, s.transport.GetObject)
	if err != nil {
		return nil, fmt.Errorf("inspect refs:\n%w", err)
	}

	if len(refs) > 0 {
		return nil, fmt.Errorf("object %x:\n%w", refs[0].ID, ErrNeedsAttestations)
	}

	return s.transport.SubmitTx(rawTx)
}
