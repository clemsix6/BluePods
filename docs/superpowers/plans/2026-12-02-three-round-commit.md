# Admissible Vertices, Three-Round Commit and Paced Production Implementation Plan

> **For agentic workers:** this plan is executed one batch at a time, tasks in order, one fresh implementation subagent per task in batches 1 to 4 and one per batch after that, **each task ends in exactly one commit** (an integration task that only verifies commits nothing when everything is green). Never amend, rebase, checkout, pull or force-push. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement the spec: an admissibility predicate (parent stake quorum) evaluated by the commit rule, the Mysticeti three-round decision rule for strict rounds, and paced production in strict rounds, then align the scenarios and the documents of record.

**Architecture:** Admissibility first (the rule's safety argument rests on it), then the rule, then a property test that proves arrival order cannot change a decision, and only then the production change, because network-speed rounds make partial views the common case. Relaxed bootstrap rounds keep their decision function and their tick-paced production throughout.

**Tech Stack:** Go 1.26 (`go.mod`), Pebble storage, structured events (`internal/events`), the scenario environment (`test/harness`, `test/scenarios`, document of record `test/TESTING.md`).

**Spec:** `docs/superpowers/specs/2026-12-02-three-round-commit-design.md`. Section numbers below (§) refer to it.

**Branch:** `fix/consensus-three-round-commit`. Every path below is relative to the repository root; the dispatch gives the worktree's absolute path.

## Global Constraints

- Go rules (the project's Go style): functions 15-25 lines, files under 300 lines (split by responsibility; `anchor_decision.go` and `dag.go` are already over, so new logic goes in new files), minimal unexported API, a docstring on every function, type and struct field, errors wrapped `fmt.Errorf("...:\n%w", err)`. Comments state intent and invariants, never values or time.
- Integer stake math goes through `cappedStakeOf` and `quorumReached` (`internal/consensus/stake.go:48`, `:64`), never raw operators.
- The commit path holds `commitMu`; production holds `roundMu`. Production must never take `commitMu` (a commit batch would stall production): everything production reads from commit state goes through an atomic mirror.
- **Events:** the `rule` attribute (§7) lands with a row update in `internal/events/catalog.go` and the `test/TESTING.md` event table in the same commit. No event or attribute is renamed or removed. The task that changes when `consensus.round.advanced` fires says so in its commit body.
- **Tests run in the foreground, one package at a time, bounded:** `go test ./internal/consensus/ -count=1 -timeout 600s` (single tests: add `-run <Name>`). Fast gate: `go test -short ./... -timeout 300s`. **Scenarios are run by the orchestrator, never by an implementer**: one cluster at a time on the machine, after the batch's commits exist, `go test ./test/scenarios/ -run '^TestScenarioX$' -v -count=1 -timeout 15m`. A failure becomes a follow-up fix commit. An implementer stops at the unit gate and reports.
- **Cover the neighbouring cases** of every fix: limits, refusals, restart, a lagging node, a malicious node. A scenario only where real nodes are needed. Never weaken a test to make it pass.
- **Shell:** no command that deletes files, in any form, even quoted inside a text. Stop only processes you started, by PID.
- The repository is public: no personal name, path or secret in code, tests, commits or documents.
- Commits: title line with no prefix, body lines `[+] [-] [&] [!]`, no footer. Comments and test messages never cite plan task numbers, review findings or bug registers.
- **Reproductions:** each one named below exists outside the repository; the dispatch gives its path, and the task that owns it copies it in. A failing reproduction is never committed before its fix, so the package stays green after every task.
- **Assert decisions, not the cursor:** a test on the commit rule checks the kind and the hash of each decided round. A rule that skips everything also moves the cursor.
- Each batch leaves `go build ./... && go vet ./...` green with the new code reachable.

## Execution model (batches)

| Batch | Subject | Spec § | Tasks | Marks |
|---|---|---|---|---|
| 1 | Ingress independent of the receiver, admissible vertices, strict production, resumed position | 3 | 9 | `review`, complex (opus) |
| 2 | Three-round decision rule | 4 | 6 | `review`, complex (opus) |
| 3 | Proof by delivery order | 4.7, 8 | 3 | complex (opus) |
| 4 | Paced production and vertex size | 5 | 5 | complex (opus) |
| 5 | Round-denominated parameters, vertex format and scenarios | 3.6, 5.6, 8 | 4 | |
| 6 | Documents of record | 9 | 2 | |

## File map

Created (internal/consensus): `pending_buffer.go`, `known_producer.go`, `admissible.go`, `regime_mirror.go`, `round_cursor.go`, `production_position.go`, `strict_tally.go`, `strict_decision.go`, `strict_indirect.go`, `production_gate.go`, `production_pacing.go`, and their `_test.go` files; `hostile_ingress_test.go`, `fabricated_parent_test.go`, `removed_producer_test.go`, `joiner_ingress_test.go`, `restart_production_test.go`, `strict_crossing_test.go`, `snapshot_window_test.go`, `commit_wedge_drift_test.go`, `partial_view_test.go`, `admissible_rule_test.go`, `delivery_order_test.go`.
Modified: `validate.go`, `anchor_decision.go`, `commit.go`, `dag.go`, `anchor.go`, `epoch.go`, `eligible.go`, `anchorbundle.go`, `internal/events/consensus.go`, `internal/events/catalog.go`, `internal/sync/manager.go`, `test/scenarios/scenario_consensus_test.go`, `test/scenarios/scenario_anchor_crash_test.go`, `test/TESTING.md`, `docs/WHITEPAPER.md`, `README.md`.

---

# Batch 1 — Ingress, admissible vertices and strict production (`review`, complex: `model: opus`)

**Spec:** §3.

**Why `review`:** batch 2's safety argument (L3) and every later test build on the predicate's exact semantics: which parents count (stored, round r - 1, producer read from the parent), what "not yet admissible" means, which weights. Two assumptions of the same argument land here as well: one vertex per validator per round (Task 1.6), and a vertex one honest node cited being storable by every other (Task 1.2). A wrong version still compiles and passes its own tests.

**Nine tasks rather than five:** each is one commit with its own regression test, dispatched to a fresh subagent, and they share one review because the argument needs them all.

**Context (verified on the branch base):** `AddVertex` (`dag.go:477`) validates, then buffers on a missing parent or an unknown producer; `tryProcessPending` (`dag.go:1657`) revalidates the whole buffer after each stored vertex. `validateProducer` (`validate.go:197`) runs before `validateSignature`. `validateParentsQuorum` (`validate.go:346`) is a one-known-parent check; `validateParentLink` (`validate.go:301`) skips parents of unknown producers. `hasQuorumFromRound` (`dag.go:1353`) relaxes on node-local windows (`dag.go:1355`) and falls back to the live set (`dag.go:1367-1370`). `onVertexAdded` (`dag.go:1033`) calls `updateRound` (`dag.go:1054`) with any received round. `roundIsRelaxed` (`regime.go:19`) reads `commitMu`-guarded fields. `HoldersForEpoch` is lock-free (`epoch.go:698`). The commit floor is set by a snapshot import alone (`store.go:387`).

### Task 1.1: Nothing unsigned enters the pending buffer, and the buffer is bounded (§3.6)

**Files:** Create `internal/consensus/pending_buffer.go` (+ test), moving the buffer out of `dag.go`; `internal/consensus/hostile_ingress_test.go` (reproduction, its forged-copy case only); Modify `validate.go` (`validateVertex` order), `dag.go`.

**Produces:**
- `validateVertex` checks identity and signature first, then producer, epoch, parents and the rest.
- The buffer keeps, per entry, the data, round and producer. Shares: one per known producer, one for all unknown producers together, each limited in entries and in bytes by package constants. A full share drops its highest round, newcomer included. Known or unknown is evaluated when the share is applied, so a registration moves the entry to its producer's own share.
- A retry re-checks the producer and the parents only: identity and signature were proven before the entry was made.
- `highestPendingRound` counts known producers' entries only.

- [ ] **Test:** the forged copy; the same with a corrupted body and with a mismatched hash; a flood from unknown producers evicts no known producer's entry and stays within its share; one known producer's flood evicts nobody else's entry; a full share keeps its lowest rounds, and the evicted ones complete once delivered again; an unknown producer's huge round does not reach the range request.
- [ ] **Run, expect FAIL → implement → PASS**, then the full package.
- [ ] **Commit:** `Pending vertices are verified first and bounded per producer`.

### Task 1.2: Storing a vertex never depends on the receiver's progress (complex, §3.6)

**Files:** Create `internal/consensus/known_producer.go`, `internal/consensus/fabricated_parent_test.go`, `removed_producer_test.go`, `joiner_ingress_test.go` (reproductions given by the dispatch); Modify `validate.go` (`validateVertex`, `validateParentLink`, `validateParentsQuorum` removed, `validateFeeSummary`, their docstrings), `pending_buffer.go`, and the comments or cases in `commit.go` and `events_dag_test.go` that describe the removed exceptions.

**Produces:**
- `validateParentLink`: an absent parent always returns the missing-parent error, whatever its producer, unless the child sits at or below the store's commit floor. The parent-round check is unchanged.
- `validateVertex` runs `validateParents` for every vertex: the convergence window no longer skips it. The one-known-parent refusal is gone.
- An unknown producer's vertex is stored when it is **cited**: reachable by parent links, through the pending buffer, from a buffered vertex of a known producer. Buffering a known producer's vertex triggers a pass over the buffer, so a vertex that was waiting for a citation is stored without waiting for another arrival. A cited entry is never evicted by an uncited one, and only cited or known producers' entries make the node fetch parents.
- `validateFeeSummary` and its rejection reason are removed, with the tests that only pin the check. The field itself leaves the format in Task 5.3; until then `buildFeeSummary` is unchanged.

- [ ] **Test, reproductions:** a fabricated parent in the strict regime and during bootstrap, with an unknown, a known and a removed producer named in the link (the bootstrap cases need a DAG longer than the relaxed silence span, because the refused member's designated rounds wait for it); a removed validator's late vertex, at the boundary that removes it and at the following one; two overlapping joiners with `minValidators` below the committee size; a snapshot joiner facing a chain withheld from one round below its window.
- [ ] **Test, neighbours:** a transaction on a replicated object, the producer and the receiver holding different validator counts (record that the base refuses the vertex before changing anything); an unknown producer's vertex nobody cites is never stored; a chain of two unknown-producer vertices cited only at its tip is stored; a vertex received during bootstrap before its parent is promoted when the parent arrives; nodes on both sides of each case end with the same decided rounds and the same stored set above the floor.
- [ ] **Run, expect FAIL → implement → PASS**, then the full package.
- [ ] **Commit:** `Any vertex an honest node cites can be stored by every other`. Body: `[!]` one validator could halt the chain with a parent that does not exist; `[!]` a node froze on a vertex of a validator it had removed or not registered yet; `[!]` a node froze on a vertex whose fee summary it computed differently; `[-]` the fee summary check and its rejection reason (breaking for a consumer of the event attribute).

### Task 1.3: The admissibility predicate

**Files:** Create `internal/consensus/admissible.go`, `internal/consensus/admissible_test.go`.

**Produces:**
- `type admissibility int` with `notYetAdmissible`, `thin`, `admissible`.
- `func (d *DAG) vertexAdmissibility(hash Hash) admissibility`: round 0 is admissible; otherwise every listed parent must be stored (else `notYetAdmissible`); the distinct producers (read with `extractProducer` from the stored parent vertex, never from the link) of parents whose round is `r-1` are weighed with `cappedStakeOf` against `HoldersForEpoch(commitEpochForRound(r-1))`; an unresolved snapshot is `notYetAdmissible`; quorum is `admissible`, otherwise `thin`.
- `type decisionPass struct` holding a per-pass memo `map[Hash]admissibility` and a `status(hash Hash) admissibility` accessor returning all three values: the tallies count `admissible` only, while the indirect rule must tell `notYetAdmissible` from `thin` (§4.3). One pass is created per decision of the commit cursor round (§4.5); nothing is cached across passes.

- [ ] **Test** (equal-stake 4 and 7 validator fixtures, vertices inserted with `store.add` as the package tests do): one parent (own previous) is thin; parents at quorum are admissible; parents one producer short are thin; a missing parent is `notYetAdmissible` and becomes admissible once stored, matching a node that held it from the start; an equivocator's two parents count its stake once; a parent at the wrong round does not count; a link whose producer field lies (names a quorum member, hash is another producer's vertex) counts the real producer; a parent from a producer outside the snapshot weighs nothing; unresolved snapshot is `notYetAdmissible`.
- [ ] **Run, expect FAIL → implement → PASS** (`go test ./internal/consensus/ -run Admiss -count=1 -timeout 300s`).
- [ ] **Commit:** `Admissibility predicate for strict-round vertices`.

### Task 1.4: Lock-free regime mirror, strict production quorum, bounded relaxed lead (§3.3)

**Files:** Create `internal/consensus/regime_mirror.go` (+ test); Modify `dag.go` (`canProduceVertex`, `hasQuorumFromRound`), `regime.go` and every site that sets `strictLatched`/`strictStartRound` (`latchStrictRegime`, epoch restore in `epoch_persist.go`, sync import in `regime_sync.go`) to publish the mirror, `commit.go` to publish the commit cursor.

**Produces:**
- An `atomic.Pointer` mirror of `(minValidators, strictLatched, strictStartRound)` published wherever those fields change, and `func (d *DAG) productionRoundIsRelaxed(round uint64) bool` reading it with `roundIsRelaxed`'s exact semantics. An atomic mirror of `lastCommitted`, which Task 4.1 reuses.
- In `canProduceVertex(round)`: if `productionRoundIsRelaxed(round)`, today's path, plus one condition: `round` is less than the commit cursor plus the larger of the grace and buffer windows together and of the relaxed silence span with the rounds that decide. Otherwise `strictProductionQuorum(round)`: the producers of the vertices `collectParents(round)` would return carry the quorum under `HoldersForEpoch(commitEpochForRound(round-1))`; an unresolved snapshot returns false (no live-set fallback, no node-local relaxation).

- [ ] **Test:** strict round with a stored sub-quorum: no production; with an unresolved snapshot: no production, frontier leaf re-announced as today; relaxed round below the bound: unchanged behaviour (existing tests stay green); a member cut off during bootstrap stops at the bound and resumes when its cursor moves; a node that has not committed the arming round never signs a round at or above the strict start, for every position of the arming round; a dead designated member in a relaxed round still gets its silence span; the mirror equals `roundIsRelaxed` after a latch, a restart restore and a sync import (`TestSyncCarriesRegimeStatePastBoundary_C2`, `regime_test.go:310`, as the model). Unit tests that produce in strict mode without a frozen snapshot must call the package's `freezeGenesis` helper; fix any that relied on the live-set fallback.
- [ ] **Run, expect FAIL → implement → PASS.** Also `go test -short ./... -timeout 300s`: other packages build DAGs and may have relied on the fallback.
- [ ] **Commit:** `Strict rounds produce only on a snapshot stake quorum`.

### Task 1.5: Quorum-driven round cursor (§3.5)

**Files:** Create `internal/consensus/round_cursor.go` (+ test); the huge-round case of `hostile_ingress_test.go`; Modify `dag.go` (`onVertexAdded`, the production attempt; `produceVertex`'s `updateRound(round + 1)` stays), `importVerticesLocked` where it seeds `d.round`.

**Produces:** `func (d *DAG) advanceRoundOnQuorum()`: starting from `d.round - 1`, while the round holds the production quorum for its regime (relaxed: one known-validator vertex, as `hasQuorumFromRound` today; strict: `strictProductionQuorum`'s predicate over the stored round), CAS `d.round` to that round + 1. `onVertexAdded` calls it instead of `updateRound(round)`, and so does every production attempt: a snapshot can start resolving at an epoch transition with no vertex arriving.

- [ ] **Test:** the huge-round reproduction; a 4-validator strict DAG at frontier F plus one validator's private chain of 30 single-parent vertices above F: `d.Round()` stays F + 1; `consensus.round.advanced` (captured with the package's event capture helper, see `events_emit_test.go`) is not emitted above F + 1; delivering the other producers' round-F+1 vertices advances it by one; relaxed rounds advance on one vertex as before; a cursor stopped by an unresolved snapshot moves on after the epoch transition with no new vertex.
- [ ] **Run, expect FAIL → implement → PASS.**
- [ ] **Commit:** `The round cursor follows the quorum frontier`. Body: `[!]` during bootstrap one stranger's vertex carried the round cursor to any round it announced; `[&]` `consensus.round.advanced` no longer fires for rounds without a production quorum (semantic change, name and attributes unchanged).

### Task 1.6: Production position (complex, §3.7)

**Files:** Create `internal/consensus/production_position.go` (+ test), `internal/consensus/restart_production_test.go` (reproduction); Modify `dag.go` (`New`, `nextProductionRound`, `addOwnVertex`, `produceVertex`, `frontierLeafToRebroadcast`), `store.go` (one function beside `add`).

**Produces:**
- `func (d *DAG) restoreProductionPosition()`, called by `New` after every option and before the goroutines: sets `lastProducedRound` to the highest stored round holding a vertex signed by this node, and `d.round` to one above the highest stored round holding the production quorum for its regime, scanning down from the store's highest round. Round 0 already signed must be told apart from nothing signed.
- `func (s *store) addDurable(data []byte, hash Hash, round uint64, producer Hash) (bool, error)`, beside `add`: the same keys as `add` in one `Storage.SetBatchSync` call, in-memory indexes updated only once the batch is on disk. `addOwnVertex` uses it. On error `produceVertex` returns nothing to broadcast, puts the transactions back in front of the queue and leaves the round unsigned.
- `nextProductionRound`: nothing signed yet, today's first-production behaviour. Otherwise, with L the last signed round: L + 1 while L is below the strict start or the latch has not fired; past it, the larger of L + 1 and one above the highest round holding a strict stake quorum, read from the store and never from `d.round`.

- [ ] **Test:** the reproduction; a restart whose only signed vertex is at round 0; a restart in the relaxed window resumes at the next round and leaves no gap; an import that carries the node's own past vertices; four nodes stopped in the middle of a round (two signed it, two did not, no vertex of the others delivered) all restarted over their stores and wired together resume, re-announce their leaves and commit past it without any double signature; a failing durable write broadcasts nothing, keeps the transactions pending and lets the next attempt sign the round; the own vertex is already readable from a second store opened on the same data when the broadcaster is called; a strict node 40 rounds behind that receives the missing rounds produces next at the frontier and its vertex is admissible; a node behind the strict start signs every round up to it, then jumps; a relaxed lead that pushed `d.round` past the strict quorum does not make the node wait there.
- [ ] **Run, expect FAIL → implement → PASS.**
- [ ] **Commit:** `Production resumes above the last signed round`. Body: `[!]` a restarted validator signed twice for the same round; `[!]` a validator broadcast its vertex before the vertex was on disk; `[!]` a validator that fell behind stayed behind for good.

### Task 1.7: A vertex names a bounded number of parents (§3.6)

**Files:** Modify `internal/consensus/validate.go` (`validateParents`), `internal/consensus/dag.go` (`collectParents`) (+ tests).

**Produces:**
- `maxVertexParents`, one package constant read by both sides. Its comment says what it must stay above (every member of the largest committee can be cited) and what it is for.
- `validateParents` refuses for good a vertex over it, before looking any parent up.
- `collectParents` returns at most that many: one vertex per holder of the previous round's epoch, then one per other producer, then further vertices of producers already cited. The order only matters past the limit; under it, the returned list is the one of today.

- [ ] **Test:** at the limit stored, one over refused and never buffered; a known producer's flood of double signatures in one round, above the limit: the vertex produced next is under it, is admissible, and cites every holder; strangers' vertices above the limit never push a holder out; under the limit the list and its order are unchanged. Set the limit through an unexported field or variable if building that many vertices makes the test slow, and keep one test on the real constant.
- [ ] **Run, expect FAIL → implement → PASS**, then the full package.
- [ ] **Commit:** `A vertex names a bounded number of parents`. Body: `[!]` one validator could make every node store as many foreign vertices as it cited.

### Task 1.8: A snapshot covers every undecided round (§3.6)

**Files:** Modify `internal/consensus/regime_sync.go` (`ExportConsistentCut` and its docstring), `internal/sync/manager.go` (the comment on the history constant); Test `internal/consensus/snapshot_window_test.go` (reproduction given by the dispatch).

**Produces:** the exported window starts `historyRounds` below the lower of the commit cursor and the round cursor, and still ends at the round cursor.

- [ ] **Test:** the reproduction, and its control with the cursor inside the window, comparing the vertices applied and not only the cursor; a cursor at zero; a cursor lower than the history length; a source up to date exports the same window as before. Check what bounds the size of a snapshot on the wire and report it: the window now grows with the source's lag.
- [ ] **Run, expect FAIL → implement → PASS**, then `internal/sync`.
- [ ] **Commit:** `A snapshot covers every round its source has yet to decide`. Body: `[!]` a node that joined from a lagging source missed part of the history without any error.

### Task 1.9: Integration — crossing into the strict regime

**Files:** Create `internal/consensus/strict_crossing_test.go`; Test `internal/consensus/admissible_test.go`.

- [ ] **Test (crossing):** five in-process DAGs that produce for themselves, wired by a broadcaster with seeded delays, start the crossing with their last signed rounds spread over several rounds. Over many seeds: with all alive, with one dead, and with all restarted a few rounds before the strict start. Production passes the strict start by a wide margin, no live node leaves out a round up to it, no node signs a round twice, and every strict vertex signed by a live node is admissible. The commit rule is still the two-round one in this batch, so this test asserts production only; Task 2.6 extends it to decisions.
- [ ] **Test (agreement):** in a strict 4-validator fixture, store a quorum at round r - 1, run `produceVertex`, then evaluate the produced vertex with `vertexAdmissibility`: `admissible`. Repeat with the parents of an epoch-tail round whose next round resolves through the forward proxy. Below quorum, `produceVertex` returns no vertex.
- [ ] **Run** `go build ./... && go vet ./... && go test ./internal/consensus/ -count=1 -timeout 600s && go test -short ./... -timeout 300s`, all green.
- [ ] **Commit:** `Drifted validators realign at the first strict round`.
- [ ] **Orchestrator, after the review:** `TestScenarioConsensusBasics`, `TestScenarioJoining`, `TestScenarioColdRestart`, one at a time.

---

# Batch 2 — Three-round decision rule (`review`, complex: dispatch with `model: opus`)

**Spec:** §4.

**Why `review`:** everything after builds on the rule; a wrong rule can pass its own tests while forking under other delivery orders. Batch 3 is the property test, but the review catches what a property test's generator does not.

**Context:** `anchorStatus` (`anchor_decision.go:74`) is the sole decision entry point, called from `commitNextRound` (`commit.go:100`); `markQuorumIfDirect` (`commit.go:370`) calls `directAnchorVerdict`. Relaxed behaviour lives in `verdictFromTally`'s relaxed branch, `resolveIndirect`'s relaxed waits, `relaxedSupporterStillPossible`, `deadDesignatedProducer`, `silentHolders`, `adjacentCertifyAgrees` (§4.9). Reproductions to make permanent: the partial-view file (helpers `pvBuild`, `pvAdd`, `pvFixture`, `pvPickRound`) and `commit_wedge_drift_test.go`.

### Task 2.1: Test vertices name their parents' real producers

**Files:** Modify `internal/consensus/dag_test.go` (`buildTestVertexAnchored` and the helpers over it) and the tests that build links by hand.

The shared builder writes an all-zero producer in every parent link. The new rule reads a vote from the link's producer, so every vertex built that way is a non-vote, a healthy DAG skips every round, and a test that only watches the cursor passes.

- [ ] The builder resolves each parent's producer from the vertices the test has built, and fails the test on a parent it does not know unless the caller names the producer explicitly (the lying and fabricated links). No production code changes, no assertion changes.
- [ ] **Run** the full package, green on the current rule.
- [ ] **Commit:** `Test vertices name the real producers of their parents`.

### Task 2.2: Votes, non-votes and certificates (complex)

**Files:** Create `internal/consensus/strict_tally.go` (+ test).

**Produces:**
- `func voteOf(v *types.Vertex, designated Hash) (Hash, bool)`: the hash of the first parent link whose producer field equals `designated`; false when none (a non-vote).
- `func (p *decisionPass) votersFor(round uint64, designated Hash) (votes map[Hash]map[Hash]bool, nonVoters map[Hash]bool)`: over counted (admissible) round vertices, per distinct producer.
- `func (p *decisionPass) isCertificate(c Hash, candidate Hash, designated Hash) bool`: c is counted and its stored parents at `round(c)-1` that are counted and vote for `candidate` carry the quorum under the weights of that round.
- `decisionPass` gains the weights accessor `weights(round uint64) (*ValidatorSet, bool)` wrapping `HoldersForEpoch(commitEpochForRound(round))`.

- [ ] **Test:** first-link vote; an honest voter citing both of an equivocator's vertices votes for the first only; a voter naming no designated link is a non-voter; an equivocating voter appears once per set; thin voters and thin certificates do not count; certificate threshold exactly at and one producer below quorum.
- [ ] **Run, expect FAIL → implement → PASS.**
- [ ] **Commit:** `Vote, non-vote and certificate tallies for the strict rule`.

### Task 2.3: Direct verdict (complex)

**Files:** Create `internal/consensus/strict_decision.go` (+ test).

**Produces:** `type strictStatus struct { kind anchorKind; anchor Hash; direct bool }` (reuse `anchorWait/anchorCommit/anchorSkip`; add an internal `undecided` marker distinct from wait) and `func (p *decisionPass) directStrict(round uint64) strictStatus`: wait when the designated producer or W(N+1)/W(N+2) does not resolve; commit B when counted certificates for B at N+2 carry the quorum and B is admissible; skip when counted non-voters at N+1 carry the quorum; otherwise undecided.

- [ ] **Test:** direct commit; direct skip with the designated producer crashed (no vertex); thin candidate with a certificate quorum is not committed; split frontier undecided; epoch tail (round N+2 in the next epoch resolves to the proxy) decides; unresolved weights wait.
- [ ] **Run, expect FAIL → implement → PASS.**
- [ ] **Commit:** `Direct three-round verdict`.

### Task 2.4: Indirect rule, recursion, dispatch, test migration (complex)

**Files:** Create `internal/consensus/strict_indirect.go` (+ test), `internal/consensus/partial_view_test.go`; Modify `anchor_decision.go` (`anchorStatus` dispatch; relaxed scan reading strict status), `commit.go` (`commitNextRound` creates one `decisionPass` per call; `markQuorumIfDirect` takes the decision's `direct` flag; indirect-walk stall requests M's ancestry via `requestMissingAncestors`), and the strict-regime cases of `anchor_decision_test.go`, `commit_wedge_test.go`, `anchor_silence_sim_test.go`, `commit_deterministic_test.go`, `commit_test.go`, `divergence_test.go` that assert two-round semantics.

**Produces:**
- `func (p *decisionPass) quorumFrontier(from uint64) uint64`: first round at or above `from` whose stored producers lack the quorum under its weights (§3.5).
- `func (p *decisionPass) status(round uint64) strictStatus`, memoized: direct verdict; if undecided, the first round r in [N+3, quorumFrontier-2] with `status(r).kind != anchorSkip`; wait if none or if that status is undecided/wait; on commit of M, walk M's causal history down to round N+2 (`store` helper bounded by round; incomplete, or holding any `notYetAdmissible` candidate, voter or certificate → wait and record M for the ancestry fetch, never a skip) and commit the lowest-hash admissible candidate holding an admissible certificate in that history, else skip.
- `anchorStatus(round)`: `roundIsRelaxed(round)` → the existing relaxed function, whose forward scan, for a later round r that is strict, reads `status(r)`: commit of M → `resolveIndirect(round, M)`; skip → continue; otherwise wait. Strict rounds → `status(round)`.
- Test migration: each strict-regime test asserting a two-round verdict is re-expressed with the round-N+2 certificate layer (keep the case it pins: C1 fork, abstain never blames, sub-quorum blame, indirect commit and skip, epoch tail, wedge classes). Tests of predicates removed in Task 2.5 stay until then.
- `partial_view_test.go`: both reproductions as permanent tests. On the fixtures as written, both views return wait. Extended with rounds N+3..N+5 where the round-N+3 designated vertex is directly committed, delivered to both views: both must reach the same decision for N, and the full view must reach it whether it decides before or after the late vertices arrive. Add the shape seen on a live 4|1 partition: five validators, quorum four, one member citing only itself; the round's designated member is the isolated one, its round-N+1 vertex reaches the majority only after the heal, and the round-N+1 anchor does not cite its round-N vertex. Majority view and isolated view decide N identically.
- An incomplete store, as a snapshot import or an earlier data directory leaves it: a candidate, a vote and a certificate each missing a parent make the round wait and trigger a fetch, and the decision after the fetch equals the one of a complete node.
- Directed tests: round N + 1 and round N + 2 committed directly while N is undecided never resolve N; a relaxed round meeting a strict commit, a strict skip and a strict wait.
- `commit_wedge_drift_test.go`: the halt with drifted producers and one crashed member. It fails on the base and passes under the rule, asserting the kind and hash of every decided round against a node that received the vertices in another order; extend it to a second member crashing after the drift ended (quorum lost: the cursor waits, and resumes when the member returns).

- [ ] **Run the reproductions on the base first and record that they FAIL** (fork), then implement, **expect PASS**; full package suite green.
- [ ] **Commit:** `Three-round commit rule for strict rounds`. Body: `[!]` partial-view fork between direct and indirect verdicts; `[&]` relaxed rounds keep their rule and read strict statuses past the strict start.

### Task 2.5: Remove the strict guards

**Files:** Modify `anchor_decision.go` (delete `certificationRuledOut`, `mergeMemberSets`, `anchorCertImpossible`, the strict blame and silence grades of `certImpossibility`, the strict branch of `directAnchorVerdict`/`verdictFromTally`; reduce `scanPastUndecided` to the relaxed dead-producer grade; move the surviving relaxed machinery into `anchor_relaxed.go` so `anchor_decision.go` is the dispatcher; remove `fullQuorumAchieved` and `markQuorumIfDirect` if no reader is left besides themselves; rewrite docstrings so each states the relaxed-only scope and its reason, §4.9), and the tests that exercised the deleted predicates (`TestAnchorCertImpossibleEquivocatorCountsAsSupporter`, the strict half of `anchor_silence_sim_test.go`, `TestCommitWedge_SilentHoldersUnblockThinBlameSplit` re-expressed under the new rule: the split round now resolves through a later commit with no silence span).

- [ ] **Run** the package suite, green; `go vet ./...` and `deadcode`-style check by `grep` that no removed symbol is referenced.
- [ ] **Commit:** `Remove strict guards the three-round rule makes unnecessary`.

### Task 2.6: Integration — decision kind in events, thin-vertex rule tests

**Files:** Modify `internal/events/consensus.go` (`AnchorCommitted` and `RoundSkipped` take a `rule string`: `direct`, `indirect`, `relaxed`), `internal/events/catalog.go`, `test/TESTING.md` event table, `commit.go` call sites; Create `internal/consensus/admissible_rule_test.go`.

- [ ] **Test (`admissible_rule_test.go`):** a thin candidate never commits, directly or indirectly; a thin vote and a thin non-vote do not count; a thin certificate does not count; a thin round-N+3 vertex that is otherwise committed cannot resolve N; a private chain of 50 thin vertices above the frontier changes no decision and `quorumFrontier` stops below it. Event capture: `rule` is `direct` on a direct commit, `indirect` on an indirect skip, `relaxed` on a relaxed round.
- [ ] **Test (crossing):** `strict_crossing_test.go` now asserts decisions: every node decides the same rounds the same way across the strict start, with all alive, with one dead and after a full restart.
- [ ] **Run** `go build ./... && go vet ./... && go test ./internal/consensus/ ./internal/events/ -count=1 -timeout 600s && go test -short ./... -timeout 300s`, green.
- [ ] **Commit:** `Decision kind on anchor and skip events; thin vertices never count`.
- [ ] **Orchestrator, after the commit:** `TestScenarioConsensusBasics`, `TestScenarioJoining`, then `TestScenarioAnchorCrash` and `TestScenarioPartition` several times in a row, with the number of runs reported. Committed and skipped rounds are compared across every node's journal, not only the scenario's verdict.

---

# Batch 3 — Proof by delivery order (complex: `model: opus`)

**Spec:** §4.7, §8.

### Task 3.1: Randomized interleaved delivery

**Files:** Create `internal/consensus/delivery_order_test.go` (reuse `divergence_test.go` generators: `buildObjSpine`, `newObserverDAG`, `deliverPermuted`'s pattern).

- [ ] **Test:** a generator builds one strict DAG of 7 equal-stake validators over 40 rounds containing a crashed designated producer, an equivocating designated producer (two vertices, honest producers citing both in different orders) that also signs the thin vertices and the parent links that lie about their producer, since a third faulty member would break the fault assumption, a split frontier (half the producers miss a designated vertex), and one epoch boundary that moves some stake. For each of several seeds, 5 observer nodes receive it under independent permutations; after **every** delivery each node runs `checkCommits`; record each node's decided sequence (round, kind, anchor) over time. Assert: at every step each node's sequence is a prefix of the longest one; final sequences and committed logs are identical; at least one round of each kind (direct commit, direct skip, indirect commit or skip) occurred, so the generator exercises the rule. **The test must be able to fail:** before committing, break the rule on purpose in three ways (resolver allowed at N + 1, resolver allowed at N + 2, thin vertices counted), and report how many seeds each one needs. Random shapes meet the last two rarely, so keep the directed tests of Task 2.4 for them and choose the number of seeds from the first.
- [ ] **Run**, expect PASS (if it fails, the failure is a defect in batch 2: report it, do not weaken the test).
- [ ] **Commit:** `Arrival order never changes a decided sequence`.

### Task 3.2: Commit-loop regressions for the reproductions and thin anchors

**Files:** Modify `internal/consensus/partial_view_test.go`.

- [ ] **Test:** drive both reproductions through `checkCommits` with vertices delivered one at a time in the order that forked before (late supporters, late blamer), asserting the committed log and the cursor match a node that held everything; same for a thin designated anchor at N+3 whose round would otherwise be committed.
- [ ] **Run**, PASS. **Commit:** `Partial-view reproductions at the commit-loop level`.

### Task 3.3: Integration — full gate

- [ ] **Run** `go build ./... && go vet ./... && go test -short ./... -timeout 300s && go test ./internal/consensus/ -count=1 -timeout 600s`. Verifies only; commits nothing when green.
- [ ] **Orchestrator, then** `TestScenarioConsensusBasics`, `TestScenarioAnchorCrash`, `TestScenarioEpochCrash`, `TestScenarioJoining`, one at a time, bounded; failures become fix commits.

---

# Batch 4 — Paced production and vertex size (complex: `model: opus`)

**Spec:** §5.

**Context:** triggers and gates in §5.1. `anchorProducerFor` (`anchor.go:26`) reads `eligibleForEpoch` (`eligible.go:50`, `commitMu`); eligible sets are assigned in `epoch.go:104-110`, `regime.go:77`, `epoch_persist.go:114-116`, and the sync import in `regime_sync.go`. The epoch mirror is `epochSnapshot`/`publishEpochMirror` (`epoch.go:628-655`).

### Task 4.1: Lock-free designation, cursor and transaction-round watermarks

**Files:** Modify `epoch.go` (`epochSnapshot` gains the three eligible sets; `publishEpochMirror` captures them), every eligible-set assignment site (publish after), `anchor.go` (a lock-free `designatedProducer(round)` reading the mirror; `anchorProducerFor` keeps its signature and delegates), `store.go` or `dag.go` (atomic highest round, at or below the round cursor, holding a transaction-bearing vertex). The commit cursor mirror is Task 1.4's.

- [ ] **Test:** `designatedProducer` equals `anchorProducerFor` across a latch, an epoch transition, a restart restore and a sync import; the transaction watermark rises on a vertex with transactions, not on an empty one, and not on one above the round cursor until the cursor reaches it; run with `-race` on the touched tests.
- [ ] **Commit:** `Lock-free anchor designation and production watermarks`.

### Task 4.2: The strict production gate (complex)

**Files:** Create `internal/consensus/production_gate.go` (+ test).

**Produces:** constants `minRoundDelay`, `anchorTimeout`, `heartbeat` (§5.3; `heartbeat` replaces `livenessTimeout`'s role for strict rounds, `livenessTimeout` keeps the relaxed tick) as DAG fields defaulted in `New`; `func (d *DAG) strictGate(round uint64, now time.Time) (ok bool, retryAt time.Time)` evaluating §5.2 conditions 1-5 in order; per-round "quorum first seen" instant recorded under `roundMu`; busy = pending transactions, or a transaction-bearing vertex stored between the commit cursor and the round cursor.

- [ ] **Test** with an injected `now`: each condition alone blocks and reports the right `retryAt`; anchor present skips the anchor wait; no designated vertex at p - 1 skips the vote wait; vote quorum present skips it; timeouts release both; idle waits the heartbeat, busy the minimum delay; one validator's transaction far above the round cursor leaves the node idle.
- [ ] **Commit:** `Strict production gate`.

### Task 4.3: Triggers, retry timer, relaxed tick kept (complex)

**Files:** Create `internal/consensus/production_pacing.go` (+ test); Modify `dag.go` (`onVertexAdded` triggers production for strict rounds; `shouldTriggerProduction` removed; `produceVertex` consults `strictGate` after `canProduceVertex` for strict rounds and arms one `time.AfterFunc` at `retryAt`, re-armed only to an earlier deadline, stopped in `Close`; `livenessLoop` ticks at `heartbeat` and still processes pending vertices; relaxed rounds keep tick plus `SubmitTx` exactly as today).

- [ ] **Test:** in-process cluster of 4 strict DAGs wired by an instant in-memory broadcaster (model on any existing multi-DAG test harness in the package; if none exists, a minimal fake `Broadcaster` that calls `AddVertex` on the peers): idle for a bounded wall time, rounds advance at about one per heartbeat; with transactions submitted continuously, rounds per second stay at or below `1/minRoundDelay` and above the idle rate; no node ever produces two vertices for one round; every produced vertex is admissible; with one node's anchor vertices withheld, the others still advance after `anchorTimeout`. Use generous bounds (this is a pacing test, not a benchmark) and `-race`.
- [ ] **Commit:** `Strict rounds produce on evidence instead of a fixed tick`. Body: `[-]` fixed-tick production for strict rounds; `[&]` relaxed bootstrap rounds keep the tick.

### Task 4.4: A vertex takes a bounded share of the pending transactions (§5.7)

**Files:** Modify `internal/consensus/dag.go` (`takePendingTxs`) (+ test).

- [ ] **Test:** pending transactions above the byte budget leave in order over several rounds, none lost or repeated; the produced vertex, with its headers, fits the network's message limit (`internal/network/protocol.go`); one transaction of the largest admitted size still leaves; a failed durable write puts the taken ones back in front of the queue.
- [ ] **Commit:** `A vertex carries a bounded amount of transactions`. Body: `[!]` a vertex over the network's message limit was stored and never sent, cutting its producer off.

### Task 4.5: Integration — suite and live scenarios

- [ ] **Run** `go build ./... && go vet ./... && go test -short ./... -timeout 300s && go test ./internal/consensus/ -race -count=1 -timeout 900s`. Verifies; commits nothing when green.
- [ ] **Orchestrator, then** `TestScenarioConsensusBasics`, `TestScenarioStress`, `TestScenarioAnchorCrash`, `TestScenarioJoinLoad`, one at a time, bounded; failures become fix commits in this batch.

---

# Batch 5 — Round-denominated parameters and scenarios

**Spec:** §5.6, §8, §4.11.

### Task 5.1: Snapshot history, shortest epoch and the two-round comments

**Files:** Modify `internal/sync/manager.go:132` (`vertexHistoryRounds` to 300; comment states it must cover the sync buffer at the fastest busy cadence, with no numbers), `anchorbundle.go:22` (three-round lag wording), `commit.go:362`, `epoch.go:91`, `epoch.go:717` (votes and certificates both weigh next-epoch rounds), `dag.go:19-41` comments that describe production as tick-driven, `cmd/node/config.go:114` (the flag's help states the shortest usable epoch and why), `test/scenarios/scenario_domains_test.go:17-20` (epoch length above that minimum).

- [ ] **Test:** existing sync tests green; `grep -rn "two rounds\|R-2\|round-N+1 stake" internal/` finds no stale claim.
- [ ] **Commit:** `Snapshot history and comments follow the three-round cadence`.

### Task 5.2: Scenario assertions

**Files:** Modify `test/scenarios/scenario_consensus_test.go` (under steady traffic on a healthy cluster, most `consensus.anchor.committed` events carry `rule=direct`; finality per transaction, measured from submission to `tx.committed`, is reported in the log), `test/scenarios/scenario_anchor_crash_test.go` (rounds designated to the crashed producer are skipped with `rule=direct`), `test/TESTING.md` (corpus row text if a scenario's purpose changed).

- [ ] **Commit** the scenario change, **then run** both scenarios, bounded, one at a time; a failure becomes a fix commit.
- [ ] **Commit:** `Scenarios assert three-round direct decisions`.

### Task 5.3: The fee summary leaves the vertex format

**Waits for:** the object-kind change on `main`, which regenerates the same types. The orchestrator merges `main` into the branch first.

**Files:** Modify `types/vertex.fbs` and the generated types, `internal/consensus/build.go`, `internal/consensus/header.go`, the identity fixtures and coverage tests, the fixtures that write a summary, `docs/WHITEPAPER.md` (vertex body `:147`, "Fee summary verification" `:474` removed, and any sentence that points to it).

- [ ] No `FeeSummary` left outside `docs/superpowers/`; the identity coverage test still walks every remaining field; the whitepaper says fees are computed at commit, once.
- [ ] **Run** the full unit suite and `go test -short ./... -timeout 300s`.
- [ ] **Commit:** `Vertices no longer carry a fee summary`. Body: `[-]` the field and its table (breaking: vertex format).

### Task 5.4: Integration — corpus recalibration

- [ ] The orchestrator runs every `TestScenario*` one at a time with `-timeout 20m`. For each failure, decide from its log whether it is a cadence assumption (a round-denominated epoch length or wait whose comment states a wall-clock intent, for example `scenario_aggregation_test.go:24-27`, `scenario_churn_test.go:21-24`, `scenario_partition_test.go:22`, `scenario_domains_test.go:17-20`) or a defect. Recalibrate a cadence assumption to keep its stated intent, one commit per scenario (`Recalibrate <scenario> for paced rounds`); report a defect to the orchestrator without weakening the scenario.
- [ ] Commits only fixes; none when everything is green.

---

# Batch 6 — Documents of record

**Spec:** §9. Conventions from the repository's `CLAUDE.md`: prose for reasoning, tables for data, sentence-case headings, straight quotes, no em dashes, the whitepaper sober and factual, edit in place.

### Task 6.1: Whitepaper and README

**Files:** Modify `docs/WHITEPAPER.md` (abstract `:5`; section 5 "Rounds and quorum" `:154`, `:158`; "Commit rule and finality" `:164`, `:168`; "Anchoring the index root" `:192`, `:218`; "Bootstrap and convergence" `:229`; section 7 `:285`, `:329`; section 13 `:722`), `README.md:5`.

- [ ] One description of the rule (section 5) that section 7 and the README restate in one sentence each; admissibility stated where the stake quorum is described; production conditions replace the 500 ms timer paragraph; three-round finality everywhere; the relaxed regime paragraph says strict rounds use the three-round rule.
- [ ] **Commit:** `Documents of record describe the three-round commit and paced production`.

### Task 6.2: Integration — consistency sweep

- [ ] `grep -n -i "two rounds\|2 rounds\|two-round\|500ms\|500 ms\|N+1" docs/WHITEPAPER.md README.md test/TESTING.md` returns no claim contradicting the spec; `site/` quotes nothing the whitepaper no longer says (`grep -rn -i "two rounds\|finality" site/src`), fix in the same commit if it does.
- [ ] Commits only fixes.
