package consensus

import (
	"bytes"
	"encoding/hex"
	"sort"

	"BluePods/internal/events"
	"BluePods/internal/logger"
	"BluePods/internal/validators"
)

// EpochGraceRounds is how many rounds after an epoch boundary an attestation
// from the previous epoch is still accepted, so an ATX collected late in epoch
// E and committed shortly into E+1 verifies rather than being rejected.
const EpochGraceRounds = 50

// isEpochBoundary returns true if the given round is an epoch boundary.
// Returns false if epochs are disabled (epochLength=0).
func (d *DAG) isEpochBoundary(round uint64) bool {
	if d.epochLength == 0 {
		return false
	}

	if round == 0 {
		return false
	}

	return round%d.epochLength == 0
}

// transitionEpoch handles the epoch boundary transition.
// 1. Settles the epoch that closed one boundary ago (deferred reward mint)
// 2. Forgets the departed validators whose last epoch is now paid
// 3. Snapshots validators → epochHolders, without those leaving (with churn limiting)
// 4. Clears epoch tracking state
// 5. Increments epoch counter
// 6. Fires epoch transition callback
//
// The reward settlement is deferred by one boundary on purpose: a vertex whose round
// sits at a boundary is committed in different batches on different nodes, so the
// bucket for that round's epoch is not final until every node has swept it up. Waiting
// one full epoch length past the epoch's close guarantees that, so all nodes settle the
// identical bucket. The MEMBERSHIP work (removals, additions, holder freeze, epoch
// increment) stays at the boundary, where it is already a pure function of committed
// history.
func (d *DAG) transitionEpoch(round uint64) {
	prevEpoch := d.currentEpoch

	// A committee that was never frozen tracked the live set, so freeze it here: the
	// steps below all ask who held a seat in the epoch now closing.
	if d.epochHolders == nil {
		d.epochHolders = d.freezeHolders(d.validators.All())
	}

	// Mint and distribute the rewards of the epoch that closed one boundary ago, now
	// that its bucket is complete on every node.
	d.settleDeferredEpoch()

	d.forgetDeparted()

	// Capture both sides of the committee change BEFORE the snapshot and
	// clearEpochState replace what they are read from. They run through the same
	// churn filters snapshotEpochHolders applies, so the epoch.transitioned event
	// below never announces a change that churn actually put off.
	added := d.churnLimitedAdditions()
	removed := d.churnLimitedRemovals()

	// Sweep leases past their grace window, reading the committed domain
	// registry — never any in-memory residue — so the swept set and its
	// order are identical on every node, including one that restarted
	// mid-epoch. newEpoch is the epoch this boundary is transitioning INTO:
	// currentEpoch has not been incremented yet at this point in the
	// function, so it is named explicitly rather than read back off d.
	d.sweepExpiredDomains(d.currentEpoch + 1)

	// The outgoing epoch has no round left to commit, so a transaction that could
	// only commit until then is refused for its date from here on.
	d.tracker.forgetCommitted(d.currentEpoch)

	// Retain the outgoing epoch's snapshot for the grace window so an ATX
	// collected late in the previous epoch still verifies shortly after the
	// boundary. snapshotEpochHolders overwrites d.epochHolders, so capture first.
	d.prevEpochHolders = d.epochHolders

	d.snapshotEpochHolders()

	// The validator tree freezes from the SAME snapshot that just froze
	// epochHolders (spec §4), so a light client's quorum weighing matches the
	// membership consensus itself uses from this boundary on. The epoch named
	// is the one this boundary opens: currentEpoch is still the outgoing one
	// here (see sweepExpiredDomains above).
	d.rebuildIndexValidators(d.currentEpoch+1, d.epochHolders.All())

	// Freeze a one-epoch-ahead snapshot so the anchor rule's forward scan can weigh
	// round-N+1 producers that fall in the next epoch when resolving a split at this
	// epoch's tail, before that epoch's own boundary has transitioned. Absent the
	// next epoch's real membership (churn is applied at its own boundary), the next
	// epoch inherits this epoch's frozen holders as the agreed forward proxy.
	d.nextEpochHolders = d.epochHolders

	// Mirror the three holder moves for designation eligibility: retain the outgoing
	// eligible set for the grace slot, freeze the new one from the produced set at
	// this boundary (a member with no committed vertex here stays ineligible for the
	// WHOLE incoming epoch), and reuse it as the forward proxy. The genesis fallback
	// mirrors the holders': an epoch-0 tail that never froze eligibility retains the
	// produced set as observed now.
	if d.eligibleHolders != nil {
		d.prevEligibleHolders = d.eligibleHolders
	} else {
		d.prevEligibleHolders = d.snapshotProduced()
	}

	d.eligibleHolders = d.snapshotProduced()
	d.nextEligibleHolders = d.eligibleHolders

	d.clearEpochState()

	d.setCurrentEpoch(d.currentEpoch + 1)

	// Publish the finished quad (epoch, current, previous, next-ahead holders)
	// as one atomic snapshot, now that every field above has reached its final
	// value for the epoch this boundary opens — and before the callback below,
	// which reads EpochHolders itself.
	d.publishEpochMirror()

	logger.Info("epoch transition",
		"round", round,
		"epoch", d.currentEpoch,
		"prevEpoch", prevEpoch,
		"validators", d.validators.Len(),
		"epochHolders", d.epochHolders.Len(),
	)

	events.EpochTransitioned(d.currentEpoch, hexSlice(added), hexSlice(removed))

	if d.onEpochTransition != nil {
		d.onEpochTransition(d.currentEpoch)
	}
}

// hexSlice hex-encodes a slice of hashes for event attributes.
func hexSlice(hashes []Hash) []string {
	out := make([]string, len(hashes))
	for i, h := range hashes {
		out[i] = hex.EncodeToString(h[:])
	}
	return out
}

// sortedMemberKeys extracts the keys of a hash set and sorts them by pubkey bytes
// ascending, giving a deterministic iteration order across all nodes regardless of
// Go's randomized map order.
func sortedMemberKeys(set map[Hash]bool) []Hash {
	keys := make([]Hash, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}

	sort.Slice(keys, func(i, j int) bool {
		return bytes.Compare(keys[i][:], keys[j][:]) < 0
	})

	return keys
}

// snapshotEpochHolders freezes the incoming epoch's holder committee. Membership is
// a pure function of COMMITTED state — the committed member set as of this boundary —
// never of the live set's transient view. The stake, address, and jail fields are
// read from the live set, which is already committed-deterministic for them (only
// genesis, committed bonds, and epoch rewards move stake). Respects maxChurnPerEpoch
// on both sides: excess additions are excluded, excess departures keep their seat.
//
// The membership filter matters because the live set is NOT network-uniform at every
// instant: a joining node optimistically self-adds its own registration to the live
// set before that registration commits (cmd/node/registration.go selfAddToValidatorSet
// -> AddValidator). That phantom sits in the live set on the self-adding node ONLY, is
// absent from committedMembers, and — never having committed — is absent from
// epochAdditions too, so the addition filter alone would admit it and fork the frozen
// snapshot on that one node. Because the frozen snapshot then drives Rendezvous
// sharding, routed reads, and BLS quorum resolution, that fork is durable. Freezing
// from committed membership excludes the phantom on every node alike.
func (d *DAG) snapshotEpochHolders() {
	leaving := d.leavingMembers()

	allowedSet := make(map[Hash]bool)
	for _, h := range d.churnLimitedAdditions() {
		allowedSet[h] = true
	}

	// Build a set of this epoch's additions for quick lookup
	additionSet := make(map[Hash]bool, len(d.epochAdditions))
	for _, a := range d.epochAdditions {
		additionSet[a] = true
	}

	// An empty committedMembers means a unit test built the whole committee up front
	// with no self-add to exclude (see freezeGenesis); treat every live validator as
	// committed then. In production committedMembers always carries the genesis
	// founder, so the filter is active from the first boundary on.
	tracked := len(d.committedMembers) > 0

	var seated []*ValidatorInfo
	for _, v := range d.validators.All() {
		// Never freeze an uncommitted optimistic self-add into the epoch committee.
		if tracked && !d.committedMembers[v.Pubkey] {
			continue
		}

		if leaving[v.Pubkey] {
			continue
		}

		// Include validator if it was NOT a new addition, or if churn allowed it in.
		if !additionSet[v.Pubkey] || allowedSet[v.Pubkey] {
			seated = append(seated, v)
		}
	}

	d.epochHolders = d.freezeHolders(seated)
}

// churnLimitedAdditions returns this epoch's additions actually admitted:
// every addition when churn is unlimited or under cap, otherwise the
// churn-limited subset sortedAdditions selects. snapshotEpochHolders (the
// actual membership filter) and the epoch.transitioned event's "added"
// attribute must agree on this set, or the event announces an addition churn
// silently excluded from membership.
//
// A validator that joined and asked to leave within the epoch never takes a seat, so
// it neither counts as an addition nor uses up the cap.
func (d *DAG) churnLimitedAdditions() []Hash {
	var joining []Hash
	for _, pubkey := range d.epochAdditions {
		if d.validators.Contains(pubkey) && !d.pendingRemovals[pubkey] {
			joining = append(joining, pubkey)
		}
	}

	if d.maxChurnPerEpoch == 0 || len(joining) <= d.maxChurnPerEpoch {
		return joining
	}

	return sortedAdditions(joining, d.maxChurnPerEpoch)
}

// sortedAdditions sorts additions by pubkey and returns the first `limit` entries.
func sortedAdditions(additions []Hash, limit int) []Hash {
	sorted := make([]Hash, len(additions))
	copy(sorted, additions)

	sort.Slice(sorted, func(i, j int) bool {
		return bytes.Compare(sorted[i][:], sorted[j][:]) < 0
	})

	if len(sorted) > limit {
		sorted = sorted[:limit]
	}

	return sorted
}

// clearEpochState resets the per-boundary membership churn tracking. It does NOT
// touch the fee or liveness buckets: those are keyed by epoch and settled (then
// deleted) one boundary later by settleDeferredEpoch, so a straddling vertex committed
// just after this boundary must still find its not-yet-settled bucket.
func (d *DAG) clearEpochState() {
	d.epochAdditions = nil
}

// InitEpochHolders is a no-op: the genesis epoch's holder snapshot is not taken
// here.
//
// The epoch-0 holder set is the frozen GENESIS snapshot, built from committed
// registrations only (genesis seeding plus committed register_validator
// transactions) and refrozen as that committed set grows, then fixed at the strict
// latch until the first epoch boundary. Freezing it here from the live validator
// set would capture a partial, per-node-divergent set (an optimistic self-add is
// not yet committed), so the freeze is driven by the commit path instead. Until it
// is frozen, HoldersForEpoch reports epoch 0 unresolved and the commit loop waits;
// it never reads the live, mutating set on the anchor path.
func (d *DAG) InitEpochHolders() {}

// setCurrentEpoch moves the live epoch and its lock-free mirror together. EVERY
// write to currentEpoch goes through it: productionEpoch reads the mirror without
// taking commitMu, so a write that skipped the mirror would stamp a stale epoch
// into every vertex the node produces until the next transition.
func (d *DAG) setCurrentEpoch(epoch uint64) {
	d.currentEpoch = epoch
	d.liveEpoch.Store(epoch)
}

// epochSnapshot is the atomically-published, immutable counterpart of
// currentEpoch/epochHolders/prevEpochHolders/nextEpochHolders: the four
// fields the commit path mutates under commitMu across several steps of a
// transition, read together as one consistent quad by EpochHolders and
// HoldersForEpoch. Publishing them as one struct behind one atomic.Pointer
// (see publishEpochMirror) is what stops a lock-free reader from ever pairing
// one epoch's counter with another epoch's holder snapshot.
type epochSnapshot struct {
	epoch   uint64        // epoch mirrors currentEpoch at publish time
	holders *ValidatorSet // holders mirrors epochHolders at publish time
	prev    *ValidatorSet // prev mirrors prevEpochHolders at publish time
	next    *ValidatorSet // next mirrors nextEpochHolders at publish time
}

// publishEpochMirror snapshots currentEpoch and the three holder sets into
// the lock-free mirror EpochHolders and HoldersForEpoch read from. The caller
// holds commitMu (or runs before any goroutine can race it, at construction)
// and must call this only once every field it captures has reached its final
// value for the change being published — never mid-transition, or a reader
// could observe a quad that never existed as a whole on the commit path.
func (d *DAG) publishEpochMirror() {
	d.epochMirror.Store(&epochSnapshot{
		epoch:   d.currentEpoch,
		holders: d.epochHolders,
		prev:    d.prevEpochHolders,
		next:    d.nextEpochHolders,
	})
}

// commitEpochForRound returns the epoch whose holder snapshot an ATX committed
// at the given round must be verified against. The boundary round R = k*epochLength
// is committed (and its ATXs verified) BEFORE transitionEpoch increments
// currentEpoch, so that round still belongs to epoch k-1. Every other round R
// maps to R/epochLength. Deterministic across all validators.
func (d *DAG) commitEpochForRound(round uint64) uint64 {
	if d.epochLength == 0 {
		return 0
	}

	epoch := round / d.epochLength

	// A nonzero multiple of epochLength is committed before the transition, so
	// it is still served by the previous epoch's holders.
	if epoch > 0 && round%d.epochLength == 0 {
		return epoch - 1
	}

	return epoch
}

// CommitEpochForRound is the exported form of commitEpochForRound, used to wire
// the ATX verifier from outside the consensus package.
func (d *DAG) CommitEpochForRound(round uint64) uint64 {
	return d.commitEpochForRound(round)
}

// HoldersForEpoch returns the holder snapshot for the given epoch, selecting the
// current snapshot for currentEpoch and the retained previous snapshot for
// currentEpoch-1. It NEVER falls back to the live, mutating validator set on the
// anchor path: a missing snapshot returns false so the commit loop WAITs. During
// the genesis epoch the current snapshot is the frozen genesis holder set (frozen
// from committed registrations at the strict latch, refrozen as the committed set
// grows before it); until it is frozen, epoch 0 is unresolved and the loop waits.
//
// It reads the atomic epochMirror rather than currentEpoch/epochHolders/
// prevEpochHolders/nextEpochHolders directly: the commit path is not its only
// caller (the anchor bundle a client polls, and a joiner's trusted-checkpoint
// judge, both call it off any lock), and selecting against the four raw
// fields individually could pair an epoch just advanced with a holder
// snapshot not yet updated to match, or the reverse. One atomic load returns
// a quad that was genuinely published together.
func (d *DAG) HoldersForEpoch(epoch uint64) (*validators.ValidatorSet, bool) {
	snap := d.epochMirror.Load()
	if snap == nil {
		return nil, false
	}

	if epoch == snap.epoch {
		if snap.holders != nil {
			return snap.holders, true
		}
		return nil, false
	}

	if snap.epoch > 0 && epoch == snap.epoch-1 && snap.prev != nil {
		return snap.prev, true
	}

	// One epoch ahead: resolve to the frozen forward proxy so the anchor rule can
	// cross an epoch tail. The proxy is frozen at the first transition; during the
	// genesis epoch (currentEpoch 0, no proxy yet) the round-N+1 citers of the epoch-0
	// tail fall in epoch 1, so resolve them to the frozen GENESIS committee (not the
	// live set). Without this the first epoch boundary is undecidable and the commit
	// loop wedges on it before any transition can freeze a proxy.
	if epoch == snap.epoch+1 {
		if snap.next != nil {
			return snap.next, true
		}
		if snap.epoch == 0 && snap.holders != nil {
			return snap.holders, true
		}
	}

	return nil, false
}
