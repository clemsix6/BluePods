package network

import (
	"encoding/binary"
	"fmt"
	"io"
)

const (
	// maxMessageSize is the maximum allowed message size (16 MB).
	maxMessageSize = 16 << 20

	// lengthPrefixSize is the size of the length prefix in bytes.
	lengthPrefixSize = 4

	// firstReadSize is the memory reserved for a message before any of its body has
	// arrived. It holds an ordinary vertex or request, which is then read in one pass.
	firstReadSize = 16 << 10
)

// writeMessage writes a length-prefixed message to the writer.
// Format: [4 bytes big-endian length] [payload]
func writeMessage(w io.Writer, data []byte) error {
	if len(data) > maxMessageSize {
		return fmt.Errorf("message too large: %d > %d", len(data), maxMessageSize)
	}

	// Write length prefix
	var lengthBuf [lengthPrefixSize]byte
	binary.BigEndian.PutUint32(lengthBuf[:], uint32(len(data)))

	if _, err := w.Write(lengthBuf[:]); err != nil {
		return fmt.Errorf("write length: %w", err)
	}

	// Write payload
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write payload: %w", err)
	}

	return nil
}

// readMessage reads a length-prefixed message from the reader.
func readMessage(r io.Reader) ([]byte, error) {
	length, err := readLength(r)
	if err != nil {
		return nil, err
	}

	return readPayload(r, length, unmetered)
}

// readLength reads the length a message announces, refusing one above the
// message-size limit.
func readLength(r io.Reader) (int, error) {
	var prefix [lengthPrefixSize]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		return 0, fmt.Errorf("read length:\n%w", err)
	}

	length := binary.BigEndian.Uint32(prefix[:])
	if length > maxMessageSize {
		return 0, fmt.Errorf("message too large: %d > %d", length, maxMessageSize)
	}

	return int(length), nil
}

// readPayload reads the length bytes a message announced. The announcement alone
// reserves almost nothing: the buffer at most doubles what has already arrived, so
// a sender holds this node's memory only by sending as much itself. reserve is told
// each time how many more bytes the buffer is about to occupy, and may refuse them.
//
// The result has no spare capacity. Go bounds a slice expression by capacity, not
// by length, so a decoder following a bad offset could otherwise read the bytes
// left behind the message instead of failing.
func readPayload(r io.Reader, length int, reserve func(size int) error) ([]byte, error) {
	data := []byte{}

	for len(data) < length {
		received := len(data)
		room := min(max(received, firstReadSize), length-received)

		if err := reserve(room); err != nil {
			return nil, err
		}

		data = append(data, make([]byte, room)...)
		if _, err := io.ReadFull(r, data[received:]); err != nil {
			return nil, fmt.Errorf("read payload:\n%w", err)
		}
	}

	return data[:length:length], nil
}

// unmetered accepts every byte: the answer to a request of this node is one it waits for.
func unmetered(int) error { return nil }
