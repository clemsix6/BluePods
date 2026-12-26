package network

import (
	"errors"
	"fmt"
	"io"

	"github.com/quic-go/quic-go"
)

// maxValidatorPendingBytes caps what the messages in flight of one connection with a
// validator may weigh. It takes several messages of the largest size.
const maxValidatorPendingBytes = 4 * maxMessageSize

// readCounted reads the length bytes a message announced, counting them with reserve as
// they arrive. They stay counted until the caller, done with them, calls release.
func readCounted(r io.Reader, length int, reserve func(int) error, giveBack func(int)) (data []byte, release func(), err error) {
	held := 0
	release = func() { giveBack(held) }

	data, err = readPayload(r, length, func(size int) error {
		if err := reserve(size); err != nil {
			return err
		}

		held += size

		return nil
	})
	if err != nil {
		release()
		return nil, nil, err
	}

	return data, release, nil
}

// admitArrival counts one more stream of this peer as arriving, until the caller calls
// arrived. Only a guest is counted, and refused when its IP has too many.
func (p *Peer) admitArrival() (arrived func(), err error) {
	if p.node.isValidator(p.publicKey) {
		return func() {}, nil
	}

	gate, ip := p.node.guestGate, clientIP(p.conn.RemoteAddr())
	if err := gate.admitArrival(ip); err != nil {
		return nil, err
	}

	return func() { gate.endArrival(ip) }, nil
}

// endGossip frees what the stream of a gossip message holds once the message is read, or
// refused. arrived is called when it is done.
//
// Abandoning the stream is enough for a validator. But it stays open until its sender ends
// it, and nothing would count those a guest leaves open: a guest is waited for, and turned
// away when the end does not come. The message itself does not wait.
func (p *Peer) endGossip(stream *quic.ReceiveStream, arrived func()) {
	if p.node.isValidator(p.publicKey) {
		stream.CancelRead(streamAbortCode)
		arrived()
		return
	}

	go func() {
		defer arrived()

		if err := awaitEnd(stream); err != nil {
			p.turnAway(fmt.Errorf("gossip stream not ended:\n%w", err))
		}
	}()
}

// awaitEnd reads a stream to its end, or until its sender resets it, as an honest one that
// gives up does. The error says that neither came in time.
func awaitEnd(stream io.Reader) error {
	_, err := io.Copy(io.Discard, stream)

	var reset *quic.StreamError
	if errors.As(err, &reset) {
		return nil
	}

	return err
}

// readGossip reads one gossip message within the budget of the peer: its connection for a
// validator, its IP for a guest, who would multiply its connections. The caller calls
// release when it is done with the message.
func (p *Peer) readGossip(r io.Reader) (data []byte, release func(), err error) {
	length, err := readLength(r)
	if err != nil {
		return nil, nil, err
	}

	if p.node.isValidator(p.publicKey) {
		return readCounted(r, length, p.reserveBytes, p.releaseBytes)
	}

	return p.node.guestGate.read(r, clientIP(p.conn.RemoteAddr()), length)
}

// readRequest reads one request within the budget of the peer. The caller calls release
// when the request is served. The number of requests is limited for a guest only: a
// validator relays those of its clients.
func (p *Peer) readRequest(r io.Reader) (data []byte, release func(), err error) {
	if p.node.isValidator(p.publicKey) {
		return p.readGossip(r)
	}

	return p.node.guestGate.readRequest(r, clientIP(p.conn.RemoteAddr()))
}

// reserveBytes counts size more bytes that arrived on this connection. It returns a
// ResourceLimitError when they exceed its budget.
func (p *Peer) reserveBytes(size int) error {
	if p.held.Add(int64(size)) > maxValidatorPendingBytes {
		p.releaseBytes(size)
		return &ResourceLimitError{Resource: "pending-bytes-per-validator"}
	}

	return nil
}

// releaseBytes gives back size bytes reserved by reserveBytes.
func (p *Peer) releaseBytes(size int) {
	p.held.Add(-int64(size))
}
