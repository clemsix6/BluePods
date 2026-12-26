# From the client to its turn: implementation plan

> **For agentic workers:** execute one task at a time, test first. One task is one commit. Never amend, rebase or move `HEAD`. The spec wins over this plan; report any contradiction instead of choosing.

**Goal:** three validators carry a transaction instead of all of them, no round asks a validator to run more than its limit, and what finds no room waits in one line that every node shares, at a price that follows it.

**Architecture:** two halves that do not depend on each other. **Carrying** replaces the queue of pending transactions of `internal/consensus` with a pool that knows each transaction's place in a shared draw. It is local to a node and never a rule of validity. **The line** is shared state, written with the round. The function that judges a transaction today is cut in three: order it, let it wait, run it.

**Tech stack:** Go, Pebble through `internal/storage`, FlatBuffers, QUIC.

**Spec:** `docs/superpowers/specs/2026-12-26-transaction-line-design.md`. Section numbers (§) refer to it.

## Where the code starts from

| Needed before | What must be in `main` |
|---|---|
| Batches 1 and 2, carrying | The three-round commit (#16) up to its batch 5: capped weight of each member (Task 2.1b), `productionGate` (Task 5.2), `fillVertex` and the transactions a producer leaves out (Task 5.4), `causalFloor`. The structural checks of outside bytes (#27) |
| Batch 3, the line as data | Batch 1 of the content hash and results plan (#73 and #95): open calls, `voiceOrder`, the family `in/`, `GetInputsRequest`. It needs batches 1 to 6 of the provable state plan (#58) itself, so a node already joins through a cut. Batch 5 of the protocol constants plan (#86): the part of everyone, `leaf_gas`, `gas_bytes`, `max_gas` 2,500 |
| Batch 4, the turn | Batches 2 to 4 of the content hash and results plan: settling, `takeRoom` and `takeRoomForAll`, `runFromTheStart`, the hashes a transaction signs, `max_price` in its format. A registration that pays (validators' entry and exit), or registrations would enter the line for free |
| Batch 5, carriers and clients | Nothing more |

- Carrying is delivered alone, in a first pull request. The line is a second one.
- Names taken from those plans may differ in the merged code. Follow the code and report it.
- Agreed with the content hash plan, which brings them: `takeRoom(member Hash, gas uint64) bool` and `takeRoomForAll(gas uint64) bool`, which say yes until Task 13; `GetInputsRequest{Cut uint64; Hashes [][32]byte}` over keys `in/` + hash; the second change of an object that waits for the first (section 5 of the content hash design), built here; `max_price`, mandatory, at least 1,000, outside the hash of the transaction and under all its signatures.

- **Left to the signature algorithms design**, not approved yet: the change of a key, which would apply in the round that orders it instead of waiting, use its part of everyone, pay the price of the moment, and debit its coin without changing its version. That work brings the operation and its test, on a full line. A carrier drops a transaction whose signature no longer proves anything through the checks of Task 2, with nothing to add.

## Global constraints

- **Carrying:** 3 carriers per turn, 3 turns, 8 rounds between two turns, 24 rounds for a transaction whose previous one does not come, 64 MB kept by a node. Constants of `internal/consensus/carry_limits.go`: they change no verdict, so they stay out of the network file.
- **The line:** `round_gas` 5,000, `line_rounds` 50, `price_step` 200 thousandths, required fields of the network file. Half a round is `round_gas / 2`. A file whose `max_gas` exceeds it is refused by name.
- **A decision of the line depends on the shared state alone**, never on what this node holds, ran, or carries. What a node computes from the line and keeps in memory is what a node that starts at this round would compute.
- **Nothing here refuses a vertex.** A transaction is skipped, not ordered, refused or run, and the vertex counts all the same.
- Everything a round writes to shared state goes through `storage.Ledger`. Every new key is declared in `provable.Classify`.
- Whole numbers only: weights, prices and shares never go through a floating point.
- A new state mutation gets an `internal/events` constructor and its line in `test/TESTING.md`. A changed event or attribute is called out in its commit as breaking.
- Unit tests run with `-race` and a bounded `-timeout`, in the foreground. Cluster scenarios run after the commit, by the session.
- Go rules of the repository: every function documented, short functions, files under 400 lines, comments that state intent and never a value.

## Review focus

What the spec implies without a test, most likely first. Each line has its test in the task named.

- A wallet submits to a node that is still catching up: its old state must not refuse a good transaction as "version still to come" nor call a full coin empty (Task 2).
- A node that is not a validator reaches none of the nine: the client is told at once, instead of waiting for a transaction nobody has (Task 5).
- A merge of 40 coins waits in line, and its sender spends one of these coins meanwhile: the coin's next version is the one after the merge, and the second transaction waits behind it (Task 9).
- The network restarts with a line that is not empty, and nobody sends anything: the line empties all the same (Task 14).
- A wallet signs a maximum price far above anything the table holds, or the largest whole number: no multiplication overflows, and the coin must cover that price before a node keeps it (Tasks 8 and 15).

---

# Half 1: carrying

## Batch 1: a node knows what it carries, and when (`review`, complex: `model: opus`)

Marked `review`: the pool decides whether a transaction is ever included again. A wrong one passes every test in which nobody is silent, and batch 2 stops the gossip that hides it today.

### Task 1: The draw

**Files:** Create `internal/consensus/carry_draw.go`, `internal/consensus/carry_limits.go`, `internal/consensus/carry_draw_test.go`. Modify `internal/consensus/stake.go` only if Task 2.1b of #16 left the capped weights unexported from their helper.

**Interfaces produced:**

```go
func carryKey(tx *types.Transaction) Hash                    // the coin that pays, or the sender when there is none
func (d *DAG) carriers(key Hash, epoch uint64) []Hash        // nine at most, in the order of the draw; nil for an epoch this node does not know
func turnOf(place int, fromClient bool) (wait uint64, ok bool) // place -1 is outside the draw; ok is false when the turn never comes
```

- Draws without replacement: draw `i` is `blake3("bluepods/carry/v1" || key || epoch (8) || i (1))`, scaled onto the weight that is left with a full-width multiplication, then the member drawn leaves. Members in key order, with the capped weights of the frozen committee of that epoch. A member without weight is never drawn.
- The committees known are the frozen ones: the epoch before, the live one, and the next once it is frozen.

- [ ] **Test** `TestCarriersFollowTheCappedStake`: 100 validators, one with 40 % of the stake, 50 tiny ones: over 20,000 keys, each is first in proportion to its capped weight, within its margin of error. A committee of 2 and one of 9 give everybody, once each.
- [ ] **Test** `TestCarriersAreTheSameEverywhere`: committees built in two orders, a restart, a joiner, a delegation committed during the epoch: same nine. Another epoch gives another nine.
- [ ] **Test** `TestTurnOf`: places 0 to 8 wait 0, 0, 0, 8, 8, 8, 16, 16, 16; outside the draw, 24 for a transaction received from a client, never otherwise.
- [ ] **Run** `go test ./internal/consensus -run 'Carriers|TurnOf' -race -timeout 5m`, FAIL, implement, PASS.
- [ ] **Commit:** `Nine validators are drawn to carry a transaction`

### Task 2: What a node checks before it keeps one

**Files:** Create `internal/consensus/carry_check.go`, its test. Modify `internal/consensus/coins.go`, `internal/consensus/tracker.go` only to read through `storage.Storage`.

**Interfaces produced:**

```go
type carryView struct { ... }                                // reads complete rounds only, through storage.Storage, without commitMu
func (d *DAG) carryView() carryView
type carryFit uint8                                          // carryReady, carryEarly (a version still to come), carryNever
func (v carryView) check(atx *types.AttestedTransaction) (fit carryFit, reason string) // everything, signatures and content included
func (v carryView) recheck(c *carried) (fit carryFit, reason string)                   // what time and the state may have changed: ordered, last epoch, epoch of the proofs, coin, versions
func (v carryView) cost(tx *types.Transaction) uint64        // fee and deposit, what the coin must hold
```

- Same functions as the commit path, never copies of them: `ValidateShape`, `verifyTxAuth`, the content check, `lifetimeRefusal`, the fee formula. The order is the one of the commit path.
- Reasons, new values of `ingress.tx.rejected`: `authenticity_failed`, `proof_failed` until transactions sign the content and `content_mismatch` after, `expired`, `valid_until_too_far`, `duplicate`, `unfunded`, `version_conflict`, and `fee_rejected` for a gas budget out of bounds.
- **Proofs age.** Until transactions sign the content, the commit path refuses proofs of the epoch before once its grace is over, free and without remembering anything. `recheck` applies the same rule: otherwise such a transaction would come back in every vertex of its carriers until its last epoch.
- **A node that is behind** knows that its state is old: while its commit cursor is more than 24 rounds under the round it sees, it keeps what only its state refuses (`unfunded`, a version to come) and lets the other eight judge.

- [ ] **Test** `TestCarryCheck`: one case per reason, each with the same verdict as the commit path on the same state. A coin that belongs to someone else. A sponsored transaction whose sponsor cannot pay. A registration, which has no coin.
- [ ] **Test** `TestCarryCheckReadsCompleteRounds`: during a round that has debited the coin and is not committed yet, the check sees the balance before it, does not wait for the round, and `-race` is silent.
- [ ] **Test** `TestLateNodeDoesNotRefuse`: a node 100 rounds behind accepts a payment on a coin it has never seen, and refuses a bad signature.
- [ ] **Run** `go test ./internal/consensus -run Carry -race -timeout 5m`, FAIL, implement, PASS.
- [ ] **Commit:** `A transaction is judged before it is kept`

### Task 3: The pool

**Files:** Create `internal/consensus/carry_pool.go`, `internal/consensus/carry_order.go`, their tests.

**Interfaces produced:**

```go
type carried struct {
	hash, key  Hash
	body       []byte   // the attested transaction, as it will travel
	cost       uint64   // what its coin must hold
	lastEpoch  uint64
	place      int      // in the draw of the live epoch, -1 outside
	fromClient bool
	since      uint64   // the round its turns count from
	orphanSince uint64  // the round since which nothing this node knows of gives the version it waits for, 0 when something does
	vertex     Hash     // the own vertex that carries it, zero when none
	vertexRound uint64
}
func newCarryPool(limit int) *carryPool                      // its lock is a leaf: nothing is called while it is held
func (p *carryPool) add(c carried, balance uint64) (reason string) // "", "duplicate", "unfunded", "busy"
func (p *carryPool) due(round, unbroken uint64, size int, v carryView) []*carried // what the vertex of this round takes, in order; unbroken is the first round of the own vertices that follow each other up to this one
func (p *carryPool) hasDue(round uint64) bool                // for the pace: no state read
func (p *carryPool) included(vertex Hash, round uint64, taken []*carried)
func (p *carryPool) ordered(hash Hash)
func (p *carryPool) vertexApplied(vertex Hash)               // what it carried and did not order is due again
func (p *carryPool) vertexLost(floor uint64)                 // the same for own vertices below the floor that were never applied
func (p *carryPool) newEpoch(epoch uint64, place func(key Hash) int) (dropped int)
```

- **The coin covers all it has promised:** `add` refuses `unfunded` when the costs kept for this key, this one included, exceed the balance. A transaction already ordered no longer counts.
- **Order:** by turn, then by arrival, except that a transaction that names a version to come goes in only after the one that produces it, in the same vertex or in an own vertex since `unbroken`. A validator that fell behind jumps rounds, and its next vertex may not descend from the last one: the first transaction then goes in again with the second. This holds for coins and for other objects held by all. For a replicated object, a version to come waits for the state.
- `due` rechecks each transaction before it gives it. One that can no longer be ordered leaves the pool.
- **An orphan leaves after 24 rounds.** The count runs only while the chain of previous transactions leads to nothing: neither the pool nor the state holds the one that gives the version awaited. A chain that comes back on itself leads to nothing. As long as the previous one is held, whatever it waits for, the next one waits with it.
- Transactions are filed by the round their turn comes, so a production attempt does not read the whole pool.
- **Full:** a new one is refused `busy`. Task 15 lets a higher price push out a lower one.
- `newEpoch` computes the places again and starts the turns again. One that is outside the draw and did not come from a client stays one more epoch, to answer the new nine, then leaves. One past its last epoch leaves.

- [ ] **Test** `TestPoolKeepsOneCoinInOrder`: 40 payments of one coin added in every order come out in the order of their versions; without the first, none comes out, and all have left after 24 rounds. With the first one held for 60 rounds, in a vertex that is never applied for instance, all come out after it.
- [ ] **Test** `TestPoolChains`: two transactions that each wait for the version the other gives leave after 24 rounds. A chain through two coins and an object held by all comes out whole. A node that jumps five rounds puts the first one in again beside the second.
- [ ] **Test** `TestPoolCoinPromise`: a coin worth one fee and a hundred transactions: one is kept. Once it is ordered, the coin can promise again what it still holds.
- [ ] **Test** `TestPoolGivesBack`: a vertex that failed its durable write, a vertex applied without ordering one of its transactions, a vertex never applied and under the causal floor: each time the transaction comes out again at the next round, and not before. One whose proofs are of a past epoch leaves the pool instead.
- [ ] **Test** `TestPoolIsBounded`: 64 MB of transactions of 440 bytes and of 256 KB: the limit holds, and a production attempt on the full pool reads the state for those it takes only.
- [ ] **Test** `TestPoolEpochs`: a transaction valid for 200 epochs crosses three boundaries: kept by the nine of each, gone from the first ones after the second boundary, kept all along by the node its client chose.
- [ ] **Run** `go test ./internal/consensus -run Pool -race -timeout 5m`, FAIL, implement, PASS.
- [ ] **Commit:** `A node keeps a transaction until it is ordered or void`

### Task 4: Integration, vertices take from the pool

**Files:** Modify `internal/consensus/dag.go` (`SubmitTx`, `pendingTxs` goes, `produceVertex`), `internal/consensus/vertex_limits.go` (`fillVertex`), `internal/consensus/production_gate.go`, `internal/consensus/commit.go` (`processTransactions`), `cmd/node/clienthandlers.go`, `cmd/node/handlers.go`, the tests that call `SubmitTx`. Create `internal/consensus/carry_network_test.go`.

**Interfaces produced:**

```go
func (d *DAG) SubmitTx(atx []byte) (carriers []Hash, reason string, err error) // from a client: checked, kept, and who must receive it
func (d *DAG) CarryTx(atx []byte) (reason string, err error)                   // from another node: kept only if this node is one of the nine
```

- `CarryTx` accepts a place in the draw of the live epoch, of the one before or of the next one.
- The gate's "busy" reads `hasDue`, never the size of the pool. What Task 5.4 of #16 leaves out is now what `due` drops: one rule, not two.
- The faucet moves to the next version of its coin only once its transaction is kept. A refused one would otherwise leave every later grant waiting for a version that never comes.
- `processTransactions` tells the pool what a round ordered and which own vertices were applied, once the round is committed.
- Gossip stays as it is until batch 2: every node still receives everything, and those outside the draw drop it.

- [ ] **Test** `TestThreeVerticesCarryIt`: 10 nodes in one process, 20 seeds: a transaction given to one node, then to all of them at once, is in 3 vertices. The figure is the median, and never above 5.
- [ ] **Test** `TestSilentCarriers`: 20 nodes. The first three of the draw, then the nine, produce their vertices and leave the transaction out, as a hostile validator would: ordered after the second turn, then by the node that received it. In both cases it runs once. With the first three stopped instead, the same.
- [ ] **Test** `TestTwoPaymentsThroughTwoDoors`: two payments in a row of one coin sent to different nodes, a hundred times: all succeed.
- [ ] **Test** `TestIdleWithAHopelessTransaction`: a transaction whose previous version never comes: the network goes back to its idle pace within the round, and stays there.
- [ ] **Test:** the tests of `SubmitTx` that send a transaction no coin pays for now send one that is valid. List them in the report. No assertion is weakened.
- [ ] **Run** the unit suite, commit, then `TestScenarioFees`, `TestScenarioStress` and `TestScenarioConsensusBasics`, three passes each.
- [ ] **Commit:** `Three validators include a transaction, not all of them`

---

## Batch 2: transactions travel to those who carry them (complex: `model: opus`)

### Task 5: Sending to nine, and no further

**Files:** Create `cmd/node/carry.go`, its test. Modify `cmd/node/handlers.go` (`ingestGossipedTx`, `GossipTx` go), `cmd/node/clienthandlers.go` (`handleSubmitTx`, `handleFaucet`), `internal/network/messages.go` (`MsgTagGossipTx` becomes `MsgTagCarryTx`, same number), `cmd/node/sync.go`.

**Interfaces produced:**

```go
func (n *Node) sendToCarriers(atx []byte, carriers []Hash) (reached int) // once each, over the existing link or a new one to the validator's address
```

- Nobody passes on a transaction received from another node.
- The links are opened side by side, with the bound on time of the other calls to a validator. The client's answer waits for the first carrier reached, not for the nine.
- **A node that is not a validator and reaches nobody** answers `no_carrier` and forgets the transaction. A validator keeps it for its own turn.

- [ ] **Test** `TestOneDoorNineReaders`: 20 nodes: a submission reaches nine at most, and no node sends what it received from another. A hostile node that sends it to all 19: only the nine keep it.
- [ ] **Test** `TestNobodyToCarry`: an observer cut from every validator answers `no_carrier`. The same bytes sent to another node pass.
- [ ] **Test** `TestSilentCarrierDoesNotHoldTheClient`: eight carriers that accept the link and never read: the client has its answer as soon as the ninth took it.
- [ ] **Run** `go test ./cmd/node ./internal/network -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A transaction goes to its carriers only`. Body calls out the end of transaction gossip.

### Task 6: A new epoch, nine new carriers

**Files:** Create `cmd/node/carry_epoch.go`, its test. Modify `internal/network/messages.go`, `cmd/node/aggregation.go` (`OnEpochTransition`), the fuzz targets of outside bytes.

**Interfaces produced:**

```go
type CarryAnnounce struct { Hashes [][32]byte }              // one way, 1,024 at most, for transactions this validator now carries
type GetCarriedRequest struct { Hashes [][32]byte }          // 256 at most
type GetCarriedResponse struct { Bodies [][]byte }           // may stop before the last one; an empty body is one it no longer has
func (d *DAG) CarriedFor() map[Hash][]Hash                   // new carrier -> hashes to announce
func (d *DAG) LacksCarried(hashes []Hash) []Hash
```

- Only a certificate of the mesh may announce or ask. A body received this way goes through `CarryTx` like any other.
- A hash is asked from one announcer at a time. The next one is asked when the first does not answer, so the nine old carriers do not send nine copies.
- The memory for hashes announced and not received is bounded per sender.

- [ ] **Test** `TestCarriedAcrossTheBoundary`: ten transactions blocked by a version to come, an epoch change that replaces the nine, then the missing one arrives: all are ordered, each body travelled once to each new carrier.
- [ ] **Test** `TestAnnouncedNonsense`: a million invented hashes from one peer: bounded memory, no request beyond its share, honest announcements still served. A fuzz target for each decoder.
- [ ] **Run** `go test ./cmd/node ./internal/network ./internal/consensus -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `The carriers of a new epoch take over`

### Task 7: Integration, documents and measures of the first half

**Files:** Create `test/scenarios/scenario_carriers_test.go`. Modify `test/harness/invariants.go`, `test/TESTING.md`, `docs/WHITEPAPER.md`, the note on lost transactions in `docs/superpowers/specs/2026-12-26-common-dag-depth-design.md`.

- [ ] **Scenario** `TestScenarioCarriers`, 10 nodes: a payment to one node and one sent to all of them, each in 3 vertices, counted in the vertices the nodes serve. The first carrier of a coin is killed, its payments still pass, and its coin can be spent after. An epoch boundary under traffic.
- [ ] **Measure** on that scenario, before and after: bytes received per node and per transaction, and the time from submission to commit. Both go in the pull request.
- [ ] **Whitepaper:** section 5, how many vertices carry a transaction; section 7, its life before it is ordered; section 10, the draw; section 11, transactions are no longer gossiped. `TESTING.md`: the new reasons.
- [ ] **Run** the unit suite, commit, then `TestScenarioCarriers`, `TestScenarioJoinLoad`, `TestScenarioCrash`, `TestScenarioEpochs` and `TestScenarioPartition`, three passes each.
- [ ] **Commit:** `Scenario: a transaction finds its carriers`

---

# Half 2: the line

## Batch 3: rations, prices and the line as data (complex: `model: opus`)

### Task 8: The price and the rations

**Files:** Create `internal/consensus/price.go`, `internal/consensus/rations.go`, their tests. Modify `internal/genesis/network.go`, `cmd/cli/network.go`, `test/harness/setup.go`, `internal/consensus/fees.go`.

**Interfaces produced:**

```go
type priceTable []uint64                                     // thousandths of the normal price, one per full round of work ahead
func newPriceTable(rounds, step uint64) priceTable           // entry 0 is 1000; each one is the one before times (1000 + step) / 1000, rounded up
func (t priceTable) at(work, half uint64) uint64             // the last entry applies beyond the end
func gasFee(normal, price uint64) (paid, destroyed uint64)   // paid = normal × price / 1000, rounded up; destroyed = paid - normal
func countedGas(gas, half uint64) uint64                     // half when gas exceeds half / 2, or gas itself: for the length and the price, never for a ration

type rations struct { ... }                                  // of one decided round
func newRations(roundGas uint64) *rations
func (r *rations) takeEverywhere(gas uint64) bool            // the half of what runs everywhere
func (r *rations) takeObjects(voices []Hash, gas, part uint64) bool // gas for the voices, part for every other validator
func (r *rations) takeLeftovers(gas uint64) bool             // step 5: what the busiest validator has left of the whole round
```

- A `take` that says no takes nothing. `takeObjects` keeps what is common to all apart from what each member adds, so a call costs its voices and not the size of the committee.
- `normal` is the fee of the constants design: the part of everyone in full, plus the rest of the gas times the share of the validators that run it.
- Multiplications are full width: the largest fee at the last price does not overflow, it stops at the largest whole number, which no coin holds.

- [ ] **Test** `TestPriceTable`: 1,000, 1,200, 1,440, 1,728 for the first entries; 5 rounds pay 2.5 times; the last place costs between 5,500 and 20,000 times the normal price on the default values, and the message says what breaks: blocking payments for a day would cost less than a third of consensus.
- [ ] **Test** `TestPriceIsNeverBelowNormal`: 100,000 random fees and prices against exact arithmetic: rounded up, never under the normal price at 1,000, `paid - destroyed` is always the normal price. The largest whole number as a fee.
- [ ] **Test** `TestNoMemberExceedsItsRation`: random calls of 1 to 40 objects and payments, 50 validators: after each round, the exact count kept beside by the test is at most 5,000 per member, 2,500 for objects, and every refusal is one that would have exceeded it.
- [ ] **Test:** a file without one of the three fields, with a zero, or whose `max_gas` exceeds half a round, is refused by name. `bpctl network new` writes them.
- [ ] **Run** `go test ./internal/consensus ./internal/genesis ./cmd/cli -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A round has a limit, and a place in line has a price`

### Task 9: The line, and what it already gives to each object

**Files:** Create `internal/consensus/line.go`, `internal/consensus/line_codec.go`, `internal/consensus/line_work.go`, their tests. Modify `internal/provable/families.go`, `internal/provable/record.go`.

**Interfaces produced:**

```go
type lineEntry struct { tx, input Hash; lastEpoch, epoch, deposit uint64; copies []uint16; awaits []Hash } // what the state holds; copies of each object it modifies, in their order
type waiting struct { lineEntry; atx *types.AttestedTransaction; round uint64; gas, part uint64; everywhere bool; modifies []Hash; voices []Hash }
func loadLine(db *storage.Storage) (*line, error)            // an entry whose body is missing or does not match its hash stops the start, by name
func (l *line) push(w *waiting)
func (l *line) remove(w *waiting)
func (l *line) each(fn func(*waiting) bool)                  // oldest first
func (l *line) versionAhead(object Hash) uint64              // how many waiting transactions modify it
func (l *line) blockedBy(w *waiting) bool                    // an earlier one modifies an object that w modifies, or reads at the version that one gives
func (l *line) refresh(voices func(object Hash, copies uint16) []Hash, byEveryone func(*waiting) bool, all bool, changed []Hash) // at the start of a round
func (l *line) workEverywhere() uint64
func (l *line) workOf(voices []Hash) uint64                  // the busiest of these validators, for calls
func (l *line) deposits() uint64
```

- `m:line/` + round in 16 hexadecimal digits: the entries that round put in line and that still wait, in their order, one after the other. The entry goes when it is empty. In the record.
- The body is `in/` + hash, the family of the content hash plan: class named. It goes when the transaction has run, unless an open call names the same hash.
- `awaits` lists the objects whose hash is not in the state yet. It shortens as they are settled.
- **Which half and which voices never come from what the node remembers.** An object may be deleted, or change hands, while a call on it waits: read again at a restart, its number of copies would be zero, and that node alone would count the call for everyone. The copies are therefore in the entry, and `refresh` computes the voices and the half at the start of each round, from the state.
- `refresh` takes every call when the committee or the list of those set aside changed, and otherwise only those that name an object drawn again or deleted since the last round. A full line would otherwise draw a hundred thousand orders per round. An object that is gone gives no voice, and costs its call nothing: it can only be refused.
- When too few validators are left, `byEveryone` moves the calls to the half of what runs everywhere, and back once there are enough.

- [ ] **Test** `TestLineSurvivesARestart`: 2,000 random pushes, removals and settlings, with an object deleted ahead of a call that names it, a validator set aside then back, an object whose holders change, and a boundary that leaves too few validators then enough: **after every round**, the line loaded from storage and refreshed equals the one in memory, field by field, and so do its work, its versions and its deposits.
- [ ] **Test** `TestVersionAhead`: a merge of 40 coins waits, then a payment on one of them: it names the version after the merge, and is blocked by it. Two readers are blocked by nothing. A reader at the version to come is blocked by the one that gives it.
- [ ] **Test** `TestWorkIsTheBusiestVoice`: two objects of 19 copies, 37 voices with nothing and one with 12,500 gas ahead: 12,500. A call that every node runs counts for everybody. A validator set aside counts from the next `refresh`.
- [ ] **Test:** the codec refuses any length but the exact one. `TestEveryKeyIsClassified` covers the family. Two nodes that received the same rounds have the same bytes.
- [ ] **Run** `go test ./internal/consensus ./internal/provable -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `One line for every node, in the state`

### Task 10: Integration, a joining node and the money supply know the line

**Files:** Modify `internal/state/supply.go`, `internal/provable/cuts.go`, `cmd/node/callinputs.go` (content hash plan, Task 3), `test/harness/invariants.go`, `internal/consensus/round_crash_fixture_test.go`.

- The deposits in line are a term of the supply, read from the entries. What the price destroys leaves the total supply.
- A joiner asks for the bodies of the line in the same request as the inputs of open calls, checks each against its hash, and applies no round before it has them all.
- The line is written by tests only until batch 4: the fixture puts entries in the crash history.

- [ ] **Test:** killed after every write of the crash history, a node has the same line, record and root as one that never stopped.
- [ ] **Test:** a joiner through a cut with 300 waiting transactions has the line of its source, byte for byte. A false body is refused and asked elsewhere.
- [ ] **Run** the unit suite, commit, then `TestScenarioJoining` and `TestScenarioCrash`, three passes each.
- [ ] **Commit:** `The line crosses restarts and joins`

This batch writes a stored format that the next one builds on. It is read with batch 4, whose review is given the commits of both.

---

## Batch 4: order, wait, run (`review`, complex: `model: opus`)

Marked `review`: these rules decide who pays and in which order everything runs. A wrong one still gives the same result on every node, so only a reader finds it.

### Task 11: Ordering a transaction

**Files:** Create `internal/consensus/order_tx.go`, its test. Modify `internal/consensus/commit.go` (`executeTx`, `deductFees`), `internal/events/tx.go`, `internal/events/catalog.go`, `test/TESTING.md`.

**Interfaces produced:**

```go
type orderVerdict uint8                                      // orderSkipped, orderLater, orderRefused, orderAccepted
func (d *DAG) orderTx(atx *types.AttestedTransaction, r *rations, commitRound uint64) (*waiting, orderVerdict, string)
func TxNotOrdered(tx, vertex [32]byte, round uint64, reason string) // no_room, price, coin, version_ahead
```

- `executeTx` is cut in three: `orderTx`, the wait, `runTx` (Task 12). `orderTx` follows the table "When it pays" of §4, line by line, in that order. Nothing is written before its fifth line.
- **The bounds of the gas declared belong to the first line, "form"**: under its part of everyone, or over `max_gas`, a transaction is skipped, free and not remembered. Today `deductFees` alone checks the upper one. A call larger than its half would otherwise never run, and would hold its objects for ever.
- The coin must hold the fee **at the price of the moment** and the deposit. It is no longer emptied when it cannot: not ordered, free.
- A version that has passed is refused and pays. Its part of everyone comes out of the ration of its own half, so a refusal that finds no room is not ordered.
- A reader that names the version to come is accepted, and waits behind the one that gives it.
- `carryView` reads the line from this task on: a version the line will give is a version to come that is held, for the checks of Tasks 2 and 3.
- The normal price goes to the rewards of the epoch of this round. The rest is destroyed: `supply.burned`, reason `congestion`.

- [ ] **Test** `TestOrderTable`: one case per line of the table, with what is paid, what is remembered, what uses a ration, and whether the same bytes pass later. Gas budgets at each bound and one beyond it, in a vertex of a hostile producer.
- [ ] **Test** `TestPriceOfAPlace`: the price follows what is ahead in the same half and for the same voices; fifty transactions that wait for the same content pay the rise themselves; one above its maximum has paid nothing and passes when the price comes down; the deposit does not depend on the price.
- [ ] **Test** `TestLine_HigherPriceIsTheSameTransaction`: a creation signed twice with two prices, both in the vertices of one round, in the two orders: one object, one fee, one deposit.
- [ ] **Test** `TestEmptyCoinsUseNothing`: a vertex full of empty coins before an honest payment: the payment runs in the round.
- [ ] **Run** `go test ./internal/consensus ./internal/events -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A transaction pays when it is ordered, and only then`. Body calls out: a coin that cannot pay is no longer emptied (breaking), new event `tx.not_ordered`.

### Task 12: Its turn

**Files:** Create `internal/consensus/run_tx.go`, its test. Modify `internal/consensus/commit.go`, `internal/consensus/ops.go`, `internal/consensus/tx_status.go`, `internal/events/tx.go`.

**Interfaces produced:**

```go
func (d *DAG) ready(w *waiting) bool                          // nothing awaited, nothing ahead on its objects
func (d *DAG) judgeAtTurn(w *waiting) (refusal string)        // everything the state may have changed
func (d *DAG) runTx(w *waiting, refusal string, round, time uint64) // runs or refuses, writes the status, frees the deposit or gives it to the object
func TxQueued(tx, vertex [32]byte, round uint64)
```

- At its turn everything is judged again except the last epoch and the price: versions read included, settled content against the signed hash, control of each object through its parents, the two rules on a declared deletion (`delete_has_children`, `delete_not_global`), the pod.
- **Judged first, then room is taken:** the part of everyone for a refusal, all its gas otherwise.
- `tx.committed` comes at the turn, with the round of the turn. For a transaction that waited, its vertex is empty on every node: the entry does not hold it, so a node that restarted could not name it. `tx.queued` does. A transaction that runs in the round that ordered it emits no `tx.queued`.
- The deposit of one that did not succeed goes to the rewards of the epoch of its turn. A refund goes to the coin that paid if it still belongs to who paid, and goes to the rewards of that epoch otherwise.
- One that signed a content other than the settled one is refused in the round that settles it, by `settleCall`.

- [ ] **Test** `TestLine_ParentGivenAwayWhileWaiting` and `TestLine_ReadersKeepAnOrder`, as §9 describes them.
- [ ] **Test** `TestTurnJudgesTheStateOfTheTurn`: while one waits, its coin is given away, an object it reads changes, a child is attached to what it deletes, a content settles otherwise: refused each time, fee kept, deposit in the rewards, and the object still usable after.
- [ ] **Test** `TestLastEpochIsJudgedOnce`: ordered in the last round of its last epoch, it runs in the next one, and its status lasts as long as that of the others.
- [ ] **Test** `TestSecondChangeWaitsForTheFirst`, the "In line" tests of section 11 of the content hash design: it applies when the first ends as its sender expected, and is refused in the round that settles the first otherwise. One that waits for two objects. It takes the place of the test of the reason `content_unsettled`, which goes.
- [ ] **Test** `TestSameObjectKeepsItsOrder`: two modifications, a small one after a large one that finds no room: the small one waits. A transaction on two objects waits behind one of each.
- [ ] **Run** `go test ./internal/consensus -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A transaction that waited is judged at its turn`. Body calls out: `tx.committed` carries the round of the turn, and no vertex for a transaction that waited (breaking), new event `tx.queued`.

### Task 13: What a decided round does

**Files:** Create `internal/consensus/decided_round.go`, its test. Modify `internal/consensus/commit.go` (`applyBatch`, `commitNextRound`: agree with the owner of the commit loop on the place of the call), `internal/consensus/patience.go`, `internal/consensus/run_by_everyone.go`, `internal/consensus/production_gate.go`.

**Interfaces produced:**

```go
func (d *DAG) applyDecidedRound(round uint64, batch []Hash)  // nil batch for a skipped round
```

- The five steps of §4, in their order. A skipped round does all but the fourth, with the time of the last committed round. The round that ends an epoch does all of them, then the epoch changes.
- `takeRoom` and `takeRoomForAll` now answer from the rations of the round, in the objects' half. Catching up reads the open calls, oldest first: voices still to call, and calls to run by every node. It keeps nothing of its own.
- Replacements and runs by every node keep their first try where the content hash plan puts it, at the end of a committed round. One that finds no room is what catching up takes, in the rounds that follow, skipped ones included.
- Catching up goes first in even rounds, the line in odd ones.
- The gate's "busy" gains the line: a node is busy while it is not empty.

- [ ] **Test** `TestFiveStepsInOrder`: one round with a replacement due, a full line, a statement that settles a content awaited in line, and new transactions: the exact list of what ran, in order, for an even and an odd round.
- [ ] **Test** `TestNothingWaitsForEver`: two calls of 2,500 without a common voice come back at each round, and a third one shares a voice with each: it runs within 3 rounds of being the oldest. The same with a call whose voice went silent.
- [ ] **Test** `TestEachKindKeepsItsHalf`: a flood of payments at four times the limit, and a call per round: no call waits. A flood of calls: payments keep 2,500, and take what the calls leave.
- [ ] **Test** `TestTooFewValidatorsLeft`: a boundary leaves fewer validators than a call has voices: the calls in line move to the other half, new payments are not ordered until they have run, 8 seconds of rounds at most, then calls by voices come back with the validators.
- [ ] **Test** `TestSkippedRoundsWork`: half of the rounds skipped: the line empties at the same number of decided rounds.
- [ ] **Run** `go test ./internal/consensus -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `Every decided round gives each validator the same ration`

### Task 14: Integration, the same line everywhere

**Files:** Create `internal/consensus/line_network_test.go`. Modify `test/harness/invariants.go`, `test/TESTING.md`.

- [ ] **Test** `TestLineIsTheSameEverywhere`: 10 nodes in one process, 20 seeds, bursts at four times the limit, payments and calls on 1 to 40 objects, a restart in the middle, a joiner, an epoch boundary, then the same with a third of the validators stopped and one that contradicts every call: same runs in the same rounds, same prices, same root after every round, line empty at the end. **The test adds up, per validator and per round, the gas of what each node really ran**, runs by every node included: never above 5,000, nor 2,500 for objects.
- [ ] **Harness:** the check of the same verdicts pairs those of a transaction that waited by the transaction alone. Test of the harness: two nodes that disagree on one of them are reported.
- [ ] **Test** `TestLine_SupplyExactEveryRound`, on that history, at each round: coins, deposits, deposits in line and rewards are the supply of the start less what was destroyed.
- [ ] **Test** `TestBelowTheLimitNothingChanges`: the same history at half the limit, on this code and with a `round_gas` a thousand times larger: same verdicts, rounds and balances.
- [ ] **Test** `TestLineBounds`: the heaviest transactions at the least gas they may declare: 40 MB of bodies at most. Payments just above 1,250 gas: a full line still empties in 50 rounds. Restarted with a full line and no traffic, the network empties it and rests.
- [ ] **Run** the unit suite, commit, then `TestScenarioFees`, `TestScenarioObjects`, `TestScenarioStress` and `TestScenarioSettlement`, three passes each.
- [ ] **Commit:** `Ten nodes, one line`

---

## Batch 5: carriers and clients read the line (complex: `model: opus`)

### Task 15: Carriers wait for room and for their price

**Files:** Modify `internal/consensus/carry_pool.go`, `internal/consensus/carry_check.go`, their tests. Create `internal/consensus/carry_line.go`.

**Interfaces produced:**

```go
type lineView struct { ... }                                 // published after each round: work ahead of each half and of each validator, versions given by the line
func (v lineView) price(voices []Hash) uint64
func (v lineView) admits(gas, part uint64, voices []Hash) bool
```

- A transaction the line would not take, or whose maximum is under the price, is blocked: it is not due, whatever its turn, and keeps nobody awake. When it becomes possible again, its turns start again from that round.
- Blocked payments and blocked calls are filed apart, or a flood of payments would hide the calls. After each round the pool looks at the payments from the highest maximum down, and stops at the first one under the price, or once it has what fills a vertex. The price of a call depends on its voices: the pool looks at 4,096 calls per round at most, and starts where it stopped the round before.
- `cost` is taken at `max_price`. Of two copies that differ by it, the pool keeps the higher one and counts it alone.
- A full pool drops the lowest `max_price` first. A new one that is the lowest is refused `busy`.
- The versions the line gives are already in the state the pool reads since batch 4: a transaction whose previous one waits in line is no orphan.

- [ ] **Test** `TestNoRushWhenThePriceFalls`: a transaction given to 30 nodes waits for its price for 60 rounds: it is then in 3 vertices, not 30.
- [ ] **Test** `TestBlockedPaymentsDoNotHideACall`: 100,000 payments blocked at the highest maximum, and one call at the normal price that becomes possible: it is due within the rounds that a full turn of the blocked calls takes.
- [ ] **Test** `TestHigherPriceReplaces`: signed again at a higher price: one is kept, the coin covers one. The lower one, received after, changes nothing.
- [ ] **Test** `TestPoolDropsTheLowestPrice`: full at 64 MB: a higher price enters, the lowest leaves, an equal one is refused `busy`. The largest whole number as `max_price`: refused `unfunded`, no overflow.
- [ ] **Test** `TestFullLineKeepsVerticesLight`: 5,000 payments wait outside a full line: the vertices of honest nodes carry none until there is room, and the network does not stay awake for those above their price.
- [ ] **Run** `go test ./internal/consensus -run 'Pool|Rush|Price|Line' -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `Carriers include what the line will take`

### Task 16: What a client sees

**Files:** Modify `internal/network/messages.go`, `cmd/node/clienthandlers.go`, `cmd/node/txstatus.go`, `pkg/client/client.go`, `pkg/client/transactions.go`, the fuzz targets.

**Interfaces produced:**

```go
type GetPriceRequest struct { Objects [][32]byte }           // none: a payment
type GetPriceResponse struct { Price, RoundsAhead uint64 }
func (c *Client) Price(objects ...[32]byte) (Price, error)
func (c *Client) RaisePrice(signed []byte, maxPrice uint64, signers ...Signer) ([]byte, error) // same transaction, same hash; every one who signed signs again
```

- **What an app needs to say it plainly**, in one answer about a transaction:
  - `in line`: the rounds of work ahead, hence the round it should run in. Paid, nothing left to do: a higher price no longer moves it.
  - `pending`, reason `price`: the price of the moment, which lets it in if its sender accepts it, and the rounds of work that must run before the price comes down to what they signed, if nobody else sends.
  - `pending`, reason `full`: the rounds of work that must run before there is a place. The price does not help.
- Both waits are estimates: others may send meanwhile. The reasons come from a node that carries the transaction, another one says `pending` alone.
- The answer about an object gains `busyRounds`, zero when no waiting transaction modifies it.
- The caller gives the maximum price, and 1,000 stands for it otherwise, the normal price: nobody pays more than they asked for. `Price` tells what to ask for on a busy network. The coin must hold the fee at that maximum, so a library that chose a high one would have small coins refused.

- [ ] **Test:** each status and its figures, read on a carrier, on another validator and on an observer. Signed again at the price the answer gave, a transaction enters the line at the next turn. With nobody else sending, each estimate is right to the round. An object with a waiting modification says how many rounds, then gives its new content. `RaisePrice` keeps the hash, refuses a lower price, and refuses a sponsored transaction without the signature of the sponsor.
- [ ] **Test:** more than 40 objects in a price request, an unknown one, one held by all beside a replicated one. A fuzz target for each decoder.
- [ ] **Run** `go test ./cmd/node ./internal/network ./pkg/client -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `A client knows the price and its place in line`

### Task 17: Integration, a cluster under load, and the documents

**Files:** Create `test/scenarios/scenario_line_test.go`. Modify `test/TESTING.md`, `docs/WHITEPAPER.md`, `docs/ROADMAP.md` if it names this work by then, `site/` where it quotes a changed claim.

- [ ] **Scenario** `TestScenarioLine`, with a small `round_gas` so that ten nodes fill it: a burst at four times the limit, payments and calls, one node killed and one that joins during it. Every node ends in the same state, each transaction has one verdict, each object and each coin is used once more after. A key that is out of money, one above its price, and one raised.
- [ ] **Scenario** in the same file: a third of the validators stopped under full load, one liar: calls end, nobody is set aside for having been busy.
- [ ] **Whitepaper:** every passage listed in §6. Figures taken again on the final code: wait and price at two and four times the limit, bytes per transaction.
- [ ] **Run** the unit suite, commit, then the whole list of scenarios of this plan once, and `TestScenarioLine` three times.
- [ ] **Commit:** `Scenario: a full network, and what everyone sees of it`
