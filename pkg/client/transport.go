package client

import (
	"fmt"

	"BluePods/internal/network"
)

// Sender carries one request to a node and brings back its answer.
type Sender func(request []byte) ([]byte, error)

// Transport asks a node the questions of a client, whatever carries them.
type Transport struct {
	send Sender // send carries each request and its answer
}

// NewTransport creates a transport whose requests travel through send.
func NewTransport(send Sender) *Transport {
	return &Transport{send: send}
}

// Status fetches the node's consensus status (round, epoch length, epoch).
func (t *Transport) Status() (*network.StatusResponse, error) {
	resp, err := t.send(network.EncodeStatus())
	if err != nil {
		return nil, fmt.Errorf("status:\n%w", err)
	}

	return network.DecodeStatusResp(resp)
}

// Validators fetches the validator set and current epoch.
func (t *Transport) Validators() (*network.GetValidatorsResponse, error) {
	resp, err := t.send(network.EncodeGetValidators())
	if err != nil {
		return nil, fmt.Errorf("validators:\n%w", err)
	}

	return network.DecodeGetValidatorsResp(resp)
}

// GetObject fetches an object FlatBuffer by ID. It returns nil bytes when the
// object is not found.
func (t *Transport) GetObject(id [32]byte) ([]byte, error) {
	return t.getObject(id, false)
}

// GetObjectLocal fetches an object only from the node's local state, never
// routing to a remote holder. It returns nil bytes when the node does not hold
// the object, which lets a caller probe local holdership.
func (t *Transport) GetObjectLocal(id [32]byte) ([]byte, error) {
	return t.getObject(id, true)
}

// getObject performs a GetObject round-trip with the given local-only flag.
func (t *Transport) getObject(id [32]byte, localOnly bool) ([]byte, error) {
	req := &network.GetObjectRequest{ObjectID: id, LocalOnly: localOnly}

	resp, err := t.send(network.EncodeGetObject(req))
	if err != nil {
		return nil, fmt.Errorf("get object:\n%w", err)
	}

	parsed, err := network.DecodeGetObjectResp(resp)
	if err != nil {
		return nil, err
	}

	if !parsed.Found {
		return nil, nil
	}

	return parsed.Data, nil
}

// SubmitTx submits a raw transaction or ATX body and returns the tx hash.
func (t *Transport) SubmitTx(body []byte) ([]byte, error) {
	resp, err := t.send(network.EncodeSubmitTx(&network.SubmitTxRequest{Body: body}))
	if err != nil {
		return nil, fmt.Errorf("submit:\n%w", err)
	}

	parsed, err := network.DecodeSubmitTxResp(resp)
	if err != nil {
		return nil, err
	}

	if parsed.Err != "" {
		return nil, fmt.Errorf("submission rejected: %s", parsed.Err)
	}

	return parsed.Hash, nil
}

// Health probes the node's liveness.
func (t *Transport) Health() (bool, error) {
	resp, err := t.send(network.EncodeHealth())
	if err != nil {
		return false, fmt.Errorf("health:\n%w", err)
	}

	return network.DecodeHealthResp(resp)
}

// DomainResolve resolves a domain name to an object ID. It returns the
// object ID and a found flag.
//
// This is the UNPROVEN live read of spec §5's freshness choice: the answer is
// the serving node's own word, taken at whatever state its trees are in, with
// the proof the response also carries discarded. It is the right verb only
// when the answer is not worth verifying; ResolveDomainProved, and
// LightClient.ResolveDomain above it, are the verifiable side of that choice.
func (t *Transport) DomainResolve(name string) ([32]byte, bool, error) {
	resp, err := t.send(network.EncodeDomainResolve(&network.DomainResolveRequest{Name: name}))
	if err != nil {
		return [32]byte{}, false, fmt.Errorf("domain resolve:\n%w", err)
	}

	parsed, err := network.DecodeDomainResolveResp(resp)
	if err != nil {
		return [32]byte{}, false, err
	}

	return parsed.ObjectID, parsed.Found, nil
}

// Faucet requests a faucet mint and returns the minted coin ID and transaction hash.
func (t *Transport) Faucet(pubkey [32]byte, amount uint64) ([32]byte, [32]byte, error) {
	resp, err := t.send(network.EncodeFaucet(&network.FaucetRequest{Pubkey: pubkey, Amount: amount}))
	if err != nil {
		return [32]byte{}, [32]byte{}, fmt.Errorf("faucet:\n%w", err)
	}

	parsed, err := network.DecodeFaucetResp(resp)
	if err != nil {
		return [32]byte{}, [32]byte{}, err
	}

	if parsed.Err != "" {
		return [32]byte{}, [32]byte{}, fmt.Errorf("faucet rejected: %s", parsed.Err)
	}

	var coinID [32]byte
	copy(coinID[:], parsed.CoinID)

	var txHash [32]byte
	copy(txHash[:], parsed.Hash)

	return coinID, txHash, nil
}

// GetTxStatus fetches a transaction's status by hash.
func (t *Transport) GetTxStatus(hash [32]byte) (*network.GetTxStatusResponse, error) {
	resp, err := t.send(network.EncodeGetTxStatus(&network.GetTxStatusRequest{Hash: hash}))
	if err != nil {
		return nil, fmt.Errorf("get tx status:\n%w", err)
	}

	return network.DecodeGetTxStatusResp(resp)
}

// Fingerprint fetches the node's convergence fingerprint. It errors
// on a node started without --test-hooks (the refusal in the response).
func (t *Transport) Fingerprint() (*network.FingerprintResponse, error) {
	resp, err := t.send(network.EncodeStateFingerprint())
	if err != nil {
		return nil, fmt.Errorf("fingerprint:\n%w", err)
	}

	parsed, err := network.DecodeStateFingerprintResp(resp)
	if err != nil {
		return nil, err
	}

	if parsed.Err != "" {
		return nil, fmt.Errorf("fingerprint refused: %s", parsed.Err)
	}

	return parsed, nil
}

// GetIndexAnchor fetches the node's cached quorum-attested index anchor
// bundle: the highest recent committed frontier for which enough
// producer-signed vertex headers agree with this node's own index root to
// reach the epoch's capped-stake quorum, together with those raw header
// records. This verb only performs the wire round-trip and decode — each
// record is network.IndexAnchorHeaderSize (184) bytes, the normative 120-byte
// vertex header (see internal/consensus/header.go's wire-layout comment)
// followed by the producer's 64-byte Ed25519 signature over
// BLAKE3(0x01 || header); decoding the record's fields and verifying the
// signature is left to the caller, exactly as a light client would. Found is
// false when the node has no quorate frontier yet.
func (t *Transport) GetIndexAnchor() (*network.GetIndexAnchorResponse, error) {
	resp, err := t.send(network.EncodeGetIndexAnchor())
	if err != nil {
		return nil, fmt.Errorf("get index anchor:\n%w", err)
	}

	return network.DecodeGetIndexAnchorResp(resp)
}

// TestControl sends a test-only network-control operation. It
// errors on a node started without --test-hooks (the refusal in the response).
func (t *Transport) TestControl(req *network.TestControlRequest) error {
	resp, err := t.send(network.EncodeTestControl(req))
	if err != nil {
		return fmt.Errorf("test control:\n%w", err)
	}

	parsed, err := network.DecodeTestControlResp(resp)
	if err != nil {
		return err
	}

	if parsed.Err != "" {
		return fmt.Errorf("test control refused: %s", parsed.Err)
	}

	return nil
}
