package network

import "io"

// maxValidatorPendingBytes caps the memory the messages of one connection with a validator
// may hold. It takes several messages of the largest size.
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

// readGossip reads one gossip message within the budget of the peer. The caller calls
// release when it is done with the message.
func (p *Peer) readGossip(r io.Reader) (data []byte, release func(), err error) {
	length, err := readLength(r)
	if err != nil {
		return nil, nil, err
	}

	return p.readBody(r, length)
}

// readRequest reads one request within the budget of the peer. The caller calls release
// when the request is served. Requests are counted for a guest only: a validator relays
// those of its clients.
func (p *Peer) readRequest(r io.Reader) (data []byte, release func(), err error) {
	length, err := readLength(r)
	if err != nil {
		return nil, nil, err
	}

	if p.node.isValidator(p.publicKey) {
		return p.readBody(r, length)
	}

	gate, ip := p.node.guestGate, clientIP(p.conn.RemoteAddr())
	if err := gate.admitStream(ip, length); err != nil {
		return nil, nil, err
	}

	data, releaseBytes, err := gate.read(r, ip, length)
	if err != nil {
		gate.releaseStream(ip)
		return nil, nil, err
	}

	return data, func() { releaseBytes(); gate.releaseStream(ip) }, nil
}

// readBody reads the length bytes a message announced. They count against the connection
// for a validator, against the IP for a guest, who would multiply its connections.
func (p *Peer) readBody(r io.Reader, length int) (data []byte, release func(), err error) {
	if p.node.isValidator(p.publicKey) {
		return readCounted(r, length, p.reserveBytes, p.releaseBytes)
	}

	return p.node.guestGate.read(r, clientIP(p.conn.RemoteAddr()), length)
}

// reserveBytes counts size more bytes held by the messages of this connection. It returns
// a ResourceLimitError when they exceed its budget.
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
