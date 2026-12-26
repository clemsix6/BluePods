package recent

import (
	"sync"
	"time"

	"BluePods/internal/consensus"
)

const (
	// defaultRounds is the number of rounds a node remembers at most.
	defaultRounds = 10_000

	// defaultBytes is the memory the rounds and transactions may take.
	defaultBytes = 64 << 20

	// maxAhead is how far above the last decided round a vertex is still recorded, so
	// that vertices far ahead never take the place of the recent rounds.
	maxAhead = 1_000
)

// Config holds the bounds of a window.
type Config struct {
	Rounds      int                        // Rounds is the number of rounds held at most
	Bytes       int                        // Bytes is the memory the rounds and transactions may take
	Submissions int                        // Submissions is the number of undecided transactions held at most
	Buffer      int                        // Buffer is the memory the encoded announcements may take
	Encode      func(*Announcement) []byte // Encode gives the message readers get; it may call Asking, never Flush nor Snapshot, and may be nil while nothing calls those two
}

// Defaults returns the bounds a node runs with. Encode is left to the caller.
func Defaults() Config {
	return Config{
		Rounds:      defaultRounds,
		Bytes:       defaultBytes,
		Submissions: defaultSubmissions,
		Buffer:      defaultBuffer,
	}
}

// Window holds the recent rounds and transactions in bounded memory.
//
// It is a leaf: under its lock it calls nothing outside this package. Every round between
// its start and the last decided one has an entry. Records handed to readers never change,
// so a page is copied as references under the lock and read outside it.
type Window struct {
	cfg Config           // cfg holds the bounds
	now func() time.Time // now is the clock of the machine, replaced by tests

	flushMu sync.Mutex // flushMu is held from taking an announcement to numbering it, and is taken before mu
	buffer  *buffer    // buffer holds the announcements, under its own lock

	mu      sync.RWMutex                // mu guards everything below
	ring    []*roundEntry               // ring holds the entry of round n at n modulo its length
	started bool                        // started is true once a round was decided
	start   uint64                      // start is the oldest round held
	top     uint64                      // top is the highest round that ever had an entry
	decided uint64                      // decided is the last decided round
	unfinal uint64                      // unfinal is the first round that is not final
	bytes   int                         // bytes is the memory counted for what is held
	visited uint64                      // visited counts the records read to drop rounds, which tests bound
	busy    []uint64                    // busy lists in order the rounds that decided transactions
	index   map[consensus.Hash]Position // index finds a transaction by its hash
	signers map[consensus.Hash]*signer  // signers holds the producers of the vertices held
	holders map[uint64]*epochHolders    // holders keeps the validator set of each epoch held
	pulse   pulse                       // pulse measures the pace of the network
	pending submissions                 // pending holds the transactions received here and not decided
	series  series                      // series numbers the producers
	draft   *draft                      // draft is the announcement in progress
}

// New returns an empty window.
func New(cfg Config) *Window {
	return &Window{
		cfg:     cfg,
		now:     time.Now,
		ring:    make([]*roundEntry, max(cfg.Rounds, 1)),
		index:   make(map[consensus.Hash]Position),
		signers: make(map[consensus.Hash]*signer),
		holders: make(map[uint64]*epochHolders),
		pulse:   newPulse(),
		pending: newSubmissions(cfg.Submissions),
		buffer:  newBuffer(cfg.Buffer),
		series:  newSeries(0),
		draft:   newDraft(),
	}
}

// Start returns the oldest round held, 0 while no round was decided.
func (w *Window) Start() uint64 {
	w.mu.RLock()
	defer w.mu.RUnlock()

	return w.start
}

// Stored records a vertex this node stored.
func (w *Window) Stored(v consensus.StoredVertex) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.pulse.highest = max(w.pulse.highest, v.Round)
	if !w.accepts(v.Round) {
		return
	}

	w.fit(v.Round)
	w.addVertex(v)
	w.trim(w.decided)
}

// accepts reports whether a vertex of round may be recorded. It never costs the last
// decided round its place.
func (w *Window) accepts(round uint64) bool {
	if !w.started || round < w.start {
		return false
	}

	if w.bytes >= w.cfg.Bytes && w.start >= w.decided {
		return false
	}

	return round <= w.decided || round-w.decided <= min(maxAhead, uint64(len(w.ring)-1))
}

// Decide files a decided round. Its records are prepared before the lock is taken, so a
// vertex being stored waits for as little as possible.
func (w *Window) Decide(r *consensus.DecidedRound) {
	txs, txBytes := prepare(r)
	set := newEpochHolders(r.Holders)
	executed := countExecuted(r.Txs)
	now := w.now()

	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.open(r.Round) {
		return
	}

	w.fileRound(r, set)
	w.fileTransactions(r.Round, txs, txBytes)
	w.settle(r)

	catchingUp := w.pulse.highest > r.Round+catchUpLag
	var finals []int32
	if r.Committed {
		finals = w.finalize(r.Round, r.At, catchingUp)
	}
	w.pulse.beat(r, executed, finals, catchingUp, now)

	w.dropBefore(min(r.State.OldestRound, r.Round))
	w.trim(r.Round + 1)
}

// countExecuted counts the transactions that were not refused.
func countExecuted(txs []consensus.DecidedTx) uint32 {
	var executed uint32
	for i := range txs {
		if txs[i].Outcome != consensus.OutcomeRefused {
			executed++
		}
	}

	return executed
}

// open moves the window to the next decided round and reports whether it is new. A window
// starts at the first round it is told, and starts again after a gap: how the rounds before
// became final is not known.
func (w *Window) open(round uint64) bool {
	if w.started && round <= w.decided {
		return false
	}

	if !w.started || round != w.decided+1 {
		w.dropBefore(round)
	}

	w.started, w.decided = true, round
	w.fit(round)

	return true
}

// fit makes a place in the ring for round.
func (w *Window) fit(round uint64) {
	if size := uint64(len(w.ring)); round >= size {
		w.dropBefore(round - size + 1)
	}
}

// trim drops the oldest rounds while the window is over its bytes, sparing keep and above.
func (w *Window) trim(keep uint64) {
	for w.bytes > w.cfg.Bytes && w.start < keep {
		w.dropOldest()
	}
}

// dropBefore drops every round below round, which becomes the start if it is above it.
func (w *Window) dropBefore(round uint64) {
	for w.start < round && w.start <= w.top {
		w.dropOldest()
	}

	w.start = max(w.start, round)
}

// dropOldest drops the oldest round and all that is filed under it.
func (w *Window) dropOldest() {
	round := w.start
	entry := w.at(round)
	w.start++

	if entry == nil {
		return
	}

	w.visited++
	w.dropVertices(entry)
	w.dropTransactions(entry)
	w.releaseHolders(entry)

	w.ring[round%uint64(len(w.ring))] = nil
	w.bytes -= entry.bytes
}

// at returns the entry of a round, nil when the window has none.
func (w *Window) at(round uint64) *roundEntry {
	if round < w.start || round > w.top {
		return nil
	}

	return w.ring[round%uint64(len(w.ring))]
}

// ensure returns the entry of a round, which it creates if needed. The round has its place
// in the ring.
func (w *Window) ensure(round uint64) *roundEntry {
	if entry := w.at(round); entry != nil {
		return entry
	}

	entry := &roundEntry{Round: Round{Number: round}}
	w.ring[round%uint64(len(w.ring))] = entry
	w.top = max(w.top, round)
	w.charge(entry, roundSize)

	return entry
}

// charge counts bytes under a round.
func (w *Window) charge(entry *roundEntry, bytes int) {
	entry.bytes += bytes
	w.bytes += bytes
}
