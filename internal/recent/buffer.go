package recent

import (
	"slices"
	"sync"
	"unsafe"
)

const (
	// defaultBuffer is the memory the encoded announcements may take.
	defaultBuffer = 8 << 20

	// messageSize is the memory of a message without its content.
	messageSize = int(unsafe.Sizeof([]byte(nil)))
)

// buffer holds the last encoded announcements, shared by all readers. Numbers follow one
// another, so a reader is only a position in it.
type buffer struct {
	limit int // limit is the memory the messages may take

	mu       sync.Mutex    // mu guards everything below
	messages [][]byte      // messages holds the announcements in order, the last one numbered last
	last     uint64        // last is the latest number given, 0 before the first
	bytes    int           // bytes is the memory the messages take
	changed  chan struct{} // changed is closed when a number is given
}

// newBuffer returns an empty buffer of at most limit bytes.
func newBuffer(limit int) *buffer {
	return &buffer{limit: limit, changed: make(chan struct{})}
}

// add gives the next number to a message. The oldest messages leave past the limit, the
// latest never does.
func (b *buffer) add(message []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.messages = append(b.messages, message)
	b.bytes += messageSize + cap(message)

	for b.bytes > b.limit && len(b.messages) > 1 {
		b.bytes -= messageSize + cap(b.messages[0])
		b.messages[0] = nil
		b.messages = b.messages[1:]
	}

	b.advance()
}

// skip gives the next number to nothing and empties the buffer, so that every reader needs
// a snapshot.
func (b *buffer) skip() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.messages, b.bytes = nil, 0
	b.advance()
}

// advance gives a number and wakes up those who wait for it.
func (b *buffer) advance() {
	b.last++
	close(b.changed)
	b.changed = make(chan struct{})
}

// latest returns the latest number given.
func (b *buffer) latest() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.last
}

// after returns the messages that follow a number and the latest number given. It refuses a
// number never given, and one whose following message has left.
func (b *buffer) after(number uint64) (messages [][]byte, last uint64, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	held := uint64(len(b.messages))
	if number > b.last || b.last-number > held {
		return nil, b.last, false
	}

	return slices.Clone(b.messages[held-(b.last-number):]), b.last, true
}

// wait returns a channel closed when the next number is given.
func (b *buffer) wait() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.changed
}
