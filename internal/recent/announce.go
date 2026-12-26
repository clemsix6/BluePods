package recent

import (
	"cmp"
	"maps"
	"slices"
)

const (
	// maxDescribed is the number of transactions one announcement describes at most.
	maxDescribed = 20

	// maxVertices, maxRounds and maxOutcomes bound the announcement in progress. Past any of
	// them it is worth nothing, and every reader needs a snapshot.
	maxVertices = 4_096
	maxRounds   = 256
	maxOutcomes = 1_024

	// snapshotRounds and snapshotTxs are what a snapshot holds at most.
	snapshotRounds = 40
	snapshotTxs    = 20
)

// VertexEntry is a vertex in an announcement.
type VertexEntry struct {
	Producer uint16 // Producer is the number that stands for its producer in this series
	Txs      uint32 // Txs is the number of transactions it carries, copies included
	At       int64  // At is when this node stored it, in Unix milliseconds of its own clock, 0 when unknown
}

// RoundVertices holds the vertices of one round recorded since the last announcement.
type RoundVertices struct {
	Round   uint64        // Round is the round they belong to
	Signed  uint64        // Signed is the weight that signed the round, these vertices included
	Total   uint64        // Total is the weight of all the holders of its epoch, 0 when unknown
	Entries []VertexEntry // Entries are the vertices, in the order this node learned them
}

// Announcement holds what changed since the one before it. A reader applies its fields in
// the order they are declared: Producers names those whose numbers Vertices uses, and what a
// round is in Rounds replaces what Vertices says of its weight.
type Announcement struct {
	Number     uint64          // Number follows the one of the announcement before
	Producers  []NumberedKey   // Producers holds the numbers given since the last announcement
	Vertices   []RoundVertices // Vertices holds the vertices recorded, by round
	Rounds     []Round         // Rounds holds every round whose state, finality or counts changed, as it is now, without its vertices
	Txs        []*Tx           // Txs describes the first transactions decided
	TxsLeftOut uint32          // TxsLeftOut is the number of transactions decided and not described
	Outcomes   []*Tx           // Outcomes holds the transactions whose outcome was learned, or found impossible to learn, since they were announced
}

// Snapshot is what a reader starts from. The announcements after its number follow it
// without a gap, and repeat nothing it holds.
type Snapshot struct {
	Series    uint64        // Series is the series its numbers belong to
	Number    uint64        // Number is the last announcement it includes, 0 before the first
	Status    Status        // Status is the state after the last decided round
	Rounds    []Round       // Rounds are the latest rounds, latest first
	Txs       []*Tx         // Txs are the latest transactions, latest first
	Producers []NumberedKey // Producers holds every number given in the series
}

// draft is the announcement in progress, under the window lock. It keeps references only:
// what readers get is built once the lock is released.
type draft struct {
	overflow  bool                      // overflow is true once too much happened to be announced
	vertices  map[uint64]*RoundVertices // vertices holds the vertices recorded, by round
	entries   int                       // entries is the number of vertices recorded
	changed   map[uint64]struct{}       // changed holds the rounds that changed
	rounds    []Round                   // rounds holds those rounds as they are, once the draft is taken
	txs       []*Tx                     // txs holds the transactions described
	leftOut   uint32                    // leftOut counts the transactions not described
	outcomes  map[Position]*Tx          // outcomes holds the outcomes learned
	producers []NumberedKey             // producers holds the numbers given
}

// newDraft returns a draft nothing happened in.
func newDraft() *draft {
	return &draft{
		vertices: make(map[uint64]*RoundVertices),
		changed:  make(map[uint64]struct{}),
		outcomes: make(map[Position]*Tx),
	}
}

// spoil gives up on the draft and frees what it holds. It stays so until it is closed.
func (d *draft) spoil() {
	*d = draft{overflow: true}
}

// empty reports whether nothing happened.
func (d *draft) empty() bool {
	return !d.overflow && d.entries == 0 && len(d.changed) == 0 && len(d.txs) == 0 && len(d.outcomes) == 0
}

// addVertex announces a vertex just recorded in a round.
func (d *draft) addVertex(entry *roundEntry, v VertexEntry) {
	if d.overflow {
		return
	}

	if d.entries++; d.entries > maxVertices {
		d.spoil()
		return
	}

	group := d.vertices[entry.Number]
	if group == nil {
		group = &RoundVertices{Round: entry.Number}
		d.vertices[entry.Number] = group
	}

	group.Signed, group.Total = entry.Signed, entry.Total
	group.Entries = append(group.Entries, v)
}

// addRound announces that a round changed.
func (d *draft) addRound(number uint64) {
	if d.overflow {
		return
	}

	d.changed[number] = struct{}{}
	if len(d.changed) > maxRounds {
		d.spoil()
	}
}

// addTxs announces the transactions a round decided.
func (d *draft) addTxs(txs []*Tx) {
	if d.overflow {
		return
	}

	described := min(len(txs), maxDescribed-len(d.txs))
	d.txs = append(d.txs, txs[:described]...)
	d.leftOut += uint32(len(txs) - described)
}

// addOutcome announces what was learned of a transaction. One the draft describes is
// described as it is now instead.
func (d *draft) addOutcome(tx *Tx) {
	if d.overflow {
		return
	}

	for i := range d.txs {
		if d.txs[i].Position == tx.Position {
			d.txs[i] = tx
			return
		}
	}

	d.outcomes[tx.Position] = tx
	if len(d.outcomes) > maxOutcomes {
		d.spoil()
	}
}

// announcement builds what readers get from a draft that was taken.
func (d *draft) announcement(number uint64) *Announcement {
	a := &Announcement{
		Number: number, Rounds: d.rounds, Txs: d.txs, TxsLeftOut: d.leftOut, Producers: d.producers,
	}

	for _, round := range slices.Sorted(maps.Keys(d.vertices)) {
		a.Vertices = append(a.Vertices, *d.vertices[round])
	}

	a.Outcomes = slices.SortedFunc(maps.Values(d.outcomes), func(x, y *Tx) int {
		return x.Position.compare(y.Position)
	})
	slices.SortFunc(a.Rounds, func(x, y Round) int { return cmp.Compare(x.Number, y.Number) })

	return a
}
