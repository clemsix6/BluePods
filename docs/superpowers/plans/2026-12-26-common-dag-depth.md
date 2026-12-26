# A common depth for causal batches: implementation plan

> **For agentic workers:** execute one task at a time, test first. The global constraints, the test commands and the commit rules are those of `2026-12-02-three-round-commit.md`, section "Global Constraints". This batch runs on the same branch, after its batch 1 and before its batch 2.

**Goal:** every node applies the same vertices, however old the chain an anchor reaches and however the node joined.

**Spec:** `docs/superpowers/specs/2026-12-26-common-dag-depth-design.md`.

**Architecture:** one constant and one floor, `cursor - depth`, read by the batch walk, the storage rule, the pending buffer and the snapshot. It replaces the commit floor a snapshot import sets. A paced sweep of whole rounds from the cursor completes the recovery of a node far behind.

## Batch (`review`, complex: dispatch with `model: opus`)

### Task 1: One floor for the batch and for storage (§2 rules 1, 2 and 4)

**Files:** Create `internal/consensus/causal_depth.go` (+ test); Modify `anchor.go` (`causalBatch`, `collectCausal`, `missingAncestors`, `missingFrontierAbove`, `absentBelow`), `commit.go` and `dag.go` (every write of `lastCommitted`), `validate.go` (`validateParents`), `known_producer.go` (`worthSettingAside`), `pending_names.go`, `pending_shares.go`, `pending_requests.go`.

**Produces:**
- `const maxCausalDepth`, whose comment says what bounds it on each side: longer than any run of skipped rounds, no longer than the shortest epoch, so that an epoch is settled after its last vertex. A test pins it to `EpochGraceRounds`, the shortest epoch the network file accepts.
- `func causalFloor(round uint64) uint64`, zero near genesis, and `func (d *DAG) storageFloor() uint64`, the floor of the commit cursor read without the commit lock. The cursor and its floor move through one function, at construction, on restore, on import and after each decided round.
- The walks take the floor of the deciding round. A parent's round is its child's minus one, so whether an absent parent matters is known without its bytes.
- `validateParents` requires a stored parent only at or above the floor. The parent-round check still applies to a parent that is stored.
- A vertex below the floor is dropped before any lookup, named or not, with no event. The pending buffer lets go of entries and names below the floor when shares are applied, never requests them, and an entry whose only absent parents fall below the floor is stored at the next retry. A cursor that advances triggers that retry.

- [ ] **Test:** the recorded case, reduced (a chain uncited for more than the depth, then cited by an anchor's history; a node with full history against one that imported a snapshot); a vertex exactly at the floor of the anchor applied and the one below not; near genesis; a gap at the floor stops the batch and is requested, a gap below it is neither; an entry that waited for a parent is stored once the floor passes that parent, without any new arrival; a vertex below the floor from a known producer, from a stranger and named by a waiting vertex; a restart restores the floor with the cursor; a vertex as late as the rule allows is credited in its own epoch before that epoch is settled, with the shortest epoch, and one round later it is not applied.
- [ ] **Run, expect FAIL → implement → PASS**, then the full package.
- [ ] **Commit:** `No batch reaches below a common depth`. Body: `[!]` an old chain nobody cited was applied by nodes with full history and in part by nodes that had joined from a snapshot; `[!]` a late chain sent a joiner back towards genesis.

### Task 2: A snapshot carries everything from the floor up (§2 rule 3)

**Files:** Modify `regime_sync.go` (`ExportConsistentCut` loses its parameter), `internal/sync/manager.go` (its history constant and the provider interface), `store.go` and `store_committed.go` (the commit floor, its key and its loading are removed), the providers used by the tests of `internal/sync` and `cmd/node`.

**Produces:** the exported window starts at the floor of the lower of the commit cursor and the round cursor, and ends at the round cursor. An import sets no floor of its own.

- [ ] **Test:** the snapshot tests of batch 1, on the new bound; a snapshot whose window starts too high (cut by its source) makes the joiner wait and request what is missing, and never apply a short batch; a joiner that serves a snapshot in turn, to a second joiner, gives it all it needs.
- [ ] **Run, expect FAIL → implement → PASS**, then `internal/sync` and `cmd/node`.
- [ ] **Commit:** `A snapshot carries every vertex a joiner can still apply`. Body: `[-]` the commit floor of an imported snapshot; `[&]` the history a snapshot carries follows from the common depth.

### Task 3: A stalled node asks for whole rounds (§2 rule 5)

**Files:** Modify `deep_gap.go` (+ test), `commit.go` (`clearStall`).

**Produces:** while the quorum frontier or the highest pending round is more than `deepGapRangeThreshold` above the cursor, a second request walks the rounds from the cursor to the frontier, one span of `roundsPerRange` at a time, and starts again at the cursor when it reaches the frontier. It is paced in stalled ticks, so a node in ordinary lag never sends it and a blocked one does not flood its peers. The cursor moving resets it. The request at the frontier (Task 1.8) keeps its own pace.

- [ ] **Test:** a node that holds a quorum of every round but lacks one uncited vertex, which its peers used to decide, receives it and decides the same (record that it stays blocked without the sweep); the walk covers every round between the cursor and the frontier, with a committee whose rounds take one response each; no sweep while the gap is ordinary; the number of requests over a long stall stays bounded per tick.
- [ ] **Run, expect FAIL → implement → PASS**, then the full package.
- [ ] **Commit:** `A stalled node asks for the rounds it may have missed`. Body: `[!]` a node back after an absence never received a vertex no one cites, although its peers had decided a round with it.

### Task 4: Integration

**Files:** Test `internal/consensus/causal_depth_network_test.go`.

- [ ] **Test:** several honest nodes with seeded delays, their cursors apart, one that joins from a snapshot during the run, one that goes away and comes back; one faulty validator that withholds chains, some resting on invented parents and some on real vertices older than the depth, and hands each tip to a single honest node. Over many seeds: the honest nodes apply the same vertices for every round they decided, compared one by one, and every one of them keeps deciding. The commit rule is still the two-round one: if a run differs in which anchor is decided rather than in what a batch holds, that is the known defect of that rule. The test must tell the two apart, and report the first kind without failing on it.
- [ ] **Run** build, vet, the consensus package, once with `-race`, then the other packages with `-short`.
- [ ] **Commit:** `Honest nodes apply the same vertices whatever a late chain holds`.
- [ ] **Orchestrator, after the review:** `TestScenarioEpochs` and `TestScenarioJoining` on GitHub, with the checks that compare applied vertices.
