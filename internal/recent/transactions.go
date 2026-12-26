package recent

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unsafe"

	"BluePods/internal/consensus"
)

const (
	// txSize is the memory of a transaction without what its slices and strings hold.
	txSize = int(unsafe.Sizeof(Tx{}))

	// indexSize is the memory of the entries that lead to a transaction, by hash and by round.
	indexSize = 80
)

// Position locates a transaction: the round that decided it, and its rank in that round.
type Position struct {
	Round uint64 // Round is the round that decided the transaction
	Index uint32 // Index is its rank among those the round decided
}

// Latest is above every position: a list that starts there starts at the latest transaction.
var Latest = Position{Round: math.MaxUint64}

// compare orders positions from the oldest to the latest.
func (p Position) compare(other Position) int {
	return cmp.Or(cmp.Compare(p.Round, other.Round), cmp.Compare(p.Index, other.Index))
}

// Doubt says why the outcome of a transaction is not known.
type Doubt uint8

const (
	DoubtNone      Doubt = iota // DoubtNone means the outcome is known, or nobody was asked
	DoubtAsking                 // DoubtAsking means the holders are being asked
	DoubtTooFew                 // DoubtTooFew means too few holders answered
	DoubtDisagree               // DoubtDisagree means the holders gave different outcomes
	DoubtForgotten              // DoubtForgotten means the outcome is no longer remembered
)

// Tx is a decided transaction. It never changes once filed: a change files another record in its place.
type Tx struct {
	consensus.DecidedTx                  // DecidedTx is what the commit loop said of it
	Position            Position         // Position is where it was decided
	Learned             []consensus.Hash // Learned are the holders that gave the outcome, empty when this node knows it by itself
	Doubt               Doubt            // Doubt says why the outcome is not known
	askedAt             int64            // askedAt is when the holders were last asked, in Unix milliseconds, 0 when never
}

// size returns the memory counted for a transaction.
func (t *Tx) size() int {
	return txSize + indexSize + len(t.Function) + len(t.Operations) + len(t.Args) +
		len(t.Learned)*len(consensus.Hash{})
}

// Transactions returns at most limit transactions decided below before, latest first.
func (w *Window) Transactions(before Position, limit int) []*Tx {
	w.mu.RLock()
	defer w.mu.RUnlock()

	return w.latestTransactions(before, limit)
}

// latestTransactions is Transactions under the lock. It goes from one round that decided
// transactions to the previous one, so that quiet rounds cost nothing.
func (w *Window) latestTransactions(before Position, limit int) []*Tx {
	var page []*Tx

	i, found := slices.BinarySearch(w.busy, before.Round)
	if !found {
		i--
	}

	for ; i >= 0 && len(page) < limit; i-- {
		txs := w.at(w.busy[i]).decided
		if w.busy[i] == before.Round {
			txs = txs[:min(uint64(len(txs)), uint64(before.Index))]
		}

		for j := len(txs) - 1; j >= 0 && len(page) < limit; j-- {
			page = append(page, txs[j])
		}
	}

	return page
}

// RoundTransactions returns at most limit transactions whose vertex is in a round, decided
// below before, latest first.
func (w *Window) RoundTransactions(number uint64, before Position, limit int) []*Tx {
	w.mu.RLock()
	defer w.mu.RUnlock()

	entry := w.at(number)
	if entry == nil {
		return nil
	}

	var page []*Tx

	end, _ := slices.BinarySearchFunc(entry.carried, before, Position.compare)
	for i := end - 1; i >= 0 && len(page) < limit; i-- {
		page = append(page, w.record(entry.carried[i]))
	}

	return page
}

// Transaction returns a decided transaction by its hash.
func (w *Window) Transaction(hash consensus.Hash) (*Tx, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	position, ok := w.index[hash]
	if !ok {
		return nil, false
	}

	return w.record(position), true
}

// record returns the transaction at a position held.
func (w *Window) record(p Position) *Tx {
	return w.at(p.Round).decided[p.Index]
}

// prepare builds the records of a decided round, and returns the memory they count for.
func prepare(r *consensus.DecidedRound) ([]*Tx, int) {
	txs := make([]*Tx, len(r.Txs))
	bytes := 0

	for i := range r.Txs {
		txs[i] = newTx(r.Txs[i], Position{Round: r.Round, Index: uint32(i)})
		bytes += txs[i].size()
	}

	return txs, bytes
}

// newTx returns the record of a decided transaction. It copies what the transaction points
// to: an extract of a message must not hold the whole message in memory. An outcome only
// holders know, with no holder to ask, is said to have too few answers from the start.
func newTx(decided consensus.DecidedTx, position Position) *Tx {
	decided.Function = strings.Clone(decided.Function)
	decided.Operations = slices.Clip(slices.Clone(decided.Operations))
	decided.Args = slices.Clip(slices.Clone(decided.Args))

	tx := &Tx{DecidedTx: decided, Position: position}
	if tx.awaitsHolders() && tx.AskReplication == 0 {
		tx.Doubt = DoubtTooFew
	}

	return tx
}

// fileTransactions files the transactions a round decided.
func (w *Window) fileTransactions(round uint64, txs []*Tx, bytes int) {
	if len(txs) == 0 {
		return
	}

	entry := w.at(round)
	entry.decided = txs
	w.busy = append(w.busy, round)
	w.charge(entry, bytes)
	w.draft.addTxs(txs)

	for _, tx := range txs {
		if _, known := w.index[tx.Hash]; !known {
			w.index[tx.Hash] = tx.Position
		}

		w.carry(tx)
	}
}

// carry counts a transaction in the round of its vertex, when the window holds that round.
func (w *Window) carry(tx *Tx) {
	if tx.VertexRound > tx.Position.Round {
		return
	}

	entry := w.at(tx.VertexRound)
	if entry == nil {
		return
	}

	entry.carried = append(entry.carried, tx.Position)
	w.draft.addRound(entry.Number)
	if tx.Outcome == consensus.OutcomeRefused {
		entry.Refused++
	} else {
		entry.Executed++
	}
}

// dropTransactions forgets the transactions a dropped round decided. Their vertices are in
// that round or below, so no round held still locates them.
func (w *Window) dropTransactions(entry *roundEntry) {
	if len(entry.decided) == 0 {
		return
	}

	for _, tx := range entry.decided {
		w.visited++
		if w.index[tx.Hash] == tx.Position {
			delete(w.index, tx.Hash)
		}
	}

	w.busy = w.busy[1:]
}
