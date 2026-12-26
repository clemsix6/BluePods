# A common depth for causal batches: implementation plan

> **For agentic workers:** execute one task at a time, test first. The global constraints, the test commands and the commit rules are those of `2026-12-02-three-round-commit.md`, section "Global Constraints". This batch runs on the same branch, after its batch 1 and before its batch 2.

**Goal:** every node applies the same vertices, however old the chain an anchor reaches and however the node joined.

**Spec:** `docs/superpowers/specs/2026-12-26-common-dag-depth-design.md`.

**Architecture:** one constant and one floor, `cursor - depth`, read by the batch walk, the storage rule, the pending buffer and the snapshot. It replaces the commit floor a snapshot import sets. A paced sweep of whole rounds from the floor completes the recovery of a node far behind.

## Batch (`review`, complex: dispatch with `model: opus`)

### Task 1: One floor for the batch and for storage (§2 rules 1, 2 and 4)

**Files:** Create `internal/consensus/causal_depth.go` (+ test); Modify `anchor.go` (`causalBatch`, `collectCausal`, `missingAncestors`, `missingFrontierAbove`, `absentBelow`), `commit.go` and `dag.go` (every write of `lastCommitted`), `validate.go` (`validateParents`), `known_producer.go` (`worthSettingAside`), `pending_names.go`, `pending_shares.go`, `pending_requests.go`.

**Produces:**
- `const maxCausalDepth`, whose comment says what bounds it on each side: longer than any run of skipped rounds, no longer than the shortest epoch, so that an epoch is settled after its last vertex. A test holds it at or below `EpochGraceRounds`; Task 4.0 of the three-round plan moves the test to the shortest epoch the network file accepts, once that check is on the branch.
- `func causalFloor(round uint64) uint64`, zero near genesis, and `func (d *DAG) storageFloor() uint64`, the floor of the commit cursor read without the commit lock. The cursor and its floor move through one function, at construction, on restore, on import and after each decided round.
- The walks take a floor from their caller: the one of the round being decided, also for the indirect decision, which walks the history of an anchor from a later round and must still see down to the round it decides.
- One rule for every reader of a parent link, in validation, walks, names and requests: the parent's round is its child's minus one, and a link that implies a round below the floor is never looked at, whether this node holds a vertex under that hash or not. Above the floor, the parent must be stored, and at the round the link implies.
- A vertex below the floor is dropped before any lookup, named or not, with no event. The pending buffer lets go of entries and names below the floor when shares are applied, never requests them, and an entry whose only absent parents fall below the floor is stored at the next retry. A cursor that advances triggers that retry.

- [ ] **Test:** the recorded case, reduced (a chain uncited for more than the depth, then cited by an anchor's history; a node with full history against one that imported a snapshot); a vertex exactly at the floor of the anchor applied and the one below not; near genesis; a gap at the floor stops the batch and is requested, a gap below it is neither; an entry that waited for a parent is stored once the floor passes that parent, without any new arrival; a link that lies about its round, from a vertex sitting exactly at the floor to one that only some nodes hold: every node stores the child and none applies the other vertex through it, and a node with a lower cursor, which refuses the child at first, stores it once its own floor has passed the link; an indirect decision whose resolving anchor is more than the depth above the round decided; a vertex below the floor from a known producer, from a stranger and named by a waiting vertex; a restart restores the floor with the cursor; a vertex as late as the rule allows is credited in its own epoch before that epoch is settled, with the shortest epoch, and one round later it is not applied.
- [ ] **Existing tests that change:** those that write `lastCommitted` directly (`deep_gap_test.go`, `commit_deterministic_test.go`, `epoch_accumulators_test.go`, `regime_test.go`, `events_emit_test.go`, `rangecatchup_test.go`) go through the function that moves the cursor, or the published floor stays behind; `joiner_ingress_test.go` is written around the import's own floor and moves to the common one, each case keeping what it protects. The import's floor stays in the store, unread, until Task 2.
- [ ] **Run, expect FAIL → implement → PASS**, then the full package.
- [ ] **Commit:** `No batch reaches below a common depth`. Body: `[!]` an old chain nobody cited was applied by nodes with full history and in part by nodes that had joined from a snapshot; `[!]` a late chain sent a joiner back towards genesis.

### Task 2: A snapshot carries everything from the floor up (§2 rules 3 and 4)

**Files:** Modify `regime_sync.go` (`ExportConsistentCut` loses its parameter), `internal/sync/manager.go` (its history constant and the provider interface), `store.go` and `store_committed.go` (the commit floor, its key and its loading are removed), `cmd/node/sync.go` (the check, and the purge below the window goes with `PurgePendingBeforeRound` if nothing else uses it), the providers used by the tests of `internal/sync` and `cmd/node`.

**Produces:**
- The exported window starts at the floor of the commit cursor and ends at the round cursor, or at the commit cursor when that one is higher. A node that has just restarted has a round cursor of zero until a vertex reaches it, and exported almost nothing.
- `func CheckSnapshotWindow(cursor uint64, vertices []VertexEntry) error`, called by the joiner before it builds its state: the lowest round is no higher than the floor, and every parent link that implies a round at or above the floor names a vertex of the snapshot. The join fails with a clear error, like any other bad snapshot. An import sets no floor of its own.

- [ ] **Existing tests that change:** `snapshot_window_test.go`, `regime_test.go`, `cmd/node/index_test.go` and the two providers pass a history length; `joiner_ingress_test.go` calls `belowCommitFloor`.
- [ ] **Test:** the snapshot tests of batch 1, on the new bound; a source that restarted and received nothing since gives its joiner a whole window, and no vertex is applied twice (record how many were); a window that starts too high, a missing parent above the floor and an empty window at a high cursor are refused; a missing parent below the floor is not; a source near genesis; a joiner that serves a snapshot in turn, to a second joiner, gives it all it needs.
- [ ] **Run, expect FAIL → implement → PASS**, then `internal/sync` and `cmd/node`.
- [ ] **Commit:** `A snapshot carries every vertex a joiner can still apply`. Body: `[-]` the commit floor of an imported snapshot; `[&]` the history a snapshot carries follows from the common depth; `[!]` a node that had just restarted gave its joiners a snapshot without its last rounds, and they applied vertices twice.

### Task 3: A stalled node asks for whole rounds (§2 rule 5)

**Files:** Create `internal/consensus/round_sweep.go` (+ test); Modify `commit.go` (both stall paths, `clearStall`), `store.go` (`rawRange`), `cmd/node/vertexfetch.go`.

**Produces:**
- The sweep: once the cursor has been stuck for a grace that ordinary decisions never reach, whether it waits for a decision or for part of a batch, it asks for one round at a time, from the floor to the quorum frontier included, then starts again at the floor. It keeps its own pace, slower than the stalled tick: most of what it brings is already held, and a halted network must not flood itself. A whole pass takes well under a minute at the usual distance. The cursor moving resets it. The distance to the frontier plays no part. The request at the frontier (Task 1.8) keeps its own pace and its own condition.
- The answer: `rawRange` starts at a random vertex of each round, and stops at a number of bytes that leaves room for the response's headers in the network's message limit, as well as at `MaxRangeVertices`. One vertex always fits.

- [ ] **Test:** three schedules, each with a note that the node stays blocked without the part it is there for. (a) A node holds a quorum of every round but lacks one uncited vertex its peers used to decide, and the network stops a few rounds above it: it receives the vertex and decides the same. (b) The same, with more invented parents under honest vertices than one share asks for: the genuine late chain below its cursor is received all the same. (c) One validator signed more vertices than a response carries, in the round of the missing one and in the round below: a bounded number of passes brings it. Also: nothing is swept during ordinary decisions, nor before the grace; the requests of a long stall stay within the pace; a round of large vertices is served within the message limit, over several requests.
- [ ] **Run, expect FAIL → implement → PASS**, then the full package and `cmd/node`.
- [ ] **Commit:** `A stalled node asks for the rounds it may have missed`. Body: `[!]` a node back after an absence never received a vertex no one cites, although its peers had decided a round with it; `[!]` a round with more vertices than one response carries could not be fetched in full.

### Task 4: Integration

**Files:** Test `internal/consensus/causal_depth_network_test.go`.

- [ ] **Test:** several honest nodes with seeded delays, their cursors apart, one that joins from a snapshot during the run, one that goes away and comes back; one faulty validator that withholds chains, some resting on invented parents, some on real vertices older than the depth and some lying about the round of a parent only one node holds, and hands each tip to a single honest node. Over many seeds: the honest nodes apply the same vertices for every round they decided, compared one by one, and every one of them keeps deciding. The commit rule is still the two-round one: if a run differs in which anchor is decided rather than in what a batch holds, that is the known defect of that rule. The test must tell the two apart: it stops comparing a run at the first round decided differently, reports a halt of the rule itself apart, and fails if fewer than a set number of runs were compared to the end, or it would pass while proving nothing.
- [ ] **Run** build, vet, the consensus package, once with `-race`, then the other packages with `-short`.
- [ ] **Commit:** `Honest nodes apply the same vertices whatever a late chain holds`.
- [ ] **Orchestrator, after the review:** `TestScenarioEpochs` and `TestScenarioJoining` on GitHub, with the checks that compare applied vertices.
