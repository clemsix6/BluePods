package consensus

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"time"

	"BluePods/internal/events"
	"BluePods/internal/genesis"
	"BluePods/internal/logger"
	"BluePods/internal/types"
	"BluePods/internal/validation"
)

const (
	// commitCheckInterval is how often to check for new commits.
	commitCheckInterval = 50 * time.Millisecond

	// deepGapRangeThreshold is the round gap between the commit cursor and the highest
	// buffered round beyond which the wait-stall recovery fetches a whole range of
	// vertices rather than the single missing frontier layer. A gap this deep means a
	// block of rounds between the cursor and the buffered frontier never arrived, and
	// forward gossip never re-pushes an old vertex, so the layer-by-layer frontier walk
	// would close them one round per stalled tick.
	deepGapRangeThreshold = 10
)

// commitLoop runs in background and detects committed vertices.
func (d *DAG) commitLoop() {
	defer d.wg.Done()

	ticker := time.NewTicker(commitCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-d.stop:
			return
		case <-ticker.C:
			d.checkCommits()
		}
	}
}

// checkCommits advances the commit cursor round by round. Each round is decided by
// the anchor rule (commit, skip, or wait); commit batches are applied in
// deterministic order, and the loop stops at the first round that cannot yet be
// decided. Replaces the arrival-order round scan so every node commits the identical
// ordered log regardless of the order vertices arrived in.
func (d *DAG) checkCommits() {
	d.commitMu.Lock()
	defer d.commitMu.Unlock()

	for d.commitNextRound() {
	}

	d.announceRoundAdvances()
}

// announceRoundAdvances emits consensus.round.advanced for every round between
// the last announced round and the current production round (d.Round(), the
// atomic round cursor — NOT the commit cursor), carrying each round's
// designated anchor producer. Must run under commitMu: anchorProducerFor reads
// commitMu-guarded epoch/eligibility state, so calling it from anywhere that
// does not hold commitMu (such as updateRound, called from network goroutines)
// would race.
func (d *DAG) announceRoundAdvances() {
	current := d.Round()
	for r := d.lastAnnouncedRound + 1; r <= current; r++ {
		designated, _ := d.anchorProducerFor(r)
		events.RoundAdvanced(r, designated)
	}
	if current > d.lastAnnouncedRound {
		d.lastAnnouncedRound = current
	}
}

// lastDecidedRound converts a commit cursor (lastCommitted's "next round to
// decide" convention) into the last DECIDED round: cursor-1, or 0 when
// nothing has been decided yet. Used to seed lastAnnouncedRound wherever the
// cursor is restored (I1), mirroring internal/sync's identically-named,
// identically-shaped helper for the same convention (the two packages keep
// separate copies rather than share an unexported symbol across packages).
func lastDecidedRound(cursor uint64) uint64 {
	if cursor == 0 {
		return 0
	}

	return cursor - 1
}

// commitNextRound decides the round at the commit cursor and advances past it. It
// returns true when the cursor advanced (so the loop continues) and false to stop:
// on WAIT (not yet decidable) or on a COMMIT whose anchor ancestry is still in
// flight. SKIP and an applied COMMIT both advance the cursor, so lastCommitted moves
// forward on every decision.
func (d *DAG) commitNextRound() bool {
	round := d.lastCommitted
	status := d.anchorStatus(round)

	if status.kind == anchorWait {
		d.onWaitStall(round)
		return false
	}

	// From here to the cursor, everything the round writes lands at once. A round
	// that turns out to be stalled has written nothing.
	d.store.ledger.Begin()

	if status.kind == anchorCommit && !d.commitAnchorBatch(round, status.anchor) {
		d.store.ledger.Commit()

		// Anchor decided, but its causal history is not fully local. Gossip and the
		// pending buffer retry passively; after two consecutive stalled ticks, ask
		// mesh peers for the missing ancestry.
		d.onCausalStall(status.anchor)
		return false
	}

	if status.kind == anchorSkip {
		events.RoundSkipped(round)
	}

	d.clearStall()
	d.advanceCommitCursor(round)
	d.store.ledger.Commit()
	d.setIndexFrontier(round)
	return true
}

// setIndexFrontier records round's combined index root once the commit cursor
// has fully decided it (a commit OR a skip), so the anchored root already
// reflects any epoch-boundary validator rebuild advanceCommitCursor triggered
// for this same round. No-op when no indexer is wired.
func (d *DAG) setIndexFrontier(round uint64) {
	if d.indexer != nil {
		d.indexer.SetFrontier(round)
	}
}

// onCausalStall records that the commit cursor's decided anchor is blocked on absent
// causal history and asks mesh peers for the missing ancestry. It fetches after two
// consecutive stalled ticks — a grace that first lets gossip and the pending buffer (a
// passive retry queue) deliver — OR immediately when the gap sits behind a buffered
// cascade: forward gossip never re-pushes an old vertex, so a grace tick there is pure
// catch-up latency and only a targeted fetch of the roots below the buffer can unblock
// the cursor. The request surfaces the whole KNOWN depth of the gap in one pass
// (missingCausalAncestry walks through the pending buffer), so a node rejoining behind a
// deep gap backfills in a bounded number of round-trips rather than one frontier layer
// per tick. It keeps re-requesting each stalled tick thereafter; the fetcher's in-flight
// dedup bounds that to one outstanding request per hash, so it is a retry, not a storm.
// Runs under commitMu.
func (d *DAG) onCausalStall(anchor Hash) {
	missing, behindBacklog := d.missingCausalAncestry(anchor)

	if d.stallAnchor != anchor {
		d.stallAnchor = anchor
		d.stallTicks = 1
	} else {
		d.stallTicks++
	}

	if d.stallTicks >= 2 || behindBacklog {
		d.fetchMissing(missing)
	}
}

// onWaitStall records that the commit cursor has WAITed at the same UNDECIDED round
// for another tick and, after two consecutive stalls, fetches the missing causal
// frontier above that round. Without this, a WAIT has no fetch trigger (the former
// I6 hole): a synced joiner that jumped past the in-flight frontier on import lacks
// historical vertices in the rounds between its floor and its join round, forward
// gossip never redelivers them, and the relaxed regime never blames the absent
// designated producer — so the cursor WAITs forever. Fetching delivers the missing
// vertices so the UNCHANGED verdict rule can decide (commit or skip). When a distant
// frontier sits buffered far above the cursor, the whole span between them is fetched
// in one range request first, since the single-layer frontier walk would otherwise
// close that gap one round per tick. A WAIT is not a decided-anchor causal stall, so
// the causal-stall accounting is reset here. Runs under commitMu.
func (d *DAG) onWaitStall(round uint64) {
	d.stallAnchor = Hash{}
	d.stallTicks = 0

	// A deep buffered frontier is a definite backlog forward gossip will never fill, so
	// fetch its whole span at once rather than waiting the two-tick grace and surfacing
	// one round per tick.
	d.requestDeepGapRange(round)

	if d.waitRound != round {
		d.waitRound = round
		d.waitTicks = 1
		return
	}

	d.waitTicks++
	if d.waitTicks >= 2 {
		d.requestMissingFrontier(round)
	}
}

// clearStall resets both the causal-stall and the WAIT-stall accounting when the
// cursor advances, so the next stall starts its two-tick count fresh. Runs under
// commitMu.
func (d *DAG) clearStall() {
	d.stallAnchor = Hash{}
	d.stallTicks = 0
	d.waitRound = 0
	d.waitTicks = 0
}

// requestMissingFrontier hands the absent causal frontier above the wedged round to
// the vertex fetcher. It is a no-op when no fetcher is wired (nil-safe) or nothing is
// missing. Like requestMissingAncestors it is asynchronous and in-flight
// deduplicated, so it retries safely each stalled tick; unlike it, it seeds the walk
// from the whole forward frontier the node holds rather than a single decided anchor,
// which is what an UNDECIDED wedge needs.
//
// The stored-frontier walk alone cannot see one class of gap: a validated store is
// causally closed, so when the missing vertex's descendants are all sitting in the
// PENDING buffer (their ancestor was cut mid-broadcast and gossip never re-pushes
// an old vertex), the walk finds nothing while the node's visible frontier thins
// below quorum and the cursor wedges. The pending buffer knows exactly which parents
// it is blocked on, so those are fetched too; any peer that stored the vertex can
// serve it. Runs under commitMu.
func (d *DAG) requestMissingFrontier(round uint64) {
	if d.vertexFetcher == nil {
		return
	}

	// TODO: the frontier walk re-runs over the whole forward frontier on every stalled
	// tick with no backoff (the tracked I6 delivery-gap / BFS-cost follow-up); bound
	// the re-walk cost once the fetch protocol grows a backoff.
	missing := d.store.missingFrontierAbove(round)
	missing = append(missing, d.pendingMissingParents()...)
	if len(missing) == 0 {
		return
	}

	d.vertexFetcher.FetchVertices(missing)
}

// requestDeepGapRange asks peers for the whole span of vertices between the commit
// cursor and the highest buffered round when that gap is deep. A far-behind validator
// receives a distant frontier by gossip and buffers it, but the frontier cannot
// promote until the block of rounds beneath it is filled; those rounds never arrive by
// gossip (forward gossip does not re-push old vertices) and the single-layer frontier
// walk surfaces only one round per stalled tick, so a deep gap closes over minutes. One
// range request closes it in a few round-trips instead. It is a no-op when no fetcher is
// wired or the gap is shallow; the fetcher deduplicates an identical range already in
// flight, so it retries safely each stalled tick. Runs under commitMu.
func (d *DAG) requestDeepGapRange(cursor uint64) {
	if d.vertexFetcher == nil {
		return
	}

	highest := d.highestPendingRound()
	if highest <= cursor || highest-cursor <= deepGapRangeThreshold {
		return
	}

	d.vertexFetcher.FetchRange(cursor, highest)
}

// requestMissingAncestors hands the anchor's absent causal ancestry to the vertex
// fetcher in one pass. It walks the anchor's history through the store AND the pending
// buffer (missingCausalAncestry), so the whole known depth is requested at once rather
// than a single frontier layer, and vertices already buffered are never re-requested.
// The fetcher is asynchronous, so this returns without blocking the commit loop on
// network I/O; a fetched root re-enters through AddVertex, its cascade flushes the
// pending buffer, and the completed batch is picked up on a later tick. Runs under
// commitMu.
func (d *DAG) requestMissingAncestors(anchor Hash) {
	missing, _ := d.missingCausalAncestry(anchor)
	d.fetchMissing(missing)
}

// fetchMissing hands a set of absent hashes to the vertex fetcher. It is a no-op when
// no fetcher is wired (nil-safe) or nothing is missing, centralizing both guards for
// the causal-stall recovery path. Each hash rides its own bounded request message, so
// the walk's breadth is fetched in parallel with no per-message size limit to chunk.
// Runs under commitMu.
func (d *DAG) fetchMissing(hashes []Hash) {
	if d.vertexFetcher == nil || len(hashes) == 0 {
		return
	}

	d.vertexFetcher.FetchVertices(hashes)
}

// advanceCommitCursor moves the persisted commit cursor past the decided round and,
// when that round is an epoch boundary, transitions the epoch. It runs inside the
// ledger round commitNextRound opened, so the cursor lands together with everything
// the round changed: a crash leaves either the old cursor and the old state, or both
// new ones, never a cursor in epoch k beside the holders of k-1. Off a boundary the
// epoch state is unchanged, so it is not rewritten.
func (d *DAG) advanceCommitCursor(round uint64) {
	d.lastCommitted = round + 1

	// The LIVE validator set rides every batch, so a restart rebuilds total_bonded and
	// each validator's stake and reward coin from the last committed round rather than
	// collapsing to the founder's bare genesis self-stake. A committed bond or delegate
	// off a boundary mutates the set on an ordinary round, so persisting it only at
	// boundaries or on a regime change would lose those mutations across a restart.
	// It is encoded after the transition, which removes validators and restakes
	// rewards: encoded before, a node restarting on the boundary would bring a
	// removed validator back for good.
	if d.isEpochBoundary(round) {
		d.transitionEpoch(round)
		d.store.saveCommitCursorBatch(d.lastCommitted, append(d.epochStateKVs(), d.liveValidatorsKV()))
		d.regimeDirty = false
		d.producedDirty = false
		return
	}

	// A committed registration this round may have refrozen the genesis snapshot or
	// fired the strict latch, and a member's FIRST committed vertex grows the live
	// produced set. Persist either change atomically WITH the cursor so a restart
	// restores a consistent (cursor, regime, produced) triple: a stale produced set
	// would make the next freeze derive a different eligible set than the rest of
	// the network.
	if d.regimeDirty || d.producedDirty {
		d.store.saveCommitCursorBatch(d.lastCommitted, append(d.epochStateKVs(), d.liveValidatorsKV()))
		d.regimeDirty = false
		d.producedDirty = false
		return
	}

	// Off a boundary and with no regime/produced change, the cursor still rides the
	// batch WITH the settlement accumulators: every committed round advanced the fees
	// and per-validator liveness, and committed flags prevent re-deriving them by
	// replay, so persisting them with the cursor keeps a restart's reward mint exact
	// (C-2). The holder snapshots are unchanged here, so they are not rewritten.
	d.store.saveCommitCursorBatch(d.lastCommitted, append(d.accumulatorKVs(), d.liveValidatorsKV()))
}

// commitAnchorBatch applies the anchor's causal batch in deterministic order and
// latches full quorum on a direct certification. It returns false when the anchor's
// causal history is not fully present locally, so the caller stops and retries once
// the pending-parent buffer delivers the missing ancestor.
func (d *DAG) commitAnchorBatch(round uint64, anchor Hash) bool {
	batch, ok := d.store.causalBatch(anchor)
	if !ok {
		return false
	}

	logger.Debug("committing anchor batch", "round", round, "vertices", len(batch))
	d.applyBatch(round, batch)
	d.markQuorumIfDirect(round)

	events.AnchorCommitted(round, anchor, d.anchorProducer(anchor), len(batch))

	return true
}

// anchorProducer returns the producer of a stored vertex, or the zero hash if
// it is not present locally (defensive; the anchor is expected to be stored
// whenever commitAnchorBatch runs, since causalBatch already resolved it).
func (d *DAG) anchorProducer(hash Hash) Hash {
	v := d.store.get(hash)
	if v == nil {
		return Hash{}
	}
	return extractProducer(v)
}

// markQuorumIfDirect latches fullQuorumAchieved when a STRICT-regime round is
// certified DIRECTLY by a round-N+1 stake quorum. Gating on the strict regime is
// the deliberate seam: a relaxed round certifies on a single supporter, which is
// not a BFT quorum, so latching the production posture on it would end convergence
// early. The strict regime beginning (round >= strictStartRound) is now what makes
// this fire — the first strict direct certification. It remains the sole caller of
// markFullQuorumAchieved: without it fullQuorumAchieved never latches, production
// quorum stays relaxed, and validateVertex keeps skipping validateParents, so a
// vertex citing a fabricated parent could enter certified causal history.
func (d *DAG) markQuorumIfDirect(round uint64) {
	if d.roundIsRelaxed(round) {
		return
	}

	if verdict, _ := d.directAnchorVerdict(round); verdict == verdictCertified {
		d.markFullQuorumAchieved()
	}
}

// knownProducersAt returns the set of distinct known-validator producers among the
// given vertex hashes. Vertices from unknown producers are ignored (security).
func (d *DAG) knownProducersAt(hashes []Hash) map[Hash]bool {
	producers := make(map[Hash]bool)

	for _, h := range hashes {
		v := d.store.get(h)
		if v == nil {
			continue
		}

		producer := extractProducer(v)
		if !d.validators.Contains(producer) {
			continue
		}

		producers[producer] = true
	}

	return producers
}

// applyBatch applies every vertex of a committed anchor batch in the batch's
// deterministic (round-then-hash) order, then marks each committed so no later batch
// revisits it. commitRound is the deciding round, passed unchanged to the proof gate
// and processTransactions so epoch and proof selection match the prior per-round
// path. Before applying, verifyRoundProofs verifies the batch's BLS quorum proofs in
// one parallel pass whose per-ATX verdicts feed the sequential apply in the identical
// order, so the set of accepted ATXs is unchanged.
func (d *DAG) applyBatch(commitRound uint64, batch []Hash) {
	verdicts := d.verifyRoundProofs(commitRound, batch)
	credited := make(map[uint64]map[Hash]bool)

	for _, h := range batch {
		v := d.store.get(h)
		if v == nil {
			continue
		}

		// Anything that reached committed history gets its anchor checked once more,
		// now that this node's own commit has passed the frontier it claims.
		d.recheckCommittedAnchor(v)

		// Attribute liveness and fees to the epoch the vertex's ROUND belongs to, not
		// the epoch current when this batch commits. A vertex adjacent to a boundary is
		// committed in different batches on different nodes (as its own anchor, or swept
		// into a later one), so keying by round is what lands it in the same bucket
		// everywhere and keeps the eventual settlement identical.
		epoch := d.commitEpochForRound(v.Round())
		events.VertexCommitted(h, extractProducer(v), v.Round())
		d.creditLiveness(epoch, v, credited)
		d.epochFees[epoch] = safeAdd(d.epochFees[epoch], d.processTransactions(v, h, commitRound, verdicts).Epoch)
		d.store.markVertexCommitted(h)

		// The vertex is now committed history: its producer enters the live produced
		// set, in the same strictly cursor-ordered position on every node.
		d.recordProducedMember(extractProducer(v))
	}
}

// creditLiveness credits a vertex's producer one round of liveness in the given
// epoch's bucket. Liveness is per distinct round, not per vertex: an equivocating
// producer's vertices of one round count once, whether one batch commits them or
// several, or that producer would inflate its effective_stake x liveness reward share.
// epoch is the round-owned epoch (commitEpochForRound), so the credit lands in the same
// bucket regardless of which batch committed the vertex.
//
// credited holds, per round this batch met, the producers already credited for it. A
// round is first filled from the committed vertices, which the caller has not yet
// extended with v.
func (d *DAG) creditLiveness(epoch uint64, v *types.Vertex, credited map[uint64]map[Hash]bool) {
	producer, round := extractProducer(v), v.Round()

	if credited[round] == nil {
		credited[round] = d.store.committedProducersAt(round)
	}

	if credited[round][producer] {
		return
	}

	credited[round][producer] = true
	d.roundsProducedBucket(epoch)[producer]++
}

// roundsProducedBucket returns epoch E's per-producer liveness map, creating an empty
// one on first use so a caller can increment it directly. The caller holds commitMu.
func (d *DAG) roundsProducedBucket(epoch uint64) map[Hash]uint64 {
	bucket := d.epochRoundsProduced[epoch]
	if bucket == nil {
		bucket = make(map[Hash]uint64)
		d.epochRoundsProduced[epoch] = bucket
	}

	return bucket
}

// totalEpochFees sums every undistributed epoch fee bucket. It is the pool the fee
// path debited from coins and has not yet redistributed, so coins_total + total_bonded
// + deposits + this equals total_supply at every instant — the fingerprint reports it
// as fees-in-flight. The caller holds commitMu.
func (d *DAG) totalEpochFees() uint64 {
	var total uint64
	for _, fees := range d.epochFees {
		total = safeAdd(total, fees)
	}

	return total
}

// proofVerdicts carries the parallel proof-verification result of a round to the
// sequential apply loop. The two loops walk the round's vertices and transactions
// in the same order, so consuming one verdict per ATX with next() keeps the
// verdict aligned to its ATX. A nil verdicts pointer means proof verification is
// disabled, and next() always reports "no error".
type proofVerdicts struct {
	errs   []error // errs holds one entry per proof-bearing ATX, in committed order
	cursor int     // cursor is the index of the next proof-bearing ATX to consume
}

// next reports the verdict for the next proof-bearing ATX in committed order.
// hasProofs must mirror the apply loop's "this ATX carries proofs" test so the
// cursor advances in lockstep with the pre-pass. ATXs without proofs are not
// represented in errs and never advance the cursor, matching the pre-pass.
func (p *proofVerdicts) next(hasProofs bool) error {
	if p == nil || !hasProofs {
		return nil
	}

	if p.cursor >= len(p.errs) {
		return nil
	}

	err := p.errs[p.cursor]
	p.cursor++

	return err
}

// verifyRoundProofs runs the parallel proof gate for a round and returns the
// per-ATX verdicts the apply loop consumes. It returns nil when proof
// verification is disabled, so executeTx falls back to its no-verification path.
func (d *DAG) verifyRoundProofs(round uint64, hashes []Hash) *proofVerdicts {
	if d.verifyATXProofsBatch == nil {
		return nil
	}

	atxs := d.collectRoundProofs(hashes)
	if len(atxs) == 0 {
		return &proofVerdicts{}
	}

	return &proofVerdicts{errs: d.verifyATXProofsBatch(atxs, round)}
}

// collectRoundProofs walks the round's vertices and transactions in committed
// order and returns one fresh AttestedTransaction per proof-bearing ATX. It
// mirrors the apply loop's iteration exactly (same vertex order, same
// Transactions index, same skip conditions) so the returned slice lines up
// one-to-one with the apply loop's proof-bearing ATXs.
func (d *DAG) collectRoundProofs(hashes []Hash) []*types.AttestedTransaction {
	var atxs []*types.AttestedTransaction

	for _, h := range hashes {
		v := d.store.get(h)
		if v == nil {
			continue
		}

		for i := 0; i < v.TransactionsLength(); i++ {
			atx := new(types.AttestedTransaction)
			if !v.Transactions(atx, i) {
				continue
			}

			if reachesProofCheck(atx) {
				atxs = append(atxs, atx)
			}
		}
	}

	return atxs
}

// reachesProofCheck reports whether executeTx gets as far as consuming a proof verdict
// for atx. It mirrors executeTx exactly: a missing transaction, a refused shape and an
// overfull wrapper all return before the proof check, and an ATX with no proofs skips
// it. Keeping the predicates identical keeps the verdict cursor aligned with the apply
// loop.
func reachesProofCheck(atx *types.AttestedTransaction) bool {
	tx := atx.Transaction(nil)
	if tx == nil || atx.ProofsLength() == 0 {
		return false
	}

	return validation.ValidateShape(tx) == nil && validation.ValidateWrapper(atx) == nil
}

// processTransactions handles committed transactions from a vertex. h is the
// vertex's own hash, threaded through to executeTx so every tx.committed event
// it emits carries the vertex that carried the transaction.
// Returns the accumulated fee summary for the vertex.
func (d *DAG) processTransactions(v *types.Vertex, h Hash, commitRound uint64, verdicts *proofVerdicts) FeeSplit {
	var atx types.AttestedTransaction
	var vertexFees FeeSplit

	producer := extractProducer(v)

	for i := 0; i < v.TransactionsLength(); i++ {
		if !v.Transactions(&atx, i) {
			continue
		}

		txFees := d.executeTx(&atx, commitRound, producer, verdicts, h)
		vertexFees.Total += txFees.Total
		vertexFees.Burned += txFees.Burned
		vertexFees.Epoch += txFees.Epoch
	}

	return vertexFees
}

// executeTx checks version conflicts, deducts fees, and executes a transaction.
// Returns the fee split for this transaction (zero for a transaction rejected
// before fees are deducted — a nil, unverifiable, or shape-rejected one).
//
// verdicts carries the round's parallel proof-verification result; it is nil
// only when executeTx is driven outside the round commit loop (such as direct
// unit tests), in which case proofs are verified inline.
//
// vertexHash is the hash of the vertex that carried atx, threaded through by
// processTransactions so every tx.committed event names its carrying vertex.
func (d *DAG) executeTx(atx *types.AttestedTransaction, commitRound uint64, producer Hash, verdicts *proofVerdicts, vertexHash Hash) FeeSplit {
	tx := atx.Transaction(nil)
	if tx == nil {
		logger.Warn("tx is nil, skipping")
		return FeeSplit{}
	}

	// Defensive copy of the tx hash for every events.TxCommitted/TxExecuted call
	// below: computed once here so every terminal outcome (including the
	// duplicate-skip branch, which has no txCommitHash-derived local of its own)
	// can report it without re-deriving it.
	var txHash Hash
	if hashBytes := tx.HashBytes(); len(hashBytes) == 32 {
		copy(txHash[:], hashBytes)
	}

	funcName := string(tx.FunctionName())
	logger.Debug("processing tx", "func", funcName)

	// Shape gate: the rules every transaction must satisfy are re-checked here, on
	// every node, through the very functions client ingress runs. Ingress binds
	// polite clients only — a byzantine producer includes what it likes, and a forged
	// submission arrives wrapped in an ATX — so the rules have to hold where every
	// node agrees or they hold nowhere. It runs per transaction and never at vertex
	// level: producers include gossiped transactions without validating them, so
	// rejecting a whole vertex over one malformed body would hand any client a
	// lever to get honest vertices dropped.
	//
	// Nothing is charged. No honest node would have accepted this shape, so it
	// buys neither block space nor a version bump, and the sender's coin is not
	// touched. That is also why the gate comes first: a refusal costs its author
	// nothing, so it must not cost every node a round of signature checks.
	if err := validation.ValidateShape(tx); err != nil {
		logger.Warn("tx shape rejected", "func", funcName, "error", err)
		d.emitTransaction(tx, false, FailOps)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "malformed_shape")
		return FeeSplit{}
	}

	// The wrapper is not signed, so an overfull one is refused like a bad proof:
	// free of charge, and without recording the hash.
	if err := validation.ValidateWrapper(atx); err != nil {
		logger.Warn("tx wrapper rejected", "func", funcName, "error", err)
		d.emitTransaction(tx, false, FailAuth)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "proof_failed")
		return FeeSplit{}
	}

	// Verify BLS quorum proofs (skip genesis/singletons/creates_objects with
	// no proofs). This runs before the commit-once guard on purpose: a proof or
	// epoch failure depends on the attested-transaction wrapper (its proofs and
	// attestation epoch), not on the inner transaction, so a client that recollects
	// against the current epoch and resubmits sends the same inner transaction hash
	// with fresh proofs. Marking that hash on a proof failure would block the
	// legitimate recollect-after-grace resubmission, so a proof failure returns
	// without recording the hash.
	if err := d.proofVerdict(atx, commitRound, verdicts); err != nil {
		logger.Warn("ATX proof verification failed", "func", funcName, "error", err)
		d.emitTransaction(tx, false, FailAuth)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "proof_failed")
		return FeeSplit{}
	}

	// Commit-time authenticity: re-verify the inner transaction's sender signature
	// and hash. This runs deterministically on every node, after the proof verdict
	// is consumed (so the batch-proof cursor stays aligned) and before the
	// commit-once guard (so a forged tx cannot poison the tracker with a chosen
	// hash to censor a legitimate one). A gossiped transaction can reach commit
	// without passing local ingress validation, so authenticity must be enforced
	// here, where every node agrees. New always defaults verifyTxAuth to the real
	// verifyTxAuthenticity, so on a live node this is fail-closed by construction
	// and cannot be skipped; only unit tests with synthetic txs override it.
	if err := d.verifyTxAuth(tx); err != nil {
		logger.Warn("tx authenticity verification failed", "func", funcName, "error", err)
		d.emitTransaction(tx, false, FailAuth)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "authenticity_failed")
		return FeeSplit{}
	}

	// Sponsored-transaction expiry: a sponsor bounds its exposure to a stale signed
	// artifact with valid_until (in epochs). This runs before fee deduction so an
	// expired sponsorship never charges the sponsor's coin. A non-sponsored tx is
	// not subject to it (its absent valid_until defaults to 0).
	if !d.sponsoredTxStillValid(tx, commitRound) {
		logger.Warn("sponsored tx expired or unbounded", "func", funcName)
		d.emitTransaction(tx, false, FailExpired)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "expired_sponsorship")
		return FeeSplit{}
	}

	// Commit-once guard: a transaction can reach the commit path more than once
	// when several producers include the same gossiped transaction in their
	// vertices. The first occurrence proceeds; later occurrences are skipped so
	// object creation, fees, and validator changes are never applied twice. The
	// hash covers the mutable refs (with versions), so a legitimate retry against a
	// newer version has a different hash and is not blocked.
	txCommit, hashed := txCommitHash(tx)
	if hashed && d.tracker.wasCommitted(txCommit) {
		logger.Debug("duplicate tx skipped", "func", funcName)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "duplicate")
		return FeeSplit{}
	}

	// The versions are only checked here. They advance once every check a node can
	// make without executing has passed: advancing them earlier would let anyone
	// invalidate an object they do not own by naming it in a doomed transaction.
	current := d.tracker.checkVersions(tx)

	// The attached copies are what the pod executes on, so they must be the
	// replicated objects the transaction names, under the proofs verified above.
	// Like a proof failure, a mismatch is a defect of the wrapper, which the sender
	// never signed: anyone can wrap a transaction badly, so it returns before the
	// hash is recorded and leaves the sender free to submit it again. A version
	// conflict comes from the signed transaction itself and keeps its own verdict.
	if current {
		if err := d.checkAttachedObjects(atx, tx); err != nil {
			logger.Warn("attached objects rejected", "func", funcName, "error", err)
			d.emitTransaction(tx, false, FailAuth)
			events.TxCommitted(txHash, vertexHash, commitRound, false, "proof_failed")
			return FeeSplit{}
		}
	}

	if hashed {
		d.tracker.markCommitted(txCommit)
	}

	if !current {
		logger.Debug("version conflict", "func", funcName)
		d.emitTransaction(tx, false, FailVersion)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "version_conflict")
		return FeeSplit{}
	}

	// Protocol-level fee deduction (before execution)
	feeSplit, storageDeposit, proceed := d.deductFees(tx, atx, producer)

	// If fee deduction rejected tx (insufficient funds, invalid gas_coin, gas budget out of bounds)
	if !proceed {
		logger.Debug("fee deduction rejected", "func", funcName)
		d.emitTransaction(tx, false, FailFee)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "fee_rejected")
		return feeSplit
	}

	// A transaction that fails from here on creates no object, so nothing will lock
	// the storage deposit deductFees already debited: every failure pools it, and
	// the debited fee stays accounted.
	failedSplit := poolUnlockedStorage(feeSplit, storageDeposit)

	// Declared protocol operations (reparent, transfer, delete) apply here, on
	// every node, without pod execution, and never fall through to a pod call.
	// Routing before the ownership check is deliberate: these operations answer
	// to the cascade control model (controls/wouldCycle over parent metadata),
	// not to the direct owner field validateMutableRefOwnership reads.
	if tx.OperationsLength() > 0 {
		return d.commitDeclaredOps(tx, txHash, vertexHash, commitRound, feeSplit, storageDeposit)
	}

	// Ownership check: sender must own all mutable_ref objects
	if !d.validateMutableRefOwnership(tx) {
		logger.Warn("mutable_ref ownership rejected", "func", funcName)
		d.emitTransaction(tx, false, FailOwner)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "ownership")
		return failedSplit
	}

	// A declared deletion of an object that still has tracked children fails the
	// whole transaction before it touches anything, so the pod carve-out channel
	// can never orphan a child.
	if d.deletesParentedObject(tx) {
		logger.Debug("declared deletion of a parented object rejected", "func", funcName)
		d.emitTransaction(tx, false, FailOps)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "delete_has_children")
		return failedSplit
	}

	// A declared deletion only stands if the pod succeeds, which only the nodes that
	// execute learn. So it needs every node to execute, or the object would survive
	// on some and not on others. A replicated object is deleted by a declared
	// operation, which takes no pod.
	if tx.DeletedObjectsLength() > 0 && !d.executedByAll(tx) {
		logger.Debug("declared deletion outside global execution rejected", "func", funcName)
		d.emitTransaction(tx, false, FailOps)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "delete_not_global")
		return failedSplit
	}

	// Handle system transactions. A refused registration fails the whole
	// transaction here, before any state is touched: joining the validator set is
	// the only thing the transaction does. The verdict comes from committed bytes
	// alone, so every node reaches it identically.
	if refusal := d.handleRegisterValidator(tx, commitRound); refusal != "" {
		logger.Warn("registration rejected", "func", funcName, "reason", refusal)
		d.emitTransaction(tx, false, FailAuth)
		events.TxCommitted(txHash, vertexHash, commitRound, false, refusal)
		return failedSplit
	}

	// A refused stake operation fails the whole transaction: moving stake is all it
	// does, so reporting it applied would tell its sender their tokens moved.
	if !d.handleStakeOperation(tx, commitRound) {
		logger.Debug("stake operation rejected", "func", funcName)
		d.emitTransaction(tx, false, FailStake)
		events.TxCommitted(txHash, vertexHash, commitRound, false, "stake_rejected")
		return failedSplit
	}

	// Nothing can reject the transaction from here on, except the pod itself.
	// Only the nodes that execute learn that a pod failed, so the versions advance
	// whatever its verdict, and State.Execute keeps the stored bodies in step.
	d.tracker.advanceVersions(tx)

	d.handleDeregisterValidator(tx, commitRound)

	// Execution sharding: skip execution if not a holder of any mutable object.
	// created_objects_replication > 0 → ALL validators execute (holder unknown
	// until after execution). max_create_domains is deprecated: pod-driven
	// domain registration is retired, so it no longer forces global execution.
	// Otherwise → only holders of mutable objects execute.
	if tx.CreatedObjectsReplicationLength() == 0 && !d.shouldExecute(atx, tx) {
		logger.Debug("skipping execution (not holder)", "func", funcName)
		d.emitTransaction(tx, true, FailNone)
		events.TxCommitted(txHash, vertexHash, commitRound, true, "")
		return feeSplit
	}

	// Execute via state (objects are in AttestedTransaction)
	var success bool
	if d.executor != nil {
		// Re-serialize AttestedTransaction as standalone buffer
		atxBytes := serializeAttestedTx(atx)
		err := d.executor.Execute(atxBytes)
		success = err == nil
		if err != nil {
			logger.Error("executor error", "func", funcName, "error", err)
		}

		errorCode := ""
		if err != nil {
			errorCode = err.Error()
		}
		events.TxExecuted(txHash, success, errorCode)
	} else {
		success = true // no executor = skip execution
	}

	logger.Debug("tx completed", "func", funcName, "success", success)

	reason := FailNone
	if success {
		// Every node reaches this point with the same verdict when the transaction
		// deletes or creates anything, so the accounting below is the same everywhere.
		d.settleDeclaredDeletions(tx, txHash)
		feeSplit = poolUnlockedStorage(feeSplit, d.unusedStorage(tx, txHash, storageDeposit))
	} else {
		reason = FailRevert
		feeSplit = failedSplit
	}
	d.emitTransaction(tx, success, reason)

	commitReason := ""
	if !success {
		commitReason = "execution_error"
	}
	events.TxCommitted(txHash, vertexHash, commitRound, success, commitReason)

	return feeSplit
}

// poolUnlockedStorage folds a storage deposit that was debited but never locked
// into a fee split's epoch pool. A created-object transaction pays its storage
// deposit up front, withheld from the pool in anticipation of locking it against
// the object the pod creates. When the transaction is refused, its execution fails
// or the pod creates fewer objects than declared, nothing locks it: pooling it
// like the consumed portion keeps the full debited fee accounted, so the supply
// identity does not leak the storage component in the deflationary direction.
//
// The verdict must be the same on every node. A transaction that creates objects is
// executed by all of them, on singletons they all hold and on the attached copies of
// everything else: checkAttachedObjects refuses one that names a replicated object
// without attaching it, which its holders alone could hand to the pod.
func poolUnlockedStorage(split FeeSplit, storage uint64) FeeSplit {
	split.Total = safeAdd(split.Total, storage)
	split.Epoch = safeAdd(split.Epoch, storage)

	return split
}

// unusedStorage returns the part of a withheld storage deposit that no object
// locked: a transaction pays for every object it declares, and its pod may create
// fewer. The tracker holds each created object's deposit, on every node. A free
// transaction withholds nothing, so its declared creations, whose number only the size
// of the transaction bounds, are not looked up.
func (d *DAG) unusedStorage(tx *types.Transaction, txHash Hash, withheld uint64) uint64 {
	if withheld == 0 {
		return 0
	}

	var locked uint64
	for i := 0; i < tx.CreatedObjectsReplicationLength(); i++ {
		locked = safeAdd(locked, d.tracker.getFees(types.CreatedObjectID(txHash, uint32(i))))
	}

	if locked >= withheld {
		return 0
	}

	return withheld - locked
}

// settleDeclaredDeletions runs the deposit accounting for every object the
// transaction declares deleted, once per object, on every node. The declared set
// (tx.deleted_objects) is intersected with the mutable_refs validateMutableRefOwnership
// already verified are owned by the sender, so only an owned, referenced object is
// settled — a tampered ID for an object the sender does not reference is ignored.
// The caller has already refused a deletion that would orphan a child
// (deletesParentedObject) or that some nodes could not observe (executedByAll), and
// runs this once the pod has succeeded: a failed call deletes nothing.
func (d *DAG) settleDeclaredDeletions(tx *types.Transaction, txHash Hash) {
	if d.coinStore == nil {
		return
	}

	gasCoinID, hasGasCoin := txGasCoinID(tx)
	for _, id := range ownedDeletedRefs(tx) {
		refund := d.settleDeletion(id, gasCoinID, hasGasCoin)
		events.ObjectDeleted(id, txHash, refund)
	}
}

// deletesParentedObject reports whether the transaction declares deleted an
// object that still has tracked children. Such a deletion rejects the whole
// transaction, exactly as the declared-operation delete does, so neither channel
// can orphan a child.
func (d *DAG) deletesParentedObject(tx *types.Transaction) bool {
	for _, id := range ownedDeletedRefs(tx) {
		if d.tracker.childCount(id) != 0 {
			return true
		}
	}

	return false
}

// executedByAll reports whether every node executes the transaction, whatever it
// holds: the transaction creates objects, or names nothing but singletons as
// mutable. A reference by domain name says nothing of its target's replication, so
// it does not qualify. The state layer holds the deletions a pod returns to the
// same rule.
func (d *DAG) executedByAll(tx *types.Transaction) bool {
	if tx.CreatedObjectsReplicationLength() > 0 {
		return true
	}

	var ref types.ObjectRef
	for i := 0; i < tx.MutableRefsLength(); i++ {
		if !tx.MutableRefs(&ref, i) {
			return false
		}

		if id, ok := mutableRefID(&ref); !ok || d.tracker.getReplication(id) > 0 {
			return false
		}
	}

	return true
}

// ownedDeletedRefs returns the IDs a transaction both declares deleted and
// references mutably, deduplicated and in mutable-ref order. Intersecting the
// declared set with the mutable refs (already verified sender-owned) drops a
// tampered ID for an object the sender does not reference.
func ownedDeletedRefs(tx *types.Transaction) []Hash {
	deleted := declaredDeletedSet(tx)
	if len(deleted) == 0 {
		return nil
	}

	var targets []Hash
	var ref types.ObjectRef
	for i := 0; i < tx.MutableRefsLength(); i++ {
		if !tx.MutableRefs(&ref, i) {
			continue
		}

		id, ok := mutableRefID(&ref)
		if !ok || !deleted[id] {
			continue
		}

		delete(deleted, id) // single-shot per object within this transaction
		targets = append(targets, id)
	}

	return targets
}

// settleDeletion releases a deleted object's storage deposit from the
// network-uniform tracker and fully accounts it: refund storageRefundBPS to the
// gas coin (raising coins_total) and burn the remainder from total_supply, or burn
// the whole deposit when there is no gas coin. Removing the tracker entry shrinks
// the deposits term of the supply identity by the same amount on every node, so
// the identity never overstates the coins backing it. It returns the refunded
// amount. The burn is gated on the refund landing, so a missing coin burns the
// whole deposit rather than leaking the refund out of supply. This is the single
// settlement point for both deletion channels (the declared op and the
// pod-driven carve-out), so it is also the single point that feeds the index's
// RemoveObject.
func (d *DAG) settleDeletion(objID, gasCoinID Hash, hasGasCoin bool) uint64 {
	deposit := d.tracker.getFees(objID)
	d.tracker.deleteObject(objID)

	if d.indexer != nil {
		d.indexer.RemoveObject(objID)
	}

	if deposit == 0 {
		return 0
	}

	params := d.mustFeeParams() // fail loud: see mustFeeParams

	if !hasGasCoin || params.StorageRefundBPS == 0 {
		d.coinStore.SubSupply(deposit) // no recipient: burn the full locked deposit
		events.SupplyBurned(deposit, "deletion")
		return 0
	}

	refund := deposit * params.StorageRefundBPS / bpsMax
	burned := deposit - refund

	// creditCoin also raises coins_total; gate the burn on it landing so a missing
	// coin burns the whole deposit rather than reducing supply while the refund
	// never reaches a coin.
	if err := creditCoin(d.coinStore, gasCoinID, refund); err != nil {
		d.coinStore.SubSupply(deposit)
		events.SupplyBurned(deposit, "deletion")
		return 0
	}

	d.coinStore.SubSupply(burned)
	events.DepositRefunded(objID, gasCoinID, refund)
	events.SupplyBurned(burned, "deletion")

	return refund
}

// declaredDeletedSet reads the transaction's deleted_objects field (concatenated
// 32-byte IDs) into a set. Trailing bytes that do not fill a full ID are ignored,
// matching the tolerant decode the execution path uses.
func declaredDeletedSet(tx *types.Transaction) map[Hash]bool {
	data := tx.DeletedObjectsBytes()
	const idSize = 32
	if len(data) < idSize {
		return nil
	}

	set := make(map[Hash]bool, len(data)/idSize)
	for i := 0; i+idSize <= len(data); i += idSize {
		var id Hash
		copy(id[:], data[i:i+idSize])
		set[id] = true
	}

	return set
}

// mutableRefID returns the 32-byte object ID of a mutable ref, or ok=false for a
// domain ref (no ID) or a malformed ID.
func mutableRefID(ref *types.ObjectRef) (Hash, bool) {
	idBytes := ref.IdBytes()
	if len(idBytes) != 32 {
		return Hash{}, false
	}

	var id Hash
	copy(id[:], idBytes)
	return id, true
}

// txGasCoinID returns the transaction's 32-byte gas coin ID and whether one is set.
func txGasCoinID(tx *types.Transaction) (Hash, bool) {
	b := tx.GasCoinBytes()
	if len(b) != 32 {
		return Hash{}, false
	}

	var id Hash
	copy(id[:], b)
	return id, true
}

// proofVerdict returns the proof-verification verdict for one ATX. An ATX with no
// proofs is always accepted (genesis/singletons), exactly as before. When the
// round was verified in parallel, the verdict is read from verdicts in committed
// order so it lines up with this ATX. When verdicts is nil (direct unit-test
// calls outside the round loop), it falls back to the inline single verifier so
// the verdict is still identical to the sequential implementation.
func (d *DAG) proofVerdict(atx *types.AttestedTransaction, commitRound uint64, verdicts *proofVerdicts) error {
	hasProofs := atx.ProofsLength() > 0

	if verdicts != nil {
		return verdicts.next(hasProofs)
	}

	if d.verifyATXProofs != nil && hasProofs {
		return d.verifyATXProofs(atx, commitRound)
	}

	return nil
}

// deductFees performs protocol-level fee deduction from gas_coin.
// Returns the fee split, the storage deposit that was debited but withheld from
// the pool, and whether the tx should proceed. The storage deposit is nonzero
// only on the fully-covered created-object path, where it is normally locked
// against the object the pod creates; the caller pools it instead when execution
// creates no object, so the debited fee never leaks from the supply identity.
// proceed=true means fees were successfully handled (or no coin store is wired).
// proceed=false means tx must be rejected (missing/invalid gas_coin, a gas budget
// out of bounds, insufficient funds).
func (d *DAG) deductFees(tx *types.Transaction, atx *types.AttestedTransaction, producer Hash) (FeeSplit, uint64, bool) {
	if d.coinStore == nil {
		return FeeSplit{}, 0, true
	}

	params := d.mustFeeParams() // fail loud: see mustFeeParams

	// The declared budget is what the pod may consume on every node that executes,
	// so it is bounded for every transaction, the fee-exempt ones included.
	if gas := tx.MaxGas(); gas < params.MinGas || gas > params.MaxGas {
		logger.Warn("max_gas out of bounds", "max_gas", gas, "min_gas", params.MinGas, "cap", params.MaxGas)
		return FeeSplit{}, 0, false
	}

	// No gas coin: reject, unless this is a validator-set-management action.
	// Genesis is seeded state and protocol actions (issuance, reward crediting,
	// slashing) are not transactions, so every user transaction must reference a
	// funded gas coin. Validator (de)registration is a network-formation action,
	// not a value transaction: a joining validator has no coin yet, and its
	// authenticity is already enforced at commit, so it is exempt here.
	gasCoinBytes := tx.GasCoinBytes()
	if len(gasCoinBytes) != 32 {
		if d.isRegisterValidatorTx(tx) || d.isDeregisterValidatorTx(tx) {
			return FeeSplit{}, 0, true
		}

		return FeeSplit{}, 0, false
	}

	var gasCoinID [32]byte
	copy(gasCoinID[:], gasCoinBytes)

	// Validate gas_coin ownership: must belong to sender
	if err := d.validateGasCoin(tx, gasCoinID); err != nil {
		logger.Warn("gas coin validation failed", "error", err)
		return FeeSplit{}, 0, false
	}

	// Split the fee: the consumed part (compute, transit, domain and the declared
	// operations' flat fees and rent) feeds the pool; storage is the object's
	// locked deposit, debited from the coin but never pooled.
	consumed, storage := d.calculateTxFeeSplit(tx, atx)
	fee := consumed + storage
	if fee == 0 {
		return FeeSplit{}, 0, true
	}

	// Deduct consumed+storage from gas_coin in one debit.
	deducted, fullyCovered, err := deductCoinFee(d.coinStore, gasCoinID, fee)
	if err != nil {
		logger.Warn("fee deduction failed", "error", err)
		return FeeSplit{}, 0, false
	}

	txHash, _ := txCommitHash(tx)
	events.FeesDeducted(txHash, gasCoinID, deducted, fullyCovered)

	// If insufficient funds: the coin was drained of whatever it held, and that
	// taken amount left the coin, so it is pooled like any consumed fee instead of
	// vanishing from the accounted supply. The tx itself is still rejected, and
	// no object is created, so there is no withheld storage deposit to report.
	if !fullyCovered {
		return FeeSplit{Total: fee, Epoch: deducted}, 0, false
	}

	// Pool only the consumed portion; the storage deposit stays withheld, locked
	// against the created object on success or pooled by the caller on failure.
	return SplitFee(consumed, *params), storage, true
}

// calculateTxFeeSplit splits a transaction's fee into the consumed portion (fed
// to the epoch reward pool) and the storage portion (locked in the created
// objects as a refundable deposit, never pooled). Declared-operation fees, a
// domain lease's rent included, are consumed: a lease buys epochs of service
// from the validators the pool pays, not an asset to be refunded. The storage
// term sums StorageDeposit over the created objects using the SAME live
// validator count state.computeStorageDeposit reads, so the debited storage
// equals the stamped deposit and total_supply is unchanged at create time.
func (d *DAG) calculateTxFeeSplit(tx *types.Transaction, atx *types.AttestedTransaction) (consumed, storage uint64) {
	params := d.mustFeeParams() // fail loud: see mustFeeParams

	totalValidators := d.validators.Len()
	for _, rep := range extractCreatedObjectsReplication(tx) {
		storage = safeAdd(storage, StorageDeposit(rep, totalValidators, params.StorageFee, params.IndexEntryFee))
	}

	full := d.calculateTxFee(tx, atx)
	if full < storage {
		return 0, full // defensive: never let storage exceed the full fee
	}

	return full - storage, storage
}

// sponsoredTxStillValid reports whether a sponsored transaction may commit at the
// given round, enforcing its valid_until bound. A sponsored tx (fee_payer present)
// MUST carry a nonzero valid_until and may commit only while valid_until is at
// least the round's commit epoch. The boundary round k*epochLength is committed
// before transitionEpoch increments currentEpoch, so commitEpochForRound maps it
// to epoch k-1 (handled there), keeping this check exact across all validators. A
// non-sponsored transaction never reads valid_until and is always valid here.
func (d *DAG) sponsoredTxStillValid(tx *types.Transaction, commitRound uint64) bool {
	if !isSponsored(tx) {
		return true
	}

	validUntil := tx.ValidUntil()
	if validUntil == 0 {
		return false
	}

	return validUntil >= d.commitEpochForRound(commitRound)
}

// validateGasCoin checks that the gas_coin exists, is a coin, and belongs to sender.
func (d *DAG) validateGasCoin(tx *types.Transaction, gasCoinID [32]byte) error {
	data := d.coinStore.GetObject(gasCoinID)
	if data == nil {
		return fmt.Errorf("gas coin not found: %x", gasCoinID[:8])
	}

	if _, err := readCoinBalance(data); err != nil {
		return fmt.Errorf("gas coin:\n%w", err)
	}

	// The gas coin must belong to whoever pays: the fee_payer for a sponsored
	// transaction, the sender for a self-paid one. The fee_payer is already bound
	// into the body hash and its signature verified at commit, so this cannot be
	// pointed at a victim's coin without that victim having signed.
	owner, err := readCoinOwner(data)
	if err != nil {
		return err
	}

	payerBytes := tx.SenderBytes()
	if isSponsored(tx) {
		payerBytes = tx.FeePayerBytes()
	}

	if len(payerBytes) != 32 {
		return fmt.Errorf("invalid gas payer length: %d", len(payerBytes))
	}

	var payer [32]byte
	copy(payer[:], payerBytes)

	if owner != payer {
		return fmt.Errorf("gas coin owner mismatch: owner=%x payer=%x", owner[:8], payer[:8])
	}

	return nil
}

// validateMutableRefOwnership checks that all mutable refs are owned by the sender.
// Returns false if any mutable ref is not owned by the sender.
//
// The verdict decides whether versions advance, so it must be identical on every
// node. Each ref's owner is therefore read from the tracker, which every node
// maintains for every object, and never from an object body: a replicated body
// lives only on its holders, and the copy a transaction carries is whatever its
// submitter put there.
func (d *DAG) validateMutableRefOwnership(tx *types.Transaction) bool {
	count := tx.MutableRefsLength()
	if count == 0 || d.coinStore == nil {
		return true
	}

	sender, ok := hash32(tx.SenderBytes())
	if !ok {
		return false
	}

	var ref types.ObjectRef

	for i := 0; i < count; i++ {
		tx.MutableRefs(&ref, i)

		if !d.mutableRefOwnedBy(&ref, sender) {
			return false
		}
	}

	return true
}

// mutableRefOwnedBy reports whether one mutable ref is rooted directly at
// sender's key. A domain ref carries no object ID and is accepted (its ownership
// is enforced elsewhere). An object nested under another object is refused, even
// to the key its parent chain ends at: a pod call reaches top-level objects only.
func (d *DAG) mutableRefOwnedBy(ref *types.ObjectRef, sender Hash) bool {
	objectID, ok := mutableRefID(ref)
	if !ok {
		// Domain refs have no ID — nothing to own here.
		return len(ref.Domain()) > 0
	}

	kind, owner, tracked := d.tracker.getParent(objectID)
	if !tracked {
		logger.Warn("mutable ref not found", "id_prefix", objectID[:4])
		return false
	}

	if kind != keyRootKind || owner != sender {
		logger.Warn("mutable ref ownership mismatch",
			"id_prefix", objectID[:4],
			"owner_prefix", owner[:4],
			"sender_prefix", sender[:4],
		)
		return false
	}

	return true
}

// calculateTxFee computes the total fee from transaction header fields.
func (d *DAG) calculateTxFee(tx *types.Transaction, atx *types.AttestedTransaction) uint64 {
	// Build mutable refs for replication ratio
	mutableRefs := extractMutableObjectRefs(tx, atx)

	// Count standard objects (non-singletons in read + mutable refs)
	readRefs := extractReadObjectRefs(tx, atx)
	allRefs := append(mutableRefs, readRefs...)
	standardCount := CountStandardObjects(allRefs)

	// Build created objects replication slice
	createdReps := extractCreatedObjectsReplication(tx)

	// Calculate replication ratio
	totalValidators := d.validators.Len()
	repNum, repDenom := ReplicationRatio(
		mutableRefs,
		len(createdReps),
		d.computeHolders,
		totalValidators,
	)

	// Declared operations are priced from the header. A transaction that carries
	// them and no pod call runs no metered code, so it pays the flat min_gas
	// compute term; one carrying both is a mixed transaction, rejected at commit
	// but charged for the execution its holders were asked to run.
	ops := genesis.ExtractOperations(tx)

	return CalculateFee(
		tx.MaxGas(),
		repNum, repDenom,
		standardCount,
		createdReps,
		ops,
		len(ops) > 0 && !txHasPodCall(tx),
		totalValidators,
		*d.feeParams,
	)
}

// extractMutableObjectRefs builds ObjectRef slice from tx mutable refs + ATX replication map.
func extractMutableObjectRefs(tx *types.Transaction, atx *types.AttestedTransaction) []ObjectRef {
	count := tx.MutableRefsLength()
	if count == 0 {
		return nil
	}

	repMap := buildReplicationMap(atx)
	refs := make([]ObjectRef, 0, count)
	var ref types.ObjectRef

	for i := 0; i < count; i++ {
		if !tx.MutableRefs(&ref, i) {
			continue
		}

		idBytes := ref.IdBytes()
		if len(idBytes) != 32 {
			continue
		}

		var id [32]byte
		copy(id[:], idBytes)

		replication := uint16(0)
		if rep, found := repMap[id]; found {
			replication = rep
		}

		refs = append(refs, ObjectRef{ID: id, Replication: replication})
	}

	return refs
}

// extractReadObjectRefs builds ObjectRef slice from tx read refs + ATX replication map.
func extractReadObjectRefs(tx *types.Transaction, atx *types.AttestedTransaction) []ObjectRef {
	count := tx.ReadRefsLength()
	if count == 0 {
		return nil
	}

	repMap := buildReplicationMap(atx)
	refs := make([]ObjectRef, 0, count)
	var ref types.ObjectRef

	for i := 0; i < count; i++ {
		if !tx.ReadRefs(&ref, i) {
			continue
		}

		idBytes := ref.IdBytes()
		if len(idBytes) != 32 {
			continue
		}

		var id [32]byte
		copy(id[:], idBytes)

		replication := uint16(0)
		if rep, found := repMap[id]; found {
			replication = rep
		}

		refs = append(refs, ObjectRef{ID: id, Replication: replication})
	}

	return refs
}

// extractCreatedObjectsReplication reads the created_objects_replication vector from tx.
func extractCreatedObjectsReplication(tx *types.Transaction) []uint16 {
	count := tx.CreatedObjectsReplicationLength()
	if count == 0 {
		return nil
	}

	reps := make([]uint16, count)
	for i := 0; i < count; i++ {
		reps[i] = tx.CreatedObjectsReplication(i)
	}

	return reps
}

// shouldExecute returns true if this node should execute the transaction.
// A node executes if it is a holder of at least one object in MutableRefs.
// Singletons (replication=0, not in ATX objects) are held by all validators.
func (d *DAG) shouldExecute(atx *types.AttestedTransaction, tx *types.Transaction) bool {
	if d.isHolder == nil {
		return true
	}

	replicationMap := buildReplicationMap(atx)

	var ref types.ObjectRef
	for i := 0; i < tx.MutableRefsLength(); i++ {
		if !tx.MutableRefs(&ref, i) {
			continue
		}

		idBytes := ref.IdBytes()
		if len(idBytes) != 32 {
			continue
		}

		var objectID [32]byte
		copy(objectID[:], idBytes)

		replication, found := replicationMap[objectID]
		if !found {
			replication = 0
		}

		if d.isHolder(objectID, replication) {
			return true
		}
	}

	return tx.MutableRefsLength() == 0
}

// buildReplicationMap extracts objectID → replication from ATX objects vector.
func buildReplicationMap(atx *types.AttestedTransaction) map[[32]byte]uint16 {
	count := atx.ObjectsLength()
	if count == 0 {
		return nil
	}

	m := make(map[[32]byte]uint16, count)
	var obj types.Object

	for i := 0; i < count; i++ {
		if !atx.Objects(&obj, i) {
			continue
		}

		idBytes := obj.IdBytes()
		if len(idBytes) != 32 {
			continue
		}

		var id [32]byte
		copy(id[:], idBytes)
		m[id] = obj.Replication()
	}

	return m
}

// handleRegisterValidator checks if TX is register_validator and adds the validator.
// The validator pubkey is taken from tx.Sender (matching the Rust pod behavior).
// Network addresses are parsed from tx.Args.
//
// It returns the reason the whole transaction must be failed for: args that are
// not a registration's, an address that is empty or too long (a validator nobody
// can reach would still be elected to hold objects), no BLS public key the sender
// proves possession of (verifiedRegistrationBLSKey), or a departure of the sender
// that is not complete yet. Only the length of the address is judged: how an
// address parses depends on the version of the library, and every node must reach
// the same verdict. Every other outcome, including "this is not a registration at
// all", returns an empty reason and leaves the transaction's fate to the rest of
// the commit path.
func (d *DAG) handleRegisterValidator(tx *types.Transaction, commitRound uint64) string {
	if !d.isRegisterValidatorTx(tx) {
		return ""
	}

	sender := tx.SenderBytes()
	if len(sender) != 32 {
		return ""
	}

	var pubkey Hash
	copy(pubkey[:], sender)

	// Parse network address, BLS pubkey and its proof of possession from the args
	quicAddr, blsPubkeyBytes, blsPoP, wellFormed := genesis.DecodeRegisterValidatorArgs(tx.ArgsBytes())
	if !wellFormed || quicAddr == "" || len(quicAddr) > genesis.MaxAddressLength {
		return reasonMalformedArgs
	}

	blsPubkey, proven := verifiedRegistrationBLSKey(pubkey, blsPubkeyBytes, blsPoP)
	if !proven {
		return reasonBLSPoPInvalid
	}

	if d.pendingRemovals[pubkey] {
		return reasonValidatorLeaving
	}

	// Read committed membership BEFORE recordCommittedMember below admits pubkey
	// to it. A node that optimistically self-added its own registration to the
	// LIVE validator set (cmd/node/registration.go selfAddToValidatorSet, called
	// before the registration it just submitted ever commits) sees isNew=false
	// from validators.Add below for THIS SAME committed transaction, while every
	// other node sees isNew=true — an asymmetric epochAdditions bookkeeping
	// (the fingerprint hashes epochAdditions verbatim, so
	// this alone forks the checksum from the moment a second validator joins).
	// committedMembers is admitted ONLY through this committed-only path, never
	// through an optimistic self-add (recordCommittedMember's own guarantee), so
	// "was already a committed member" is identical on every node and is the
	// correct gate for epochAdditions instead of the live-set isNew.
	wasCommittedMember := d.committedMembers[pubkey]

	isNew := d.validators.Add(pubkey, quicAddr, blsPubkey)
	events.ValidatorRegistered(pubkey, quicAddr)

	// Admit the validator to the committed member set and refresh the genesis regime.
	// This is the committed-only path (never an optimistic self-add), so the frozen
	// genesis snapshot and the strict latch derive identically on every node (I7).
	d.recordCommittedMember(pubkey, commitRound)

	d.setRewardCoinFromArgs(tx, pubkey)

	// Track mid-epoch additions for churn limiting. Gated on committed membership
	// (wasCommittedMember, captured above), not the live-set isNew: every node
	// agrees on which registrations were already committed, regardless of any
	// node's own optimistic self-add.
	if !wasCommittedMember && d.epochLength > 0 {
		d.epochAdditions = append(d.epochAdditions, pubkey)
	}

	// Retry pending vertices — some may be from this newly registered producer.
	// Run async to avoid blocking the commit path. isNew (the live-set add) is the
	// right gate here: it fires whenever THIS node's local set actually gained the
	// producer just now, whether via this commit or (having already gained it
	// through an earlier optimistic self-add) not at all — a redundant retry on a
	// node that already knew the producer is harmless, so no symmetry is required.
	if isNew {
		go d.processPendingVertices()
	}

	// Enter transition immediately when minValidators is reached.
	// This prevents producing vertices with cross-references before transition
	// parent filtering kicks in.
	if d.minValidators > 0 && d.validators.Len() >= d.minValidators {
		d.enterTransition(commitRound)
	}

	return ""
}

// setRewardCoinFromArgs designates the validator's reward coin from committed,
// network-uniform transaction data alone: an explicit reward-coin arg when present,
// else the transaction's declared gas coin. It never reads the live coin store, so
// every node designates the identical coin regardless of when it applies the
// registration, and the designation cannot diverge between a live commit and a
// replay. When neither input is present the reward coin is left zero: the coinless
// path compounds the validator's reward into its self-stake deterministically (the
// epoch split skips the liquid credit with a warning rather than failing the epoch).
func (d *DAG) setRewardCoinFromArgs(tx *types.Transaction, pubkey Hash) {
	if coin, ok := genesis.DecodeRegisterValidatorRewardCoin(tx.ArgsBytes()); ok {
		d.validators.SetRewardCoin(pubkey, coin)
		return
	}

	if coin, ok := declaredGasCoin(tx); ok {
		d.validators.SetRewardCoin(pubkey, coin)
	}
}

// declaredGasCoin returns the transaction's declared gas coin id when it is a full
// 32-byte id. It reads only committed transaction bytes — never the live coin store —
// so the reward-coin designation it feeds is identical on every node.
func declaredGasCoin(tx *types.Transaction) (Hash, bool) {
	gasCoinBytes := tx.GasCoinBytes()
	if len(gasCoinBytes) != 32 {
		return Hash{}, false
	}

	var coinID Hash
	copy(coinID[:], gasCoinBytes)

	return coinID, true
}

// handleDeregisterValidator checks if TX is deregister_validator and marks for removal.
// The validator stays active until the next epoch boundary.
func (d *DAG) handleDeregisterValidator(tx *types.Transaction, commitRound uint64) {
	if !d.isDeregisterValidatorTx(tx) {
		return
	}

	sender := tx.SenderBytes()
	if len(sender) != 32 {
		return
	}

	var pubkey Hash
	copy(pubkey[:], sender)

	d.pendingRemovals[pubkey] = true
	events.ValidatorDeregistered(pubkey)

	logger.Info("validator deregistration pending",
		"pubkey_prefix", pubkey[:4],
		"commitRound", commitRound,
	)
}

// handleStakeOperation applies a transaction that calls one of the system pod's
// stake functions and reports whether it may stand. Any other transaction passes
// untouched. A stake operation carries its coin and nothing else: anything more
// could still make the pod fail once the stake has moved.
func (d *DAG) handleStakeOperation(tx *types.Transaction, commitRound uint64) bool {
	isStakeOp := d.isBondTx(tx) || d.isUnbondTx(tx) || d.isDelegateTx(tx) || d.isUndelegateTx(tx)
	if !isStakeOp || d.coinStore == nil {
		return true
	}

	if !carriesOnlyItsCoin(tx) {
		return false
	}

	if d.handleBond(tx) {
		// A committed bond may complete the bootstrap stake — the last committed member
		// gaining a non-zero self-stake — so refresh the genesis regime to re-freeze the
		// snapshot with the new stake and arm the strict latch. The registration path
		// refreshes on membership; this refreshes on stake, so the latch observes bonds
		// that land after every member is already registered.
		d.refreezeGenesisRegime(commitRound)
		return true
	}

	return d.handleUnbond(tx) || d.handleDelegate(tx) || d.handleUndelegate(tx)
}

// carriesOnlyItsCoin reports whether a transaction references one object by ID, the
// coin its stake moves to or from, and creates and deletes nothing.
func carriesOnlyItsCoin(tx *types.Transaction) bool {
	if tx.CreatedObjectsReplicationLength() > 0 || tx.DeletedObjectsLength() > 0 || tx.ReadRefsLength() > 0 {
		return false
	}

	var ref types.ObjectRef

	return tx.MutableRefsLength() == 1 && tx.MutableRefs(&ref, 0) && len(ref.Domain()) == 0
}

// handleBond applies a bond transaction: it strictly debits the staked coin and
// raises the sender's self-stake. The staked coin is the transaction's first
// mutable_ref (its ownership is validated upstream by validateMutableRefOwnership).
// Returns true when the bond was applied. The debit is strict: an under-funded
// bond is rejected without touching the coin (it never uses deductCoinFee, which
// zeroes a coin on shortfall).
func (d *DAG) handleBond(tx *types.Transaction) bool {
	sender, coinID, amount, ok := d.parseStakeTx(tx, d.isBondTx)
	if !ok {
		return false
	}

	current := d.validators.Get(sender)
	if current == nil {
		return false
	}

	newStake := safeAdd(current.SelfStake, amount)
	if newStake < d.minStake {
		logger.Warn("bond below minimum stake", "new_stake", newStake, "min_stake", d.minStake)
		return false
	}

	if !d.strictDebit(coinID, amount) {
		return false
	}

	d.validators.SetSelfStake(sender, newStake)
	events.StakeBonded(sender, coinID, amount)
	return true
}

// handleUnbond applies an unbond transaction: it lowers the sender's self-stake
// and credits the amount back to the coin (the first mutable_ref). Returns true
// when applied. TODO: enforce an unbonding delay (the withdrawn stake should stay
// locked and slashable for a period, finalized with slashing in spec §10).
func (d *DAG) handleUnbond(tx *types.Transaction) bool {
	sender, coinID, amount, ok := d.parseStakeTx(tx, d.isUnbondTx)
	if !ok {
		return false
	}

	current := d.validators.Get(sender)
	if current == nil || current.SelfStake < amount {
		return false
	}

	// Minimum-stake floor: a full exit (down to exactly 0) is allowed, but an
	// unbond that would leave a POSITIVE self-stake below minStake is rejected, so
	// a registered validator can never sit beneath the floor handleBond enforces.
	remaining := current.SelfStake - amount
	if d.minStake > 0 && remaining > 0 && remaining < d.minStake {
		logger.Warn("unbond would leave sub-minimum stake",
			"remaining", remaining, "min_stake", d.minStake)
		return false
	}

	if err := creditCoin(d.coinStore, coinID, amount); err != nil {
		logger.Warn("unbond credit failed", "error", err)
		return false
	}

	d.validators.SetSelfStake(sender, current.SelfStake-amount)
	events.StakeUnbonded(sender, coinID, amount)
	return true
}

// handleDelegate applies a delegate transaction atomically: it validates the
// target validator is known, not jailed and not leaving, strictly debits the
// delegator's coin (the first mutable_ref) by amount, adds it to the delegator's
// stake position with that validator, created on the first delegation, and raises
// the validator's delegated total — all or nothing. The delegated total is never
// raised without a funded position. A departure waits for the delegators to
// withdraw, so taking new ones would let anyone hold it back with one token.
// Returns true when the delegation was applied.
func (d *DAG) handleDelegate(tx *types.Transaction) bool {
	delegator, coinID, validator, amount, ok := d.parseDelegateTx(tx, d.isDelegateTx, true)
	if !ok {
		return false
	}

	target := d.validators.Get(validator)
	if target == nil || target.Jailed || d.pendingRemovals[validator] {
		return false
	}

	if !d.strictDebit(coinID, amount) {
		return false
	}

	posID := DelegationID(delegator, validator)
	current, _ := d.readDelegationAmount(posID, validator) // zero when there is no position yet

	d.coinStore.SetObject(buildDelegationObject(delegator, validator, safeAdd(current, amount)))
	d.validators.AddDelegated(validator, amount)

	events.StakeDelegated(validator, posID, amount)
	return true
}

// handleUndelegate applies an undelegate transaction: it reads the delegator's
// stake position, destroys it, credits the principal back to the coin (the first
// mutable_ref), and lowers the validator's delegated total. Returns true when
// applied. TODO: enforce an unbonding delay (the withdrawn delegation should stay
// locked and slashable for a period, finalized with slashing in spec §10).
func (d *DAG) handleUndelegate(tx *types.Transaction) bool {
	delegator, coinID, validator, _, ok := d.parseDelegateTx(tx, d.isUndelegateTx, false)
	if !ok {
		return false
	}

	posID := DelegationID(delegator, validator)
	amount, ok := d.readDelegationAmount(posID, validator)
	if !ok {
		return false
	}

	if err := creditCoin(d.coinStore, coinID, amount); err != nil {
		logger.Warn("undelegate credit failed", "error", err)
		return false
	}

	d.coinStore.DeleteObject(posID)
	d.validators.SubDelegated(validator, amount)
	events.StakeUndelegated(validator, posID, amount)
	return true
}

// readDelegationAmount loads a delegation position and returns its amount. ok is
// false when the object is missing, is not a delegation position, or does not
// target validator.
func (d *DAG) readDelegationAmount(posID, validator [32]byte) (uint64, bool) {
	data := d.coinStore.GetObject(posID)
	if data == nil {
		return 0, false
	}

	obj := types.GetRootAsObject(data, 0)
	if obj.Kind() != types.ObjectKindDelegation {
		return 0, false
	}

	gotValidator, amount, ok := decodeDelegationContent(obj.ContentBytes())
	if !ok || gotValidator != validator {
		return 0, false
	}

	return amount, true
}

// parseDelegateTx validates a delegate/undelegate transaction and extracts the
// delegator (sender), the coin ID (first mutable_ref), the target validator, and
// (for delegate) the Borsh u64 amount. matches gates the pod and function name.
// ok is false on any malformed input.
func (d *DAG) parseDelegateTx(tx *types.Transaction, matches func(*types.Transaction) bool, withAmount bool) (delegator, coinID, validator [32]byte, amount uint64, ok bool) {
	if d.coinStore == nil || !matches(tx) {
		return delegator, coinID, validator, 0, false
	}

	senderBytes := tx.SenderBytes()
	if len(senderBytes) != 32 {
		return delegator, coinID, validator, 0, false
	}
	copy(delegator[:], senderBytes)

	coinID, ok = firstMutableRefID(tx)
	if !ok {
		return delegator, coinID, validator, 0, false
	}

	validator, amount, ok = decodeDelegateArgs(tx.ArgsBytes(), withAmount)
	if !ok || (withAmount && amount == 0) {
		return delegator, coinID, validator, 0, false
	}

	return delegator, coinID, validator, amount, true
}

// decodeDelegateArgs reads the validator(32) and optional amount(8 LE) from
// delegate/undelegate args. ok is false for any other length: the pod refuses
// trailing bytes, and the two sides must agree on what a valid call is.
func decodeDelegateArgs(args []byte, withAmount bool) (validator [32]byte, amount uint64, ok bool) {
	need := 32
	if withAmount {
		need += 8
	}
	if len(args) != need {
		return validator, 0, false
	}

	copy(validator[:], args[:32])
	if withAmount {
		amount = binary.LittleEndian.Uint64(args[32:40])
	}

	return validator, amount, true
}

// isDelegateTx checks if a transaction calls delegate on the system pod.
func (d *DAG) isDelegateTx(tx *types.Transaction) bool {
	return d.isSystemFunc(tx, delegateFunc)
}

// isUndelegateTx checks if a transaction calls undelegate on the system pod.
func (d *DAG) isUndelegateTx(tx *types.Transaction) bool {
	return d.isSystemFunc(tx, undelegateFunc)
}

// parseStakeTx validates a bond/unbond transaction and extracts the sender, the
// staked coin ID (first mutable_ref), and the Borsh u64 amount. matches gates the
// pod, function name, and coin store. ok is false on any malformed input.
func (d *DAG) parseStakeTx(tx *types.Transaction, matches func(*types.Transaction) bool) (sender, coinID [32]byte, amount uint64, ok bool) {
	if d.coinStore == nil || !matches(tx) {
		return sender, coinID, 0, false
	}

	senderBytes := tx.SenderBytes()
	if len(senderBytes) != 32 {
		return sender, coinID, 0, false
	}
	copy(sender[:], senderBytes)

	coinID, ok = firstMutableRefID(tx)
	if !ok {
		return sender, coinID, 0, false
	}

	amount, ok = decodeStakeAmount(tx.ArgsBytes())
	if !ok || amount == 0 {
		return sender, coinID, 0, false
	}

	return sender, coinID, amount, true
}

// strictDebit subtracts amount from a coin only if it fully covers it, leaving
// the coin untouched otherwise. Unlike deductCoinFee it never zeroes on shortfall.
func (d *DAG) strictDebit(coinID [32]byte, amount uint64) bool {
	data := d.coinStore.GetObject(coinID)
	if data == nil {
		return false
	}

	balance, err := readCoinBalance(data)
	if err != nil || balance < amount {
		return false
	}

	d.coinStore.SetObject(writeCoinBalance(data, balance-amount))
	d.coinStore.SubCoins(amount)
	return true
}

// firstMutableRefID returns the 32-byte ID of the transaction's first mutable_ref.
func firstMutableRefID(tx *types.Transaction) ([32]byte, bool) {
	var id [32]byte
	if tx.MutableRefsLength() == 0 {
		return id, false
	}

	var ref types.ObjectRef
	tx.MutableRefs(&ref, 0)
	idBytes := ref.IdBytes()
	if len(idBytes) != 32 {
		return id, false
	}

	copy(id[:], idBytes)
	return id, true
}

// decodeStakeAmount reads a Borsh u64 (little-endian) amount from bond/unbond
// args. Like the pod's own decoder, it refuses trailing bytes.
func decodeStakeAmount(args []byte) (uint64, bool) {
	if len(args) != 8 {
		return 0, false
	}

	return binary.LittleEndian.Uint64(args), true
}

// isBondTx checks if a transaction calls bond on the system pod.
func (d *DAG) isBondTx(tx *types.Transaction) bool {
	return d.isSystemFunc(tx, bondFunc)
}

// isUnbondTx checks if a transaction calls unbond on the system pod.
func (d *DAG) isUnbondTx(tx *types.Transaction) bool {
	return d.isSystemFunc(tx, unbondFunc)
}

// isSystemFunc reports whether tx targets the system pod with the given function.
func (d *DAG) isSystemFunc(tx *types.Transaction, fn string) bool {
	podBytes := tx.PodBytes()
	if len(podBytes) != 32 || !bytes.Equal(podBytes, d.systemPod[:]) {
		return false
	}

	return string(tx.FunctionName()) == fn
}

// isDeregisterValidatorTx checks if a transaction calls deregister_validator on system pod.
func (d *DAG) isDeregisterValidatorTx(tx *types.Transaction) bool {
	podBytes := tx.PodBytes()
	if len(podBytes) != 32 {
		return false
	}

	if !bytes.Equal(podBytes, d.systemPod[:]) {
		return false
	}

	funcName := string(tx.FunctionName())
	return funcName == deregisterValidatorFunc
}

// isRegisterValidatorTx checks if a transaction calls register_validator on system pod.
func (d *DAG) isRegisterValidatorTx(tx *types.Transaction) bool {
	podBytes := tx.PodBytes()
	if len(podBytes) != 32 {
		return false
	}

	if !bytes.Equal(podBytes, d.systemPod[:]) {
		return false
	}

	funcName := string(tx.FunctionName())
	return funcName == registerValidatorFunc
}

// txCommitHash returns a transaction's 32-byte hash, or ok=false when the hash
// field is malformed (such a transaction is processed without the commit-once
// guard rather than being dropped on a bad hash length).
func txCommitHash(tx *types.Transaction) (Hash, bool) {
	hashBytes := tx.HashBytes()
	if len(hashBytes) != 32 {
		return Hash{}, false
	}

	var hash Hash
	copy(hash[:], hashBytes)

	return hash, true
}

// emitTransaction sends a committed transaction to the output channel. It runs
// under commitMu and waits when the channel is full, so whoever reads the channel
// must never take that lock: everything a reader needs travels with the
// transaction.
func (d *DAG) emitTransaction(tx *types.Transaction, success bool, reason FailReason) {
	var txHash Hash
	if hashBytes := tx.HashBytes(); len(hashBytes) == 32 {
		copy(txHash[:], hashBytes)
	}

	var sender Hash
	if senderBytes := tx.SenderBytes(); len(senderBytes) == 32 {
		copy(sender[:], senderBytes)
	}

	committed := CommittedTx{
		Hash:     txHash,
		Round:    d.lastCommitted,
		Success:  success,
		Reason:   reason,
		Function: string(tx.FunctionName()),
		Sender:   sender,
	}

	select {
	case d.committed <- committed:
	case <-d.stop:
	}
}
