package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"sync"
	"time"

	"BluePods/internal/genesis"
	"BluePods/internal/network"
	"BluePods/internal/types"
	"BluePods/internal/validation"
	"BluePods/pkg/daemon"
)

// epochFreshness is how long a client relies on the epoch a node gave it. A node serves
// an address only so many requests, and asking before each transaction would use them up.
// A lifetime spans several epochs, so signing with one that has just ended costs nothing.
const epochFreshness = time.Second

// Client connects to a BluePods node over QUIC. It submits singleton-only
// transactions raw and routes transactions that touch replicated objects through
// the client daemon (rendezvous, attestation collection, ATX assembly).
type Client struct {
	nodeAddr  string         // nodeAddr is the node's QUIC address (e.g. "127.0.0.1:9000")
	systemPod [32]byte       // systemPod is the system pod ID
	transport *QUICTransport // transport is the SDK's QUIC request transport
	daemon    *daemon.Daemon // daemon collects attestations for replicated objects

	epochMu sync.Mutex // epochMu guards epoch and epochAt
	epoch   uint64     // epoch is the last one the node announced
	epochAt time.Time  // epochAt is when the node announced it, zero before the first time
}

// Wallet holds a keypair and tracks owned coins.
type Wallet struct {
	privKey ed25519.PrivateKey     // privKey is the Ed25519 private key
	pubKey  ed25519.PublicKey      // pubKey is the Ed25519 public key
	coins   map[[32]byte]*CoinInfo // coins tracks owned coins by ID
	objects map[[32]byte]bool      // objects tracks IDs of created objects

	// checkpoint is the wallet's trust anchor for proved index reads (spec
	// §10's "bpctl accepts a trust checkpoint, persisted alongside the
	// wallet"). nil means the wallet holds none: its owner reads the index
	// through the unproven path, same as before this field existed.
	checkpoint *Checkpoint
}

// CoinInfo holds metadata about a coin.
type CoinInfo struct {
	ID      [32]byte // ID is the unique object identifier
	Version uint64   // Version is the current object version
	Balance uint64   // Balance is the coin amount
}

// ObjectInfo holds parsed object data.
type ObjectInfo struct {
	ID          [32]byte // ID is the object identifier
	Version     uint64   // Version is the current version
	Owner       [32]byte // Owner is the owner's public key
	Replication uint16   // Replication is the replication factor
	Content     []byte   // Content is the raw content bytes

	// Kind is what the object is: an application's own data, a coin, or a stake
	// position. The content alone never tells.
	Kind types.ObjectKind
}

// ValidatorInfo holds validator network information.
type ValidatorInfo struct {
	Pubkey   [32]byte // Pubkey is the validator's public key
	QUICAddr string   // QUICAddr is the QUIC endpoint
}

// NewClient creates a client connected to a node over QUIC. It synchronizes the
// validator set and epoch through the daemon (MsgGetValidators / MsgStatus). The
// system pod ID is supplied by the caller, as it is not network-discoverable over
// the client QUIC surface.
func NewClient(nodeAddr string, systemPod [32]byte) (*Client, error) {
	d, err := daemon.New([]string{nodeAddr})
	if err != nil {
		return nil, fmt.Errorf("init daemon:\n%w", err)
	}

	// Confirm the node is reachable and synced for status.
	if _, err := NewQUICTransport(nodeAddr).Status(); err != nil {
		return nil, fmt.Errorf("get status:\n%w", err)
	}

	c := &Client{
		nodeAddr:  nodeAddr,
		systemPod: systemPod,
		transport: NewQUICTransport(nodeAddr),
		daemon:    d,
	}

	return c, nil
}

// SystemPod returns the system pod ID.
func (c *Client) SystemPod() [32]byte {
	return c.systemPod
}

// NewWallet creates a new wallet with a random Ed25519 keypair.
func NewWallet() *Wallet {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)

	return &Wallet{
		privKey: priv,
		pubKey:  pub,
		coins:   make(map[[32]byte]*CoinInfo),
		objects: make(map[[32]byte]bool),
	}
}

// NewWalletFromKey creates a wallet from an existing Ed25519 private key.
// Used for integration testing where a node's private key is loaded from file.
func NewWalletFromKey(privKey ed25519.PrivateKey) *Wallet {
	return &Wallet{
		privKey: privKey,
		pubKey:  privKey.Public().(ed25519.PublicKey),
		coins:   make(map[[32]byte]*CoinInfo),
		objects: make(map[[32]byte]bool),
	}
}

// Pubkey returns the wallet's public key as a 32-byte array.
func (w *Wallet) Pubkey() [32]byte {
	var pk [32]byte
	copy(pk[:], w.pubKey)
	return pk
}

// GetCoin returns coin info by ID, or nil if not tracked.
func (w *Wallet) GetCoin(id [32]byte) *CoinInfo {
	return w.coins[id]
}

// Checkpoint returns the wallet's trust checkpoint and whether it holds one
// at all. A wallet with none is the ordinary case (see SetCheckpoint) and its
// caller reads the index unproven; ok is what a caller checks before
// deciding to verify.
func (w *Wallet) Checkpoint() (Checkpoint, bool) {
	if w.checkpoint == nil {
		return Checkpoint{}, false
	}

	return *w.checkpoint, true
}

// SetCheckpoint pins or replaces the wallet's trust checkpoint. A caller
// re-pins it after every epoch walk a LightClient built from the previous
// value performs (LightClient.Checkpoint), so the trust anchor a Save
// persists is never older than the reads it already served.
func (w *Wallet) SetCheckpoint(cp Checkpoint) {
	w.checkpoint = &cp
}

// Faucet requests tokens from the node's faucet over QUIC.
// Returns the minted coinID and the transaction hash.
func (c *Client) Faucet(pubkey [32]byte, amount uint64) ([32]byte, [32]byte, error) {
	coinID, txHash, err := c.transport.Faucet(pubkey, amount)
	if err != nil {
		return [32]byte{}, [32]byte{}, fmt.Errorf("faucet:\n%w", err)
	}

	return coinID, txHash, nil
}

// Validators returns the list of active validators from the daemon's synced set.
func (c *Client) Validators() ([]ValidatorInfo, error) {
	vs := c.daemon.Validators()
	if vs == nil {
		return nil, fmt.Errorf("validator set not synced")
	}

	all := vs.All()
	result := make([]ValidatorInfo, len(all))

	for i, v := range all {
		result[i].Pubkey = v.Pubkey
		result[i].QUICAddr = v.QUICAddr
	}

	return result, nil
}

// GetObject retrieves an object by ID from the node over QUIC.
func (c *Client) GetObject(id [32]byte) (*ObjectInfo, error) {
	data, err := c.transport.GetObject(id)
	if err != nil {
		return nil, fmt.Errorf("get object:\n%w", err)
	}

	if data == nil {
		return nil, fmt.Errorf("object not found: %x", id[:8])
	}

	return parseRequested(data, id)
}

// GetObjectLocal retrieves an object only if the node holds it locally, without
// routing to a remote holder. It returns nil (no error) when the node is not a
// holder, which a caller uses to probe holdership.
func (c *Client) GetObjectLocal(id [32]byte) (*ObjectInfo, error) {
	data, err := c.transport.GetObjectLocal(id)
	if err != nil {
		return nil, fmt.Errorf("get object local:\n%w", err)
	}

	if data == nil {
		return nil, nil
	}

	return parseRequested(data, id)
}

// Status returns the node's consensus status and operational counters over QUIC.
func (c *Client) Status() (*network.StatusResponse, error) {
	return c.transport.Status()
}

// GetTxStatus returns a transaction's status (state and failure reason) over QUIC.
func (c *Client) GetTxStatus(hash [32]byte) (*network.GetTxStatusResponse, error) {
	return c.transport.GetTxStatus(hash)
}

// Fingerprint returns the node's convergence fingerprint (last committed
// round, checksum, and supply terms). It requires the node to have been
// started with --test-hooks; otherwise it errors with the node's refusal.
func (c *Client) Fingerprint() (*network.FingerprintResponse, error) {
	return c.transport.Fingerprint()
}

// GetIndexAnchor returns the node's cached quorum-attested index anchor
// bundle (see QUICTransport.GetIndexAnchor).
func (c *Client) GetIndexAnchor() (*network.GetIndexAnchorResponse, error) {
	return c.transport.GetIndexAnchor()
}

// SetPartition replaces the node's blocklist with blocked, dropping mesh
// traffic to and from every one of them until cleared. It requires the node
// to have been started with --test-hooks; otherwise it errors with the
// node's refusal.
func (c *Client) SetPartition(blocked [][32]byte) error {
	return c.transport.TestControl(&network.TestControlRequest{
		Op:      network.TestControlOpSetPartition,
		Pubkeys: blocked,
	})
}

// ClearPartition empties the node's blocklist, restoring normal traffic to
// and from every peer. It requires the node to have been started with
// --test-hooks; otherwise it errors with the node's refusal.
func (c *Client) ClearPartition() error {
	return c.transport.TestControl(&network.TestControlRequest{Op: network.TestControlOpClearPartition})
}

// parseRequested parses a node's answer to a request for the object with the given ID,
// refusing any other object: a node is not trusted to answer what it was asked.
func parseRequested(data []byte, id [32]byte) (*ObjectInfo, error) {
	info, err := ParseObject(data)
	if err != nil {
		return nil, err
	}

	if info.ID != id {
		return nil, fmt.Errorf("node answered object %x for %x", info.ID[:8], id[:8])
	}

	return info, nil
}

// ParseObject parses an Object FlatBuffer into an ObjectInfo, or fails when the bytes,
// which come from a node, are not a well-formed object. It is exported for callers
// (such as the integration tests) that fetch raw object bytes over the QUIC transport
// and need to decode them.
func ParseObject(data []byte) (*ObjectInfo, error) {
	if err := validation.VerifyObject(data); err != nil {
		return nil, err
	}

	obj := types.GetRootAsObject(data, 0)

	info := &ObjectInfo{
		Version:     obj.Version(),
		Replication: obj.Replication(),
		Kind:        obj.Kind(),
	}
	copy(info.ID[:], obj.IdBytes())
	copy(info.Owner[:], obj.OwnerBytes())

	info.Content = make([]byte, len(obj.ContentBytes()))
	copy(info.Content, obj.ContentBytes())

	return info, nil
}

// submit routes a signed raw transaction through the daemon. A singleton-only
// transaction is submitted raw and wrapped by the validator; a transaction that
// touches replicated objects has its attestations collected and is submitted as
// an ATX.
func (c *Client) submit(rawTx []byte) error {
	if _, err := c.daemon.SubmitTransaction(context.Background(), rawTx); err != nil {
		return fmt.Errorf("submit transaction:\n%w", err)
	}

	return nil
}

// submitSigned has a transaction signed under fresh terms, submits it, and returns
// its hash.
func (c *Client) submitSigned(sign func(terms genesis.Terms) ([]byte, [32]byte)) ([32]byte, error) {
	terms, err := c.newTerms()
	if err != nil {
		return [32]byte{}, err
	}

	rawTx, hash := sign(terms)

	return hash, c.submit(rawTx)
}

// newTerms draws the terms of a transaction to sign now. The epoch its lifetime starts
// from is the node's word, not a proof. A node that announces one far ahead obtains a
// transaction the network refuses at first and accepts once that epoch comes near: a
// refusal for a last epoch too far ahead does not mean the transaction is dead.
func (c *Client) newTerms() (genesis.Terms, error) {
	epoch, err := c.currentEpoch()
	if err != nil {
		return genesis.Terms{}, fmt.Errorf("read the current epoch:\n%w", err)
	}

	return genesis.NewTerms(epoch), nil
}

// currentEpoch returns the epoch the node announces, asking it again only once the last
// answer is no longer fresh. The lock is never held while asking: callers that share a
// client would otherwise wait for a silent node one after the other.
func (c *Client) currentEpoch() (uint64, error) {
	c.epochMu.Lock()
	epoch, fresh := c.epoch, time.Since(c.epochAt) < epochFreshness
	c.epochMu.Unlock()

	if fresh {
		return epoch, nil
	}

	status, err := c.Status()
	if err != nil {
		return 0, err
	}

	c.epochMu.Lock()
	defer c.epochMu.Unlock()
	c.epoch, c.epochAt = status.Epoch, time.Now()

	return status.Epoch, nil
}

// RefreshCoin updates a coin's version and balance from the network.
// Creates the coin entry if it doesn't exist yet. It refuses an object that is not
// a coin, whatever its content looks like.
func (w *Wallet) RefreshCoin(c *Client, coinID [32]byte) error {
	obj, err := c.GetObject(coinID)
	if err != nil {
		return fmt.Errorf("refresh coin:\n%w", err)
	}

	if obj.Kind != types.ObjectKindCoin {
		return fmt.Errorf("object %x is not a coin: kind %s", coinID[:8], obj.Kind)
	}

	if len(obj.Content) != 8 {
		return fmt.Errorf("coin content is %d bytes, want a balance", len(obj.Content))
	}

	balance := binary.LittleEndian.Uint64(obj.Content)

	w.coins[coinID] = &CoinInfo{
		ID:      coinID,
		Version: obj.Version,
		Balance: balance,
	}

	return nil
}
