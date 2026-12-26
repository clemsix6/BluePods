# Admissible Vertices, Three-Round Commit and Paced Production Implementation Plan

> **For agentic workers:** this plan is executed one batch at a time, tasks in order, one fresh implementation subagent per task in batches 1 to 5 and one per batch after that, **each task ends in exactly one commit** (an integration task that only verifies commits nothing when everything is green). Never amend, rebase, checkout, pull or force-push. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement the spec: vertices stored independently of the receiver's progress, an admissibility predicate evaluated by the commit rule, the Mysticeti three-round decision rule, production without a bootstrap regime, paced rounds, and a vertex whose signed bytes are the bytes that travel; then align the scenarios and the documents of record.

**Architecture:** Ingress and admissibility first (the rule's safety argument rests on them), then the rule, then a property test that proves arrival order cannot change a decision. These three are proven on DAGs built by hand with a given committee. The bootstrap regime leaves only then, once the founding committee is on `main`, and production is written for strict rounds alone. Faster rounds come after, because they make partial views the common case.

**Tech Stack:** Go 1.26 (`go.mod`), Pebble storage, structured events (`internal/events`), the scenario environment (`test/harness`, `test/scenarios`, document of record `test/TESTING.md`).

**Spec:** `docs/superpowers/specs/2026-12-02-three-round-commit-design.md`. Section numbers below (§) refer to it.

**Branch:** `fix/consensus-three-round-commit`. Every path below is relative to the repository root; the dispatch gives the worktree's absolute path.

## Global Constraints

- Go rules (the project's Go style): functions 15-25 lines, files under 300 lines (split by responsibility; `anchor_decision.go` and `dag.go` are already over, so new logic goes in new files), minimal unexported API, a docstring on every function, type and struct field, errors wrapped `fmt.Errorf("...:\n%w", err)`. Comments state intent and invariants, never values or time.
- Integer stake math goes through `cappedStakeOf` and `quorumReached` (`internal/consensus/stake.go:48`, `:64`), never raw operators.
- The commit path holds `commitMu`; production holds `roundMu`. Production must never take `commitMu` (a commit batch would stall production): everything production reads from commit state goes through an atomic mirror.
- **Nothing is added to the bootstrap regime.** Until batch 4 a DAG configured with `minValidators` keeps the old rule and the old production whole, and a DAG without it uses the new rule for every round. No code or test covers a mix of the two.
- **Events:** the `rule` attribute (§7) lands with a row update in `internal/events/catalog.go` and the `test/TESTING.md` event table in the same commit. No event or attribute is renamed or removed; a commit that adds or removes a `reason` of `consensus.vertex.rejected` updates its row in `test/TESTING.md` and says so. The task that changes when `consensus.round.advanced` fires says so in its commit body.
- **Tests run in the foreground, one package at a time, bounded:** `go test ./internal/consensus/ -count=1 -timeout 600s` (single tests: add `-run <Name>`). Fast gate: `go test -short ./... -timeout 300s`. **Scenarios are run by the orchestrator, never by an implementer**: one cluster at a time on the machine, after the batch's commits exist, `go test ./test/scenarios/ -run '^TestScenarioX$' -v -count=1 -timeout 15m`. A failure becomes a follow-up fix commit. An implementer stops at the unit gate and reports.
- **Cover the neighbouring cases** of every fix: limits, refusals, restart, a lagging node, a malicious node. A scenario only where real nodes are needed. Never weaken a test to make it pass.
- **Shell:** no command that deletes files, in any form, even quoted inside a text. Stop only processes you started, by PID.
- The repository is public: no personal name, path or secret in code, tests, commits or documents.
- Commits: title line with no prefix, body lines `[+] [-] [&] [!]`, no footer. Comments and test messages never cite plan task numbers, review findings or bug registers.
- **Reproductions:** each one named below exists outside the repository; the dispatch gives its path, and the task that owns it copies it in. A failing reproduction is never committed before its fix, so the package stays green after every task.
- **Assert decisions, not the cursor:** a test on the commit rule checks the kind and the hash of each decided round. A rule that skips everything also moves the cursor.
- Each batch leaves `go build ./... && go vet ./...` green with the new code reachable.

## Execution model (batches)

| Batch | Subject | Spec § | Tasks | Marks | Waits for |
|---|---|---|---|---|---|
| 1 | What a node accepts, admissible vertices | 3.1, 3.2, 3.6 | 9 | `review`, complex (opus) | the atomic round write |
| | A common depth for causal batches | its own spec and plan, `2026-12-26-common-dag-depth.md` | 4 | `review`, complex (opus) | |
| 2 | Three-round decision rule | 4 | 6 | `review`, complex (opus) | |
| 3 | Proof by delivery order | 4.7, 8 | 3 | complex (opus) | |
| 4 | No bootstrap regime, strict production | 3.3-3.5, 3.7, 4.9, 4.10 | 8 | `review`, complex (opus) | the founding committee |
| 5 | Paced production and vertex size | 5 | 5 | complex (opus) | |
| 6 | Vertex format | 3.8 | 3 | complex (opus) | the object-kind change, the network identity |
| 7 | Round-denominated parameters and scenarios | 5.6, 8 | 3 | | |
| 8 | Documents of record | 9 | 2 | | |

**Three `review` marks, one above the usual two.** Batches 1 and 2 carry the safety argument. Batch 4 carries its remaining assumption, one vertex per validator per round across restarts, which a wrong version breaks without failing a build, and it is written after another change has landed under it.

## File map

Created (internal/consensus): `pending_buffer.go`, `pending_retry.go`, `pending_shares.go`, `pending_names.go`, `pending_requests.go`, `producer_set.go`, `known_producer.go`, `vertex_form.go`, `admissible.go`, `commit_tally.go`, `direct_decision.go`, `indirect_decision.go`, `parent_choice.go`, `round_cursor.go`, `production_position.go`, `production_gate.go`, `production_pacing.go`, and their `_test.go` files; `hostile_ingress_test.go`, `fabricated_parent_test.go`, `removed_producer_test.go`, `joiner_ingress_test.go`, `snapshot_window_test.go`, `deep_gap_test.go`, `commit_wedge_drift_test.go`, `partial_view_test.go`, `admissible_rule_test.go`, `delivery_order_test.go`, `restart_production_test.go`, `committee_change_test.go`.
Modified: `validate.go`, `build.go`, `header.go`, `anchor_decision.go`, `commit.go`, `dag.go`, `anchor.go`, `epoch.go`, `eligible.go`, `anchorbundle.go`, `regime_sync.go`, `store.go`, `internal/events/consensus.go`, `internal/events/catalog.go`, `internal/sync/manager.go`, `types/vertex.fbs`, `test/scenarios/scenario_consensus_test.go`, `test/scenarios/scenario_anchor_crash_test.go`, `test/TESTING.md`, `docs/WHITEPAPER.md`, `README.md`.
Deleted: `regime.go` and what is left of the two-round rule in `anchor_decision.go`, with their tests (batch 4).

---

# Batch 1 — What a node accepts (`review`, complex: `model: opus`)

**Spec:** §3.1, §3.2, §3.6.

**Why `review`:** batch 2's safety argument (L3) and every later test build on the predicate's exact semantics: which parents count (stored, round r - 1, producer read from the parent), what "not yet admissible" means, which weights. The same argument assumes that a vertex one honest node cited can be stored by every other. A wrong version still compiles and passes its own tests.

**Nine tasks rather than five:** each is one commit with its own regression test, dispatched to a fresh subagent. Two reviewers read the batch once it is complete, one part each and both with the whole diff at hand: what a node accepts (Tasks 1.3 to 1.6), and what it sets aside, asks for again or receives in a snapshot (Tasks 1.1, 1.2, 1.7 to 1.9).

**Context (verified on the branch base):** `AddVertex` (`dag.go:477`) validates, then buffers on a missing parent or an unknown producer; the retry pass revalidates the buffer after each stored vertex. `validateProducer` (`validate.go:197`) reads the live set. `validateParentsQuorum` (`validate.go:346`) is a one-known-parent check; `validateParentLink` (`validate.go:301`) skips parents of unknown producers. `HoldersForEpoch` is lock-free (`epoch.go:698`). The commit floor is set by a snapshot import alone (`store.go:387`). A range response carries `vertexRangeChunk` vertices (`cmd/node/vertexfetch.go:21`).

### Task 1.1: Nothing unsigned enters the pending buffer, and the buffer is bounded (§3.6)

**Files:** Create `internal/consensus/pending_buffer.go` (+ test), moving the buffer out of `dag.go`; `internal/consensus/hostile_ingress_test.go` (reproduction, its forged-copy case only); Modify `validate.go` (`validateVertex` order), `dag.go`.

**Produces:**
- `validateVertex` checks identity and signature first, then producer, epoch, parents and the rest.
- The buffer keeps, per entry, the data, round and producer. Shares: one per known producer, one for all unknown producers together, each limited in entries and in bytes by package constants. A full share drops its highest round, newcomer included. Known or unknown is evaluated when the share is applied, so a registration moves the entry to its producer's own share.
- A retry re-checks the producer and the parents only: identity and signature were proven before the entry was made.
- `highestPendingRound` counts known producers' entries only.

- [x] **Test:** the forged copy; the same with a corrupted body and with a mismatched hash; a flood from unknown producers evicts no known producer's entry and stays within its share; one known producer's flood evicts nobody else's entry; a full share keeps its lowest rounds, and the evicted ones complete once delivered again; an unknown producer's huge round does not reach the range request.
- [x] **Run, expect FAIL → implement → PASS**, then the full package.
- [x] **Commit:** `Pending vertices are verified first and bounded per producer`.

**As built:** the retry runs everything after the signature (`validateSignedVertex`), and the buffer is split in `pending_buffer.go` and `pending_retry.go`. Shares are per signer here; Task 1.2 replaces that rule.

### Task 1.2: Shares follow the history (complex, §3.6)

**Files:** Create `internal/consensus/pending_shares.go` (+ test); Modify `pending_buffer.go`, `pending_retry.go`, `commit.go` (the requests of missing parents), `epoch.go` and the registration path where the known set changes.

**Produces:**
- One share per known producer, holding its waiting vertices and every waiting vertex those name, at any depth. One entry is stored once and counted in each share that holds it. One common allotment for the vertices no known producer's history names.
- Naming is recorded on the parent's hash when the child is set aside, survives the child's eviction, and is dropped with the share that made it. Names outlive the vertices that made them, so each share has its own cap on them, and keeps those of the lowest rounds.
- A hash the commit loop asks for (`requestMissingAncestors`, `requestMissingFrontier`) counts as named, under the producer of the vertex being decided.
- A full share drops its highest round, newcomer included. An entry leaves the buffer when no share holds it.
- A registration starts naming for the producer's waiting vertices at once. A producer that leaves the known set loses its share, and what other shares hold stays.
- Each share asks for a bounded number of missing parents per stalled tick, lowest rounds first. The shares take turns, one hash each, starting from another share at each tick, because the fetcher ignores what exceeds its requests in flight.
- `isNamed(hash Hash) bool`, which Task 1.3 reads.

- [x] **Test:** a known producer fills its own share with low-round noise, and its genuine vertex, which an honest vertex names, still completes (record that Task 1.1's rule never stores it); a chain longer than a share, and a round wider than one, both complete; an entry held by two shares survives eviction from one; a child evicted while its parent is in flight, then the parent arrives; a stored vertex whose missing parent comes from a removed producer; strangers' noise against a short strangers' chain; registration and removal; two faulty producers with hundreds of parents invented at round 0, against a fetcher that accepts a bounded number of requests at once, do not keep an honest share's missing parent from being requested; a producer whose vertices are evicted at once does not grow the names past their cap.
- [x] **Run, expect FAIL → implement → PASS**, then the full package.
- [x] **Commit:** `A pending share holds the history its producer names`. Body: `[!]` a validator that filled its own share kept its genuine vertex, cited by others, from ever being stored.

**As built:** `isNamed(hash Hash, round uint64)` takes the round a child implies, so a child that lies about it names nothing. What the commit loop asks for is named under a share of its own, not under the decided vertex's producer, whose own noise could evict it. Names no waiting vertex makes are capped per share by `maxPendingShareNames`, which must be no smaller than the parent limit of Task 1.6. Shares are applied in one pass over the buffer, once a fixed fraction of it has arrived, so the buffer may exceed the bounds by that fraction in between. `missingCausalRoots`, `missingCausalAncestry` and `pendingParentSnapshot` are gone; `missingAncestors` and `missingFrontierAbove` return hash and round. Files: `pending_shares.go`, `pending_names.go`, `pending_requests.go`, `producer_set.go`.

### Task 1.3: Storing a vertex never depends on the receiver's progress (complex, §3.6)

**Files:** Create `internal/consensus/known_producer.go`, `internal/consensus/fabricated_parent_test.go`, `removed_producer_test.go`, `joiner_ingress_test.go` (reproductions given by the dispatch); Modify `validate.go` (`validateVertex`, `validateParentLink`, `validateParentsQuorum` removed, `validateFeeSummary`, their docstrings), `pending_retry.go`, the comments or cases in `commit.go` and `events_dag_test.go` that describe the removed exceptions, `internal/events/consensus.go` (the reasons listed in the comment), `test/TESTING.md` (the row of `consensus.vertex.rejected`).

**Produces:**
- `validateParentLink`: an absent parent always returns the missing-parent error, whatever its producer and whatever the store's commit floor. The parent-round check is unchanged.
- A vertex at or below the store's commit floor is set aside only when it is named; otherwise it is dropped, without a rejection event of its own kind.
- `validateVertex` runs `validateParents` for every vertex: the convergence window no longer skips it. The one-known-parent refusal is gone, with its reason `parent_quorum`.
- An unknown producer's vertex is stored when it is named: `isNamed` with its own round, or listed as a parent by a stored vertex of a known producer. Setting a known producer's vertex aside triggers a pass over the buffer, so a vertex that was waiting for a name is stored without waiting for another arrival.
- `validateFeeSummary` and its reason `fee_summary` are removed, with the tests that only pin the check. The field leaves the format in batch 6; until then `buildFeeSummary` is unchanged.

- [x] **Test, reproductions:** a fabricated parent with an unknown, a known and a removed producer named in the link; a removed validator's late vertex, at the boundary that removes it and at the following one; two overlapping joiners (the given reproduction relies on a node adding itself to its own set before its registration commits: build the fixture without it); a snapshot joiner, one validator signing a vertex at the edge of the window over an invented parent with a private chain up to the frontier: the joiner never stores nor cites the chain, and the others keep deciding; a validator back after more than a window announces its old last vertex: a joiner drops it and requests nothing.
- [x] **Test, neighbours:** a transaction on a replicated object, the producer and the receiver holding different validator counts (record that the base refuses the vertex before changing anything); an unknown producer's vertex nobody names is never stored; a chain of two unknown-producer vertices named only at its tip is stored; nodes on both sides of each case end with the same decided rounds and the same stored set.
- [x] **Run, expect FAIL → implement → PASS**, then the full package.
- [x] **Commit:** `Any vertex an honest node cites can be stored by every other`. Body: `[!]` one validator could halt the chain with a parent that does not exist; `[!]` a node froze on a vertex of a validator it had removed or not registered yet; `[!]` a node froze on a vertex whose fee summary it computed differently; `[-]` rejection reasons `parent_quorum` and `fee_summary` (breaking for a consumer of the event attribute).

**As built:** the pass over the buffer runs only when a vertex set aside gives a waiting vertex its first name, a named stranger's vertex included; `bufferPendingVertex` returns that as a bool. "Listed by a stored vertex" needs no mechanism of its own: the commit loop names what a stored history lacks under its own share, and the vertex is stored at the next retry. `worthSettingAside` (`known_producer.go`) holds the floor rule, and skips a vertex stored in the meantime, whose name is already gone. Added test files: `ingress_node_test.go` (helpers), `known_producer_test.go`, `fee_ingress_test.go`.

### Task 1.4: The admissibility predicate

**Files:** Create `internal/consensus/admissible.go`, `internal/consensus/admissible_test.go`.

**Produces:**
- `type admissibility int` with `notYetAdmissible`, `thin`, `admissible`.
- `func (d *DAG) vertexAdmissibility(hash Hash) admissibility`: round 0 is admissible; otherwise every listed parent must be stored (else `notYetAdmissible`); the distinct producers (read with `extractProducer` from the stored parent vertex, never from the link) of parents whose round is `r-1` are weighed with `cappedStakeOf` against `HoldersForEpoch(commitEpochForRound(r-1))`; an unresolved snapshot is `notYetAdmissible`; quorum is `admissible`, otherwise `thin`.
- `type decisionPass struct` holding a per-pass memo `map[Hash]admissibility` and a `status(hash Hash) admissibility` accessor returning all three values: the tallies count `admissible` only, while the indirect rule must tell `notYetAdmissible` from `thin` (§4.3). One pass is created per decision of the commit cursor round (§4.5); nothing is cached across passes.

- [x] **Test** (equal-stake 4 and 7 validator fixtures, vertices inserted with `store.add` as the package tests do): one parent (own previous) is thin; parents at quorum are admissible; parents one producer short are thin; a missing parent is `notYetAdmissible` and becomes admissible once stored, matching a node that held it from the start; an equivocator's two parents count its stake once; a parent at the wrong round does not count; a link whose producer field lies (names a quorum member, hash is another producer's vertex) counts the real producer; a parent from a producer outside the snapshot weighs nothing; unresolved snapshot is `notYetAdmissible`.
- [x] **Run, expect FAIL → implement → PASS** (`go test ./internal/consensus/ -run Admiss -count=1 -timeout 300s`).
- [x] **Commit:** `Admissibility predicate for vertices`.

**As built:** `admissible.go` reads the producer from the stored parent and exposes `decisionPass.status(hash)`; the per-round accessor of batch 2 is `roundStatus`.

### Task 1.5: One accepted form, signature before body (complex, §3.6)

**Files:** Create `internal/consensus/vertex_form.go` (+ test); Modify `build.go` (the producer writes its vertex through the shared function), `validate.go` (`validateSignature`'s order, a reason `not_canonical`), `internal/events/consensus.go`, `test/TESTING.md`, and the test fixtures that write vertices with another field order.

**Produces:**
- `func canonicalVertex(v *types.Vertex) []byte`: the one serialization a vertex may take. Production emits its output, the receiver compares the received bytes with it.
- The order in validation: identity computed over the header with the declared body hash, then the signature, then the body rebuilt and compared. A forged signature costs no rebuild.
- `validationReason` returns `not_canonical` for a vertex in another form.
- The verifier of untrusted bytes at the top of `AddVertex` comes from `main` or from its branch; this task runs after it and does not repeat its bounds.

- [x] **Test:** the padded-vertex reproduction (appended bytes); a gap slipped between two fields; the genuine vertex accepted after its padded copy; a stranger's forgery with a full-size body triggers no rebuild (count calls through a test hook, not time); every kind of transaction the client can send goes through production and is accepted by a second DAG, including empty vectors, absent optional fields and an attested transaction; two valid signatures over one identity are both accepted forms and store one vertex.
- [x] **Run, expect FAIL → implement → PASS**, then the full package.
- [x] **Commit:** `A vertex is accepted only in the form its producer writes`. Body: `[!]` a relay could swell another validator's vertex to the network's message limit; `[+]` rejection reason `not_canonical`.

**As built:** the reasons come from `classifyRejection`. `signVertex` and `canonicalVertex` share `sealVertex`, so production and the check cannot drift; `buildSignedVertex` is gone and the test fixtures sign through `signVertex`. `validateSignature` takes the received bytes and ends with `validateBody`. This branch was written without the verifier of untrusted bytes: until it is merged, a crafted length inside a signed vertex can still make the body check slow. Nodes with and without this change refuse each other's vertices.

### Task 1.6: A vertex names a bounded number of parents (§3.6)

**Files:** Create `internal/consensus/parent_choice.go` (+ test), moving `collectParents` out of `dag.go`; Modify `validate.go` (`validateParents`), `internal/events/consensus.go`, `test/TESTING.md`.

**Produces:**
- `maxVertexParents`, one package constant read by both sides. Its comment says what it must stay above (every member of the largest committee can be cited), what it must not exceed (`maxPendingShareNames`), and what it is for.
- `validateParents` refuses for good a vertex over it, before looking any parent up.
- `collectParents` returns at most that many, in this order (§3.4): the node's own previous vertex, one vertex per holder of the previous round's committee as the snapshot gives it (never the live set), one per other registered validator, one per unknown producer, then further vertices of producers already cited. The order only matters past the limit; under it, the returned list is the one of today.
- `validationReason` returns `too_many_parents` for the refusal.

- [x] **Test:** at the limit stored, one over refused and never buffered; a known producer's flood of double signatures in one round, above the limit: the vertex produced next is under it, is admissible, and cites every holder; strangers' vertices above the limit never push out a holder, nor a registered validator that is not a holder yet; under the limit the list and its order are unchanged. Set the limit through an unexported field or variable if building that many vertices makes the test slow, and keep one test on the real constant.
- [x] **Run, expect FAIL → implement → PASS**, then the full package.
- [x] **Commit:** `A vertex names a bounded number of parents`. Body: `[!]` one validator could make every node store as many foreign vertices as it cited; `[+]` rejection reason `too_many_parents`.

**As built:** the limit is checked before the producer, so an oversized vertex of a stranger is refused too and never waits. `chooseParents` takes the limit as a parameter, which is how the tests lower it; one production test uses the real constant.

### Task 1.7: A snapshot covers every undecided round (§3.6)

**Files:** Modify `internal/consensus/regime_sync.go` (`ExportConsistentCut` and its docstring), `internal/sync/manager.go` (the comment on the history constant); Test `internal/consensus/snapshot_window_test.go` (reproduction given by the dispatch).

**Produces:** the exported window starts `historyRounds` below the lower of the commit cursor and the round cursor, and still ends at the round cursor.

- [x] **Test:** the reproduction, and its control with the cursor inside the window, comparing the vertices applied and not only the cursor; a cursor at zero; a cursor lower than the history length; a source up to date exports the same window as before. Check what bounds the size of a snapshot on the wire and report it: the window now grows with the source's lag.
- [x] **Run, expect FAIL → implement → PASS**, then `internal/sync`.
- [x] **Commit:** `A snapshot covers every round its source has yet to decide`. Body: `[!]` a node that joined from a lagging source missed part of the history without any error.

**As built:** as planned. A snapshot travels as one message, compressed, and nothing else bounds it, so a source far enough behind can no longer serve one: its window grows with its lag. A joiner then has to ask another source.

### Task 1.8: A lagging node asks for the rounds it lacks (§3.6)

**Files:** Modify `internal/consensus/commit.go` (`requestDeepGapRange`); Create `internal/consensus/deep_gap_test.go`.

**Produces:** `func (d *DAG) quorumFrontier(from uint64) uint64`, the first round at or above `from` whose stored producers lack the stake quorum under its weights; an unresolved snapshot counts as lacking. Tasks 2.4, 4.3 and 4.5 reuse it. The range starts at `quorumFrontier(commit cursor)`, that round included, and spans at most the number of rounds one response can carry for the current committee, one round at least. The highest pending round still triggers it, and no longer sizes it. The response size is a constant of the consensus package that `cmd/node/vertexfetch.go` reads, so the two cannot drift.

- [x] **Test:** through a fake fetcher that answers like the node's (lowest rounds first, at most one chunk): a node 60 rounds behind with a committee whose three undecided rounds fill a chunk catches up while the network advances (record that the base does not); the same with a small committee; an announced round near the top of the range changes no request; a gap that starts inside a partly received round; a late founder that lacks round 0 itself.
- [x] **Run, expect FAIL → implement → PASS**, then the full package.
- [x] **Commit:** `A lagging node asks for the rounds it lacks`. Body: `[!]` past some committee size a node far behind received the same known vertices at every request.

**As built:** `quorum_frontier.go` holds `quorumFrontier` and `holdsStakeQuorum`; `deep_gap.go` holds the request and `MaxRangeVertices`, exported for `cmd/node/vertexfetch.go`. No request is made when the frontier is above the highest buffered round. A response is bounded by a number of vertices and not by bytes, so a range of heavy vertices can still exceed the network's message limit; that bound belongs to the session that serves the requests.

### Added while building Task 1.9: a node announces its founding vertex again

The integration test stalled at round 0 without any attack. `frontierLeafToRebroadcast` read a last signed round of zero as "nothing signed", so a network whose first vertices were lost never started. The store now tells the two apart. Production changes belong to batch 4, but this one blocks Task 1.9. `nextProductionRound` reads zero the same way: Task 4.4 covers it.

- [x] **Commit:** `A node announces its founding vertex again`.

### Task 1.9: Integration — the whole ingress together

**Files:** Test `internal/consensus/hostile_ingress_test.go`.

- [x] **Test:** in-process DAGs without `minValidators`, wired by a broadcaster and a fetcher with seeded delays, one of them faulty and using at once: invented parents, double signatures up to the parent limit, padded copies of the others' vertices, a chain withheld then released, noise in its own share. The honest nodes keep storing each other's vertices, and end with the same stored set up to the last common round.
- [x] **Run** `go build ./... && go vet ./... && go test ./internal/consensus/ -count=1 -timeout 600s && go test -short ./... -timeout 300s`, all green, and the package once with `-race`.
- [x] **Commit:** `One faulty validator cannot keep honest vertices from being stored`.
- [ ] **Orchestrator, after the review:** `TestScenarioConsensusBasics`, `TestScenarioJoining`, `TestScenarioColdRestart`, one at a time. These clusters still run the bootstrap regime: a decision that differs between nodes before the strict start is the known fork, not a failure of this batch.
- **As built:** no broadcaster, no clock and no goroutine: a tick delivers what is due and gives each node its turn, so a seed replays the same run. The test spans `hostile_ingress_test.go`, `ingress_storm_test.go`, `ingress_storm_check_test.go`, `storm_node_test.go`, `storm_outsider_test.go` and `faulty_validator_test.go`. It fails when an attack stops reaching the honest nodes, so a later refusal must come with another form of the attack. It takes most of the package's time under `-race`.

### Task 1.10: What the review of the batch found (§3.6)

- [x] Tests first, each red before its fix: `vertex_limits_test.go`, `own_vertex_test.go`, `named_strangers_test.go`.
- [x] **Commit:** `Only committed members leave a mark in the committed state`.
- [x] **Commit:** `No node stores a vertex the network cannot complete, check cheaply or serve`.
- **As built:** `vertex_limits.go` holds the limits of a vertex and the production that obeys them (`fillVertex` replaces `takePendingTxs`). `validateVertex` settles everything the bytes settle, then calls `validateInContext`, which is all a pending vertex goes through again. An absent parent is the typed error `absentParent`, and the waiting entry keeps it.

### Task 1.11: A silent peer costs a short wait (§3.6)

- [x] Tests first: `cmd/node/silent_peers_test.go`.
- [x] **Commit:** `Silent peers no longer keep a late node behind`.
- **As built:** `vertexfetch.go` asks through `askInTurn`, over `peersInTurn`, which reads the connected peers again at each turn and gives validators first (`DAG.IsValidator`).

### Task 1.12: An arrival costs what waits for it (§3.6)

- [x] Tests first: `late_node_test.go`, `pending_cost_test.go`, and the lines of the buffer the review found without a test.
- [x] **Commit:** `A late node catches up whatever waits beside it`.
- **As built:** `DAG.pendingChildren` lists waiting vertices under the parent they lack. `AddVertex` calls `releaseChildren(hash)`; `processPendingVertices` is the full pass, run by the liveness loop, a registration, and a vertex set aside that names others waiting. `absentParent` holds the parent's place, and `validateInContext(v, found)` goes on from there. `settlePendingShares` returns what it read, and `pendingMissingParents` rests in proportion. A vertex stored or refused after a wait is announced like any other.
- `raceDetector` sizes the tests that measure speed: under the race detector they look for races only.

---

# Batch 2 — Three-round decision rule (`review`, complex: dispatch with `model: opus`)

**Spec:** §4.

**Why `review`:** everything after builds on the rule; a wrong rule can pass its own tests while forking under other delivery orders. Batch 3 is the property test, but the review catches what a property test's generator does not.

**Context:** `anchorStatus` (`anchor_decision.go:74`) is the sole decision entry point, called from `commitNextRound` (`commit.go:100`); `markQuorumIfDirect` (`commit.go:370`) calls `directAnchorVerdict`. The old rule stays whole for a DAG configured with `minValidators`, and leaves in batch 4 (§4.10). New files carry no "strict" in their names: there is one rule at the end. Reproductions to make permanent: the partial-view file (helpers `pvBuild`, `pvAdd`, `pvFixture`, `pvPickRound`) and `commit_wedge_drift_test.go`.

### Task 2.1: Test vertices name their parents' real producers

**Files:** Modify `internal/consensus/dag_test.go` (`buildTestVertexAnchored` and the helpers over it) and the tests that build links by hand.

The shared builder writes an all-zero producer in every parent link. The new rule reads a vote from the link's producer, so every vertex built that way is a non-vote, a healthy DAG skips every round, and a test that only watches the cursor passes.

- [ ] The builder resolves each parent's producer from the vertices the test has built, and fails the test on a parent it does not know unless the caller names the producer explicitly (the lying and fabricated links). No production code changes, no assertion changes.
- [ ] **Run** the full package, green on the current rule.
- [ ] **Commit:** `Test vertices name the real producers of their parents`.

### Task 2.1b: The designated producer is drawn by stake (§4.12)

**Files:** Modify `internal/consensus/anchor.go` (`anchorProducerFor`), `stake.go` (the per-member capped weights, shared with `cappedStakeOf`), `eligible.go` if the fallback moves (+ tests).

**Produces:** the hash of the round scaled onto the total weight with a full-width multiplication, never a remainder, which would favour the first keys when the total nears the width of the integer. Weights come from the whole frozen committee, then only eligible members take part.

- [ ] **Test:** over many rounds, each member is designated in proportion to its capped stake, a member above the cap no more than the cap allows, and a crowd of tiny members no more than their stake together; a jailed member never; no eligible member with weight, and a committee without stake; the same draw on nodes that built the committee in different orders, after a restart, and on a node that joined from a snapshot; a delegation or a registration committed during the epoch changes nothing before the next freeze.
- [ ] **Commit:** `The designated producer is drawn by stake`. Body: `[!]` many small validators could be designated for most rounds and have them skipped.

### Task 2.2: Votes, non-votes and certificates (complex)

**Files:** Create `internal/consensus/commit_tally.go` (+ test).

**Produces:**
- `func voteOf(v *types.Vertex, designated Hash) (Hash, bool)`: the hash of the first parent link whose producer field equals `designated`; false when none (a non-vote).
- `func (p *decisionPass) votersFor(round uint64, designated Hash) (votes map[Hash]map[Hash]bool, nonVoters map[Hash]bool)`: over counted (admissible) round vertices, per distinct producer.
- `func (p *decisionPass) isCertificate(c Hash, candidate Hash, designated Hash) bool`: c is counted and its stored parents at `round(c)-1` that are counted and vote for `candidate` carry the quorum under the weights of that round.
- `decisionPass` gains the weights accessor `weights(round uint64) (*ValidatorSet, bool)` wrapping `HoldersForEpoch(commitEpochForRound(round))`.

- [ ] **Test:** first-link vote; an honest voter citing both of an equivocator's vertices votes for the first only; a voter naming no designated link is a non-voter; an equivocating voter appears once per set; thin voters and thin certificates do not count; certificate threshold exactly at and one producer below quorum.
- [ ] **Run, expect FAIL → implement → PASS.**
- [ ] **Commit:** `Vote, non-vote and certificate tallies for the three-round rule`.

### Task 2.3: Direct verdict (complex)

**Files:** Create `internal/consensus/direct_decision.go` (+ test).

**Produces:** `type roundDecision struct { kind anchorKind; anchor Hash; direct bool }` (reuse `anchorWait/anchorCommit/anchorSkip`; add an internal `undecided` marker distinct from wait) and `func (p *decisionPass) directDecision(round uint64) roundDecision`: wait when the designated producer or W(N+1)/W(N+2) does not resolve; commit B when counted certificates for B at N+2 carry the quorum and B is admissible; skip when counted non-voters at N+1 carry the quorum; otherwise undecided.

- [ ] **Test:** direct commit; direct skip with the designated producer crashed (no vertex); thin candidate with a certificate quorum is not committed; split frontier undecided; epoch tail (round N+2 in the next epoch resolves to the proxy) decides; unresolved weights wait.
- [ ] **Run, expect FAIL → implement → PASS.**
- [ ] **Commit:** `Direct three-round verdict`.

### Task 2.4: Indirect rule, recursion, dispatch, test migration (complex)

**Files:** Create `internal/consensus/indirect_decision.go` (+ test), `internal/consensus/partial_view_test.go`; Modify `anchor_decision.go` (`anchorStatus` dispatch), `commit.go` (`commitNextRound` creates one `decisionPass` per call; indirect-walk stall requests M's ancestry via `requestMissingAncestors`), and the strict-regime cases of `anchor_decision_test.go`, `commit_wedge_test.go`, `anchor_silence_sim_test.go`, `commit_deterministic_test.go`, `commit_test.go`, `divergence_test.go` that assert two-round semantics.

**Produces:**
- `func (p *decisionPass) roundStatus(round uint64) roundDecision`, memoized: direct verdict; if undecided, the first round r in [N+3, quorumFrontier(N) - 2] (Task 1.8) with `roundStatus(r).kind != anchorSkip`; wait if none or if that status is undecided/wait; on commit of M, walk M's causal history down to round N+2 (`store` helper bounded by round; incomplete, or holding any `notYetAdmissible` candidate, voter or certificate → wait and record M for the ancestry fetch, never a skip) and commit the lowest-hash admissible candidate holding an admissible certificate in that history, else skip.
- `anchorStatus(round)`: a DAG configured with `minValidators` takes the existing function, untouched; any other takes `roundStatus(round)`. This single `if` is the whole coexistence.
- Test migration: every strict-regime test that asserts a two-round verdict moves to a DAG without `minValidators` and gets the round-(N+2) certificate layer, keeping the case it pins: C1 fork, abstain never blames, sub-quorum blame, indirect commit and skip, epoch tail, wedge classes. Tests of the relaxed regime stay as they are until batch 4.
- `partial_view_test.go`: both reproductions as permanent tests. On the fixtures as written, both views return wait. Extended with rounds N+3..N+5 where the round-N+3 designated vertex is directly committed, delivered to both views: both must reach the same decision for N, and the full view must reach it whether it decides before or after the late vertices arrive. Add the shape seen on a live 4|1 partition: five validators, quorum four, one member citing only itself; the round's designated member is the isolated one, its round-N+1 vertex reaches the majority only after the heal, and the round-N+1 anchor does not cite its round-N vertex. Majority view and isolated view decide N identically.
- An incomplete store, as a snapshot import or an earlier data directory leaves it: a candidate, a vote and a certificate each missing a parent make the round wait and trigger a fetch, and the decision after the fetch equals the one of a complete node.
- Directed tests: round N + 1 and round N + 2 committed directly while N is undecided never resolve N.
- `commit_wedge_drift_test.go`: the halt with drifted producers and one crashed member. It fails on the base and passes under the rule, asserting the kind and hash of every decided round against a node that received the vertices in another order; extend it to a second member crashing after the drift ended (quorum lost: the cursor waits, and resumes when the member returns).

- [ ] **Run the reproductions on the base first and record that they FAIL** (fork), then implement, **expect PASS**; full package suite green.
- [ ] **Commit:** `Three-round commit rule`. Body: `[!]` partial-view fork between direct and indirect verdicts; `[!]` permanent halt after drifted rounds; `[&]` a DAG configured with a bootstrap threshold keeps the two-round rule.

### Task 2.5: Integration — thin vertices never count

**Files:** Create `internal/consensus/admissible_rule_test.go`.

- [ ] **Test:** a thin candidate never commits, directly or indirectly; a thin vote and a thin non-vote do not count; a thin certificate does not count; a thin round-N+3 vertex that is otherwise committed cannot resolve N; a private chain of 50 thin vertices above the frontier changes no decision and `quorumFrontier` stops below it.
- [ ] **Run** `go build ./... && go vet ./... && go test ./internal/consensus/ ./internal/events/ -count=1 -timeout 600s && go test -short ./... -timeout 300s`, green.
- [ ] **Commit:** `Thin vertices never count in a decision`.
- [ ] No scenario here: clusters keep the bootstrap threshold until the founding committee lands, so they would exercise the old rule.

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
- [ ] No scenario here, for the reason given in Task 2.5.

---

# Batch 4 — No bootstrap regime, strict production (`review`, complex: `model: opus`)

**Spec:** §3.3 to §3.5, §3.7, §4.9, §4.10.

**Why `review`:** one vertex per validator per round, restarts included, is an assumption of the safety argument. A version that breaks it builds and passes.

**Waits for:** the founding committee on `main`. It gives `New(db, founders, ...)`, epoch 0 frozen at construction and never refrozen, no strict latch and no bootstrap option left; `roundIsRelaxed` still exists and returns false, `shouldTriggerProduction` returns false so the tick paces production. The fields `minValidators` (zero) and `transitionRound` (never) stay until this batch removes them with their last readers. The orchestrator merges it into the branch, checks these points, corrects this batch where they differ, and has it reviewed on paper before Task 4.1.

**Context (branch base):** `hasQuorumFromRound` (`dag.go:1353`) relaxes on node-local windows (`dag.go:1355`) and falls back to the live set (`dag.go:1367-1370`). `onVertexAdded` (`dag.go:1033`) calls `updateRound` (`dag.go:1054`) with any received round. Neither `d.round` nor `lastProducedRound` is restored. After a snapshot import `collectParents` keeps only the producers of the snapshot until the first production (`dag.go:1457`).

### Task 4.0: Fixtures on the founding committee

**Files:** the package's test fixtures, and whatever else the merge breaks.

The merged change removes `WithMinValidators` and `freezeGenesis`, which the fixtures of batches 1 to 3 use, and `New` takes the founders.

- [ ] Every fixture gives its committee at construction. No assertion changes; a test that loses its meaning without a threshold is listed in the report, not deleted.
- [ ] **Run** the full package and the other packages, green.
- [ ] **Commit:** `Test committees are given at construction`.

### Task 4.1: The two-round rule and the regime go away (complex, §4.9, §4.10)

**Files:** Delete `regime.go` and the relaxed test files; Modify `anchor_decision.go` (left with `anchorStatus`, the anchor kinds and what the new rule reads), `commit.go` (`markQuorumIfDirect`, the transition entry), `dag.go` (`isBootstrap`, `minValidators`, `transitionRound`, `fullQuorumAchieved`, `enterTransition`, the grace and buffer windows), `validate.go` (`validateProducer` accepting any producer under the threshold), `internal/events/consensus.go` (`AnchorCommitted` and `RoundSkipped` take a `rule`: `direct` or `indirect`), `internal/events/catalog.go`, `test/TESTING.md`.

- [ ] Every guard of §4.9's table is gone, with the tests that exercised only it. A test that pins a case the new rule must also handle was moved in Task 2.4; check that none is lost, and list the deleted ones in the report.
- [ ] **Test:** a vertex of an unknown producer is a wait from round 0; `rule` is `direct` on a direct commit and `indirect` on an indirect skip.
- [ ] **Run** the full package and `go test -short ./...`; `grep` finds no reference to a removed symbol, in code or comment.
- [ ] **Commit:** `One commit rule for every round`. Body: `[-]` the two-round rule and the bootstrap regime; `[+]` attribute `rule` on `consensus.anchor.committed` and `consensus.round.skipped`.

### Task 4.2: Production needs the snapshot's stake quorum (§3.3, §3.4)

**Files:** Modify `dag.go` (`canProduceVertex`, `hasQuorumFromRound`, `syncModeActive`, `trustedProducers`), `parent_choice.go`.

**Produces:** a vertex at round r is produced only when the producers of the vertices `collectParents` returns carry the quorum under `HoldersForEpoch(commitEpochForRound(r-1))`. An unresolved snapshot produces nothing and re-announces the frontier leaf. No fallback on the live set, no node-local relaxation, no parent filter after a sync.

- [ ] **Test:** a stored sub-quorum produces nothing; so does an unresolved snapshot, and the leaf is announced again; a synced node cites a producer that registered after the snapshot (the reproduction: it keeps one parent of two on the base); the parents at quorum only once a producer outside the snapshot is counted: no production; every produced vertex is `admissible`, the epoch tail included. Tests that relied on the fallback get a committee at construction.
- [ ] **Run, expect FAIL → implement → PASS.** Also `go test -short ./... -timeout 300s`: other packages build DAGs.
- [ ] **Commit:** `Production needs a stake quorum of the committee`. Body: `[!]` a node that joined from a snapshot could stay unable to produce.

### Task 4.3: Quorum-driven round cursor (§3.5)

**Files:** Create `internal/consensus/round_cursor.go` (+ test); the huge-round case of `hostile_ingress_test.go`; Modify `dag.go` (`onVertexAdded`, the production attempt; `produceVertex`'s `updateRound(round + 1)` stays), `importVerticesLocked` where it seeds `d.round`.

**Produces:** `func (d *DAG) advanceRoundOnQuorum()`: raises `d.round` to `quorumFrontier(d.round - 1)` (Task 1.8), never down. `onVertexAdded` calls it instead of `updateRound(round)`, and so does every production attempt: a snapshot can start resolving at an epoch transition with no vertex arriving.

- [ ] **Test:** the huge-round reproduction; a 4-validator DAG at frontier F plus one validator's private chain of 30 single-parent vertices above F: `d.Round()` stays F + 1; `consensus.round.advanced` (captured with the package's event capture helper, see `events_emit_test.go`) is not emitted above F + 1; delivering the other producers' round-F+1 vertices advances it by one; a cursor stopped by an unresolved snapshot moves on after the epoch transition with no new vertex.
- [ ] **Run, expect FAIL → implement → PASS.**
- [ ] **Commit:** `The round cursor follows the quorum frontier`. Body: `[!]` one vertex carried the round cursor to any round it announced; `[&]` `consensus.round.advanced` no longer fires for rounds without a production quorum (semantic change, name and attributes unchanged).

### Task 4.4: The last signed round survives a restart (complex, §3.7)

**Files:** Create `internal/consensus/production_position.go` (+ test), `internal/consensus/restart_production_test.go` (reproduction); Modify `dag.go` (`New`, `addOwnVertex`, `produceVertex`, `frontierLeafToRebroadcast`), `store.go` (one function beside `add`).

**Produces:**
- `func (d *DAG) restoreProductionPosition()`, called by `New` after the state is restored and before any loop: `lastProducedRound` is the higher of the record below and of the highest stored round holding a vertex signed by this node, `d.round` the quorum frontier above the commit cursor. Round 0 already signed is told apart from nothing signed.
- `func (s *store) addDurable(data []byte, hash Hash, round uint64, producer Hash) (bool, error)`: the pairs `add` writes, built by one shared helper, and the record of the last signed round, in a single `Storage.SetBatchSync`; the in-memory index moves only once the batch is on disk. `addOwnVertex` uses it. On error nothing is broadcast, the transactions go back in front of the queue and the round stays unsigned.
- The record of the last signed round lives under a prefix of its own (`signed/`), written by nothing else and carried by no snapshot. Whatever clears a data directory to apply a snapshot over it must spare that prefix; tell the owner of `ApplySnapshot` once it lands.
- `nextProductionRound` never returns a round at or below the last signed one. Today it returns `d.round` when that is lower than the next one, which after a restore in the middle of a round is the round just signed.
- A vertex of the node's own key that it does not hold, as soon as its signature is checked and even if it is then set aside: before its first production since the start, the node raises its last signed round to that one, record included, never down; after it, a round at or above the first one signed since the start makes the node stop producing and log an error that names the cause, and an older one changes nothing. The vertex itself is stored like any other.

- [ ] **Test:** the reproduction; a restart whose only signed vertex is at round 0; an import that carries the node's own past vertices; four nodes stopped in the middle of a round (two signed it, two did not, no vertex of the others delivered), all restarted over their stores and wired together, announce their leaves again and commit past it with no double signature; a failing durable write broadcasts nothing, keeps the transactions pending and lets the next attempt sign the round; the own vertex is readable from a second store opened on the same data when the broadcaster is called; an older copy of the store receives the node's later vertices and signs none of those rounds again; two nodes under one key: the one that has signed since its start stops; a node that joined from a snapshot and has produced receives one of its genuine vertices from below the window, and goes on; a lower round received before the first production does not lower the position; a store emptied of everything but the record signs nothing at or below it, and so does a node restarted after it raised its position from a vertex it never stored.
- [ ] **Run, expect FAIL → implement → PASS.**
- [ ] **Commit:** `Production resumes above the last signed round`. Body: `[!]` a restarted validator signed twice for the same round; `[!]` a validator broadcast its vertex before the vertex was on disk; `[+]` a validator that sees its key sign elsewhere stops producing.

### Task 4.5: A node behind rejoins the frontier (complex, §3.7)

**Files:** Modify `production_position.go` (+ test).

**Produces:** `nextProductionRound` returns the first round above the last signed one that does not hold a stake quorum **in an epoch the node has entered**, read from the store and never from `d.round`. The search starts at the commit cursor when that is higher, since every decided round holds one; with nothing signed it starts there. A round of an epoch the node has not entered always counts as unfilled, so it is reached one at a time.

- [ ] **Test:** a node 40 rounds behind that receives the missing rounds produces next at the frontier, and its vertex is admissible and cited; a node behind a boundary it has not committed goes one round at a time past it, and passes the filled rounds once it has; a round left short of the new committee's quorum under a filled one is the one it signs; a first production; the round it returns never repeats across the entry into an epoch.
- [ ] **Run, expect FAIL → implement → PASS.**
- [ ] **Commit:** `A validator that fell behind rejoins the frontier`. Body: `[!]` a validator that fell behind stayed behind for good.

### Task 4.6: A boundary that changes the committee (§3.7, §4.10)

**Files:** Create `internal/consensus/committee_change_test.go`.

- [ ] **Test:** in-process DAGs that produce for themselves, wired by a broadcaster with seeded delays, start a few rounds before a boundary with their last signed rounds spread out. Over many seeds: the committee goes from one founder to several members, grows, shrinks, and moves stake; with all alive, with one dead, with one faulty that signs only the rounds it chooses, and with all restarted just before the boundary. No node signs a round twice, every vertex of a live node is admissible, every node decides the same rounds the same way, and decisions pass the boundary by a wide margin.
- [ ] **Directed test:** old committee of four, one leaves and one joins. Three of the old ones sign the two rounds after the boundary, the faulty joiner signs only the second, the fourth old member receives everything late. The first round after the boundary ends with the new committee's quorum and is decided.
- [ ] **The test must be able to fail:** let `nextProductionRound` pass over rounds of an epoch not entered, then let it jump above the highest filled round, and report which seeds fail each time. If none does, widen the shapes until one does.
- [ ] **Commit:** `Validators cross a change of committee without a gap`.

### Task 4.7: Integration — live clusters on the new rule

- [ ] **Run** `go build ./... && go vet ./... && go test ./internal/consensus/ -count=1 -timeout 600s && go test -short ./... -timeout 300s`. Commits nothing when green.
- [ ] **Orchestrator, after the review:** `TestScenarioConsensusBasics`, `TestScenarioJoining`, `TestScenarioColdRestart`, `TestScenarioEpochCrash`, then `TestScenarioAnchorCrash` and `TestScenarioPartition` several times in a row, with the number of runs reported. Committed and skipped rounds are compared across every node's journal, not only the scenario's verdict. Failures become fix commits.

---

# Batch 5 — Paced production and vertex size (complex: `model: opus`)

**Spec:** §5.

**Context:** triggers and gates in §5.1. `anchorProducerFor` (`anchor.go:26`) reads `eligibleForEpoch` (`eligible.go:50`, `commitMu`); eligible sets are assigned at construction, at each epoch transition, on restore and on the sync import. The epoch mirror is `epochSnapshot`/`publishEpochMirror` (`epoch.go:628-655`).

### Task 5.1: Lock-free designation, cursor and transaction-round watermarks

**Files:** Modify `epoch.go` (`epochSnapshot` gains the three eligible sets; `publishEpochMirror` captures them), every eligible-set assignment site (publish after), `anchor.go` (a lock-free `designatedProducer(round)` reading the mirror; `anchorProducerFor` keeps its signature and delegates), `store.go` or `dag.go` (atomic highest round, at or below the round cursor, holding a transaction-bearing vertex). An atomic mirror of the commit cursor joins them.

- [ ] **Test:** `designatedProducer` equals `anchorProducerFor` across an epoch transition, a restart restore and a sync import; the transaction watermark rises on a vertex with transactions, not on an empty one, and not on one above the round cursor until the cursor reaches it; run with `-race` on the touched tests.
- [ ] **Commit:** `Lock-free anchor designation and production watermarks`.

### Task 5.2: The production gate (complex)

**Files:** Create `internal/consensus/production_gate.go` (+ test).

**Produces:** constants `minRoundDelay`, `anchorTimeout`, `heartbeat` (§5.3; `heartbeat` replaces `livenessTimeout`) as DAG fields defaulted in `New`; `func (d *DAG) productionGate(round uint64, now time.Time) (ok bool, retryAt time.Time)` evaluating §5.2 conditions 1-5 in order; per-round "quorum first seen" instant recorded under `roundMu`; busy = pending transactions, or a transaction-bearing vertex stored between the commit cursor and the round cursor.

- [ ] **Test** with an injected `now`: each condition alone blocks and reports the right `retryAt`; anchor present skips the anchor wait; no designated vertex at p - 1 skips the vote wait; vote quorum present skips it; timeouts release both; idle waits the heartbeat, busy the minimum delay; one validator's transaction far above the round cursor leaves the node idle.
- [ ] **Commit:** `Production gate`.

### Task 5.3: Triggers and retry timer (complex)

**Files:** Create `internal/consensus/production_pacing.go` (+ test); Modify `dag.go` (`onVertexAdded` triggers production; `shouldTriggerProduction` removed; `produceVertex` consults `productionGate` after `canProduceVertex` and arms one `time.AfterFunc` at `retryAt`, re-armed only to an earlier deadline, stopped in `Close`; `livenessLoop` ticks at `heartbeat` and still processes pending vertices).

- [ ] **Test:** in-process cluster of 4 DAGs wired by an instant in-memory broadcaster (model on any existing multi-DAG test harness in the package; if none exists, a minimal fake `Broadcaster` that calls `AddVertex` on the peers): idle for a bounded wall time, rounds advance at about one per heartbeat; with transactions submitted continuously, rounds per second stay at or below `1/minRoundDelay` and above the idle rate; no node ever produces two vertices for one round; every produced vertex is admissible; with one node's anchor vertices withheld, the others still advance after `anchorTimeout`. Use generous bounds (this is a pacing test, not a benchmark) and `-race`.
- [ ] **Commit:** `Rounds advance on evidence instead of a fixed tick`. Body: `[-]` fixed-tick production.

### Task 5.4: A producer leaves out transactions that cannot count (§5.7)

**Files:** Modify `internal/consensus/vertex_limits.go`, or move `fillVertex` to a file of its own if the selection makes it too long. The size limit itself landed with Task 1.10.

**Produces:** the producer also leaves out, for good, the pending transactions that are past their last epoch, already executed, or unable to pay by its own state. It is a local choice and never a validity rule: a vertex that carries one stays valid, or two nodes at different points of the log would judge it differently.

- [ ] **Test:** an expired, an executed and an unpayable transaction never enter a vertex this node produces, and a vertex of another producer that carries them is stored and committed; a failed durable write puts the taken ones back in front of the queue.
- [ ] **Commit:** `A producer leaves out the transactions that cannot count`.

### Task 5.5: Integration — suite and live scenarios

- [ ] **Run** `go build ./... && go vet ./... && go test -short ./... -timeout 300s && go test ./internal/consensus/ -race -count=1 -timeout 900s`. Verifies; commits nothing when green.
- [ ] **Orchestrator, then** `TestScenarioConsensusBasics`, `TestScenarioStress`, `TestScenarioAnchorCrash`, `TestScenarioJoinLoad`, one at a time, bounded; failures become fix commits in this batch.

---

# Batch 6 — Vertex format (complex: `model: opus`)

**Spec:** §3.8.

**Waits for:** the object-kind change, which regenerates the same types, and the network-file change, which puts the network's identity in every signature. That change owns the identity and what is signed; this batch keeps both. The orchestrator merges `main` into the branch first.

### Task 6.1: Header, signature and body as they travel (complex)

**Files:** Modify `types/vertex.fbs` and the generated types (the body alone, without the fee summary), `header.go`, `build.go`, `validate.go`, `commit.go` and every reader of a vertex in `internal/`, `cmd/node/`, `pkg/`; Delete `vertex_form.go`; the identity fixtures and coverage tests.

**Produces:**
- One function that splits received bytes into header, signature and body with every length checked, and one that joins them. The body hash is taken over the body as received, the identity over the header, the signature over the signing function the network-file change introduced, unchanged. Nothing rebuilds a body.
- A vertex carries its own tag on the gossip stream, in every place that sends or reads one (`cmd/node/handlers.go`, `cmd/node/sync.go`, `internal/network/messages.go`). Its first byte is now one of its producer's key, which could be read as the tag of a gossiped transaction.
- The header keeps the layout light clients verify, and `pkg/` reads the new form.
- `buildFeeSummary` and the reason `not_canonical` are gone.

- [ ] **Test:** each part cut short, lengthened by one byte or swapped with another vertex's is refused; the padded and gapped copies of Task 1.5 are refused by the hash; a vertex signed for another network is still refused; a producer whose key starts with the gossiped-transaction tag, and one whose key starts with each other tag of the stream, is heard by its peers; a body FlatBuffers cannot read is refused after its signature is checked; the identity covers every header field (the coverage test walks them all); the anchor bundle still verifies.
- [ ] **Run** the full unit suite and `go test -short ./... -timeout 300s`.
- [ ] **Commit:** `The signed bytes of a vertex are the bytes that travel`. Body: `[-]` fee summary (breaking: vertex format); `[-]` rejection reason `not_canonical`; `[+]` a tag for vertices on the gossip stream.

### Task 6.2: The whitepaper describes the format

**Files:** Modify `docs/WHITEPAPER.md` (vertex layout `:147`, "Fee summary verification" `:474` removed, and any sentence that points to it).

- [ ] The three parts of a vertex and what each hash covers; fees are computed at commit, once. No `FeeSummary` left outside `docs/superpowers/`.
- [ ] **Commit:** `The whitepaper describes the vertex as it travels`.

### Task 6.3: Integration

- [ ] **Run** `go build ./... && go vet ./... && go test ./... -short -timeout 300s && go test ./internal/consensus/ -count=1 -timeout 600s`. Commits nothing when green.
- [ ] **Orchestrator:** `TestScenarioConsensusBasics`, `TestScenarioJoining`, one at a time.

---

# Batch 7 — Round-denominated parameters and scenarios

**Spec:** §5.6, §8, §4.11.

### Task 7.1: The two-round comments

**Files:** Modify `anchorbundle.go:22` (three-round lag wording), `commit.go:362`, `epoch.go:91`, `epoch.go:717` (votes and certificates both weigh next-epoch rounds), `dag.go:19-41` comments that describe production as tick-driven. The shortest usable epoch is enforced by the network file, outside this plan.

- [ ] `grep -rn "two rounds\|R-2\|round-N+1 stake" internal/` finds no stale claim.
- [ ] **Commit:** `Comments follow the three-round cadence`.

### Task 7.2: Scenario assertions

**Files:** Modify `test/scenarios/scenario_consensus_test.go` (under steady traffic on a healthy cluster, most `consensus.anchor.committed` events carry `rule=direct`; finality per transaction, measured from submission to `tx.committed`, is reported in the log), `test/scenarios/scenario_anchor_crash_test.go` (rounds designated to the crashed producer are skipped with `rule=direct`), `test/TESTING.md` (corpus row text if a scenario's purpose changed).

- [ ] **Commit** the scenario change, **then run** both scenarios, bounded, one at a time; a failure becomes a fix commit.
- [ ] **Commit:** `Scenarios assert three-round direct decisions`.

### Task 7.3: Integration — corpus recalibration

- [ ] The orchestrator runs every `TestScenario*` one at a time with `-timeout 20m`. For each failure, decide from its log whether it is a cadence assumption (a round-denominated epoch length or wait whose comment states a wall-clock intent, for example `scenario_aggregation_test.go:24-27`, `scenario_churn_test.go:21-24`, `scenario_partition_test.go:22`, `scenario_domains_test.go:17-20`) or a defect. Recalibrate a cadence assumption to keep its stated intent, one commit per scenario (`Recalibrate <scenario> for paced rounds`); report a defect to the orchestrator without weakening the scenario.
- [ ] Commits only fixes; none when everything is green.

---

# Batch 8 — Documents of record

**Spec:** §9. Conventions from the repository's `CLAUDE.md`: prose for reasoning, tables for data, sentence-case headings, straight quotes, no em dashes, the whitepaper sober and factual, edit in place.

### Task 8.1: Whitepaper and README

**Files:** Modify `docs/WHITEPAPER.md` (abstract `:5`; section 5 "Rounds and quorum" `:154`, `:158`; "Commit rule and finality" `:164`, `:168`; "Anchoring the index root" `:192`, `:218`; "Bootstrap and convergence" `:229`; section 7 `:285`, `:329`; section 9's join procedure `:646`, which still names a number of rounds; section 13 `:722`), `README.md:5`.

- [ ] One description of the rule (section 5) that section 7 and the README restate in one sentence each; admissibility stated where the stake quorum is described; production conditions replace the 500 ms timer paragraph; the designated producer drawn by capped stake, with the reason already given for votes; the common depth below which no vertex is applied, and what a client must know about it: a transaction left in a vertex too old is not applied through it, and sending the same bytes again is safe, since a transaction is applied once at most; three-round finality everywhere; nothing about relaxed rounds is left.
- [ ] **Commit:** `Documents of record describe the three-round commit and paced production`.

### Task 8.2: Integration — consistency sweep

- [ ] `grep -n -i "two rounds\|2 rounds\|two-round\|500ms\|500 ms\|N+1" docs/WHITEPAPER.md README.md test/TESTING.md` returns no claim contradicting the spec; `site/` quotes nothing the whitepaper no longer says (`grep -rn -i "two rounds\|finality" site/src`), fix in the same commit if it does.
- [ ] Commits only fixes.
