package recent

import (
	"testing"
)

// filled returns a buffer of limit bytes that was given count messages of ten bytes, each
// starting with its number.
func filled(limit, count int) *buffer {
	b := newBuffer(limit)
	for n := range count {
		message := make([]byte, 10)
		message[0] = byte(n + 1)
		b.add(message)
	}

	return b
}

// TestBuffer_FromItsFirstItsLastAndJustBefore checks where a reader may resume.
func TestBuffer_FromItsFirstItsLastAndJustBefore(t *testing.T) {
	b := filled(5*(messageSize+10), 20)

	for _, c := range []struct {
		from uint64 // from is the last number the reader handled
		want int    // want is the number of messages it gets, -1 when refused
	}{{20, 0}, {19, 1}, {16, 4}, {15, 5}, {14, -1}, {0, -1}} {
		messages, last, ok := b.after(c.from)
		equal(t, "last", last, 20)
		equal(t, "accepted", ok, c.want >= 0)
		if !ok {
			continue
		}

		equal(t, "messages", len(messages), c.want)
		for i, message := range messages {
			equal(t, "message", uint64(message[0]), c.from+uint64(i)+1)
		}
	}
}

// TestBuffer_ANumberNeverGivenIsRefused checks numbers from another life of the node.
func TestBuffer_ANumberNeverGivenIsRefused(t *testing.T) {
	b := newBuffer(1_000)

	_, _, ok := b.after(0)
	equal(t, "0 before the first", ok, true)
	_, _, ok = b.after(1)
	equal(t, "1 before the first", ok, false)

	b.skip()
	_, _, ok = b.after(0)
	equal(t, "0 after a number without a message", ok, false)
	_, _, ok = b.after(1)
	equal(t, "that number", ok, true)
	_, _, ok = b.after(2)
	equal(t, "the one after", ok, false)
}

// TestBuffer_StaysWithinItsBytes checks the bound, and the one exception to it.
func TestBuffer_StaysWithinItsBytes(t *testing.T) {
	limit := 5*(messageSize+10) + 3
	b := filled(limit, 1_000)
	equal(t, "messages", len(b.messages), 5)
	equal(t, "bytes", b.bytes, 5*(messageSize+10))

	b.add(make([]byte, 10*limit))
	equal(t, "messages beside one too big", len(b.messages), 1)

	messages, _, ok := b.after(1_000)
	equal(t, "accepted", ok, true)
	equal(t, "messages", len(messages), 1)

	b.add(make([]byte, 10))
	equal(t, "messages after it", len(b.messages), 1)
	equal(t, "bytes after it", b.bytes, messageSize+10)
}

// TestBuffer_WakesThoseWhoWait checks that a number given closes the channel.
func TestBuffer_WakesThoseWhoWait(t *testing.T) {
	b := newBuffer(1_000)

	for _, give := range []func(){func() { b.add(nil) }, b.skip} {
		changed := b.wait()
		select {
		case <-changed:
			t.Fatal("closed before anything happened")
		default:
		}

		give()
		<-changed
	}
}
