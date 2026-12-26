package network

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand"
	"net"
	"sync"
	"time"

	"github.com/quic-go/quic-go"

	"BluePods/internal/events"
	"BluePods/internal/logger"
)

const (
	// defaultReconnectDelay is the default delay between reconnection attempts.
	defaultReconnectDelay = 5 * time.Second

	// maxReconnectDelay is the maximum delay between reconnection attempts.
	maxReconnectDelay = 60 * time.Second

	// alpnProtocol is the ALPN protocol identifier.
	alpnProtocol = "bluepods/1"

	// maxIncomingUniStreams is how many unidirectional streams a peer may have
	// open on one connection before QUIC stops granting it credit.
	//
	// It must be set, not inherited: quic-go's default is 100, sized for a
	// request/response protocol, and this mesh opens one stream PER GOSSIP
	// MESSAGE. Every vertex a node receives is relayed to its peers, so a catch-up
	// burst puts thousands of messages in flight in a second and the default is
	// exhausted in milliseconds. What that costs is not slower gossip: the sender
	// blocks in OpenUniStreamSync until credit returns, and vertices the receiver
	// needs to reach quorum at its round never arrive at all — the mesh stops
	// committing while every node looks healthy. The budget belongs to the traffic
	// shape, and this one is the number of messages that can be in flight to one
	// peer at once.
	maxIncomingUniStreams = 4096

	// maxIncomingBidiStreams is the concurrent request/response stream budget per
	// connection: snapshot, vertex-fetch and attestation round trips, which are
	// far fewer than gossip messages but share the same connection.
	maxIncomingBidiStreams = 256
)

// Config holds the configuration for a Node.
type Config struct {
	PrivateKey     ed25519.PrivateKey // PrivateKey is the node's ed25519 private key
	ListenAddr     string             // ListenAddr is the address to listen on (e.g., ":9000")
	ReconnectDelay time.Duration      // ReconnectDelay is the initial delay between reconnection attempts
	ClientsPerIP   int                // ClientsPerIP is how many clients without a certificate one IP may have connected, 0 for the default
}

// Node represents a network node that can accept and initiate connections.
type Node struct {
	privateKey ed25519.PrivateKey // privateKey is the node's ed25519 private key
	publicKey  ed25519.PublicKey  // publicKey is the node's ed25519 public key
	listenAddr string             // listenAddr is the address to listen on
	tlsConfig  *tls.Config        // tlsConfig is the TLS configuration
	quicConfig *quic.Config       // quicConfig is the QUIC configuration

	transport *quic.Transport // transport is the shared QUIC transport (single UDP socket)
	listener  *quic.Listener  // listener is the QUIC listener

	peers   map[string][]*Peer // peers maps public key hex to the live connections with that peer, oldest first
	peersMu sync.RWMutex       // peersMu protects peers map

	knownAddrs   map[string]*knownAddr // knownAddrs maps public key hex to where the peer is dialed when it is lost
	knownAddrsMu sync.Mutex            // knownAddrsMu protects knownAddrs map

	reconnectDelay time.Duration // reconnectDelay is the initial reconnection delay

	dedup *Dedup // dedup tracks seen messages to prevent duplicate processing

	blocklist *blocklist // blocklist drops mesh traffic to/from test-partitioned peers

	onConnect    func(*Peer)                         // onConnect is called when a peer connects
	onMessage    func(*Peer, []byte)                 // onMessage is called when a message is received
	onDisconnect func(*Peer)                         // onDisconnect is called when a peer disconnects
	onRequest    func(*Peer, []byte) ([]byte, error) // onRequest handles bidirectional request/response
	handlersMu   sync.RWMutex                        // handlersMu protects event handlers

	validatorTest   func(ed25519.PublicKey) bool // validatorTest tells a known validator from a guest
	validatorTestMu sync.RWMutex                 // validatorTestMu protects validatorTest

	clientGate *clientGate // clientGate enforces the limits of the clients without a certificate
	guestGate  *clientGate // guestGate enforces the limits of the guests
	maxGuests  int         // maxGuests caps the guests connected at once
	admitMu    sync.Mutex  // admitMu lets one peer in at a time, so that each is counted

	messageTimeout  time.Duration // messageTimeout bounds how long a message may take to arrive
	responseTimeout time.Duration // responseTimeout bounds how long a peer may take to read a response

	ctx    context.Context    // ctx is the node's context
	cancel context.CancelFunc // cancel cancels the node's context
	wg     sync.WaitGroup     // wg waits for goroutines to finish
}

// NewNode creates a new network node.
func NewNode(cfg Config) (*Node, error) {
	if cfg.PrivateKey == nil {
		return nil, fmt.Errorf("private key is required")
	}

	if cfg.ListenAddr == "" {
		return nil, fmt.Errorf("listen address is required")
	}

	reconnectDelay := cfg.ReconnectDelay
	if reconnectDelay == 0 {
		reconnectDelay = defaultReconnectDelay
	}

	cert, err := generateCertificate(cfg.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("generate certificate: %w", err)
	}

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
		// RequestClientCert (not RequireAnyClientCert) lets certless clients
		// connect: mesh validators still present a cert and are classified as
		// peers, while clients connect anonymously into the ephemeral tier.
		ClientAuth:         tls.RequestClientCert,
		InsecureSkipVerify: true, // We verify the public key manually
		NextProtos:         []string{alpnProtocol},
	}

	// One quic.Config serves both tiers on this listener: mesh validators, sized
	// for gossip fan-out (maxIncomingUniStreams unidirectional streams) and
	// request/response traffic (maxIncomingBidiStreams bidirectional streams);
	// and ephemeral clients, who share that same per-connection stream budget.
	// The client tier is bounded by other means instead of a tier-specific quic
	// config: clientGate's per-IP connection and stream admission limits, plus
	// the clientIdleTimeout read deadline set on every client stream.
	quicConfig := &quic.Config{
		MaxIdleTimeout:        30 * time.Second,
		KeepAlivePeriod:       10 * time.Second,
		MaxIncomingUniStreams: maxIncomingUniStreams,
		MaxIncomingStreams:    maxIncomingBidiStreams,
	}

	// Create shared UDP socket and QUIC transport.
	// Using a single transport for both listening and dialing ensures all
	// connections share the same UDP socket, which is the recommended quic-go pattern.
	udpAddr, err := net.ResolveUDPAddr("udp", cfg.ListenAddr)
	if err != nil {
		return nil, fmt.Errorf("resolve listen address: %w", err)
	}

	udpConn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return nil, fmt.Errorf("bind UDP socket: %w", err)
	}

	transport := &quic.Transport{
		Conn: udpConn,
		// VerifySourceAddress forces every unvalidated source through a QUIC
		// Retry round-trip before any connection work, proving it owns a
		// routable address and eliminating spoofed-source amplification.
		VerifySourceAddress: func(net.Addr) bool { return true },
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &Node{
		privateKey:      cfg.PrivateKey,
		publicKey:       cfg.PrivateKey.Public().(ed25519.PublicKey),
		listenAddr:      cfg.ListenAddr,
		tlsConfig:       tlsConfig,
		quicConfig:      quicConfig,
		transport:       transport,
		peers:           make(map[string][]*Peer),
		knownAddrs:      make(map[string]*knownAddr),
		reconnectDelay:  reconnectDelay,
		dedup:           NewDedup(),
		blocklist:       newBlocklist(),
		clientGate:      newClientGate(clientLimits(cmp.Or(cfg.ClientsPerIP, defaultClientsPerIP))),
		guestGate:       newClientGate(guestLimits),
		maxGuests:       maxGuests,
		messageTimeout:  defaultMessageTimeout,
		responseTimeout: defaultResponseTimeout,
		ctx:             ctx,
		cancel:          cancel,
	}, nil
}

// PublicKey returns the node's public key.
func (n *Node) PublicKey() ed25519.PublicKey {
	return n.publicKey
}

// Addr returns the node's network address.
func (n *Node) Addr() string {
	if n.transport == nil {
		return ""
	}

	return n.transport.Conn.LocalAddr().String()
}

// ConnectedPeers returns the number of currently connected mesh peers.
func (n *Node) ConnectedPeers() int {
	n.peersMu.RLock()
	defer n.peersMu.RUnlock()

	return len(n.peers)
}

// Start starts the node and begins accepting connections.
func (n *Node) Start() error {
	listener, err := n.transport.Listen(n.tlsConfig, n.quicConfig)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	n.listener = listener

	n.wg.Add(1)
	go n.acceptLoop()

	return nil
}

// Connect connects to a remote node at the given address.
func (n *Node) Connect(addr string) (*Peer, error) {
	remoteAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("resolve address: %w", err)
	}

	conn, err := n.transport.Dial(n.ctx, remoteAddr, n.tlsConfig, n.quicConfig)
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}

	pubKey, err := extractPublicKey(conn.ConnectionState().TLS)
	if err != nil {
		conn.CloseWithError(1, "setup failed")
		return nil, fmt.Errorf("extract public key: %w", err)
	}

	peer, err := n.admitPeer(conn, pubKey, addr, true)
	if err != nil {
		conn.CloseWithError(refusedCode, err.Error())
		return nil, err
	}

	return peer, nil
}

// Broadcast sends a message to every connected validator, and to as many guests as Gossip
// does, without waiting for any of them.
func (n *Node) Broadcast(data []byte) {
	n.Gossip(data, math.MaxInt)
}

// fanOut starts sending data to every peer and returns without waiting for any of them.
// The caller must not change data afterwards.
//
// Waiting would let any peer set the pace of this node. A peer decides alone how many
// streams it accepts, and one that accepts none makes a send last until its timeout. The
// callers are the loop that produces vertices, the relay of what other peers send, and
// the requests of clients: all of them would run at the speed of the worst peer.
func (n *Node) fanOut(peers []*Peer, data []byte) {
	for _, p := range peers {
		p.sendLater(data)
	}
}

// Gossip starts sending data to fanout validators and to a few guests, drawn at random among
// those connected, and returns without waiting. Drawn together, guests would take the place
// of validators, and enough of them would cut this node off from the network. The error is
// always nil: a peer that cannot be reached is not one for the caller.
func (n *Node) Gossip(data []byte, fanout int) error {
	validators, guests := n.rankedPeers()

	n.fanOut(selectRandomPeers(validators, fanout), data)
	n.fanOut(selectRandomPeers(guests, min(fanout, maxGuestsPerMessage)), data)

	return nil
}

// selectRandomPeers returns up to n random peers from the slice.
// If n >= len(peers), returns all peers.
func selectRandomPeers(peers []*Peer, n int) []*Peer {
	if n >= len(peers) {
		return peers
	}

	indices := rand.Perm(len(peers))[:n]
	selected := make([]*Peer, n)

	for i, idx := range indices {
		selected[i] = peers[idx]
	}

	return selected
}

// Peers returns all connected peers, the validators first.
func (n *Node) Peers() []*Peer {
	validators, guests := n.rankedPeers()

	return append(validators, guests...)
}

// GetPeer returns the peer for the given public key, or nil if not connected.
func (n *Node) GetPeer(pubkey ed25519.PublicKey) *Peer {
	keyHex := hex.EncodeToString(pubkey)

	n.peersMu.RLock()
	defer n.peersMu.RUnlock()

	return currentLink(n.peers[keyHex])
}

// OnConnect sets the handler called when a peer connects.
func (n *Node) OnConnect(fn func(*Peer)) {
	n.handlersMu.Lock()
	n.onConnect = fn
	n.handlersMu.Unlock()
}

// OnMessage sets the handler called when a message is received.
func (n *Node) OnMessage(fn func(*Peer, []byte)) {
	n.handlersMu.Lock()
	n.onMessage = fn
	n.handlersMu.Unlock()
}

// OnDisconnect sets the handler called when a peer disconnects.
func (n *Node) OnDisconnect(fn func(*Peer)) {
	n.handlersMu.Lock()
	n.onDisconnect = fn
	n.handlersMu.Unlock()
}

// OnRequest sets the handler for incoming bidirectional requests.
// The handler receives request data and returns response data.
func (n *Node) OnRequest(fn func(*Peer, []byte) ([]byte, error)) {
	n.handlersMu.Lock()
	n.onRequest = fn
	n.handlersMu.Unlock()
}

// Close stops the node and closes all connections.
func (n *Node) Close() error {
	n.cancel()

	if n.listener != nil {
		n.listener.Close()
	}

	n.peersMu.Lock()
	for _, links := range n.peers {
		for _, p := range links {
			p.Close()
		}
	}
	n.peers = make(map[string][]*Peer)
	n.peersMu.Unlock()

	if n.transport != nil {
		n.transport.Close()
	}

	n.dedup.Close()
	n.wg.Wait()

	return nil
}

// acceptLoop accepts incoming connections.
func (n *Node) acceptLoop() {
	defer n.wg.Done()

	for {
		conn, err := n.listener.Accept(n.ctx)
		if err != nil {
			return // Listener closed
		}

		go n.handleIncoming(conn)
	}
}

// handleIncoming handles an incoming connection. One that presents a certificate joins
// the mesh, as a validator or as a guest. Any other is an anonymous client, which never
// touches the peers, their addresses, or reconnection.
func (n *Node) handleIncoming(conn *quic.Conn) {
	pubKey, err := extractPublicKey(conn.ConnectionState().TLS)
	if err != nil {
		n.handleClientConn(conn)
		return
	}

	peer, err := n.admitPeer(conn, pubKey, conn.RemoteAddr().String(), false)
	if err != nil {
		conn.CloseWithError(refusedCode, err.Error())
		return
	}

	n.callOnConnect(peer)
}

// setupPeer creates a Peer from a QUIC connection. dialed says whether this node opened
// it.
func (n *Node) setupPeer(conn *quic.Conn, pubKey ed25519.PublicKey, addr string, dialed bool) *Peer {
	keyHex := hex.EncodeToString(pubKey)

	peer := &Peer{
		publicKey: pubKey,
		address:   addr,
		conn:      conn,
		dialed:    dialed,
		node:      n,
		sendSlot:  make(chan struct{}, 1),
		since:     time.Now(),
	}

	if found, peerCount := n.addLink(keyHex, peer); found {
		logger.Info("peer added", "pubkey", keyHex[:16], "total", peerCount)
		events.PeerConnected(keyHex)
	}

	if dialed || n.isValidator(pubKey) {
		n.rememberAddr(keyHex, addr)
	}

	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		peer.receiveLoop()
	}()

	return peer
}

// handlePeerDisconnect handles the end of a connection with a peer. The peer itself is
// gone, and to be found again, only when no other connection links it to this node.
func (n *Node) handlePeerDisconnect(p *Peer) {
	keyHex := hex.EncodeToString(p.publicKey)

	if !n.removeReplacedLink(keyHex, p) {
		n.forgetLink(keyHex, p)
	}
}

// forgetLink removes a connection from those with its peer. When it was the last one, the
// peer is gone: this is told, and the peer looked for if it has to be.
func (n *Node) forgetLink(keyHex string, p *Peer) {
	gone, peerCount := n.removeLink(keyHex, p)
	if !gone {
		return
	}

	logger.Info("peer disconnected", "pubkey", keyHex[:16], "remaining", peerCount)
	events.PeerDisconnected(keyHex)

	n.callOnDisconnect(p)

	if !n.beginSearch(p) {
		return
	}

	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		n.reconnectPeer(p.publicKey)
	}()
}

// callOnConnect calls the onConnect handler if set.
func (n *Node) callOnConnect(p *Peer) {
	n.handlersMu.RLock()
	fn := n.onConnect
	n.handlersMu.RUnlock()

	if fn != nil {
		fn(p)
	}
}

// callOnMessage calls the onMessage handler if set.
func (n *Node) callOnMessage(p *Peer, data []byte) {
	n.handlersMu.RLock()
	fn := n.onMessage
	n.handlersMu.RUnlock()

	if fn != nil {
		fn(p, data)
	}
}

// callOnDisconnect calls the onDisconnect handler if set.
func (n *Node) callOnDisconnect(p *Peer) {
	n.handlersMu.RLock()
	fn := n.onDisconnect
	n.handlersMu.RUnlock()

	if fn != nil {
		fn(p)
	}
}

// callOnRequest calls the onRequest handler if set.
func (n *Node) callOnRequest(p *Peer, data []byte) ([]byte, error) {
	n.handlersMu.RLock()
	fn := n.onRequest
	n.handlersMu.RUnlock()

	if fn == nil {
		return nil, fmt.Errorf("no request handler registered")
	}

	return fn(p, data)
}
