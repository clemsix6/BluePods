# Content hash in the state, and transaction results: implementation plan

> **For agentic workers:** execute one task at a time, test first. One task is one commit. Never amend, rebase or move `HEAD`. The specs win over this plan; report any contradiction instead of choosing.

**Goal:** every node knows how every transaction ended and what every object contains, and a copy of an object is checked by its hash, without any signature of its holders.

**Architecture:** the validators asked to run a call state its outcome in their next vertex. A new part of `internal/consensus` counts these statements while the round is applied, replaces the silent, makes every node run what is contradicted, and writes the outcome and the new hashes in the state. Once that works, transactions stop carrying proofs, then BLS leaves the code.

**Branch:** `feat/content-hash`, from `main` once both specs are in it.

**Tech stack:** Go, Pebble through `internal/storage`, FlatBuffers, BLAKE3, wazero. Rust for the arguments of the system pod.

**Specs:**
- `docs/superpowers/specs/2026-12-26-content-hash-in-state-design.md`, called **H** below;
- `docs/superpowers/specs/2026-12-26-transaction-results-design.md`, called **R** below, on the branch of #73.

## Where the code starts from

| Needed before | What must be in `main` |
|---|---|
| Batch 1 | batches 1 to 6 of the provable state plan (#58), so that a node joins through a cut; the three-round commit (#16), with the pace rule and the last form of the vertex: header, signature with its length, then the body as received; the structural checks of outside bytes (#27); the network time (`m:time`, #79) |
| Batch 4 | nothing more. If the authenticators of the signature algorithms are approved and ready, the transaction changes once for both |
| Batch 5 | the staked entry and exit, which writes the registration again |

- Names taken from the provable state plan: `tracked`, `SetContentHash`, `attest.ContentHash`, `txStatus`, `setStatus`, `runByEveryone`, `Classify`, `RecordEntries`, `CloseRound`, `Cut`, the class *Named*. If the merged code differs, follow the code and report it.
- **After this plan:** batch 7 of the provable state plan. Its Task 24 finds the bodies a node lacks when it starts, with the `fetchBody` of Task 9.
- **H section 5, a second change that waits for the first, belongs to the plan of the transaction line** (#102, approved), with the "In line" tests of H section 11. It comes after this plan and before the first public network. Until then, that second change is refused.
- **Two later designs each have one place to plug in:**
  - the draw of the holders (#104) replaces the body of `voiceOrder` (Task 2), and adds "not drawn yet" to `runFromTheStart` (Task 8);
  - the transaction line replaces the bodies of `takeRoom` and `takeRoomForAll` (Tasks 7 and 8), which say yes until then, and turns the refusal of Task 12 into a wait.

## Global constraints

- Patience: 20 rounds. Set aside: 600,000 ms of network time. Replacements: 3 for a silent voice, 2 more voices for each validator skipped. Certain end: 100 rounds. Repeat of a statement: 5 rounds. Protocol constants, in one file, `internal/consensus/settle_limits.go`.
- Copies: 19 at least for a replicated object, `min_replication` in the network file (Task 17). Test networks give a lower one.
- A statement: 4,096 records and 4,096 hashes at most, 40 objects per call.
- **A decision depends on the shared state alone**: never on what this node holds, on its own results, on its quarantine or on its clock.
- **Bad content never refuses a whole vertex.** Only the form of the statement does, read from its bytes alone.
- **A node that cannot run a call says nothing.** It never states a failure for a fault of its own.
- Everything a round writes to shared state goes through `storage.Ledger`. Every new key is declared in `provable.Classify`.
- A new state mutation gets an `internal/events` constructor and its line in `test/TESTING.md`. A removed event or attribute is called out in its commit as breaking.
- Unit tests run with `-race` and a bounded `-timeout`, in the foreground. Cluster scenarios run after the commit.
- Go rules of the repository: every function documented, short functions, files under 400 lines, comments that state intent and never a value.
- To delete a tracked file, report it: whoever dispatches does it.

## Review focus

What the specs imply without a test, most likely first. Each line has its test in the task named.

- A small network, 4 validators and 3 copies, loses one machine: calls go on, run by every node, and nothing waits twenty rounds each time (Task 8).
- A validator restarts in the middle of traffic: it states what it had computed, is not set aside if it comes back within the patience, and is called again after its ten minutes otherwise (Task 11).
- The network is cut in half for a minute, then decides sixty rounds at once: nobody is set aside for it (Task 7).
- One call modifies 40 objects, and the same validator is a voice for several of them, some only after a replacement (Tasks 6 and 7).
- The network goes idle right after a call: it is settled at the busy pace, and the network rests afterwards (Task 6).

---

## Batch 1: calls are run, and kept open (complex: `model: opus`)

The open calls, the numbers and the inputs are formats that later batches write against. They are read again with batch 3, whose review is given the commits of batches 1 to 3. At the end of this batch, nothing settles a call yet: it stays open, and its status stays entrusted, as in the provable state plan.

### Task 1: Running a call without writing its result

**Files:** Create `internal/state/outcome.go`, `internal/podvm/errors.go`, their tests. Modify `internal/state/state.go` (`Execute`, `runPod`, `processOutput`), `internal/podvm/pool.go`, `internal/consensus/commit.go` (`executeTx`), `internal/genesis/network.go`, `internal/provable/families.go`.

**Interfaces produced:**

```go
// package podvm
var ErrCannotRun = errors.New("this node cannot run the call") // wraps: module not loaded, host module, instantiation, memory refused by the machine

// package state
type Outcome struct { Failed bool; Reason string; Objects []OutcomeObject }
type OutcomeObject struct { Place uint8; ID, Hash [32]byte; Kind types.ObjectKind; Content []byte } // every replicated object the call may modify, returned or not
func (s *State) Run(input []byte) (Outcome, error)          // writes nothing; the only error is podvm.ErrCannotRun
func (s *State) ApplyOutcome(input []byte, o Outcome) error // writes the bodies this node must keep
```

- `Place` is the index in `mutable_refs`. An object the pod did not return has its previous content and hash.
- **`Run` reads its input alone.** It never looks for a replicated object in the storage, where only some nodes would find it.
- Everything the pod does wrong is `Failed`: a trap, gas exhausted, memory over the limit of the module, an output `processOutput` refuses. The list of what is `ErrCannotRun` is closed: what is not in it is a failure of the pod.
- `Execute` keeps its contract for calls that every node runs, on top of `Run` and `ApplyOutcome`. On `ErrCannotRun`, it returns that error as such, and `executeTx` stops the node with reason `cannot_execute`, before the round is committed: a node that records a failure the others do not see would diverge.
- `m:knownPods`: the sorted identifiers of the pods every node has, in the record, written at genesis with the system pod. `executeTx` refuses a call to another pod where it refuses a stale version, with the same price and reason `unknown_pod`.

- [ ] **Test** `TestRunWritesNothing`: a pod that modifies two objects and returns one; the storage is byte for byte the same after `Run`; the outcome names both, the second with its old hash.
- [ ] **Test** `TestRunReadsItsInputAlone`: a replicated object left out of the input is reported missing to the pod in the same way on a node that stores it and on one that does not.
- [ ] **Test** `TestPodFaultIsAFailure`: `unreachable`, an infinite loop, a memory request over the limit, an output that names a foreign object, an empty output: `Failed`, no error.
- [ ] **Test** `TestNodeFaultIsNotAFailure`: a module that is not loaded, a closed runtime: `ErrCannotRun`, and through `executeTx` the node stops with the round unwritten.
- [ ] **Test** `TestUnknownPodIsRefusedEverywhere`: alone, and in a call that creates an object: refused on every node, fee kept, no node stops.
- [ ] **Check** that the rules of the system pod (#101: no floating point, no recursion but in its allocator) are in `main`. If not, report it.
- [ ] **Run** `go test ./internal/podvm ./internal/state ./internal/consensus -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A call can be run without writing its result`

### Task 2: Numbers, voices and open calls

**Files:** Create `internal/consensus/open_calls.go`, `internal/consensus/open_calls_codec.go`, `internal/consensus/voices.go`, `internal/consensus/settle_limits.go`, their tests. Modify `internal/consensus/commit.go` (`executeTx`), `internal/provable/families.go`, `internal/provable/record.go`, `cmd/node/join.go` where a state is adopted.

**Interfaces produced:**

```go
type voice struct { member Hash; called uint64; stated bool; failed bool; hash Hash }
type openObject struct { place uint8; id, previous Hash; copies uint16; voices []voice; skipped uint16 }
type openCall struct { number uint64; validUntil uint64; tx Hash; round, time uint64; input Hash; objects []openObject }

func (d *DAG) voiceOrder(id Hash) []Hash                    // every validator of the frozen committee, holders first
func (d *DAG) openCallFor(tx *types.Transaction, input []byte, round uint64) openCall // takes the next number
func (s *openCalls) round(r uint64) []openCall
func (s *openCalls) save(r uint64, calls []openCall)        // deletes the entry when calls is empty
```

- `m:nextNumber` (8 bytes) and `m:open/` + round in 16 hexadecimal digits, one entry per round that has open calls: both in the record. Calls in an entry are in increasing order of number. `time` is the network time of the round, so that a node can date the objects without the input.
- `in/` + hash holds the input: the transaction, the objects it carries with all their fields as they were, the time of the round. The hash is `blake3("bluepods/call/input/v1" || bytes)`, the one the open call names. Its class is *Named*: a cut keeps it.
- `own/` + number holds the outcome this node obtained, contents included. Its class is local, and it is dropped when a state is adopted. Both disappear with the call.
- `voiceOrder` is `attest.ComputeHolders` over the whole committee: the first `copies` members are exactly today's holders.
- At its run, an entrusted call takes its number, its voices are the first `copies` of each object it modifies, its input is kept on every node, and its status is entrusted. A node that is one of the voices runs it and keeps `own/`. Holders go on writing the body as today until Task 5.

- [ ] **Test** `TestVoicesAreTodaysHolders`: 200 random objects, 3 and 19 copies, 40 validators: the first voices are `ComputeHolders`, and the order holds every validator once.
- [ ] **Test** `TestOpenCallIsTheSameEverywhere`: a voice and a node that holds nothing write the same `m:open/` and `m:nextNumber` bytes, for a pod that succeeds and one that fails.
- [ ] **Test** `TestInputDoesNotFollowTheState`: an object the call only reads is changed in the next round; the kept input still has the old content and the old time.
- [ ] **Test** `TestAdoptedStateForgetsOwnResults`: after an adoption, nothing remains under `own/`.
- [ ] **Test:** each codec refuses any length but the exact one; every field survives the round trip, enumerated by reflection; `TestEveryKeyIsClassified` covers the four families.
- [ ] **Run** `go test ./internal/consensus ./internal/provable ./cmd/node -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A call entrusted to a few validators is open until it is settled`

### Task 3: Integration, the inputs of open calls travel with a cut

**Files:** Create `internal/network/inputmessages.go`, `cmd/node/callinputs.go`, their tests. Modify `internal/provable/cuts.go`, `internal/network/messages.go`, the join of the provable state, the fuzz targets.

**Interfaces produced:**

```go
type GetInputsRequest struct { Cut uint64; Hashes [][32]byte }  // 256 at most, increasing
type GetInputsResponse struct { Found bool; Inputs [][]byte }   // may stop before the last one, never empty when Found
```

- They are read in the storage snapshot of the cut, since a node drops the input of a call once it is settled. The transaction line will ask for the bodies of its waiting transactions with the same message.
- The node that joins checks each input against its hash, and applies no round before it has them all. It then runs the calls it is a voice of.

- [ ] **Test** `TestJoinerHasTheOpenCalls`: a joiner through a cut with 30 open calls has the same record as its source at each of the rounds that follow, and the same inputs, the source having restarted since the cut.
- [ ] **Test:** a false input is refused and asked elsewhere. A source that no longer has the cut leaves the joiner asking another one. A fuzz target for each decoder.
- [ ] **Run** the unit suite, commit, then `TestScenarioJoining` once.
- [ ] **Commit:** `A node that joins receives the calls still open`

---

## Batch 2: calls are settled when all their voices agree (complex: `model: opus`)

Until batch 3, a call with a silent voice stays open. Transactions still carry their proofs, so nothing else depends on it yet.

### Task 4: The statement in a vertex

**Files:** Create `internal/consensus/statement.go`, `internal/consensus/statement_produce.go`, their tests. Modify `types/vertex.fbs` and the generated files in `internal/types`, `internal/consensus/build.go`, `internal/validation/shapes.go`, the fuzz targets of outside bytes.

**Interfaces produced:**

```go
type record struct { number uint64; objects []stated }      // no object: the call failed
type stated struct { place uint8; hash Hash }
func encodeStatement(records []record) []byte               // number (8) || count (1) || count × (place (1) || hash (32))
func decodeStatement(data []byte) ([]record, error)         // the rules of R section 8, and nothing that depends on the state
func (d *DAG) publishOwed()                                 // end of each decided round: what this node could state now, as an immutable copy
func (d *DAG) owedStatement(vertexRound uint64) []byte      // read by production from that copy, without commitMu; nil when there is nothing to say
```

- `statement:[ubyte]` is a field of the table of the vertex body, covered by the body hash, absent when there is nothing to say. An empty vector is refused.
- `publishOwed` lists the results in `own/` whose call is still open, with the objects this node is a voice of and that the call does not show as stated by it yet. `owedStatement` leaves out calls applied at `vertexRound` or later, and what this node already put in a vertex signed less than 5 rounds ago. Lowest number first, up to the limits.
- The statement takes its room before the transactions of the vertex.

- [ ] **Test** `TestStatementForm`: numbers equal or going down, places equal or going down, 41 objects, 4,097 records, 4,097 hashes, one byte short, one byte long, an empty vector: refused at reception by the bytes alone. The largest valid one, 172 KB, is accepted.
- [ ] **Test** `TestProducerNeverSpeaksTooEarly`: a producer that chose its round, then decides two rounds before it builds: the vertex names none of their calls, the next one does.
- [ ] **Test** `TestStatementIsRepeated`: a vertex that is never applied: stated again at the fifth round, not before. One that was applied is never repeated, even while the call stays open.
- [ ] **Test:** the golden vector of the vertex body is written again by hand. A producer refuses its own malformed statement as its peers do.
- [ ] **Measure** the time to read the worst statement of a whole round, 100 vertices, and write it in the PR.
- [ ] **Run** `go test ./internal/consensus ./internal/validation ./internal/types/... -race -timeout 9m`, FAIL, implement, PASS. `cargo check` on `pods/`.
- [ ] **Commit:** `Validators state the calls they ran in their vertices`. Body calls out the breaking vertex.

### Task 5: Settling by the voices

**Files:** Create `internal/consensus/settle.go`, its test. Modify `internal/consensus/commit.go` (`applyBatch`, `executeTx`), `internal/consensus/ops.go`, `internal/consensus/tx_status.go`, `internal/consensus/tracker.go`, `internal/consensus/rejected_tx_test.go`, `internal/provable/families.go`, `internal/events/tx.go`, `internal/events/catalog.go`, `test/TESTING.md`.

**Interfaces produced:**

```go
type settledBy string                                       // "voices", "everyone"
func (d *DAG) readStatement(v *types.Vertex, commitRound uint64)     // before the transactions of the vertex
func (d *DAG) settleCall(c openCall, o callOutcome, by settledBy, commitRound uint64)
type callOutcome struct { failed bool; hashes map[uint8]Hash }
func TxSettled(tx [32]byte, round uint64, success bool, by string)   // package events
```

- A record counts only for the objects its producer is a voice of, at the places the call modifies, once per voice and object. Anything else is ignored, without a trace.
- A call is settled when every voice of every object it modifies has stated, and all say failed, or all give for each object the same hash. This happens while the round is read, at the statement that completes it.
- `settleCall` writes the status, unless the epoch that remembers the transaction was already forgotten, and the hashes: the previous one of each object if the call failed. For a success, `modifiedAt` of every replicated object the call may modify, returned or not, takes the `time` of the call.
- **From here on, nobody writes the body of an entrusted call before it is settled.** Then any node whose `own/` matches the outcome writes the bodies with `ApplyOutcome`, still a voice or not, and the call, its input and its result disappear.
- A node that wrote a body it does not hold keeps it under `kept/` + epoch + object, local, dropped at the end of the next epoch.
- **Dates of a replicated object**, in the tracking entry alone: its creation, a successful call that every node runs, a transfer and a change of parent write them as section 5 of the object dates design says. If its body still has date fields, they go: the pod reads those of the entry.
- **Breaking:** `tx.committed` loses `success` for an entrusted transaction.

- [ ] **Test** `TestAllVoicesSettle`: 1, 3, 13 and 19 copies: one voice short settles nothing, the last one settles, in the same round, with the same root, on a voice, on a holder and on a stranger.
- [ ] **Test** `TestStatementOrderInARound`: the last voices come in one round in every order of vertices, two vertices of one producer included: one outcome.
- [ ] **Test** `TestIgnoredStatements`: a stranger, a place that names no object of the call, a number not given yet, a settled one, a repeated record: nothing changes in the state.
- [ ] **Test** `TestFailedCallRestoresTheHash`, `TestSuccessDatesEveryObject`: a pod that returns one object out of two: both have the time of the round, the second its old hash. The same call run by every node gives the same dates, a creation has two equal ones, and a transfer dates the object on every node.
- [ ] **Test** `TestSettledAfterItsEpoch`: epochs of 50 rounds, a call settled at its hundredth round after its transaction was forgotten: no status is written, and no key stays behind.
- [ ] **Test** `TestEveryNodeSaysFailed`: the defect of R section 12: a pod fails on a replicated object, and a node that holds nothing says failed. Red on the code of `main`.
- [ ] `TestFailedExecution_HolderAndNonHolderAgree` is written again: the body follows the settling, not the commit.
- [ ] **Run** `go test ./internal/consensus ./internal/state ./internal/events -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A call is settled once all its voices agree`

### Task 6: Integration, a network that knows its results

**Files:** Modify `internal/consensus` where the pace rule lives, `cmd/node/aggregation.go`, `cmd/node/clienthandlers.go` (status of a transaction). Create `internal/consensus/settle_network_test.go`. Modify `test/scenarios/scenario_objects_test.go`, `test/harness/invariants.go`.

- The pace rule gains two cases: a result this node can state now, and an open call.
- The status a client reads comes from the state. A node that holds nothing answers like the others.
- If the window of recent rounds (`internal/recent`) is in `main`, `settleCall` hands it the outcome, so that the feed announces it.

- [ ] **Test** `TestNetworkSettlesEveryCall`: 10 nodes in one process, 20 seeds, calls on 1 to 40 objects, half of the pods fail: same status, same hashes and same root on every node, nothing left open at the end.
- [ ] **Test** `TestOneValidatorManyPlaces`: a call on 40 objects with 3 copies on 5 validators: each states all its objects in one record.
- [ ] **Test** `TestIdleNetworkSettlesAtBusyPace`: a call on an idle network is settled in less than 10 busy rounds, and the network then rests.
- [ ] **Test** `TestJoinerSettlesWithTheOthers`: a node that joins with 30 calls open settles them in the same rounds, with the same root, and states its own.
- [ ] **Harness:** the convergence check compares the status of every transaction on every node, and fails if a call is open after the network rests.
- [ ] **Scenario:** `TestScenarioObjects` gains a pod that fails and one that succeeds on an object kept by three nodes of five, asked to every node.
- [ ] **Run** the unit suite, commit, then `TestScenarioObjects`, `TestScenarioHierarchy`, `TestScenarioJoining` and `TestScenarioHostileTransactions`, three passes each.
- [ ] **Commit:** `Every node knows how every call ended`

---

## Batch 3: voices that are silent or lie (`review`, complex: `model: opus`)

Marked `review`: these rules decide what is true. A wrong one still compiles, and passes every test where everybody is honest. The review is given the commits of batches 1 and 2 too, and reads their formats again with these rules.

### Task 7: The patience, the replacements and the validators set aside

**Files:** Create `internal/consensus/patience.go`, `internal/consensus/aside.go`, their tests. Modify `internal/consensus/open_calls.go`, `internal/consensus/commit.go` (`applyBatch`, `commitNextRound`), `internal/provable/record.go`, `internal/events/consensus.go`, `test/TESTING.md`.

**Interfaces produced:**

```go
func (d *DAG) noteFrontier(v *types.Vertex)                 // highest frontier each member showed in applied vertices
func (d *DAG) roundSeenByTwoThirds() uint64                 // capped stake of the committee, frontier_round of the headers, never the quarantine
func (d *DAG) judgeVoices(commitRound uint64)               // end of a committed round, after its last vertex
func (d *DAG) takeRoom(member Hash, gas uint64) bool        // for a replacement; true until the transaction line
type asideEntry struct { member Hash; since, until uint64; vertexAfter uint64; reason uint8 } // until in network time
func ValidatorSetAside(member [32]byte, round uint64, reason string, tx [32]byte)
```

- `m:frontiers` holds (member, highest frontier) and, for each round still waited for, the round where two thirds had seen it. `m:aside` holds the entries sorted by member. Both in the record. The line and the entry of a member go when it leaves the committee.
- The clock of a voice starts at the first committed round where `roundSeenByTwoThirds` reaches the round that called it. A voice is late when 20 decided rounds, skipped ones included, have passed since.
- **Two readings of the list, and the difference counts:**
  - The voices of a new call, and the price of the line, use the list as it was at the start of the round.
  - `judgeVoices` runs once every statement of the round is read. It sets aside all the late voices of the round first, then chooses the replacements among those that neither the list nor this round sets aside. Otherwise the dead would replace the dead, twenty rounds each time.
- A validator set aside leaves every open object where it has not stated yet. What it stated stays. A late voice that is no longer in the committee is replaced without an entry, since nothing would ever end it.
- For an object, the voices wanted are `copies + 2 × skipped`, where `skipped` counts the silent, the wrong, and the members set aside met on the way. New ones come from `voiceOrder` at that moment, past the members already called. A replacement runs the kept input and writes `own/` in the round that calls it.
- An entry ends when the network time passes `until` and a vertex whose round is above `since` is applied.

- [ ] **Test** `TestThreeReplaceASilentVoice`: with 19 copies and one silent voice, 21 voices settle the call; with two set aside at the start, 23 are asked among the first 25.
- [ ] **Test** `TestDeadNeverReplaceDead`: 8 validators of 40 die together: every replacement called in the round that judges them is alive.
- [ ] **Test** `TestBurstOfRoundsSetsNobodyAside`: sixty rounds decided in one go after a cut, with 4,096 hashes owed by one voice: nobody is late. Red if the clock starts at the round of the call.
- [ ] **Test** `TestDeadMachineIsNotCalledBack`: an old vertex of a dead validator applied after its ten minutes does not end its entry; a vertex made since does.
- [ ] **Test** `TestAsideCountsFromTheNextRound`: a vertex that ends an entry is applied between two calls of the same round: both calls ask the same voices.
- [ ] **Test** `TestGoneVoiceLeavesNoEntry`: a voice leaves at the boundary and is late twenty rounds later: replaced, and `m:aside` stays empty.
- [ ] **Test** `TestSameVoicesOnEveryNode`: several late in one round, vertices in every order, a boundary of epoch and a change of committee while calls are open: same `m:open/` and `m:aside` bytes.
- [ ] **Test** `TestStatedElsewhereStillCounts`: a validator set aside for one call keeps the voice it gave in another.
- [ ] **Test** `TestVoiceCalledForAnotherObject`: a voice of the first object replaces a silent one on the second: it states the second in its next vertex, both statements count, and nobody is named a liar.
- [ ] **Test** `TestForgerNeedsEveryVoice`: 100 validators, 19 copies, random orders: the share of objects where hostile voices alone would settle, honest ones silenced one after the other, is 0.99 % for 65 hostile validators, the exact computation, within its margin of error. With two replacements instead of three, it would be every object.
- [ ] **Run** `go test ./internal/consensus ./internal/provable ./internal/events -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A silent validator is replaced by three others`

### Task 8: Calls that every node runs

**Files:** Create `internal/consensus/run_by_everyone.go`, its test. Modify `internal/consensus/settle.go`, `internal/consensus/patience.go`, `internal/events/tx.go`.

**Interfaces produced:**

```go
func (d *DAG) runFromTheStart(tx *types.Transaction) bool   // too few validators left to give every voice
func (d *DAG) settleByEveryone(c openCall, commitRound uint64) // runs the kept input
func (d *DAG) takeRoomForAll(gas uint64) bool               // true until the transaction line
func ResultContradicted(tx, member, vertex [32]byte, round uint64)
```

- Four reasons lead there: two voices of a call differ, one says failed and another not included; `voiceOrder` has no one left; the call is 100 decided rounds old; `runFromTheStart`, in which case the call is settled in the round that runs it, with status and hashes, and no number is taken.
- **The first three run at the end of a committed round, after `judgeVoices`**, oldest call first. A skipped round runs nothing: the hundredth means the first committed round from there. A transaction of the same round therefore still finds the object unsettled, on every node.
- After each contradicted call, the voices it proved wrong are set aside, replaced elsewhere, and their other statements dropped, before the next one is looked at. A replacement is never one of them.
- A voice that has not stated yet when its call is settled this way is not judged.
- On `ErrCannotRun` here, the node stops, as in Task 1.

- [ ] **Test** `TestOneHonestVoiceIsEnough`: all voices but one state the same false hash: the true one is written, all the liars are set aside, one run by everyone even if they lied on fifty calls of the round. Each liar is named once per transaction, even if it repeats itself.
- [ ] **Test** `TestEveryCallEnds`: each voice called stays silent in turn: settled at the hundredth round, or at the first committed one after it.
- [ ] **Test** `TestSmallNetwork`: 4 validators, 3 copies: one stops: no call is slower than the first ones, and calls by voices come back once it returns.
- [ ] **Test** `TestThirdOfTheNetworkStops`: 40 validators, 19 copies, 13 stop at once: every call ends within 40 rounds, then every node runs every call, and none waits.
- [ ] **Test** `TestSameRootWhicheverWay`: the same call settled by its voices, by everyone after a contradiction, and by everyone from the start: same status, hashes, dates.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `When two voices differ, every node runs the call`

### Task 9: The body follows the hash

**Files:** Create `cmd/node/bodies.go`, its test. Modify `cmd/node/clienthandlers.go` (`handleGetObject`, `holdsObjectLocally`), `cmd/node/aggregation.go` (`scanObjectsForEpoch`), `internal/consensus/scanner.go`.

**Interfaces produced:**

```go
func (n *Node) currentBody(id [32]byte) (kind types.ObjectKind, content []byte, ok bool) // the stored body, or the kept one, only if it matches the hash in the state
func (n *Node) fetchBody(ctx context.Context, id [32]byte) bool                          // one matching copy from any node, holders first
```

- A holder can have an old body: it was set aside when the call ran, its own result was wrong, or its disk is damaged. **A node serves a replicated body only when it matches the state**, looks in `kept/` too, and otherwise answers that it does not have it.
- While an object is being settled, a node that ran the call gives the content it obtained, marked `settling`.
- **`handleGetObject` fills `created_at` and `updated_at` of a replicated object from the tracking entry.** The body no longer has them, and the client library and `bpctl object show` would print `unknown` for good (object dates plan, #79).
- At a boundary, `scanObjectsForEpoch` calls `fetchBody` for each object this node must hold and whose body does not match, a local copy or not. It does the same for one it was asked for and found old. The proofs of holders are no longer read here.

- [ ] **Test** `TestStaleHolderSaysNothing`: a holder set aside during a change does not give the old content, fetches the new one, then gives it.
- [ ] **Test** `TestReplacedVoiceKeepsWhatItRan`: a voice replaced for its silence, whose result was right, has the body.
- [ ] **Test** `TestFetchedBodyHasItsDates`: a node that received the body from another one gives a client the same two dates as that one.
- [ ] **Test** `TestAllHoldersAway`: the three holders of an object are away during a change: a client reads the new content from a voice, through a node that never had it, until the end of the next epoch.
- [ ] **Test** `TestBoundaryFetchesByHash`: a new holder with an old local copy takes the right one from the only node that has it, and refuses a false one.
- [ ] **Run** `go test ./cmd/node ./internal/consensus -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A node only gives a body that matches the state`

### Task 10: What a validator set aside does not earn

**Files:** Modify `internal/consensus/commit.go` (`creditLiveness`), `internal/consensus/epoch.go` (`distributeEpochRewards`, `rewardWeight`), `internal/consensus/epoch_accumulators.go`, `internal/provable/record.go`, `test/harness/invariants.go` (the supply check), `test/TESTING.md`.

- `creditLiveness` counts a round of a validator set aside in a second bucket per epoch, `epochRoundsAside`. `producedMembers` does not change.
- The total weight counts both buckets. The share of the second leaves the total supply before the remainder is credited, once per settled epoch, with the event `supply.burned` and the reason `set_aside`, as the protocol constants design names it (#86, section 4). It is not a leftover: it goes to no later epoch.

- [ ] **Test** `TestAsideEarnsNothing`: five validators, one aside for half of an epoch: it earns half, the others exactly what they would have earned without it, and the supply falls by the difference, which is the amount of one `supply.burned`. The same for one set aside for a wrong statement.
- [ ] **Test:** everyone aside for the whole epoch: the pool is destroyed, nothing divides by zero. Delegators of a validator set aside follow it.
- [ ] **Run** `go test ./internal/consensus -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `Income lost while set aside is destroyed`

### Task 11: Integration, a network with outages, liars, restarts and boundaries

**Files:** Create `internal/consensus/settle_faults_test.go`, `test/scenarios/scenario_settlement_test.go`. Modify `cmd/node/testhooks.go`, `cmd/node/resume.go`, `test/TESTING.md`.

- A test hook makes a node state false hashes, or state nothing while it goes on with everything else.

- [ ] **Test** `TestOutageCostsOnce`: 40 validators, 19 copies, 8 stop at once under traffic: every call is settled within 40 rounds, and those sent 30 rounds later within 10.
- [ ] **Test** `TestRestartedVoice`: killed between its run and its next vertex, it states the same thing. Back within its patience, it is not set aside.
- [ ] **Test** `TestCallAcrossTheBoundary`: applied in the last round of an epoch, with a voice that leaves the committee: its last vertices still count, then it is replaced; new holders have the body once the call is settled.
- [ ] **Test:** the crash test of rounds, with calls open and validators set aside: killed after every write, a node has the same record as one that never stopped.
- [ ] **Scenario** `TestScenarioSettlement`: 7 nodes, 3 copies. One node states nothing: the object still changes, and it is set aside. One liar: named on every node by `tx.result.contradicted`, set aside, and nobody else.
- [ ] **Run** the unit suite, commit, then `TestScenarioSettlement`, `TestScenarioCrash`, `TestScenarioEpochs` and `TestScenarioColdRestart`, three passes each.
- [ ] **Commit:** `Scenario: calls end whatever their voices do`

---

## Batch 4: transactions carry a hash instead of proofs (`review`, complex: `model: opus`)

Marked `review`: it changes what every sender signs.

### Task 12: The sender signs the hash of each object

**Files:** Modify `types/transaction.fbs`, `types/vertex.fbs`, their generated files in Go and Rust, `internal/genesis/transaction.go` (the shared builder of the signed body), `internal/validation/validate.go`, `internal/consensus/attached.go`, `internal/consensus/commit.go`, `internal/consensus/build.go`, `internal/state/state.go` (`extractObjects`), `cmd/node/clienthandlers.go`, `pkg/daemon/submit.go`, `test/scenarios/scenario_consensus_test.go`, and every other reader of the attached objects. Create `internal/validation/carried.go`, its test.

**Interfaces produced:**

```go
func CheckCarried(atx *types.AttestedTransaction) error     // package validation: reads the transaction alone
```

- `ObjectRef` gains `content_hash:[ubyte]`, 32 bytes for a replicated object, absent for a singleton and a name. It is in the signed body.
- `Transaction` gains `max_price:uint64`, in thousandths of the normal price, 1,000 at least, refused by its form otherwise. It stays **out of the hash** of the transaction, and every signature covers it, that of the sponsor included: what is signed is the hash followed by `max_price` on 8 bytes. Nobody reads it before the transaction line. The client library writes 1,000.
- `AttestedTransaction` gains `bodies:[CarriedBody]`, a kind and a content, in the order of the replicated references. **Every writer and every reader moves to it here.** `objects`, `proofs` and `attestation_epoch` stay in the schema until Task 14 removes them with the last code that names them. A transaction that still fills them is skipped alone, like one with a wrong body.
- `CheckCarried` runs before a transaction is passed on or put in a vertex. At commit, a transaction whose bodies do not match what it signed is skipped alone, free and not remembered: the good one can still come.
- At commit, each signed hash is then compared with the tracking entry. Different, or zero because the object is being settled: refused like a stale version, reason `content_changed` or `content_unsettled`. Waiting instead is the work of the transaction line.
- **A reference carries a hash exactly when the tracker says that the object is replicated.** Otherwise the transaction is refused, reason `content_hash_missing` or `content_hash_unexpected`, and pays. Without this rule, only the holders would find the object.
- The fields a pod reads beside the content come from the tracking entry of every node, never from the transaction. The two dates are among them, so the sentence of the SDK on `ObjectMeta` that says a replicated object gives zeros goes (`pods/pod-sdk`).

- [ ] **Test** `TestSwappedBodyIsSkippedAlone`: one swapped body in a vertex of three transactions: the two others are applied, the vertex counts, and the genuine version of the third is applied later.
- [ ] **Test** `TestSwappedBodyIsNotPassedOn`: a node that receives it from a client, or from a validator, neither forwards it nor puts it in a vertex.
- [ ] **Test** `TestSignedHashMustBeCurrent`: a hash one change late, a hash of the future, zeros, 31 bytes.
- [ ] **Test** `TestReplicatedObjectNeedsItsHash`: a replicated object named without a hash and without a body: the same refusal on a holder and on a stranger. A singleton named with a hash: refused too.
- [ ] **Test** `TestMaxPriceIsSignedOutsideTheHash`: two prices give the same hash; a price changed on the way breaks each signature; 999 and an absent field are refused.
- [ ] **Test** `TestPodSeesTheStateFields`: owner, version, dates and parent given to the pod are those of the state, on a voice that never held the object.
- [ ] **Run** `go vet ./...` and `go test ./... -race -timeout 15m`, scenarios excluded, FAIL, implement, PASS. `cargo test` on `pods/`.
- [ ] **Commit:** `A transaction signs the content it was made for`. Body calls out the breaking formats.

### Task 13: Clients ask one node

**Files:** Modify `pkg/client/client.go`, `pkg/client/transactions.go`, `pkg/daemon/submit.go`, `cmd/node/clienthandlers.go`. `pkg/daemon/aggregation.go` goes.

- A wallet reads an object from one node, computes the hash of its content, signs it with the version, and sends. `pkg/daemon` keeps the building and the sending of the carried transaction.
- An object being settled is given with `settling: true`, by the nodes that run the call. The client library waits for `tx.settled` before it signs the next change.

- [ ] **Test:** a node that gives a false content costs its client a refused transaction, never an accepted one. A client with a single reachable node, which does not hold the object, still transfers it.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A client needs one node to use an object`

### Task 14: Integration, no proof left on the path

**Files:** Modify `types/vertex.fbs` and its generated files (`objects`, `proofs`, `attestation_epoch` go), `internal/consensus/commit.go` (`verifyRoundProofs` and its verdicts go), `cmd/node/aggregation.go`, `internal/aggregation` (`verify.go` goes), `test/scenarios/scenario_aggregation_test.go` (renamed `scenario_replicated_test.go`), `scenario_consensus_test.go`, `scenario_hostile_tx_test.go`, `scenario_hostile_wrapper_test.go`, `test/TESTING.md`.

- [ ] **Scenario** `TestScenarioReplicated`, in place of `TestScenarioAggregation`: 10 nodes, 3 copies. Transfer with one holder alive; then all three stopped, and the object still changes; race between two versions; a second change sent before the first is settled, refused, and after, accepted; a content altered on the way. The return of the three holders is in Task 24 of the provable state plan.
- [ ] **Measure** the time per round on the crash test history, before and after, and write both in the PR.
- [ ] **Run** the unit suite, commit, then the scenarios named above and `TestScenarioLostHolder`, three passes each.
- [ ] **Commit:** `Commit no longer checks any proof of an object`

---

## Batch 5: BLS leaves the code

### Task 15: The packages that signed objects go

**Files:** `internal/aggregation` goes, except `holdersOf` and what fees read, which move to `cmd/node/holders.go`. Modify `internal/state/state.go` (`SetObjectSigner`, `eagerlySign`), `cmd/node/handlers.go`, `node.go`, `aggregation.go`, `sync.go`, `internal/sync/snapshot.go` if signatures are still there, `internal/provable/families.go` (`objsig:`). `internal/attest/batch.go` and `protocol.go` go.

- [ ] **Test:** no key starts with `objsig:` in the storage of the crash test history, and `Classify` no longer knows that family.
- [ ] **Run** `go vet ./...` and `go test ./... -race -timeout 15m`, scenarios excluded, FAIL, implement, PASS.
- [ ] **Commit:** `Holders no longer sign objects`

### Task 16: Integration, validators no longer have a BLS key

**Files:** Modify `internal/validators/validators.go`, `internal/index/validator_tree.go`, `internal/consensus/epoch.go`, `epoch_persist.go`, `regime.go`, `indexer.go`, `internal/genesis/network.go`, `founder.go`, `state.go`, `borsh.go`, `transaction.go`, `internal/network/messages.go`, `pkg/client/transactions.go`, `cmd/node/registration.go`, `init.go`, `pods/pod-system/src/functions/register_validator/args.rs`, `go.mod`, and their tests. `internal/consensus/registration_pop.go`, `internal/attest/bls.go` and `pop.go` go: `internal/attest` keeps `hash.go` and `rendezvous.go`.

- The reason `bls_pop_invalid` goes: breaking, called out in the commit.

- [ ] **Test:** the golden vectors of the validator leaf, of the registration arguments and of the network file are written again by hand. A registration that still carries a BLS key is refused by its length. `go list -deps ./...` names no `blst`.
- [ ] **Run** the unit suite and `cargo test` on `pods/`, FAIL, implement, PASS, commit, then `TestScenarioBootstrap`, `TestScenarioStake` and `TestScenarioChurn` once each.
- [ ] **Commit:** `A validator has one key`

---

## Batch 6: the minimum of copies, the call by name, the documents

### Task 17: A replicated object has enough copies

**Files:** Modify `internal/genesis/network.go`, `internal/validation/validate.go`, `internal/consensus/commit.go`, `cmd/cli/network.go`, `test/harness/setup.go`.

- `min_replication` in the network file, 19 in the template. A transaction that creates a replicated object with fewer copies is refused at submission and at commit, reason `replication_too_low`. Zero stays a singleton. More copies than validators is accepted: every node then holds the object and runs its calls.
- If the protocol constants already put this field in the network file, only the two refusals remain to write.
- The harness gives 3, so that a cluster of five has objects that some nodes do not hold.

- [ ] **Test:** 18, 19, 0 and 65,535 copies, on a network of 5 and one of 30. The starting objects of a network file follow the same rule.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A replicated object has a minimum of copies`

### Task 18: A name is accepted only where it has an effect

**Files:** Modify `internal/validation/validate.go` (`ValidateShape`), `cmd/node/clienthandlers.go`, `internal/consensus/staged_domain.go` and `types/transaction.fbs` and `pkg/client/domain.go` (comments, R section 9), and the two unit tests that state the old rule.

- [ ] **Test:** the "By name" line of R section 12, in unit tests, and one case in `TestScenarioRefusals`.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A call that names an object by domain for nothing is refused`

### Task 19: Integration and documents

**Files:** Modify `docs/WHITEPAPER.md`, `docs/ROADMAP.md` if it exists by then, `test/TESTING.md`, `site/` where it quotes a changed claim.

- [ ] **Whitepaper:** every passage listed in H section 12 and R sections 9 and 10, and in section 10 the total supply, which also falls by the lost income of validators set aside. Section 6 is written again. Figures are taken again on the final code: time to settle, outage of a fifth, work and bytes per object.
- [ ] **Sweep:** no document, comment or message still speaks of attestations, of 67 % of holders or of a quorum of an object.
- [ ] **Run** the unit suite, commit, then the whole list of scenarios of this plan once.
- [ ] **Commit:** `The documents describe objects checked by their hash`
