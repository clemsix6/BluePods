//go:build !js

package daemon

import (
	"context"
	"fmt"
	"sync"

	"BluePods/internal/network"
	"BluePods/internal/validators"
)

// Daemon is the client-side library that synchronizes the validator set, computes
// object holders by rendezvous hashing, collects attestations, and submits
// attested transactions. It imports only the pure shared packages (attest,
// genesis, validators, network), never the node's heavy
// subsystems.
type Daemon struct {
	// nodeAddrs are the QUIC addresses of nodes used for syncing and submission.
	nodeAddrs []string

	// mu protects the synced validator set and epoch.
	mu sync.RWMutex

	// validatorSet is the locally cached validator set used for rendezvous.
	validatorSet *validators.ValidatorSet

	// epoch is the network epoch the validator set was synced at.
	epoch uint64
}

// New creates a daemon over the given node addresses and synchronizes the
// validator set and epoch from one of them.
func New(nodeAddrs []string) (*Daemon, error) {
	if len(nodeAddrs) == 0 {
		return nil, fmt.Errorf("at least one node address is required")
	}

	d := &Daemon{nodeAddrs: nodeAddrs}

	if err := d.SyncValidators(); err != nil {
		return nil, fmt.Errorf("initial validator sync:\n%w", err)
	}

	return d, nil
}

// Epoch returns the epoch the cached validator set was synced at.
func (d *Daemon) Epoch() uint64 {
	d.mu.RLock()
	defer d.mu.RUnlock()

	return d.epoch
}

// Validators returns the cached validator set used for rendezvous hashing.
func (d *Daemon) Validators() *validators.ValidatorSet {
	d.mu.RLock()
	defer d.mu.RUnlock()

	return d.validatorSet
}

// SyncValidators fetches the validator set and epoch from a node and caches them.
// It also pulls the epoch from the status message so the daemon scopes its
// attestations to the live epoch.
func (d *Daemon) SyncValidators() error {
	resp, err := d.roundTrip(network.EncodeGetValidators())
	if err != nil {
		return fmt.Errorf("get validators:\n%w", err)
	}

	parsed, err := network.DecodeGetValidatorsResp(resp)
	if err != nil {
		return fmt.Errorf("decode validators:\n%w", err)
	}

	vs := validators.NewValidatorSet(nil)
	for i := range parsed.Validators {
		v := &parsed.Validators[i]
		vs.Add(validators.Hash(v.Pubkey), v.QUICAddr, v.BLSPubkey)
	}

	d.mu.Lock()
	d.validatorSet = vs
	d.epoch = parsed.Epoch
	d.mu.Unlock()

	return nil
}

// GetObject fetches an object FlatBuffer by ID from a node. It returns nil bytes
// and a nil error when the object is not found.
func (d *Daemon) GetObject(id [32]byte) ([]byte, error) {
	resp, err := d.roundTrip(network.EncodeGetObject(&network.GetObjectRequest{ObjectID: id}))
	if err != nil {
		return nil, fmt.Errorf("get object:\n%w", err)
	}

	parsed, err := network.DecodeGetObjectResp(resp)
	if err != nil {
		return nil, fmt.Errorf("decode object:\n%w", err)
	}

	if !parsed.Found {
		return nil, nil
	}

	return parsed.Data, nil
}

// roundTrip sends one request to the configured nodes in turn, until one answers.
func (d *Daemon) roundTrip(request []byte) ([]byte, error) {
	var lastErr error

	for _, addr := range d.nodeAddrs {
		resp, err := ask(context.Background(), addr, request)
		if err == nil {
			return resp, nil
		}
		lastErr = err
	}

	return nil, fmt.Errorf("all nodes failed:\n%w", lastErr)
}

// ask sends one request to a node, within the time an exchange is given.
func ask(ctx context.Context, addr string, request []byte) ([]byte, error) {
	askCtx, cancel := context.WithTimeout(ctx, network.AskTimeout)
	defer cancel()

	return network.Ask(askCtx, addr, request)
}
