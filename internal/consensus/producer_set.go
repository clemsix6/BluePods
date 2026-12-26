package consensus

import "math/bits"

const (
	// slotWord is how many slots one word of a producerSet covers.
	slotWord = 64
)

// producerSet is a set of share slots, one bit each. In a healthy network every known
// producer names the same waiting history, so what a vertex carries about its namers
// must stay far below the size of the parent links it already holds.
type producerSet []uint64

// with returns the set with the slot added. The receiver may be modified.
func (s producerSet) with(slot int) producerSet {
	for len(s) <= slot/slotWord {
		s = append(s, 0)
	}
	s[slot/slotWord] |= 1 << (slot % slotWord)

	return s
}

// union returns the set with every slot of other added. The receiver may be modified,
// other never is.
func (s producerSet) union(other producerSet) producerSet {
	for len(s) < len(other) {
		s = append(s, 0)
	}
	for i, word := range other {
		s[i] |= word
	}

	return s
}

// without removes every slot of other from the receiver.
func (s producerSet) without(other producerSet) {
	for i := range min(len(s), len(other)) {
		s[i] &^= other[i]
	}
}

// anyBut reports whether the set holds a slot that excluded does not.
func (s producerSet) anyBut(excluded producerSet) bool {
	for i, word := range s {
		if i < len(excluded) {
			word &^= excluded[i]
		}
		if word != 0 {
			return true
		}
	}

	return false
}

// empty reports whether the set holds no slot.
func (s producerSet) empty() bool {
	return !s.anyBut(nil)
}

// each calls fn for every slot of the set that excluded does not hold.
func (s producerSet) each(excluded producerSet, fn func(slot int)) {
	for i, word := range s {
		if i < len(excluded) {
			word &^= excluded[i]
		}

		for ; word != 0; word &= word - 1 {
			fn(i*slotWord + bits.TrailingZeros64(word))
		}
	}
}
