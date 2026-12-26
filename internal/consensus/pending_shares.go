package consensus

import (
	"cmp"
	"encoding/hex"
	"slices"

	"BluePods/internal/logger"
)

const (
	// maxPendingShareEntries bounds how many vertices one share of the pending
	// buffer holds.
	maxPendingShareEntries = 1024

	// maxPendingShareBytes bounds the serialized size of one share of the pending
	// buffer. It must be no smaller than the largest message the network layer
	// carries, or a legitimate vertex could be too large to ever wait for a parent.
	maxPendingShareBytes = 16 << 20

	// pendingSlack is the part of the buffer that may arrive before shares are applied
	// again, as a divisor of what the last pass kept. A pass reads the whole buffer, so
	// spreading it over a fixed fraction of the buffer makes its cost per arrival
	// independent of the buffer's size.
	pendingSlack = 4

	// namesPerTick spreads the cost of asking for missing parents over the stalled ticks. A
	// request goes through every name, and a tick goes by without one for each time it met
	// this many. A few validators can fill their shares with invented parents, and a request
	// at every tick would then hold the locks of the commit loop and of every arrival nearly
	// all the time.
	namesPerTick = 1 << 14

	// linksPerName is how many links cost as much to go through as one name. In an honest
	// network the waiting vertices of a round all name the same parents, so links are many
	// and names few, and a late node must not wait for links as an attack waits for names.
	linksPerName = 8
)

const (
	// strangersSlot is the common allotment: vertices of unknown producers that nobody
	// known names.
	strangersSlot = iota

	// commitSlot is the share of the commit loop, which names what the stored history
	// lacks. That history is needed whoever signed it, so no producer's noise may
	// compete with it.
	commitSlot

	// reservedSlots is how many slots stand for something else than a producer.
	reservedSlots
)

// strangers is the holder of an entry nobody known answers for. It names nothing.
// Never modified.
var strangers = producerSet{}.with(strangersSlot)

// pendingShares assigns the waiting vertices to shares. Guarded by pendingMu.
//
// A share holds its producer's waiting vertices and every waiting vertex those name, at
// any depth. An entry is stored once, whatever the number of shares that hold it, and
// leaves the buffer when none does. Between two passes only names are kept up to date:
// who holds what is worked out by settlePendingShares.
type pendingShares struct {
	names      map[vertexRef]*pendingName // names are the vertices a waiting or stored vertex names and the store lacks
	slots      map[Hash]int               // slots maps each known producer met so far to its bit in a producerSet
	freeSlots  []int                      // freeSlots are the bits departed producers gave back
	bytes      int                        // bytes is the serialized size of all entries
	arrivals   uint64                     // arrivals numbers the entries, so a resident wins over a newcomer of its round
	settled    pendingLoad                // settled is what the last pass kept, lowered as entries leave
	rest       int                        // rest is how many stalled ticks go by before missing parents are asked for again
	nextAsking int                        // nextAsking rotates which share comes first when missing parents are asked for
}

// pendingLoad measures the pending buffer.
type pendingLoad struct {
	entries int // entries is the number of vertices
	bytes   int // bytes is their serialized size
	names   int // names is the number of names
}

// holdersOf returns the shares that hold the entry: its signer's when the signer is
// known, and those whose history names it. An entry nobody known answers for falls to
// the common allotment. The result must not be modified. Runs under pendingMu.
func (d *DAG) holdersOf(entry *pendingEntry) producerSet {
	var holders producerSet
	if name := d.pendingShares.names[entry.ref()]; name != nil {
		holders = holders.union(name.holders)
	}
	if slot, known := d.slotOf(entry.producer); known {
		holders = holders.with(slot)
	}

	if !holders.anyBut(strangers) {
		return strangers
	}
	holders.without(strangers)

	return holders
}

// slotOf returns the producer's slot, assigning one at the first use. It returns false
// for a producer outside the validator set. Runs under pendingMu.
func (d *DAG) slotOf(producer Hash) (int, bool) {
	if !d.validators.Contains(producer) {
		return 0, false
	}

	s := &d.pendingShares
	if slot, ok := s.slots[producer]; ok {
		return slot, true
	}

	slot := reservedSlots + len(s.slots)
	if last := len(s.freeSlots) - 1; last >= 0 {
		slot, s.freeSlots = s.freeSlots[last], s.freeSlots[:last]
	}

	if s.slots == nil {
		s.slots = make(map[Hash]int)
	}
	s.slots[producer] = slot

	return slot, true
}

// refreshPendingShares applies a change of the validator set to the buffer: a producer
// that registered names what its waiting vertices name from now on, and one that left
// loses its share.
func (d *DAG) refreshPendingShares() {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	d.settlePendingShares()
}

// settlePendingSharesIfDue runs a pass once enough has arrived since the last one. As
// long as the whole buffer fits in one share, no share can overflow and none is run.
// Runs under pendingMu.
func (d *DAG) settlePendingSharesIfDue() {
	load, settled := d.pendingLoad(), d.pendingShares.settled

	if load.entries > max(maxPendingShareEntries, settled.entries+settled.entries/pendingSlack) ||
		load.bytes > max(maxPendingShareBytes, settled.bytes+settled.bytes/pendingSlack) ||
		load.names > max(maxPendingShareNames, settled.names+settled.names/pendingSlack) {
		d.settlePendingShares()
	}
}

// settlePendingShares works out which shares hold each entry and brings every share back
// within its bounds. It reads each waiting vertex a fixed number of times, whatever the
// number of producers. It returns what it costs, in names. Runs under pendingMu.
func (d *DAG) settlePendingShares() int {
	d.releaseDepartedProducers()

	entries := d.pendingByRound()
	holders := make([]producerSet, len(entries))
	links := 0

	// Children come first, so an entry has all its holders when it hands them down.
	for i := len(entries) - 1; i >= 0; i-- {
		holders[i] = d.holdersOf(entries[i])
		links += d.handDown(entries[i], holders[i])
	}

	cost := len(d.pendingShares.names) + links/linksPerName
	d.trimPendingEntries(entries, holders)
	d.trimPendingNames()
	d.pendingShares.settled = d.pendingLoad()

	return cost
}

// handDown adds the holders of an entry to the vertices it names, and records those names if
// they were not. It returns how many it read: none for an entry nobody known answers for.
// Runs under pendingMu.
func (d *DAG) handDown(entry *pendingEntry, holders producerSet) int {
	if !holders.anyBut(strangers) {
		entry.recorded = false
		return 0
	}

	refs := entry.parents()
	for _, ref := range refs {
		name := d.pendingShares.names[ref]
		if name == nil && !entry.recorded {
			name = d.nameOf(ref)
		}
		if name != nil {
			name.holders = name.holders.union(holders)
		}
	}
	entry.recorded = true

	return len(refs)
}

// releaseDepartedProducers takes back the slots of producers that left the validator
// set, and with each the share it stood for. Runs under pendingMu.
func (d *DAG) releaseDepartedProducers() {
	s := &d.pendingShares
	var departed producerSet

	for producer, slot := range s.slots {
		if !d.validators.Contains(producer) {
			departed = departed.with(slot)
			delete(s.slots, producer)
			s.freeSlots = append(s.freeSlots, slot)
		}
	}

	if departed.empty() {
		return
	}

	for _, name := range s.names {
		name.holders.without(departed)
	}
}

// pendingByRound returns the entries from the lowest round up and, within a round, in
// their order of arrival. Runs under pendingMu.
func (d *DAG) pendingByRound() []*pendingEntry {
	entries := make([]*pendingEntry, 0, len(d.pendingVertices))
	for _, entry := range d.pendingVertices {
		entries = append(entries, entry)
	}

	slices.SortFunc(entries, func(a, b *pendingEntry) int {
		return cmp.Or(cmp.Compare(a.round, b.round), cmp.Compare(a.arrival, b.arrival))
	})

	return entries
}

// trimPendingEntries drops the entries that no share has room for, each share filling
// from its lowest round up: the lowest rounds complete first, so they are the ones worth
// holding. Dropping an entry is a local memory decision, never a verdict: the vertex is
// accepted like any other when it is delivered again. Runs under pendingMu.
func (d *DAG) trimPendingEntries(entries []*pendingEntry, holders []producerSet) {
	if len(entries) <= maxPendingShareEntries && d.pendingShares.bytes <= maxPendingShareBytes {
		return
	}

	room := shareRoom{count: maxPendingShareEntries, bytes: maxPendingShareBytes}

	for i, entry := range entries {
		if room.admit(holders[i], len(entry.data)).empty() {
			d.dropPending(entry.hash)
			logger.Debug("evicted pending vertex",
				"round", entry.round,
				"producer", hex.EncodeToString(entry.producer[:8]),
			)
		}
	}
}

// pendingLoad measures the buffer as it stands. Runs under pendingMu.
func (d *DAG) pendingLoad() pendingLoad {
	return pendingLoad{
		entries: len(d.pendingVertices),
		bytes:   d.pendingShares.bytes,
		names:   len(d.pendingShares.names),
	}
}

// lowerSettledLoad follows entries and names as they leave, so a buffer that emptied
// cannot fill again to its former size before shares are applied. Runs under pendingMu.
func (d *DAG) lowerSettledLoad() {
	load, settled := d.pendingLoad(), &d.pendingShares.settled

	settled.entries = min(settled.entries, load.entries)
	settled.bytes = min(settled.bytes, load.bytes)
	settled.names = min(settled.names, load.names)
}

// shareRoom fills shares one item at a time. A share takes items in the order they come
// until one does not fit, and nothing after it, so what it keeps is always the start of
// that order.
type shareRoom struct {
	count int           // count is the number of items one share takes
	bytes int           // bytes is the total size one share takes
	used  []pendingLoad // used is what each slot has taken
	full  producerSet   // full are the shares that take nothing more
}

// admit offers an item to every holder and returns those that take it.
func (r *shareRoom) admit(holders producerSet, size int) producerSet {
	var taken producerSet

	holders.each(r.full, func(slot int) {
		for len(r.used) <= slot {
			r.used = append(r.used, pendingLoad{})
		}

		used := &r.used[slot]
		if used.entries+1 > r.count || used.bytes+size > r.bytes {
			r.full = r.full.with(slot)
			return
		}

		used.entries++
		used.bytes += size
		taken = taken.with(slot)
	})

	return taken
}
