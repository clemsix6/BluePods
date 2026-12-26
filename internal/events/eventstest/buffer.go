package eventstest

import (
	"bytes"
	"sync"
)

// Buffer collects the log lines a test captures. Unlike a bytes.Buffer, it may be
// read while the code under test still logs from its own goroutines.
type Buffer struct {
	mu  sync.Mutex   // mu protects buf
	buf bytes.Buffer // buf holds the lines written so far
}

// Write appends one log line.
func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

// String returns everything written so far.
func (b *Buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// Reset forgets everything written so far.
func (b *Buffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.buf.Reset()
}
