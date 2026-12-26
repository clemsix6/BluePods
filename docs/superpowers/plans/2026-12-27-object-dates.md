# Network time and object dates: implementation plan

> **For agentic workers:** execute one task at a time, test first. One task is one commit. Never amend, rebase or move `HEAD`. The spec wins over this plan; report any contradiction instead of choosing.

**Goal:** every node gives each decided round the same time, and every object says when it was created and when it last changed.

**Architecture:** the commit loop takes the median of the clocks signed in the parents of each anchor, holds it within a step, and writes it with the commit cursor. The protocol then dates what it writes with the time of the round, and hands that time to pods.

**Tech stack:** Go, Pebble through `internal/storage`, FlatBuffers. Rust for the SDK and its example pod.

**Spec:** `docs/superpowers/specs/2026-12-26-object-dates-design.md`. "Section" below means a section of it.

## Deliveries

| Delivery | Batches | Branch |
|---|---|---|
| The time of a round | 1 and 2 | `feat/network-time`, from `main` once #16, #33 and #94 are in it |
| The dates of singletons, and what a pod sees | 3 | `feat/object-dates`, from `main` once the first is in it |
| The dates of replicated objects | none here | They are written and read by the content hash plan (#95), at the end of this document |

- From #33 come `Network.BornAt` and `consensusOptions`; from #16, the admissible anchor, the capped weight of each member of a committee and the common depth; from #94, `liveNetwork`, the test network in virtual time. If the merged code differs, follow the code and report it.
- If #27 is in `main` by batch 3, a new schema field is also described in `internal/validation/shapes.go`.

## Global constraints

- **Unit:** milliseconds since the Unix epoch, `uint64`. Zero means that no time is known. A vertex signs nanoseconds, and each clock is rounded down when it is read, which gives the same median.
- **Step:** `time_step` in the network file, 2,000 ms by default, named once as `genesis.DefaultTimeStep`. The command and the test harness use the name.
- **Alert:** the gap is one minute, named once as `clockAlertGap`. Tests use the name.
- **The time of a round depends on the anchor, on its parents and on the committee of the round below.** Never on this node's clock, on the order of arrival, nor on what this node holds.
- **Nothing is refused because of a clock:** no vertex, no transaction, no round. A node with a wrong clock goes on signing.
- Everything a round writes to shared state goes through `storage.Ledger`, in the write that moves the cursor.
- A new event has its constructor in `internal/events` and its line in `test/TESTING.md`. Adding an attribute is not a breaking change.
- Unit tests run with `-race` and a bounded `-timeout`, in the foreground. Cluster scenarios run after the commit.
- Go rules of the repository: every function documented, short functions, files under 400 lines, comments that state intent and never a value.

## Review focus

What the spec implies without a test, most likely first. Each line has its test in the task named.

- The founders start the network before its birth date: the time waits at that date until their clocks pass it, and each node alerts once, not at every round (Tasks 1.3 and 2.2).
- The gap hovers around one minute: one alert, not two per second (Task 2.2).
- The clock of a machine is set back by hours while its node runs: the node goes on producing, and the time of the network never goes back (Task 1.3).
- One founder alone, or one that outweighs the others: the time follows its clock, within the step (Task 1.5).
- A client asks a node that does not give the time: it reads "unknown", never a date in 1970 (Task 2.1).

---

## Batch 1: the time of a round (`review`, complex: `model: opus`)

Everything that lasts for people will be counted with this time, and its place on disk is a format that the provable state reads.

### Task 1.1: The network file states the step of its time

**Files:** Modify `internal/genesis/network.go`, `cmd/cli/network.go`, `test/harness/network.go`, their tests, and every fixture that builds a `genesis.Network`.

**Interfaces produced:**

```go
const DefaultTimeStep uint64 = 2000                          // package genesis, in milliseconds
TimeStep uint64 `json:"time_step"`                           // field of Network, after BornAt
```

- Loading refuses a file where it is missing or zero, with a message that names the field, as it does for `born_at`. There is no upper bound: a test network lifts it to move its clocks by days.
- The command writes the default. It has no option for it: whoever wants another step edits the file.

- [ ] **Test:** a file without `time_step` and one where it is zero are refused, and the message names the field. The file the command assembles holds `genesis.DefaultTimeStep`.
- [ ] **Run** `go test ./internal/genesis ./cmd/cli ./cmd/node ./test/harness -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `The network file states the step of its time`. Body: `[&]` breaking, a mandatory field.

### Task 1.2: The median and its step

**Files:** Create `internal/consensus/network_time.go`, `internal/consensus/network_time_test.go`.

**Interfaces produced:**

```go
type weighedClock struct { clock, weight uint64 }            // one producer: its clock in milliseconds, its capped stake
func medianClock(clocks []weighedClock) (clock uint64, ok bool) // ok is false when nothing weighs
func nextTime(previous, median, step uint64) uint64          // the median, kept between previous and previous + step
```

- The median is the lowest clock such that those at or below it hold at least half of the weight. An exact half is enough. Neither function can overflow, whatever the clocks.

- [ ] **Test** `TestMedianClock`, one line per case:

| Clocks, with their weight | Median |
|---|---|
| 100, 200, 300, equal | 200 |
| 100, 200, 300, 400, equal: an exact half | 200 |
| 100 (1), 200 (1), 300 (5) | 300 |
| 100 (0), 200 (1) | 200 |
| 0, 500, the largest integer, equal | 500 |
| none, or none that weighs | not ok |

- [ ] **Test** `TestNextTime`: a median below, between and above the two bounds; a step that would pass the largest integer.
- [ ] **Test** `TestMedianStaysBetweenHonestClocks`: a thousand committees drawn from a fixed seed, with unequal stakes. The parents carry at least two thirds of the total, and the liars just under a third of it. All lying ahead, all behind, then both: the median lies between the lowest and the highest honest clock.
- [ ] **Test** `TestFalseClocksGoNoFasterThanTheTable`: 99 equal validators lead in turn, and the false ones are a year ahead. A false leader cites all of its own and only as many honest ones as a quorum needs; an honest one cites everybody. Elapsed over real time stays within 1.4 with 34 false clocks and 4 with 50, at 500 ms a round; 14 and 40 at 50 ms.
- [ ] **Test** `TestTimeCatchesUpAfterAStop`: all the clocks jump by a day. At 500 ms a round, the time is back on them after 57,600 rounds, never moves by more than the step, and never passes them.
- [ ] **Run** `go test ./internal/consensus -run 'Median|NextTime|FalseClocks|CatchesUp' -race -timeout 5m`, FAIL, implement, PASS.
- [ ] **Commit:** `Median of the signed clocks, held by a step`

### Task 1.3: Every decided round has a time

**Files:** Modify `internal/consensus/network_time.go`, `dag.go` (fields, options), `commit.go` (`commitAnchorBatch`), `epoch_accumulators.go`, `build.go`, `round_crash_fixture_test.go`, `clock_isolation_test.go` (its comment says that nothing reads the clock), `types/vertex.fbs` (the comment of `timestamp`) and its generated files. Create `internal/consensus/round_time_test.go`.

**Interfaces consumed:** `medianClock`, `nextTime`; `HoldersForEpoch(commitEpochForRound(round))`; the capped weight per member that the commit rule uses (`stake.go`).

**Interfaces produced:**

```go
func WithNetworkTime(bornAt, step uint64) Option             // in milliseconds; a DAG built without it keeps its time at zero
func WithWallClock(clock func() time.Time) Option            // the clock this node signs with, time.Now by default
func (d *DAG) NetworkTime() uint64                           // the time of the last decided round, without a lock
func (d *DAG) parentClocks(round uint64, anchor Hash) (clocks []weighedClock, ok bool)
```

- **`parentClocks`** gives one clock per producer, that of the first of its vertices in the anchor's list. Producer and clock come from the stored parent, never from the link. The weight is the capped stake in the committee of `round - 1`, and a producer outside it is left out.
- `ok` is false when a parent or that committee is missing. The round is then not applied: `commitAnchorBatch` returns false, as for a missing ancestor, and the same recovery runs. An admissible anchor never gets there for its committee.
- **The time is set once the batch is known to be complete, and before its first transaction is applied.** A skipped round, an anchor without a parent and parents that weigh nothing leave it where it was. The epoch change of `advanceCommitCursor` comes after, so it reads the time of its round.
- **Kept under `m:time`,** 8 bytes, big-endian, as one more pair of `accumulatorKVs`: every write of the cursor includes them, at adoption, at a boundary and between. `restoreAccumulators` reads it back, since it also runs in the first epoch, where nothing else is restored.
- **The clock the anchor signed goes beside it, under `m:anchorClock`,** same form, zero when the round is skipped. Nothing reads it here: a node that joins through a cut of the provable state (#58) will not have the body of that one parent.
- `WithNetworkTime` puts the birth date only where no time was restored.
- `buildVertex` signs `d.wallClock()`. The pace of production goes on reading `time.Now`: a shifted clock must not change it.

- [ ] **Test** `TestParentClocks`: a producer with two vertices in the round, in both orders of the list; a link that names another producer than its vertex; a producer outside the committee; unequal stakes, one above the cap; a missing parent. The first round after an epoch boundary, where members and stakes changed and where the live set differs from both committees: the weights are those of the round below.
- [ ] **Test** `TestTimeOfARound`, reading `NetworkTime` after each round: an anchor of round 0, a skipped round and a median below the previous time leave it. A median far ahead moves it by the step. Two clocks out of four a year ahead at the very first rounds move it by the step too.
- [ ] **Test** `TestBatchHasOneTime`: an executor that reads `NetworkTime` when it is called. All the transactions of a batch see the time of the anchor's round, whatever the round of their vertex.
- [ ] **Test** `TestNetworkBornInTheFuture`: the clocks are two hours before the birth date. The time stays on it, then follows the clocks once they pass it.
- [ ] **Test** `TestClockSetBack`: the clock of one node goes back three hours between two vertices. The node goes on producing, and no round has a time below the previous one.
- [ ] **Test** `TestRoundIsWrittenWholeOrNotAtAll`: its history now signs clocks and has a birth date, so a node killed at any write has the cursor, the time and the anchor's clock of the same round. A restarted node gives the same `NetworkTime`, in the first epoch and after it. The anchor's clock is the one its vertex signed, then zero after a skipped round.
- [ ] **Run** `go test ./internal/consensus -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `Every decided round has a time`

### Task 1.4: A joining node receives the time

**Files:** Modify `internal/consensus/regime_sync.go`, `fingerprint_export.go`, `internal/sync/snapshot.go` (its format number), `internal/sync/fingerprint.go`, `fingerprint_hash.go`, and their tests.

**Interfaces produced:**

```go
NetworkTime uint64                                           // field of FingerprintCut
func hashEpochCounters(h *blake3.Hasher, currentEpoch, issuanceRateMicro, networkTime uint64)
```

- The time goes in the regime blob, right after the epoch number, so it is read in the same hold as the cursor. `CheckRegimeState` encodes again what it read, so it refuses the former shape without another line.
- The format number of the snapshot goes up by one from the one in `main`. If #83 replaced it with a fingerprint, that one is regenerated.
- The convergence fingerprint covers the time: every scenario that compares nodes then compares their times. It is no longer the same from one idle round to the next, and the comment of `Fingerprint` says so. The harness already compares it at equal rounds.

- [ ] **Test** `TestJoinerTakesTheTime`: a node joins at round F over a directory that holds an older time. It has the time of its source. The next anchor cites the anchor of F, and both nodes give that round and the ten that follow the same time, across an epoch boundary that changes the stakes.
- [ ] **Test** `TestFingerprintCoversTheTime`: two nodes that differ by the time alone have two checksums. The truncated blobs that the existing test refuses now include one cut inside the time.
- [ ] **Run** `go test ./internal/consensus ./internal/sync -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A joining node receives the time of the network`

### Task 1.5: Integration, a network that agrees on its time

**Files:** Modify `cmd/node/settings.go`, `cmd/node/settings_test.go`, `internal/consensus/live_network_test.go`, `docs/WHITEPAPER.md`. Create `internal/consensus/network_time_live_test.go`.

- `consensusOptions` passes `WithNetworkTime(n.cfg.Network.BornAt, n.cfg.Network.TimeStep)`: every way of starting goes through it, a listener's included.
- Each node of `liveNetwork` signs the virtual time plus a shift of its own, and the network records the time each node gives to each round.

- [ ] **Test** `TestEveryPathHoldsTheSameSettings` reads `timeStep` too, from a file where it is not the default.
- [ ] **Test** `TestSameTimeOnEveryNode`: seven nodes, clocks a few hundred milliseconds apart, random delays, one node away and back, five seeds. Every round has one time on all the nodes that decided it.
- [ ] **Test** `TestFalseClocksInALiveNetwork`: two nodes out of seven a year ahead, then a year behind: the time follows the honest clocks. Three out of seven: it moves by no more than the step a round, and rounds go on being decided.
- [ ] **Test** `TestOneClockThatWeighsMost`: a network of one validator, then four of which one holds 97 % of the stake. The time follows that clock. It jumps by an hour: the time moves by the step.
- [ ] **Whitepaper:** section 5, what a producer's timestamp is for, and the time of a round with its median, its step and the birth date; the list of what the network file holds; section 12, the table of what false clocks can do and what the step leaves them.
- [ ] **Run** `go build ./... && go vet ./...`, then the unit suite, scenarios excluded, `-race -timeout 15m`. Then `TestScenarioJoining`, `TestScenarioColdRestart` and `TestScenarioEpochs`, once each, after the commit.
- [ ] **Commit:** `The network agrees on the time of each round`

---

## Batch 2: what others see of it

### Task 2.1: A node gives the time of the network

**Files:** Modify `internal/events/consensus.go`, `internal/consensus/commit.go`, `internal/network/messages.go`, `cmd/node/clienthandlers.go`, `cmd/cli/commands.go`, `test/TESTING.md`, and their tests.

**Interfaces produced:**

```go
func AnchorCommitted(round uint64, anchor, producer [32]byte, vertices int, roundTime uint64) // attribute round_time
NetworkTime uint64                                           // last field of StatusResponse, 8 bytes at the end of the answer
```

- The attribute is not named `time`: that is the date of the log line, which the harness reads.
- Decoding stays tolerant: an answer that ends before the field gives zero.
- `bpctl status` gains one line, `network time: 2026-12-27T08:30:05Z (2s behind this machine)`, `ahead of` when it is, and `unknown` for zero.

- [ ] **Test:** the answer survives a round trip; one cut at its former length decodes with a time of zero, and the command prints `unknown`. The attribute equals `NetworkTime` after the round. `handleStatus` gives the time of the DAG.
- [ ] **Run** `go test ./internal/events ./internal/network ./internal/consensus ./cmd/... -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A node gives the time of the network`

### Task 2.2: A node alerts when its clock and the network's part

**Files:** Create `internal/consensus/clock_watch.go`, its test. Modify `internal/consensus/commit.go` (`commitNextRound`), the file of the `node.*` events, `internal/events/catalog.go`, `test/TESTING.md`.

**Interfaces consumed:** `parentClocks`, `NetworkTime`, `d.wallClock`; the producers of a stored round, the vertices that wait for their parents, the capped weights, `deepGapRangeThreshold`.

**Interfaces produced:**

```go
const clockAlertGap = time.Minute
func (d *DAG) watchClock(round uint64, anchor Hash)                    // after the round is written, committed rounds only
func ClockDrifted(round uint64, gapMs int64, agreeingMille uint64, drifted bool) // package events, node.clock.drifted
```

- The gap is the time of the round minus this node's clock: positive when the network is ahead. `agreeing_mille` is the share of the counted weight whose clocks are within `clockAlertGap` of this node's. Only an alert needs that share, so the parents are read again for it alone, not at every round.
- The alert opens when the gap passes `clockAlertGap` either way, and closes when it is back under half of it. One event each, with `drifted` true, then false.
- **A node that is catching up compares nothing.** It is catching up when producers that hold more than a third of the weight have a vertex more than `deepGapRangeThreshold` rounds above the one it just decided, stored or waiting for its parents. One validator can send a vertex of any round, so the highest round seen proves nothing.
- It reads and tells. It changes neither the production of vertices nor any vote.

- [ ] **Test** `TestClockAlert`: ahead, then behind; the share when the whole network is late after a stop, and when this node alone is wrong; the closing.
- [ ] **Test** `TestClockAlertOpensOnce`: a gap that goes from 59 to 61 seconds and back twenty times gives one event. A network born two hours in the future gives one too.
- [ ] **Test** `TestNoAlertWhileCatchingUp`: a node that decides two hundred old rounds at once says nothing, then compares again once it follows. One validator that chains its own vertices two hundred rounds above silences nobody.
- [ ] **Test** `TestDriftedNodeGoesOnSigning`: ten minutes ahead, it produces as many vertices as the others.
- [ ] **Run** `go test ./internal/consensus ./internal/events -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A node alerts when its clock and the network's part`

### Task 2.3: A test can shift the clock of a node

**Files:** Modify `internal/network/testhooks_messages.go`, `cmd/node/testhooks.go`, `cmd/node/node.go`, `cmd/node/settings.go`, `pkg/client/client.go`, `test/TESTING.md`, and their tests. Create `test/harness/clock.go`.

**Interfaces produced:**

```go
const TestControlOpShiftClock byte = 3                       // package network
ShiftMs int64                                                // field of TestControlRequest, 8 bytes after the operation
func (c *Client) ShiftClock(by time.Duration) error          // package client, beside SetPartition
func (c *Cluster) ShiftClock(i int, by time.Duration)        // package harness; zero puts the clock back
```

- The node keeps the shift in an atomic and passes `WithWallClock` only under `--test-hooks`. Without that flag the message is refused, like a partition.

- [ ] **Test:** the message survives a round trip with a negative shift, and a partition still does. A node without `--test-hooks` refuses it and signs its own clock.
- [ ] **Run** `go test ./internal/network ./cmd/node ./pkg/client ./test/harness -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `Tests can shift the clock of a node`

### Task 2.4: Integration, a cluster and its time

**Files:** Create `test/scenarios/scenario_network_time_test.go`. Modify `docs/WHITEPAPER.md`, `test/TESTING.md`.

- [ ] **Scenario** `TestScenarioNetworkTime`, five nodes:
  - every round that two nodes committed has the same `round_time` in both journals, and it never decreases;
  - one clock is shifted ten minutes ahead: that node alone emits `node.clock.drifted`, goes on producing, and the time of the network stays within `clockAlertGap` of the real one;
  - that node is killed and restarted: the rounds it then commits have the times the others gave them, and the nodes converge.
- [ ] **Whitepaper:** section 12, that a node alerts and never refuses to sign, with the reason.
- [ ] **Run** the unit suite, commit, then the scenario, three passes, and `TestScenarioPartition` once.
- [ ] **Commit:** `Scenario: a network and its time`

---

## Batch 3: the dates of singletons, and what a pod sees (complex: `model: opus`)

It is the whole of its delivery, so its final review reads the same commits as a review of the batch would.

### Task 3.1: An object has two dates

**Files:** Modify `types/object.fbs`, `types/podio.fbs`, the Go and Rust files `types/generate.sh` writes, `internal/attest/hash.go`, `internal/consensus/identity_coverage_test.go`, `identity_fixture_test.go`, `internal/validation/shapes.go` if it exists.

**Interfaces produced:** `created_at:uint64` and `updated_at:uint64`, last fields of `Object`; `time:uint64`, last field of `PodExecuteInput`. All in milliseconds.

- Their comments in the schema say that the protocol alone writes them, and that the body of a replicated object leaves them at zero.
- `ComputeObjectHash` covers both, after the kind.

- [ ] **Test:** `TestComputeObjectHash_CoversEveryField` fails on the new schema until the hash covers the two fields. `TestVertexIdentity_MutationMatrixMatchesSchema` fails until each has its mutation, on a fixture where neither is zero: FlatBuffers leaves a zero out, so it cannot be changed in place.
- [ ] **Run** `go test ./internal/attest ./internal/types ./internal/validation ./internal/consensus -race -timeout 9m` and `cargo check --target wasm32-unknown-unknown --manifest-path pods/pod-sdk/Cargo.toml`, FAIL, implement, PASS.
- [ ] **Commit:** `An object has two dates`. Body: `[&]` breaking, the object, its hash and the input of a pod.

### Task 3.2: A call dates the singletons it may modify

**Files:** Modify `internal/consensus/dag.go` (`Executor`), `internal/consensus/commit.go`, `internal/state/state.go`, their tests and every fake executor.

**Interfaces produced:**

```go
Execute(tx []byte, roundTime uint64) error                   // method of consensus.Executor, and of *state.State
func (s *State) ensureMutableVersions(tx *types.Transaction, roundTime uint64, succeeded bool)
```

- The commit loop passes `NetworkTime()`. `serializeInput` puts it in `PodExecuteInput.time`.
- **Creation:** both dates are the time of the round. **Success:** `updated_at` of every singleton the transaction may modify, returned by the pod or not. **Failure:** no date moves, although the version does.
- Whatever a pod returns in these fields is ignored. The body of a replicated object keeps two zeros, in every case.

- [ ] **Test** `TestCallDatesSingletons`, read back from storage: created; returned by the pod; declared mutable and not returned; the pod fails; a pod that returns other dates on a creation and on an update. The same five on a replicated object: zeros.
- [ ] **Test:** the input a pod receives holds the time of the round and the dates before the call.
- [ ] **Run** `go test ./internal/state ./internal/consensus ./cmd/node -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A call dates the objects it may modify`

### Task 3.3: The protocol dates what it writes itself (complex)

**Files:** Modify `internal/consensus/coins.go`, `delegation.go`, `commit.go`, `epoch.go`, `ops.go`, `dag.go` (`SetOnObjectReparented`), `internal/types/reparent.go`, `internal/state/state.go` (`ReparentObject`), `cmd/node/aggregation.go`, `internal/genesis/state.go`, and their tests.

**Interfaces produced:**

```go
func writeCoinBalance(data []byte, newBalance, roundTime uint64) []byte
func deductCoinFee(store CoinStore, coinID [32]byte, fee, roundTime uint64) (deducted uint64, fullyCovered bool, err error)
func creditCoin(store CoinStore, coinID [32]byte, amount, roundTime uint64) error
func (d *DAG) growPosition(delegator, validator [32]byte, amount uint64) // the one writer of a position, for a delegation and a reward
func Reparent(data []byte, parent [32]byte, parentKind byte, version, movedAt uint64) (moved []byte, ok bool) // package types
```

- `growPosition` carries over the creation date of the position it replaces, and uses the time of the round when there is none. `handleDelegate` and `compoundDelegation` both go through it.
- `Reparent` dates a singleton and leaves a replicated body at zero. The callback to the state carries the same time.
- A starting coin has the birth date twice.
- A debit or a credit still leaves the version alone.

- [ ] **Test** `TestProtocolDates`, one line per write, each at a time of its own: fee, refund, reward of a validator, what is left of a pool, bond, unbond, stake returned to a validator that leaves, delegation, reward of a delegator, undelegation, transfer, attachment under another object. The creation date never moves. The object that gains or loses a child keeps both its dates.
- [ ] **Test** `TestPositionKeepsItsCreationDate`: three delegations and a reward keep it. A position emptied, then opened again, has a new one.
- [ ] **Test** `TestBoundaryDatesItsRewards`: coins and positions take the time of the round that closed the epoch, whether it committed or was skipped.
- [ ] **Test** `TestStartingCoinsAreBornWithTheNetwork`.
- [ ] **Run** `go test ./internal/... ./cmd/node -race -timeout 15m`, FAIL, implement, PASS.
- [ ] **Commit:** `The protocol dates what it writes`

### Task 3.4: A pod reads the time and the dates

**Files:** Modify `pods/pod-sdk/src/lib.rs`, `pods/pod-sdk/Cargo.toml`, `pods/pod-system/Makefile`, `.github/workflows/ci.yml`, `.github/workflows/nightly-corpus.yml`. Create `pods/pod-sdk/examples/wait.rs`, `internal/state/wait_pod_test.go`.

**Interfaces produced:**

```rust
pub fn now(&self) -> u64                                     // Context: the time of the round, in milliseconds
pub created_at: u64, pub updated_at: u64                     // ObjectMeta: the dates before the call
```

- `build_object` leaves the dates out: the node ignores them. The documentation of `now` says what the time is worth: right to within a few seconds, late after a stop of the network, and never a source of randomness. The one of `ObjectMeta` says that a replicated object gives zeros.
- `wait.rs` is the example of the SDK as much as a test: `touch(wait_ms)` refuses an object changed less than `wait_ms` ago, and otherwise writes in it the time and the two dates it was given. `make release` of the system pod also builds it, instrumented the same way, to `pods/pod-system/build/wait.wasm`: one command still prepares a worktree. CI uploads `pod.wasm` alone today: both workflows upload the two files, which keeps the directory that the other jobs download.

- [ ] **Test** `TestWaitingPeriod`, through `State.Execute`: refused one millisecond before the end of the wait, accepted at the end, and an attempt refused meanwhile did not extend it. The three numbers in the content are the time of the call and the dates before it. A missing file fails the test, it does not skip it.
- [ ] **Run** `cd pods/pod-system && make release`, then `go test ./internal/state ./internal/podvm -race -timeout 9m` and `cargo test --manifest-path wasm-gas/Cargo.toml --test system_pod -- --ignored`, FAIL, implement, PASS.
- [ ] **Commit:** `Pods read the time and the dates of their objects`. Body: `[&]` the system pod has a new identity.

### Task 3.5: Integration, dates that people see

**Files:** Modify `pkg/client/client.go` (`ObjectInfo`, `parseObject`), `cmd/cli/object.go`, `test/scenarios/scenario_objects_test.go`, `docs/WHITEPAPER.md`, `test/TESTING.md`.

**Interfaces produced:** `CreatedAt, UpdatedAt uint64`, fields of `client.ObjectInfo`, in milliseconds.

- `bpctl object show` prints `created:` and `updated:` in UTC, and `unknown` for zero.

- [ ] **Scenario:** `TestScenarioObjects` creates a singleton, updates it and transfers it. After each, every node gives the same dates, and they are the `round_time` of the round named by `tx.committed`. One node restarts and gives them again.
- [ ] **Whitepaper:** section 2, the two dates and where they are kept; section 7, the sentence that says the DAG holds the trace of the creation of an object; section 8, a pod reads the time of the round and still cannot read the clock of the machine.
- [ ] **Run** `go build ./... && go vet ./...`, the unit suite, commit, then the scenario, three passes, `TestScenarioStake` and `TestScenarioEpochs` once each.
- [ ] **Commit:** `Clients read the dates of an object`

---

## What other plans do with this one

- **Content hash (#95):** its Tasks 5 and 12 write the dates of a replicated object in the tracking entry and give them to pods, as section 5 says. Its Task 9 fills the two fields from the entry when a node gives a replicated object to a client, so that the client library and the command line show them, and its Task 12 removes the sentence of the SDK about zeros.
- **Provable state (#58):** it reads `m:time` and puts it in the root. `m:anchorClock` goes in its record, and its Task 21 gives it to `parentClocks` for the one parent that has no body, the anchor of the cut. Its test there: the first round after a cut, with an anchor that cites the anchor of the cut. If that plan is in `main` first, this one lists the name in the record.
- **Name leases, issuance, the limit on validator changes, the return of a stake and sanctions** read `NetworkTime()`, each in its own plan.

## Coverage of the spec

| Section | Tasks |
|---|---|
| 4, the time of a round | 1.2, 1.3 |
| 4, where it is kept | 1.3, 1.4; the root and the record belong to #58 |
| 4, false clocks, after a stop | 1.2, 1.5 |
| 4, a node alerts | 2.2, 2.3 |
| 4, the network file | 1.1 |
| 5, the dates | 3.1, 3.2, 3.3; replicated objects belong to #95 |
| 6, what a pod sees | 3.2, 3.4 |
| 7, what others see | 2.1, 3.5 |
| 10, tests | in the tasks above; a call settled later belongs to #95 |
| 11, documents | 1.5, 2.4, 3.5 |
