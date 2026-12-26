package consensus

import (
	"crypto/ed25519"
	"errors"
	"fmt"

	"BluePods/internal/types"
)

// Sentinel errors for the non-buffer validateVertex failure paths, with those of
// vertex_limits.go.
// classifyRejection maps each to its consensus.vertex.rejected reason code via
// errors.Is, rather than fragile error-string prefix matching (which is used
// only for the BUFFER case isUnknownProducerError).
//
// errIndexRoot is the one sentinel that is NOT a rejection: it carries the
// quarantine verdict (the vertex is stored, withheld from relay and reference),
// so it never reaches classifyRejection — isQuarantineVerdict intercepts it at
// both admission sites first.
var (
	errBadSignature = errors.New("bad_signature")
	errWrongEpoch   = errors.New("wrong_epoch")
	errParentRound  = errors.New("parent_round")
	errNotCanonical = errors.New("not_canonical")
	errIndexRoot    = errors.New("index_root")
)

// classifyRejection maps a terminal validateVertex error to its
// consensus.vertex.rejected reason code. It must only be called on an error
// that is NOT a buffer case (isMissingParentError/isUnknownProducerError were
// already checked and returned false) and NOT the quarantine verdict — every
// remaining validateVertex error path wraps exactly one of the sentinels below.
func classifyRejection(err error) string {
	switch {
	case errors.Is(err, errBadSignature):
		return "bad_signature"
	case errors.Is(err, errWrongEpoch):
		return "wrong_epoch"
	case errors.Is(err, errParentRound):
		return "parent_round"
	case errors.Is(err, errNotCanonical):
		return "not_canonical"
	case errors.Is(err, errParentCount):
		return "too_many_parents"
	case errors.Is(err, errRepeatedParent):
		return "repeated_parent"
	case errors.Is(err, errVertexSize):
		return "too_large"
	default:
		return "unknown" // defensive fallback; unreachable in practice — a forgotten case must surface as "unknown", never masquerade as a real reason
	}
}

// validateVertex performs full validation of a vertex before accepting it.
// This is the single entry point for all vertex validation (external and local).
//
// What the vertex's own bytes settle comes first, because every later check can answer
// "wait": a vertex set aside on such an answer must already be proven to be the one its
// producer signed, or a corrupted copy could take the place of the genuine vertex, and to
// be one that can be stored.
func (d *DAG) validateVertex(v *types.Vertex, data []byte) error {
	// 1. No vertex may be too large to be served
	if len(data) > maxVertexBytes {
		return fmt.Errorf("vertex of %d bytes, at most %d:\n%w", len(data), maxVertexBytes, errVertexSize)
	}

	// 2. Identity, signature and form must be valid
	if err := d.validateSignature(v, data); err != nil {
		return err
	}

	// 3. It must name its parents as a vertex may
	if err := validateParentList(v); err != nil {
		return err
	}

	return d.validateInContext(v, 0)
}

// validateInContext runs the checks that read more than the vertex's own bytes. It is all
// that is left to check of a pending vertex, whose own bytes were checked before it was set
// aside. An earlier check may have found its first parents stored: found is how many, and
// they are not looked at again.
//
// A refusal for good depends only on the vertex's bytes and on its parents' bytes.
// Whatever depends on how far this node has come (an absent parent, a producer it does
// not know) is a wait: a node that refused for good a vertex its peers stored and cited
// could never complete a causal batch that reaches it.
func (d *DAG) validateInContext(v *types.Vertex, found int) error {
	// 4. A committee member must answer for the vertex
	if err := d.validateProducer(v); err != nil {
		return err
	}

	// 5. The epoch must be one the anchored frontier allows
	if err := d.validateEpoch(v); err != nil {
		return err
	}

	// 6. Every parent must be stored and sit in the round just below. Whether they
	// carry a stake quorum is not an ingress question: the commit rule reads it from
	// the committee snapshot (vertexAdmissibility).
	if err := d.validateParents(v, found); err != nil {
		return err
	}

	// 7. The anchored index root must match this node's own history, when this
	// node has the history to check it against (stage 1; unverifiable anchors
	// pass untouched).
	//
	// It runs LAST because its verdict is the only one that does not stop the
	// vertex from being STORED: a proven liar is quarantined, not dropped. Every
	// other check must therefore have passed before it is reached, or the
	// quarantine door would be a way to put structurally invalid vertices into
	// every honest node's store. A vertex that is both wrong-root and malformed
	// comes back with the malformed verdict and stays terminally rejected.
	return d.validateIndexAnchor(v)
}

// validateEpoch checks the epoch a vertex's header claims against a
// receiver-independent window derived from the vertex's OWN ANCHORED FRONTIER: the
// epoch that committed round belongs to (commitEpochForRound), plus or minus one.
//
// The two fields are read off the SAME state. A producer stamps the live epoch its
// commit path maintains (productionEpoch, the liveEpoch mirror) and anchors the
// frontier its commit path recorded (committedFrontier), and both move inside one
// commitNextRound call: advanceCommitCursor transitions the epoch at a boundary,
// setIndexFrontier records the round it just decided. An honest header is therefore
// internally consistent however far the node's commit cursor trails its production
// round — the property this rule needs, and the one the vertex's ROUND cannot give:
// the round comes from the PRODUCTION clock, and the gap between the two clocks is
// unbounded (a partition-healed node produces hundreds of rounds above the cursor
// it is stuck on, a cold-restarted one resumes production below its cursor, and
// sustained load lifts the lag past an epoch length with no fault at all). Bounding
// a commit-clock field by a production-clock window rejected all three network-wide.
//
// The window is one epoch either side of the frontier's own.
//
//   - Plus one is reached on every boundary: at round R = k*epochLength
//     transitionEpoch moves the live epoch to k BEFORE setIndexFrontier records R,
//     and commitEpochForRound maps that boundary round back to k-1 (it is committed
//     under the outgoing epoch's holders). The same edge covers a producer that
//     read the lock-free epoch mirror after a transition the frontier seam had not
//     caught up to yet.
//   - Minus one is the mirror-image tolerance. Production reads the frontier first
//     and the epoch second, so today the epoch can only be the fresher of the two;
//     the low side keeps the rule from depending on that read order, and the field
//     must be bounded on BOTH sides regardless: from the quorum-bundle work on it
//     names the validator tree a header's quorum is weighed against, so an
//     unbounded-below claim is a stale-validator-set attack.
//
// The receiver's own currentEpoch is deliberately NOT the reference. It is not
// network-uniform at any instant: the producer of a vertex in flight across a
// boundary is one epoch behind a receiver that already transitioned (the boundary
// window the anchor rule already tolerates in HoldersForEpoch), and a node that
// crashed, joined, or stalled trails the live epoch by however far its commit
// cursor trails — while it needs exactly those ahead-of-its-epoch tip vertices to
// buffer, trigger deep-gap recovery and catch up at all. Comparing against
// currentEpoch in either direction would reject them and wedge the node.
//
// A producer with no indexer wired anchors frontier 0 forever (committedFrontier's
// zero pair), so its window stays 0..1 however far its live epoch runs. That is not
// a carve-out this rule owes anything: stage 1 already ends that configuration one
// epoch earlier, since a zero index root is tolerated only while the vertex's own
// round is in the genesis epoch (validateIndexAnchor). Every production path wires
// the index before the DAG produces or verifies a vertex (cmd/node's fresh-chain,
// restart and sync constructions all pass WithIndexer), so an indexer-less DAG is a
// test and tooling configuration, and a test that needs a nonzero epoch anchors a
// frontier that reaches it.
//
// With epochs disabled (epochLength 0) no boundary is ever crossed, so the only
// epoch any header may claim is 0.
func (d *DAG) validateEpoch(v *types.Vertex) error {
	if d.epochLength == 0 {
		if v.Epoch() != 0 {
			return fmt.Errorf("epoch mismatch: epochs disabled, only epoch 0 is valid, got %d:\n%w",
				v.Epoch(), errWrongEpoch)
		}

		return nil
	}

	low, high := epochWindow(d.commitEpochForRound(v.FrontierRound()))

	if v.Epoch() < low || v.Epoch() > high {
		return fmt.Errorf("epoch mismatch: frontier %d allows epochs %d..%d, got %d:\n%w",
			v.FrontierRound(), low, high, v.Epoch(), errWrongEpoch)
	}

	return nil
}

// epochWindow returns the inclusive epoch window around the epoch the anchored
// frontier commits in: one below to one above (see validateEpoch for what each
// edge is), clamped at 0.
func epochWindow(frontierEpoch uint64) (low, high uint64) {
	if frontierEpoch > 0 {
		low = frontierEpoch - 1
	}

	return low, frontierEpoch + 1
}

// validateSignature verifies that data is the vertex its producer signed: the identity is
// the hash of the header, the signature covers the identity, and the body is the one the
// header commits to, in the one form accepted. A valid signature over a hash nothing binds
// to the body would let a producer sign one vertex and ship another.
//
// The body comes after the signature because reading it means rebuilding it: a stranger's
// forgery must cost one signature check, whatever the size of the body it carries.
func (d *DAG) validateSignature(v *types.Vertex, data []byte) error {
	sig := v.SignatureBytes()
	if len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("invalid signature size: %d:\n%w", len(sig), errBadSignature)
	}

	pubkey := v.ProducerBytes()
	if len(pubkey) != ed25519.PublicKeySize {
		return fmt.Errorf("invalid pubkey size: %d:\n%w", len(pubkey), errBadSignature)
	}

	hashBytes := v.HashBytes()
	if len(hashBytes) != 32 {
		return fmt.Errorf("invalid hash size: %d:\n%w", len(hashBytes), errBadSignature)
	}

	if err := validateHeaderHash(v); err != nil {
		return err
	}

	if !ed25519.Verify(pubkey, hashBytes, sig) {
		return fmt.Errorf("invalid signature:\n%w", errBadSignature)
	}

	return d.validateBody(v, data)
}

// validateHeaderHash requires the identity a vertex claims to be the hash of the header it
// declares, body hash included, or the parent links and store keys would point at
// something else entirely. It reads the header alone.
func validateHeaderHash(v *types.Vertex) error {
	header := headerOf(v)
	identity := header.hash()

	if declared := hashFrom(v.HashBytes()); declared != identity {
		return fmt.Errorf("header hash mismatch: declared %x, computed %x:\n%w",
			declared[:8], identity[:8], errBadSignature)
	}

	return nil
}

// absentParent is the wait of a vertex whose parent is not stored.
type absentParent struct {
	hash  Hash // hash is the first parent found absent
	place int  // place is its rank in the list, so how many parents before it are stored
}

// Error names the absent parent.
func (e *absentParent) Error() string {
	return fmt.Sprintf("parent not found: %x", e.hash)
}

// validateParents checks that every parent of a vertex is stored and is from the round just
// below. An absent parent is a wait whoever the link names as its producer: that name is
// only a claim by the child's author, and a child stored without its parent would be cited
// by honest producers and leave every node unable to complete the causal batches that reach
// it, for good if the parent does not exist. The check starts after the first found parents.
func (d *DAG) validateParents(v *types.Vertex, found int) error {
	if v.Round() == 0 {
		return nil // round zero has nothing below it
	}

	var link types.VertexLink
	for i := found; i < v.ParentsLength(); i++ {
		v.Parents(&link, i)
		ref := vertexRef{hash: extractLinkHash(&link), round: v.Round() - 1}
		if d.store.hasAt(ref) {
			continue
		}

		// The round index says nothing of a vertex it lacks, so the vertex itself settles
		// whether it is absent or from another round.
		parent := d.store.get(ref.hash)
		if parent == nil {
			return &absentParent{hash: ref.hash, place: i}
		}
		if parent.Round() != ref.round {
			return fmt.Errorf("parent round mismatch: expected %d, got %d:\n%w", ref.round, parent.Round(), errParentRound)
		}
	}

	return nil
}

// extractLinkProducer extracts the producer hash from a vertex link.
func extractLinkProducer(link *types.VertexLink) Hash {
	var h Hash
	if b := link.ProducerBytes(); len(b) == 32 {
		copy(h[:], b)
	}
	return h
}
