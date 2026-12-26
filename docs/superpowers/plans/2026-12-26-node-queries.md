# Node queries and live feed Implementation Plan

> **For agentic workers:** this plan is executed one batch at a time by `pipeline-implement`, in order. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Any node answers what a public explorer asks about the recent life of the network, and announces what happens as it happens.

**Architecture:** The commit loop sends one message per decided round, after the round is written. One goroutine files it in a bounded window in memory (`internal/recent`), which also receives stored vertices and submissions. Requests, the terminal dashboard and the feed all read that window, and none of them takes a lock of the commit path.

**Tech Stack:** Go, QUIC (`quic-go`), Pebble, the fixed-field messages of `internal/network`.

**Spec:** `docs/superpowers/specs/2026-12-26-node-queries-design.md`, approved at `2b47317`.

## Global Constraints

- A commit takes at most 5% longer with 64 readers, one of them stuck, than with none.
- Window: 10,000 rounds and 64 MB, the byte limit first. Submissions: 50,000. Announcement buffer: 8 MB.
- Curve: 30 points of 30 seconds. Rates over the last 10 seconds of network time. Median time to final over the last 100 rounds.
- Maximums per answer: `ListNodes` 256, `ListRounds` 64, `ListTransactions` 100, `GetOutcomes` 100. Snapshot: 40 rounds, 20 transactions. Announcement: every 100 ms, 20 transactions described.
- Feed: 8 per IP, 64 per node by default, 1 MB not acknowledged, 5 minutes without an acknowledgement, 10 seconds for a blocked write.
- Holders: an outcome is retained once `n - QuorumSize(n) + 1` agree, never fewer than 2 when `n >= 2`. Others are asked after 2 seconds. At most 2 messages per second and per holder, 100 hashes each. An unknown outcome is asked again after 10 seconds.
- The window is a leaf: under its lock it calls nothing outside its package.
- No event and no attribute is renamed or removed. `tx.committed` gains `scope`.
- Every commit builds: `go build ./...` passes at the end of each task.
- No answer says "succeeded" for a transaction this node neither executed nor obtained from enough holders.
- Every number read from a message is bounded before it is used to reserve memory or to index.
- Tests run through the wrapper the dispatch names, in the foreground, with a `-timeout`. Scenarios are run by the orchestrator, never by a batch.
- Commits follow the repository convention, without a footer. No `amend`, no `rebase`, no `checkout`.

## Review Focus

1. **A node that has just restarted.** Its window starts at the first round it decides, and the rates, medians and arrival times it does not have are absent. Never zero, never a guess. (Tasks 1 and 2)
2. **A network that resumes after a long stop.** Rates and curve show a gap, not a burst and not a division by a tiny interval. (Task 2)
3. **A forged copy that carries the hash of someone's pending or applied transaction.** It never changes what the page says of the genuine one. (Tasks 3 and 6)
4. **A holder asked before it has decided the round.** Its "unknown" means not yet: it is asked again, and the page still shows the outcome. (Tasks 15 and 16)
5. **A call that names its objects only by domain name.** No node executes it: its outcome is not known, never a success. (Tasks 6 and 16)

## Batches and what they wait for

| Batch | Content | Waits for | Model |
|---|---|---|---|
| 1 `review` | `internal/recent` | nothing | opus, for task 4 |
| 2 `review` | Commit path and wiring | #16, #40 | opus |
| 3 | Requests, Go client, `bpctl` | batch 2 | opus, for task 12 |
| 4 | Outcomes asked to holders | batch 3 | opus |
| 5 | Feed | batch 4, #55 and the response budget that follows it | opus |
| 6 | Scenarios and documents | batch 5 | sonnet |

Before batches 2 and 5 the orchestrator merges `origin/main` into the branch, and rereads the line references below.

---

## Batch 1: the window (`review`)

Later batches write against its types and rely on its invariants, and a wrong one still compiles.

### Task 1: Rounds and transactions, with their bounds

**Files:**
- Create: `internal/consensus/decided.go` (types only), `internal/recent/window.go`, `internal/recent/rounds.go`, `internal/recent/transactions.go`
- Test: `internal/recent/window_test.go`

**Interfaces, `internal/consensus/decided.go`:**

```go
type Outcome uint8 // OutcomeUnknown = 0, OutcomeRefused, OutcomeSucceeded, OutcomeFailed
type Scope uint8   // ScopeAll = 0, ScopeHolders; String() gives "all" and "holders"

type StoredVertex struct {
	Hash, Producer Hash
	Round          uint64
	Txs            uint32 // transactions carried, copies included
	Weight, Total  uint64 // producer's capped voting weight among the holders of the round's epoch, and their sum
	At             int64  // Unix ms at which this node stored it, 0 when unknown
}

type DecidedTx struct {
	Hash, Vertex   Hash
	VertexRound    uint64
	Index          uint32 // position in its vertex
	Sender, Payer  Hash
	System         bool   // calls the system pod: without it, a function called "split" is not a payment
	Function       string
	Operations     []byte // kinds of its declared operations
	Object         Hash   // first object it modifies
	Fee            uint64 // what left the payer's coin, the deposit of created objects included
	Args           []byte // at most 64 bytes: the start of a call's arguments, or the detail of its first declared operation
	Created        uint16 // objects really created, 0 unless it succeeded
	Scope          Scope
	Outcome        Outcome
	Reason         FailReason
	AskObject      Hash   // ScopeHolders only: the modified object with the most holders
	AskReplication uint16 // 0 when there is no such object
}

type RefusedCopy struct { Hash Hash; Reason FailReason }

type PublishedState struct {
	Round, OldestRound, Epoch, Objects, Supply uint64
	Clock                                      int64 // Unix ms
	Registered, Committee                      uint32
	StrictStart                                uint64
	StrictLatched                              bool
}

type DecidedRound struct {
	Round            uint64
	Committed        bool // false when its anchor was skipped
	Anchor, Producer Hash
	Clock            int64 // clock signed by the anchor, Unix ms, 0 when skipped
	At               int64 // Unix ms at which this node decided it
	Epoch            uint64
	Holders          *ValidatorSet // frozen for Epoch
	Vertices         []StoredVertex
	Txs              []DecidedTx
	Refused          []RefusedCopy
	Repeated         []Hash // copies of transactions decided before
	State            PublishedState
}
```

**Interfaces, `internal/recent`:**

```go
type Config struct {
	Rounds, Bytes, Submissions, Buffer int
	Encode                             func(*Announcement) []byte
}
func Defaults() Config // the values of Global Constraints, without Encode
func New(cfg Config) *Window

func (w *Window) Stored(v consensus.StoredVertex)
func (w *Window) Decide(r *consensus.DecidedRound)

type Position struct { Round uint64; Index uint32 } // round that decided, rank in it
var Latest = Position{Round: math.MaxUint64}

type Round struct {
	Number, FinalWith  uint64     // FinalWith is 0 while the round is not final
	State              RoundState // RoundOpen, RoundCommitted, RoundSkipped
	Clock, FinalAt     int64
	FinalAfter         int64      // ms from its first arrival to its finality, measured once by this node's clock; 0 when not measured
	Signed, Total      uint64     // weight of its distinct producers, and of all holders
	Executed, Refused  uint32     // decided transactions whose vertex is in this round; may still grow once it is final
	Vertices           []Vertex
}
type Vertex struct { // 56 bytes: what 10,000 idle rounds of 100 validators can hold in 64 MB
	Hash     consensus.Hash
	Producer *consensus.Hash // one copy of the key for the whole window
	At       int64           // when this node stored it, Unix ms of its own clock, 0 when unknown
	Txs      uint32
	// and what tells whether its weight is counted, unexported
}
type Presence struct {
	First  uint64 // the later of the window's start and the first round it signed there; 0 when it signed none
	Last   uint64 // the last decided round it signed
	Signed uint32 // decided rounds it signed
}
type Tx struct {
	consensus.DecidedTx
	Position Position
	Learned  []consensus.Hash // holders that gave the outcome
	Doubt    Doubt            // why the outcome is not known: DoubtNone, DoubtAsking, DoubtTooFew, DoubtDisagree, DoubtForgotten
}

func (w *Window) Start() uint64
func (w *Window) Rounds(before uint64, limit int) []Round
func (w *Window) Round(number uint64) (Round, bool)
func (w *Window) Transactions(before Position, limit int) []*Tx
func (w *Window) RoundTransactions(number uint64, before Position, limit int) []*Tx
func (w *Window) Transaction(hash consensus.Hash) (*Tx, bool)
func (w *Window) HoldersAt(epoch uint64) *consensus.ValidatorSet
func (w *Window) Presence(producer consensus.Hash) Presence
```

**Decisions:**

- Rounds live in a ring of `cfg.Rounds` slots indexed by `round % len`. A transaction is filed under the round that decided it. A round also keeps the positions, not pointers, of the transactions whose vertex it holds. A vertex's round never exceeds the round that decides it, so dropping from the oldest never leaves a dangling position.
- `*Tx` never changes once filed: a change files a new record in its place. `Round.Vertices` is append-only, and correcting an entry replaces the slice. So a page is copied under the lock as references and read outside it.
- The window starts at the first round it is told was decided. Vertices of earlier rounds are dropped then and ignored afterwards: how those rounds became final is not known. Their transactions are kept when a later round decides them.
- A vertex more than 1,000 rounds above the last decided one is ignored, so that it can neither empty the window nor take the place of recent rounds. Before the first `Decide` there is no such round, and every vertex is ignored. A round loses the arrival times of what was ignored, and shows them as absent.
- `Decide` prepares its records before taking the lock, and only links them under it: a stored vertex waits for the shortest time.
- `Executed` counts the decided transactions that were not refused, whatever their pod did. It is the only count that is the same on every node, and it claims no success. The spec says "applied": this goes in `Spec adjustments`.
- `Stored` and `Decide` may name the same vertex in either order. The second one completes the first: `At`, `Weight` and `Total` are filled where they were 0, and kept where they were known.
- Two vertices of one producer in a round count its weight once in `Signed` and once in `Presence`.
- Cost of a transaction: its fixed size plus the length of its strings and slices, plus 80 bytes for its two index entries. Drop the oldest round while over either bound or while it is below `State.OldestRound`.
- One holder set is kept per epoch the window covers, by reference: the last one told. The set of the first epoch grows with each registration until the strict regime starts, so a later one replaces an earlier one, bytes included.
- For the same reason what is told last wins for `Total`, and `Signed` never exceeds it.
- `Presence` counts decided rounds only. A vertex of a round not decided yet counts when that round is.
- The slice of a round is made for as many vertices as the round before it had, so that growth leaves no spare room.

- [ ] **Step 1: Write the failing tests**

```go
func TestWindow_DropsTheOldestRoundPastTheRoundLimit(t *testing.T)   // Rounds: 4, decide 1..6: Start() == 3
func TestWindow_DropsTheOldestRoundPastTheByteLimit(t *testing.T)    // Bytes for about 10 txs: Start() advances, newest kept
func TestWindow_ByteLimitWinsWhenBothAreReached(t *testing.T)
func TestWindow_ADroppedRoundTakesItsTransactions(t *testing.T)      // Transaction(hash) false, RoundTransactions empty
func TestWindow_DroppingCostsWhatIsDropped(t *testing.T)             // entries visited by a drop, counted by the window: the same with 100 and 9,000 rounds held
func TestWindow_StartsAtTheOldestVertex(t *testing.T)                // State.OldestRound 50: Start() == 50
func TestWindow_StartsAtTheFirstDecidedRound(t *testing.T)           // first message 100 names vertices of 98 and 99: Start() == 100, their transactions listed with VertexRound 99
func TestWindow_AVertexFarAheadIsIgnored(t *testing.T)               // 1,001 above the last decided one, and any vertex before the first Decide
func TestWindow_ALateVertexJoinsAFinalRound(t *testing.T)            // Signed grows; decided by a later round, its transactions raise Executed; FinalWith and FinalAt stay
func TestWindow_TwoVerticesOfOneProducerCountOnce(t *testing.T)      // Signed == weight, len(Vertices) == 2
func TestWindow_StoredAndDecidedInEitherOrder(t *testing.T)          // same Round both ways, At kept, a weight of 0 completed
func TestWindow_ListsLatestFirstAndResumes(t *testing.T)             // pages of 3 joined == all, no gap, nothing twice
func TestWindow_EmptyAnswersNothing(t *testing.T)
```

- [ ] **Step 2:** Run `go test ./internal/recent/ -run TestWindow -count=1 -timeout 2m`. Expected: FAIL, undefined `New`.
- [ ] **Step 3:** Implement the types and the four groups of functions.
- [ ] **Step 4:** Run the same command. Expected: PASS.
- [ ] **Step 5:** Commit "Window of the recent rounds and transactions".

### Task 2: Finality, rates and curve

**Files:**
- Create: `internal/recent/finality.go`, `internal/recent/curve.go`, `internal/recent/status.go`
- Test: `internal/recent/finality_test.go`, `internal/recent/status_test.go`

**Interfaces:**

```go
type Status struct {
	consensus.PublishedState
	Start                              uint64
	RoundsMilli, ExecutedMilli         uint32 // per second, times 1,000
	Rated, CatchingUp                  bool   // Rated is false while there is nothing to compute a rate from
	Final                              int32  // median ms over the last 100 final rounds, -1 when absent
	Curve                              []CurvePoint
}
type CurvePoint struct { At int64; Rounds, Executed, Refused uint32; Final int32 }

func (w *Window) Status() Status
```

**Decisions:**

- A committed anchor at round R makes final, with R, every open round below R. Its own round stays open.
- Time to final of a round: `FinalAt` minus the earliest `At` of its vertices, set once in `FinalAfter` when it becomes final, at least 1. It is not measured when a vertex of the round has no known arrival then, as after a restart: the first arrival known would be a guess. The median, the curve and the announcements read that field and nothing else.
- Network time is the median of the last five anchor clocks, and never goes back. Nothing checks the clock a producer signs, so one more than a minute ahead of this node's own does not count: without that rule, three wrong ones out of five would freeze the rates until a restart. A clock in the past is harmless, it only holds the median still for a while.
- `CatchingUp` when the highest stored round is more than 50 above the last decided one. `Final` is then -1.
- The status is computed once per `Decide` and read by copy. The package reads the clock of the machine through an unexported `now func() time.Time` field.
- The curve is a ring of 30 points indexed by network time. A gap empties the points it jumps over. Each point keeps at most 1,024 samples for its median.

- [ ] **Step 1: Write the failing tests**

```go
func TestFinality_AnAnchorDoesNotMakeItsOwnRoundFinal(t *testing.T)     // commit 5: 4 final with 5, 5 open
func TestFinality_ASkippedRoundBecomesFinalWithTheNextAnchor(t *testing.T) // skip 5, commit 6: 5 final with 6
func TestFinality_SeveralSkippedInARow(t *testing.T)                    // skip 5, 6, 7, commit 8: 4 to 7 final with 8
func TestStatus_NothingYetIsAbsentNotZero(t *testing.T)                 // Rated false, Final -1
func TestStatus_ALongStopIsAGapNotABurst(t *testing.T)                  // one hour between two anchors: ExecutedMilli counts only what follows; 30 points emptied
func TestStatus_WrongClocksChangeNothing(t *testing.T)                  // one, then three anchors out of five dated in the year 3000, then 100 normal rounds: same rates as without them
func TestStatus_CatchingUpHasNoMedian(t *testing.T)
func TestCurve_FifteenMinutesAtAnyPace(t *testing.T)                    // 2 and 20 rounds per second: 30 points both times
```

- [ ] **Step 2:** Run `go test ./internal/recent/ -count=1 -timeout 2m`. Expected: FAIL on the new tests.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Same command. Expected: PASS.
- [ ] **Step 5:** Commit "Finality, rates and curve of the window".

### Task 3: Submissions, refused copies and learned outcomes

**Files:**
- Create: `internal/recent/submissions.go`, `internal/recent/outcomes.go`
- Test: `internal/recent/submissions_test.go`, `internal/recent/outcomes_test.go`

**Interfaces:**

```go
func (w *Window) Submit(hash consensus.Hash)
func (w *Window) Pending(hash consensus.Hash) (refused consensus.FailReason, ok bool)
func (w *Window) Asking(hash consensus.Hash) bool // marks an unknown outcome as being asked; false when there is nothing to ask or it was asked less than 10 s ago
func (w *Window) Learn(hash consensus.Hash, outcome consensus.Outcome, doubt Doubt, holders []consensus.Hash)
```

**Decisions:**

- Submissions are a map plus a `container/list` in order of arrival. Past `cfg.Submissions` the oldest leaves. A decision removes its hash.
- A refused copy only adds its reason to a pending hash. It creates no entry, and it never touches a decided transaction.
- `Submit` of a decided hash does nothing.
- A hash of `Repeated` leaves the submissions: the transaction was decided before the window, or before a restart. The page then looks past the window (task 12) instead of saying "pending".
- `Learn` only applies to an unknown outcome with `ScopeHolders`. It never replaces a known one.
- A transaction with `ScopeHolders`, an unknown outcome and `AskReplication == 0` is filed with `DoubtTooFew`, and `Asking` returns false.

- [ ] **Step 1: Write the failing tests**

```go
func TestSubmissions_ARefusedCopyLeavesItPendingWithTheReason(t *testing.T)
func TestSubmissions_ARefusedCopyOfAnUnknownHashLeavesNoTrace(t *testing.T)
func TestSubmissions_ARefusedCopyNeverTouchesADecidedOne(t *testing.T)     // FailExpired and FailAuth after a success
func TestSubmissions_ARepeatedOneIsNoLongerPending(t *testing.T)
func TestSubmissions_TheOldestLeavesPastTheLimit(t *testing.T)             // and the window's Start() does not move
func TestOutcomes_LearnedOnceAndNeverReplaced(t *testing.T)
func TestOutcomes_AskedAgainAfterTenSecondsOnly(t *testing.T)
func TestOutcomes_NobodyToAskIsNotKnown(t *testing.T)
func TestOutcomes_AReaderHoldingTheOldRecordSeesNoChange(t *testing.T)     // run with -race
```

- [ ] **Step 2:** Run `go test ./internal/recent/ -race -count=1 -timeout 3m`. Expected: FAIL on the new tests.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Same command. Expected: PASS.
- [ ] **Step 5:** Commit "Submissions and learned outcomes in the window".

### Task 4: Announcements and their buffer (complex)

**Files:**
- Create: `internal/recent/announce.go`, `internal/recent/buffer.go`
- Test: `internal/recent/announce_test.go`, `internal/recent/buffer_test.go`

**Interfaces:**

```go
type Announcement struct {
	Number     uint64
	Vertices   []RoundVertices // {Round, Signed, Total uint64; Entries []VertexEntry{Producer uint16; Txs uint32; At int64}}
	Rounds     []Round         // every round whose state, finality or counts changed, as it is now; Vertices left nil
	Txs        []*Tx           // at most 20
	TxsLeftOut uint32
	Outcomes   []*Tx           // learned since they were announced
	Producers  []NumberedKey   // {Number uint16; Key consensus.Hash}, first seen in this announcement
}
type Snapshot struct {
	Series, Number uint64
	Status         Status
	Rounds         []Round // 40
	Txs            []*Tx   // 20
	Producers      []NumberedKey // every number given in this series
}

func (w *Window) Flush()                 // closes the announcement in progress, if anything happened
func (w *Window) Snapshot() Snapshot
func (w *Window) Series() uint64
func (w *Window) After(number uint64) (messages [][]byte, last uint64, ok bool) // ok is false when number left the buffer, or was never given
func (w *Window) Changed() <-chan struct{}                                      // closed at the next announcement
```

**Decisions:**

- `Flush` takes the announcement in progress under the window lock, encodes it outside, then appends it under the buffer's own lock. `Flush` and `Snapshot` both hold `flushMu` from the taking to the appending, which keeps numbers in order.
- A round is announced each time it changes, a final one included when a late vertex raises its counts. A reader replaces what it knew of it.
- `Snapshot` takes the announcement in progress and copies its own content in one hold of the window lock, and carries the number of that announcement. What follows is in the next one: no gap, nothing twice.
- An announcement in progress holds at most 4,096 vertices, 256 rounds and 1,024 outcomes. Past that it is worth nothing: whoever closes it, `Flush` or `Snapshot`, empties the buffer and takes a number instead of appending it, so every reader gets a snapshot. This is the case of a node that catches up.
- Until something calls `Flush`, the announcement in progress stops growing at these bounds. `Encode` may be nil as long as nothing calls it.
- Numbers start at 1 and keep rising in a new series, so that an old number is never taken for a new one. A series is never 0. `After` accepts every number from the one just before the oldest message kept to the latest given. A snapshot taken before anything happened carries 0, and `After(0)` then waits like any other.
- When 65,535 producers have a number, the window draws a new series and starts again.
- The buffer drops its oldest messages past `cfg.Buffer` bytes, and never its latest.
- A reader applies `Producers`, then `Vertices`, then `Rounds`, then the rest: the fields are declared in that order. It takes `Changed()` before it calls `After()`.
- `Encode` runs without the window lock but under `flushMu`: it may call `Asking`, never `Flush` nor `Snapshot`.

- [ ] **Step 1: Write the failing tests**

```go
func TestAnnounce_NothingHappenedAnnouncesNothing(t *testing.T)
func TestAnnounce_DescribesTwentyTransactionsAndCountsTheRest(t *testing.T)
func TestAnnounce_AnOutcomeLearnedLaterIsAnnounced(t *testing.T)
func TestAnnounce_AProducerIsNamedOnce(t *testing.T)
func TestAnnounce_SnapshotThenAnnouncementsHaveNoGapAndNothingTwice(t *testing.T) // writers running, -race: replay from 100 snapshots, compare with the window
func TestAnnounce_TooMuchAtOnceSendsEveryoneToASnapshot(t *testing.T)   // closed by Flush, and closed by Snapshot
func TestAnnounce_AFinalRoundWhoseCountGrowsIsAnnouncedAgain(t *testing.T)
func TestAnnounce_ASnapshotOfAnEmptyWindowIsFollowed(t *testing.T)      // number 0, then the first announcement, without a second snapshot
func TestAnnounce_ANewSeriesWhenNumbersRunOut(t *testing.T)
func TestBuffer_FromItsFirstItsLastAndJustBefore(t *testing.T)
func TestBuffer_ANumberNeverGivenIsRefused(t *testing.T)
func TestBuffer_StaysWithinItsBytes(t *testing.T)
```

- [ ] **Step 2:** Run `go test ./internal/recent/ -race -count=1 -timeout 3m`. Expected: FAIL on the new tests.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Same command. Expected: PASS.
- [ ] **Step 5:** Commit "Numbered announcements shared by all readers".

### Task 5: Integration, the window against a plain model

**Files:**
- Test: `internal/recent/model_test.go`, `internal/recent/memory_test.go`

- [ ] **Step 1:** `TestWindow_MatchesAPlainModel`: 200 random networks of 3 to 30 producers, with skipped rounds, late vertices, double vertices, forged and expired copies, and learned outcomes. The model keeps everything in plain slices and recomputes each answer from scratch. After each round, every answer of the window equals the model's, cut to the window's start.
- [ ] **Step 2:** `TestWindow_ReadersBesideAWriter` under `-race`: 16 goroutines read everything while rounds are decided.
- [ ] **Step 3:** `TestWindow_CountsItsMemoryRight`: fill to 64 MB with 330-byte transactions, compare the byte count to `runtime.MemStats.HeapAlloc` after a GC. Within 25%.
- [ ] **Step 4:** Reintroduce three defects by hand, one at a time, check that a test fails each time, and undo them: finality includes the anchor's own round; a refused copy overwrites a decided one; `Snapshot` takes its number after its copy. Name the failing tests in the report.
- [ ] **Step 5:** Run `go vet ./internal/recent/ ./internal/consensus/` and `go test ./internal/recent/ -race -count=1 -timeout 5m`. Expected: PASS.
- [ ] **Step 6:** Commit "Window checked against a plain model".

**As built.** `finality.go` came with task 1. The package also has `holders.go`, `producers.go` and `feed.go`. A gap in the decided rounds makes the window start again at the later one, and a round decided twice is ignored. A vertex above the last decided round never pushes that round out: `Start()` can then be one more than the last decided round, so nobody subtracts one from the other without a check. Network time is unknown until five clocks have come, and rates until ten seconds of it have passed. `Learn` ignores "refused", which every node knows by itself.

---

## Batch 2: the commit path (`review`, opus)

It changes what every node announces about every transaction, and all later batches trust it.

### Task 6: One message per decided round, and the common rule

**Files:**
- Create: `internal/consensus/scope.go`, `internal/consensus/deciding.go`
- Modify: `internal/consensus/commit.go` (`commitNextRound`, `applyBatch`, `processTransactions`, `executeTx`, `shouldExecute`, `emitTransaction`, `deductFees`), `internal/consensus/ops.go:49`, `internal/consensus/dag.go` (`committed`, `Committed`), `internal/consensus/types.go` (`CommittedTx` goes away), `internal/events/tx.go`, `cmd/node/node.go` (`processCommitted` reads `Decided` and files each transaction where it does today, until task 9)
- Test: `internal/consensus/scope_test.go`, `internal/consensus/deciding_test.go`, and the tests that read `Committed()`

**Interfaces:**

```go
func (d *DAG) Decided() <-chan *DecidedRound           // replaces Committed
func (d *DAG) scopeOf(atx *types.AttestedTransaction, tx *types.Transaction) (scope Scope, ask Hash, replication uint16)
func (d *DAG) decide(c *carried, outcome Outcome, reason FailReason, eventReason string, fee uint64)
func (d *DAG) refuseCopy(c *carried, reason FailReason, eventReason string)
type carried struct { atx *types.AttestedTransaction; tx *types.Transaction; hash, vertex Hash; vertexRound, commitRound uint64; index uint32 }
func TxCommitted(tx, vertex [32]byte, round uint64, success bool, reason, scope string) // internal/events
```

**Decisions:**

- `scopeOf` is `ScopeAll` when the transaction carries declared operations, creates an object, has no mutable reference, or has a mutable reference by identifier whose replication is 0. Otherwise `ScopeHolders`, with the mutable object of highest replication (lowest identifier on a tie). Replication comes from `buildReplicationMap`, the source `shouldExecute` reads. `shouldExecute` calls `scopeOf`, so the two cannot diverge. References by domain name name no object to ask.
- `executedByAll` answers another question (whether a pod may delete) and does not change.
- Every exit of `executeTx` calls `decide` or `refuseCopy`, which file the record **and** emit `tx.committed`. No exit calls `events.TxCommitted` directly.

| Exit | Call |
|---|---|
| Shape, wrapper, proof, signature, attached objects, lifetime | `refuseCopy` |
| No transaction in the wrapper | nothing, as today |
| Duplicate | its hash joins `Repeated`, and the event as today |
| Version, fee, ownership, operations, deletion, registration, stake | `decide(OutcomeRefused)` |
| Not a holder | `decide(OutcomeUnknown)`; the event keeps `success=true` |
| Executed | `decide(OutcomeSucceeded)` or `decide(OutcomeFailed, FailRevert)` |

- **A refusal has `ScopeAll`**, whatever the transaction modifies: every node reaches it by itself, without executing. So do refused copies and duplicates. `scope=holders` only ever goes with an execution.
- A declared operation applies on every node: `commitDeclaredOps` gives `OutcomeSucceeded` or `OutcomeRefused`.
- The record under construction is a field guarded by `commitMu`. `commitNextRound` sends it after `ledger.Commit()` and `setIndexFrontier`, for a commit and for a skip. A stalled anchor sends nothing. Sending waits when the channel is full, as today, and gives up on `d.stop`. Tests, `CommitATX` among them, call `executeTx` outside a round: with no record open, `decide` and `refuseCopy` only emit the event.
- `Fee` is the amount `events.FeesDeducted` receives, which `deductFees` also returns. `FeeSplit.Total` is not: it is the fee asked when the coin could not cover it, and it leaves out the deposit of a creation.
- `Created` is counted right after a success, while the round is being written: the identifiers `types.CreatedObjectID(hash, 0)`, 1, and so on, until the first the tracker does not know. A pod may create fewer objects than its transaction announced.
- `Args` of a transaction that declares operations holds the detail of the first one, built by `func opDetail(op *types.DeclaredOp) []byte` in `deciding.go`. A name is preceded by its full length in one byte, and cut where the 64 bytes end.

| Kind | Detail |
|---|---|
| Reparent | kind of the target (1 byte), target (32) |
| Delete | nothing |
| Register or renew a name | term in epochs (4, little-endian), name |
| Update or delete a name | name |
| Transfer a name | new owner (32), name |

- Tests drive `executeTx` directly. Give them one helper in `commit_rig_test.go`, `lastVerdict(t, dag) DecidedTx`, and replace the reads of `Committed()` with it.

- [ ] **Step 1: Write the failing tests**

```go
func TestOpDetail(t *testing.T) // each kind; a name of 253 bytes: 64 bytes, and its length says 253
func TestScopeOf(t *testing.T) // table: operations; creation; no mutable; one singleton; singleton + replicated; replicated only (10 and 50: asks the 50); domain name only (ScopeHolders, replication 0)
func TestDecide_HolderAndOtherNodeAgreeOnTheScope(t *testing.T)     // two rigs, holds true and false: Outcome Succeeded and Unknown, same Scope and AskObject
func TestDecide_AFailedPodIsNotKnownElsewhere(t *testing.T)         // holds: Failed/FailRevert; the other: Unknown, never Succeeded
func TestDecide_ACopyIsRefusedWithoutADecision(t *testing.T)        // forged signature, bad proof, expired, too far: Refused has one entry, Txs none
func TestDecide_AnExpiredCopyAfterASuccess(t *testing.T)
func TestDecide_AGenuineOneAfterADamagedCopy(t *testing.T)          // same hash: applied
func TestDecide_ARefusalIsKnownToEveryNode(t *testing.T)            // version conflict on a replicated object, on a holder and on another node: Refused, ScopeAll
func TestDecide_ADuplicateIsRepeatedAndNothingElse(t *testing.T)
func TestDecide_FeeIsWhatLeftTheCoin(t *testing.T)                  // a coin of 10 for a fee of 100: 10; a creation: fee plus deposit
func TestDecide_CountsTheObjectsReallyCreated(t *testing.T)         // 3 announced and 2 created: 2; a failed one: 0
func TestDecide_OneMessagePerRoundAfterTheWrite(t *testing.T)       // when the message arrives, the ledger's cursor is already on disk
func TestDecide_ASkippedRoundIsAnnounced(t *testing.T)
func TestDecide_AStalledAnchorSendsNothing(t *testing.T)
func TestTxCommitted_CarriesTheScope(t *testing.T)
```

- [ ] **Step 2:** Run `go test ./internal/consensus/ -run 'TestOpDetail|TestScopeOf|TestDecide|TestTxCommitted' -count=1 -timeout 5m`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go build ./...` and `go test ./internal/consensus/ ./internal/events/ -count=1 -timeout 15m`. Expected: PASS.
- [ ] **Step 5:** Commit "One message per decided round, and an outcome only where it is known".

### Task 7: Published state and number of objects

**Files:**
- Create: `internal/consensus/published.go`
- Modify: `internal/consensus/tracker.go` (`trackObject`, `deleteObject`, `Import`), `internal/consensus/commit.go` (`advanceCommitCursor`), `internal/consensus/store.go`, `internal/consensus/dag.go` (`New`, `Start`)
- Test: `internal/consensus/published_test.go`

**Interfaces:**

```go
func (d *DAG) Published() PublishedState    // no lock
func (s *store) oldestRound() uint64        // first entry of s.rounds
func (ot *objectTracker) count() uint64
```

**Decisions:**

- `atomic.Pointer[PublishedState]`, stored after the ledger commit and before the message is sent, and once in `Start`, before the loops, from what was restored. Not in `New`: the coins and the genesis state arrive between the two. Before `Start` it is the zero state, never nil. `Round` is the last decided round, `lastDecidedRound(cursor)`.
- The count is one local record, `m:objects`, in the ledger write of the round, only when it changed. A missing record is computed once with `each`. An import recomputes it. It is not shared state: the state fingerprint must not change.
- Export the key prefix, so the provable state can list it among its local keys.

- [ ] **Step 1: Write the failing tests**

```go
func TestPublished_AnswersWhileACommitIsHeld(t *testing.T)     // commitMu locked by the test: Published returns within 100 ms
func TestPublished_GivesTheLastDecidedRound(t *testing.T)      // not the next one
func TestPublished_RightAfterARestart(t *testing.T)            // nothing decided since: supply and objects are the restored ones
func TestObjectCount_FollowsCreationsAndDeletions(t *testing.T)
func TestObjectCount_SurvivesARestartAndAnImport(t *testing.T)
func TestObjectCount_IsComputedWhenMissing(t *testing.T)
func TestObjectCount_LeavesTheFingerprintAlone(t *testing.T)
```

- [ ] **Step 2:** Run them. Expected: FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./internal/consensus/ ./internal/sync/ -count=1 -timeout 15m`. Expected: PASS.
- [ ] **Step 5:** Commit "State of the last decided round, readable without the commit lock".

### Task 8: Stored vertices and their weight

**Files:**
- Create: `internal/consensus/observer.go`
- Modify: `internal/consensus/dag.go` (`AddVertex`, `addOwnVertex`), `internal/consensus/pending_retry.go` (`storePending`), `internal/consensus/commit.go` (`applyBatch`)
- Test: `internal/consensus/observer_test.go`

**Interfaces:**

```go
func WithVertexObserver(fn func(StoredVertex)) Option
func (d *DAG) describeVertex(v *types.Vertex, hash Hash) StoredVertex // At left at 0
```

**Decisions:**

- The observer runs on the goroutine that stored the vertex, after `store.add` succeeded, at the three places that store one. It may run under `roundMu`, so it must not call the DAG. An option, not a setter: a vertex can arrive as soon as the DAG exists.
- `applyBatch` puts `describeVertex` of every vertex of the batch in the record, so a restarted node fills the rounds it stored before.
- Weights are `cappedWeight` over the holders of the round's epoch, in a table kept behind an `atomic.Pointer` while the set is the same pointer. No holders for that epoch yet: both are 0.

- [ ] **Step 1: Write the failing tests**

```go
func TestObserver_SeesReceivedOwnAndBufferedVertices(t *testing.T)   // each exactly once
func TestObserver_WeightsAreTheOnesOfTheCommitRule(t *testing.T)     // sum over all producers == cappedStakeOf total; jailed and unknown: 0
func TestObserver_AcrossAnEpochUsesTheRoundsOwnHolders(t *testing.T)
func TestObserver_ACommittedBatchNamesItsVertices(t *testing.T)
```

- [ ] **Step 2:** Run them. Expected: FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./internal/consensus/ -race -count=1 -timeout 20m`. Expected: PASS.
- [ ] **Step 5:** Commit "Stored vertices reach an observer with their weight".

### Task 9: Integration, the node reads the window

**Files:**
- Rename: `cmd/node/stats.go` to `cmd/node/recent.go` (the window and its wiring), `cmd/node/txstatus.go` to `cmd/node/decided.go` (`processDecided`), and their tests alike, then replace their content
- Modify: `cmd/node/node.go` (`NewNode`, `processCommitted`, `Snapshot`), `cmd/node/init.go:89`, `cmd/node/sync.go:294,356`, `cmd/node/handlers.go` (`ingestGossipedTx`), `cmd/node/clienthandlers.go` (`handleSubmitTx`, `handleFaucet`, `handleStatus`, `handleGetTxStatus`), `cmd/node/tui/dashboard.go`, `internal/network/messages.go` (`StatusResponse`)
- Test: `cmd/node/recent_test.go`, `cmd/node/decided_test.go`

**Decisions:**

- The two old files go through `git mv`: **no `rm` and no `git rm` in a shell**, in any batch.
- `processCommitted` becomes `processDecided`: it files each round in the window and logs its transactions. It starts with the DAG at the three places that create one.
- `StatusResponse.LastCommitted` becomes `LastDecided`, and `TotalTx` goes away, so the compiler shows every reader: `cmd/cli/commands.go:25`, `cmd/cli/tui`, `test/harness/diagnostics.go:78`, `test/harness/setup.go:93`. The last one compared the **next** round: it becomes `LastDecided+1 >= StrictStart`.
- A transaction received by gossip is submitted to the window as one received from a client is (`ingestGossipedTx`): "received here" covers both.
- `GetTxStatus` answers from the window until task 12 removes it. An unknown outcome is `TxStatePending`, never `TxStateFinalized`.
- The dashboard shows transactions refused or failed over the window, under that label.

- [ ] **Step 1:** Write `TestNode_StatusAnswersWhileACommitIsHeld`, `TestNode_AnOutcomeItDoesNotKnowIsNotASuccess`, `TestNode_ASubmissionIsPendingThenDecided`.
- [ ] **Step 2:** Run `go test ./cmd/node/ -run TestNode_ -count=1 -timeout 5m`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Write `TestDecided_SameOnEveryNode` in `internal/consensus`: four nodes over the existing simulation, two of them not holders. Every `DecidedRound` is identical on all, except `At`, the outcomes of `ScopeHolders`, and `State.OldestRound`.
- [ ] **Step 5:** Run `go build ./... && go vet ./...` and `go test ./internal/... ./cmd/... ./pkg/... ./test/harness/ -count=1 -timeout 25m`. Expected: PASS.
- [ ] **Step 6:** Commit "The node answers from its window".

---

## Batch 3: the requests

### Task 10: Messages

**Files:**
- Create: `internal/network/fields.go`, `internal/network/recentqueries.go`, `internal/network/recentanswers.go`
- Test: `internal/network/fields_test.go`, `internal/network/recentqueries_test.go`

**Interfaces:**

```go
type fieldReader struct { data []byte; err error } // u8, u16, u32, u64, i64, hash, bytes(max int), count(max, size int) int, done() error
```

One `Encode…`/`Decode…` pair per message, in the style of `messages.go`: `ListNodes`, `ListRounds`, `GetRound`, `ListTransactions`, `GetTransaction`, `Identify`, and their answers. Tags are the next free ones after `0x26` when the batch starts.

**Decisions:**

- `count(max, size)` refuses a number above `max`, or whose items would not fit in what is left, before anything is reserved. A message with bytes left over is refused.
- Each answer begins with the round it was read at and the round the window starts at.
- In a list of rounds, a vertex is a producer index into a table of keys at the head of the answer, its transactions, and its arrival relative to the first of the round. Only `GetRound` carries hashes.
- A not-known duration, round or median is a flag, not a special number.
- A transaction carries whether it calls the system pod, the number of objects it really created, and the detail of its first operation. The comment of the first says why: any pod can name a function "split".
- A transaction carries the clock of the round that decided it, so a list needs no other request to show when.
- A round carries its time to final as a duration, `Round.FinalAfter`, which the window measured from this node's clock at both ends. `Clock` is the time of the network and arrival is the time of the node: no reader may subtract one from the other, and the comment of each field says which one it is.

- [ ] **Step 1: Write the failing tests**

```go
func TestRecentQueries_RoundTrip(t *testing.T)                      // each message, empty, ordinary and full
func TestRecentQueries_EveryTruncationIsRefused(t *testing.T)       // each prefix of each full message: error, no panic
func TestRecentQueries_AnAnnouncedCountReservesNothing(t *testing.T) // count = max uint32 in a 40-byte message: error, under 1 KB allocated
func TestRecentQueries_FullListsFitTheirSize(t *testing.T)          // 64 rounds of 100 vertices <= 60 KB, 100 transactions <= 60 KB, 256 nodes <= 60 KB
```

- [ ] **Step 2:** Run them, FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./internal/network/ -count=1 -timeout 10m`, PASS.
- [ ] **Step 5:** Commit "Messages of the recent queries".

### Task 11: Status, nodes, rounds and transactions

**Files:**
- Create: `cmd/node/recenthandlers.go`
- Modify: `cmd/node/clienthandlers.go` (dispatch, `handleStatus`), `internal/network/messages.go` (`StatusResponse`, `IsClientMessage`)
- Test: `cmd/node/recenthandlers_test.go`

**Decisions:**

- `StatusResponse` holds section 8 of the spec: signing round (`dag.Round()`), last decided, oldest, window start, clock, epoch and its length, rates, median, objects, supply, registered, committee, curve, system pod, peers, strict regime.
- The round an answer was read at is `Status().Round` of the window, taken before any lookup, never `dag.Published()`: that one moves before the round is filed, and an answer would claim a round it has not read. The same goes for `GetOutcomes`.
- `ListNodes` is sorted by key and starts after the given one. Weight and membership of the committee come from the frozen set of the current epoch, stakes from the live one, presence from the window. "Rounds decided" is counted from `Presence.First`.
- A limit of 0 or above the maximum means the maximum.

- [ ] **Step 1:** Tests: each limit and each continuation, an empty window, a node in the middle of a catch-up, a validator jailed, on its way out, and registered but not yet in the committee.
- [ ] **Step 2:** Run `go test ./cmd/node/ -run TestRecentHandlers -count=1 -timeout 5m`, FAIL. **Step 3:** Implement. **Step 4:** Same command, PASS.
- [ ] **Step 5:** Commit "Status, nodes, rounds and transactions over QUIC".

### Task 12: One transaction, and what an identifier is (complex)

**Files:**
- Create: `cmd/node/transactionpage.go`, `internal/consensus/lookup.go`
- Modify: `internal/network/messages.go` (`GetTxStatus` and `TxState*` go away), `cmd/node/clienthandlers.go`
- Test: `cmd/node/transactionpage_test.go`, `internal/consensus/lookup_test.go`

**Interfaces:**

```go
func (d *DAG) WasDecided(hash Hash) (bool, error) // looks past the window, in the executed set
func (d *DAG) IsTracked(id Hash) bool             // object known, read from complete rounds only
```

**Decisions:**

- States: unknown, pending (with the reason of a refused copy), decided. A decided one carries outcome, reason, source and doubt. The source is "holders", with their keys, only when its scope is `ScopeHolders`; a holder that executed it itself names itself alone. Otherwise it is "every node", a refusal included.
- The signed transaction is rebuilt from its vertex by `genesis.RebuildTxInBuilder`: inside a vertex it is a table reached through offsets, not a slice to cut out. Its hash and signature cover the canonical body, which the rebuild keeps. If the vertex is gone, the answer goes without it.
- For each replicated object: epoch of the attestation and keys of the holders that signed, from the bitmap and `HoldersAt(epoch)`, computed through the node's one holder function (`holdersOf`, split so that it takes the set). An epoch the window no longer has: the keys are left out, not guessed.
- The executed set is filed by last epoch, then hash. Looking one up by hash alone tries each epoch from the previous one to `MaxTxLifetime` ahead. **One such search runs at a time per node**, and a request that waits more than 500 ms gets an error, not "unknown". It reads complete rounds, through `Storage`. A hash found there and not in the window: decided, `DoubtForgotten`.
- `Identify` uses the same search for its transaction flag. The spec says five direct lookups: this one is a search, which goes in `Spec adjustments`.
- `Client.WaitForTx` waits for a decided transaction whose outcome is known. It returns an error that names the doubt when the outcome cannot be known.

- [ ] **Step 1:** Tests: each state; success, refusal and failure; outcome not known on a node that is not a holder; hash and signature of the returned transaction check; two attested objects with different holders; a transaction whose vertex is gone; one past the window; one past the window and submitted again, which stops being pending once its copy is seen; one the node never saw; two searches at once; `Identify` for each of the five kinds, for none, and for a key that is both a validator and an owner.
- [ ] **Step 2:** Run them, FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./cmd/node/ ./internal/consensus/ -count=1 -timeout 20m`, PASS.
- [ ] **Step 5:** Commit "The page of a transaction".

### Task 13: Go client

**Files:**
- Create: `pkg/client/recent.go`, `pkg/client/worth.go`
- Modify: `pkg/client/quic.go:191`, `pkg/client/indexreads.go:101`, `pkg/client/client.go:210`
- Test: `pkg/client/recent_test.go`

**Interfaces:**

```go
type Worth uint8 // WorthTold, WorthSigned; proved answers keep the types of provedanswers.go
func (c *Client) ListNodes(after [32]byte) (*NodesPage, error)
func (c *Client) ListRounds(before uint64) (*RoundsPage, error)
func (c *Client) GetRound(round uint64) (*RoundPage, error)
func (c *Client) ListTransactions(before *Position) (*TransactionsPage, error)
func (c *Client) RoundTransactions(round uint64, before *Position) (*TransactionsPage, error)
func (c *Client) GetTransaction(hash [32]byte) (*TransactionPage, error)
func (c *Client) Identify(id [32]byte) (Identity, error)
```

**Decisions:** `GetTransaction` recomputes the hash and checks the signature. Content that does not match the hash asked for is an error. The content is then `WorthSigned`, and the outcome stays `WorthTold`. No field that a node sends carries a worth.

- [ ] **Step 1:** Tests: a node that returns another transaction, an altered one, more items than the maximum, a page out of order. All refused.
- [ ] **Step 2:** Run them, FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./pkg/... -count=1 -timeout 10m`, PASS.
- [ ] **Step 5:** Commit "Recent queries in the Go client".

### Task 14: Integration, `bpctl`

**Files:**
- Create: `cmd/cli/recent.go`, `cmd/cli/recent_test.go`
- Modify: `cmd/cli/main.go` (`dispatch`, `usage`), `cmd/cli/commands.go`, `cmd/cli/settle.go:29`, `cmd/cli/tui/model.go:103,209`, `test/scenarios/helpers_test.go:89`

- [ ] **Step 1:** `bpctl nodes`, `bpctl rounds [--before N]`, `bpctl tx <hash>`. An outcome that is not known prints its reason in words, never "failed" nor "succeeded". `requireTxStatusMatchesCommit` accepts "not known" only when the event says `scope=holders`.
- [ ] **Step 2:** `TestRecentQueries_OverARealConnection` in `pkg/client`: one node, real QUIC, each request once, with a payment and a refused transaction.
- [ ] **Step 3:** Run `go build ./... && go vet ./...` and `go test ./internal/... ./cmd/... ./pkg/... ./test/harness/ -count=1 -timeout 25m`, PASS. Run `go vet ./test/scenarios/`.
- [ ] **Step 4:** Commit "bpctl shows nodes, rounds and transactions".

---

## Batch 4: outcomes asked to the holders (opus)

### Task 15: When an outcome is retained

**Files:** Create `cmd/node/tally.go`, test `cmd/node/tally_test.go`

**Interfaces:**

```go
func outcomeThreshold(holders int) int // max(n - attest.QuorumSize(n) + 1, 2), or n when n < 2
type tally struct { … }
func (t *tally) add(holder consensus.Hash, outcome consensus.Outcome)
func (t *tally) verdict() (outcome consensus.Outcome, doubt recent.Doubt, holders []consensus.Hash, settled bool)
```

**Decisions:** a holder counts once, its first answer. "Unknown" counts as no answer, once the holder has decided the round (task 16). When all have answered or been given up: `DoubtDisagree` if two different outcomes were given, otherwise `DoubtTooFew`.

- [ ] **Step 1:** Table test: thresholds 1, 2, 2, 4, 17 for 1, 2, 3, 10, 50 holders; liars one fewer than the threshold never win; as many as the threshold do, which is the documented limit; disagreement; silence; the same holder twice.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** PASS. **Step 5:** Commit "Outcome retained from several holders".

### Task 16: Asking

**Files:** Create `cmd/node/outcomes.go`, test `cmd/node/outcomes_test.go`; modify `internal/network/recentqueries.go` (`GetOutcomes` and its answer)

**Interfaces:**

```go
func newOutcomeAsker(w *recent.Window, holders func(set *consensus.ValidatorSet, id [32]byte, replication int) []consensus.Hash, send func(ctx context.Context, holder consensus.Hash, request []byte) ([]byte, error)) *outcomeAsker
func (a *outcomeAsker) Want(txs []*recent.Tx)                                   // never waits
func (a *outcomeAsker) Wait(ctx context.Context, hash consensus.Hash)           // until learned, given up, or ctx ends
func (a *outcomeAsker) Close()
```

**Decisions:**

- Holders are those of `AskObject` in `HoldersAt(epoch of the round that decided)`. The first `threshold` are asked, starting at a random one so that readers do not all load the same holder, and the others after 2 seconds or at the first disagreement.
- One queue per holder: at most 100 hashes a message, a message every 500 ms. At most 10,000 questions in progress: past that `Want` drops, and the page says too few answered.
- Nodes decide the same round at different moments, and the feed asks right after its own decision. An answer read at a round below the one that decided the transaction means "not yet": the holder is asked again with its next message, and keeps its turn to answer. A question ends 4 seconds after it was first asked.
- `send` goes through `peer.Request` of the mesh. A holder that is not a peer counts as silent.
- `GetOutcomes` answers from the window only what this node executed itself: a learned outcome is given as unknown. It asks nobody.

- [ ] **Step 1:** Tests, with a fake `send`: 250 hashes to one holder go out as 3 messages over 1 s; a holder that never answers; one that lies; all silent; the same transaction wanted 100 times costs one question; a second `Want` within 10 s asks nothing; a learned outcome is not passed on by `GetOutcomes`; a transaction with nobody to ask; holders that are one round late at the first question and give the outcome at the second; holders that stay late, which ends as too few answers; `Close` while questions are in progress. Run with `-race`.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** PASS. **Step 5:** Commit "Outcomes asked to the holders".

### Task 17: Integration, pages and lists

**Files:** Modify `cmd/node/recenthandlers.go`, `cmd/node/transactionpage.go`, `cmd/node/node.go`, `cmd/node/recent.go`

- [ ] **Step 1:** Lists call `Want` on the unknown outcomes they return. The page of a transaction calls `Want` then `Wait` for at most 4 seconds. The asker closes with the node.
- [ ] **Step 2:** `TestOutcomes_BetweenRealNodes`: five nodes over the mesh, an object held by three, a pod call that fails. A node that is not a holder shows "failed" with two holders or more; with the three holders closed, it says too few answered, in under 5 seconds.
- [ ] **Step 3:** Run `go test ./cmd/node/ ./internal/network/ ./internal/recent/ -race -count=1 -timeout 20m`, PASS.
- [ ] **Step 4:** Commit "Pages and lists show outcomes learned from holders".

---

## Batch 5: the feed (opus)

### Task 18: Long streams

**Files:** Create `internal/network/longstream.go`, test `internal/network/longstream_test.go`; modify `internal/network/clientconn.go` (`handleClientConn`, `serveClientStream`, `clientGate`), `internal/network/node.go` (`Config`), `cmd/node/config.go`

**Interfaces:**

```go
type LongStream struct { … }
func (s *LongStream) Send(message []byte) error  // fails after 10 s blocked
func (s *LongStream) Received() <-chan []byte    // messages of the client, 64 bytes at most each; closed with the stream
func (s *LongStream) Close(reason CloseReason)   // CloseNone, CloseSilent, CloseBlocked, CloseTooMany, CloseStopping
func (n *Node) OnLongStream(fn func(request []byte, s *LongStream))
// Config.MaxFeeds int, 0 = none; option --max-feeds, default 64
```

**Decisions:**

- `LongStream` is built over an interface (`io.ReadWriter`, write deadline, cancel), so the browser entry can give it another transport.
- The stream gives back its request slot, its bytes and its rate token's place as soon as it is accepted. It then counts against 8 per IP and `MaxFeeds`. What it sends is outside the response budget: the pacing of task 19 bounds it.
- A refused one receives a message with the reason. The connection stays open for requests.
- `handleClientConn` does not close for idleness while the connection carries a long stream, and starts counting again when the last one ends.
- A client that sends more than 100 messages per second on it is closed.

- [ ] **Step 1:** Tests over real QUIC: the 9th of an IP and the 65th of a node are refused with a reason, and requests still work; `MaxFeeds` 0; a connection silent for longer than the idle limit keeps its stream; after the stream ends the connection closes; a reader that stops reading is closed after the write limit (shortened by the test); the request slot is free while the stream is open; closing the node ends every stream.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./internal/network/ -race -count=1 -timeout 15m`, PASS. **Step 5:** Commit "Long streams with their own limits".

### Task 19: Serving the feed

**Files:** Create `internal/network/feedmessages.go`, `internal/feed/encode.go`, `internal/feed/pace.go`, `cmd/node/feed.go`; test beside each; modify `cmd/node/recent.go`

**Interfaces:**

```go
// internal/feed
func Encode(a *recent.Announcement) []byte                  // cmd/node gives it to recent.Config.Encode
func EncodeSnapshot(s recent.Snapshot, nodes []network.NodeEntry) []byte
type Pace struct { … }                                      // pure: no goroutine, no clock of its own
func (p *Pace) Sent(number uint64, size int, now time.Time)
func (p *Pace) Acknowledged(number uint64, now time.Time) error // a number never sent is an error
func (p *Pace) MaySend() bool                               // under 1 MB not acknowledged
func (p *Pace) Silent(now time.Time) bool                   // something sent, nothing acknowledged for 5 minutes
```

**Decisions:**

- `internal/network` does not import `internal/recent`: the messages have their own structs. `internal/feed` imports both and converts, so that the node and the benchmark of task 21 use the same encoder.
- One goroutine flushes the window every 100 ms, whether or not someone reads, and calls `Want` on the announced transactions only when there is at least one reader. It learns them from its own wrapper around `Encode`, which sees every announcement, the ones closed by `Snapshot` included. Opening or resuming a stream calls `Want` on what it replays.
- An unknown outcome with `ScopeHolders` and no doubt is written as "being asked": the question leaves with the announcement.
- Per reader: wait for `Changed`, an acknowledgement or a timer; send what `After` gives; when it refuses, send a snapshot, at most one per second.
- Opening: series and last number. Another series, 0 or a number out of the buffer gives a snapshot.
- The snapshot carries the nodes as `ListNodes` gives them, 1,000 at most.

- [ ] **Step 1:** Tests: `Pace` alone with a fake clock; resuming at the first and last number of the buffer and just before; another series; a reader that never acknowledges stops receiving at 1 MB, then is closed at 5 minutes; one that acknowledges again after leaving the buffer gets a snapshot; an acknowledgement never sent closes the stream; nobody reads, nobody is asked.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./cmd/node/ ./internal/feed/ ./internal/network/ -race -count=1 -timeout 15m`, PASS. **Step 5:** Commit "Live feed".

### Task 20: Subscribing

**Files:** Create `pkg/client/subscribe.go`, `cmd/cli/watch.go`; test `pkg/client/subscribe_test.go`

**Interfaces:**

```go
type Update struct { Snapshot *FeedSnapshot; Announcement *FeedAnnouncement } // exactly one is set
func (c *Client) Subscribe(ctx context.Context, handle func(Update) error) error // returns when ctx ends or handle fails
```

**Decisions:** it acknowledges after `handle` returns, never on a timer. After a cut it resumes from the last number handled, after 1 s, doubling up to 30 s. A gap in the numbers, or a producer number it was never given, makes it ask for a snapshot. A round already received replaces the one before it. `bpctl watch` prints one line per round and per transaction.

- [ ] **Step 1:** Tests: a cut in the middle resumes with no gap and nothing twice; a restarted node gives a new series; a closed silent reader comes back with a snapshot; a slow `handle` slows only itself; a node that skips a number; a client silent for ten minutes, closed after five, that shows nothing twice when it comes back.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./pkg/client/ ./cmd/cli/ -race -count=1 -timeout 10m`, PASS. **Step 5:** Commit "Subscribe, and bpctl watch".

### Task 21: Integration, speed of the commit

**Files:** Create `internal/consensus/readers_bench_test.go` (external package `consensus_test`); modify `internal/consensus/export_test.go`, which #40 brings

- [ ] **Step 1:** `BenchmarkCommitWithReaders`: 100 validators, 100 transactions a round, the real window and `feed.Encode`; `readers=0` and `readers=64`, each reader looping over status, lists, one transaction and the feed, one of them stuck. Report ns per committed round.
- [ ] **Step 2:** Run it alone on the machine, 10 times each, alternating, and compare medians. **At most 5% longer.** Above: report the figures and stop. Do not change the threshold.
- [ ] **Step 3:** Run `go build ./... && go vet ./...` and the unit suite, PASS.
- [ ] **Step 4:** Commit "Commit speed measured beside 64 readers", with both medians in the body.

---

## Batch 6: scenarios and documents

### Task 22: `TestScenarioLiveFeed`

**Files:** Create `test/scenarios/scenario_live_feed_test.go`

- [ ] **Step 1:** Ten nodes, an object held by three. A client follows node 0 through 20 payments, 5 object writes and a refused transaction. What it saw equals the `tx.committed` events of that node, without `duplicate`: no gap, nothing twice.
- [ ] **Step 2:** Cut the connection for 5 seconds under load: same check. Restart the node: new series, a snapshot, and a window that says where it starts.
- [ ] **Step 3:** A pod call that fails on the replicated object: a node that is not a holder shows the failure on the page, in the list and in the feed. Then the case where nobody can say. In this order, because a call needs the signatures of the holders: collect the proofs of a second call while they run, stop the three of them, which leaves 70% of the votes, then submit it before the epoch of its proofs is too old. The page says "not known, too few answered".
- [ ] **Step 4:** `go vet ./test/scenarios/`, then commit. The orchestrator runs it.

### Task 23: `TestScenarioCLI`

- [ ] **Step 1:** Add `nodes`, `rounds`, `tx` for a payment, a refusal and an unknown hash, and `watch` during one payment, in `test/scenarios/scenario_cli_test.go`. **Step 2:** `go vet`, then commit.

### Task 24: Documents of record

- [ ] **Step 1:** `docs/WHITEPAPER.md`: "QUIC client surface" describes the requests, the feed, its limits and what an answer is worth, and no longer names `GetTxStatus`. "Consensus and commit" gives the definition of a final transaction and of a final round.
- [ ] **Step 2:** `test/TESTING.md`: `scope` in the row of `tx.committed` (line 309), with what `success=true` means under `scope=holders`; the new scenario; the client methods (line 273).
- [ ] **Step 3:** Check each sentence against the code, then commit "Documents of record for the queries and the feed".

### Task 25: Integration, the whole suite

- [ ] **Step 1:** `go build ./... && go vet ./...`, the unit suite, and `-race` on `internal/recent`, `internal/feed`, `internal/network`, `cmd/node` and `pkg/client`.
- [ ] **Step 2:** The orchestrator runs `LiveFeed`, `CLI`, `Objects`, `Fees`, `Crash`, `Joining`, `ColdRestart` and `HostileTransactions` on the branch.
- [ ] **Step 3:** Search the repository for `GetTxStatus`, `CommittedTx`, `LastCommitted`, `txIndex` and `newStats`: none left outside the history of the specs and plans.

---

## Where each section of the spec lands

| Section | Tasks |
|---|---|
| 4, finality | 2 |
| 5, window | 1, 2, 3, 5, 9 |
| 6, outcome, holders, after the window | 3, 6, 12, 15, 16, 17 |
| 7, requests | 10 to 14, 16 |
| 8, status | 2, 7, 11 |
| 9, feed | 4, 18, 19, 20 |
| 10, events | 6 |
| 12, tests | each task, 21 to 25 |
| 13, documents | 24 |

Fuzz targets for the new messages follow the shape of those in #26. If it is merged when batch 3 starts, task 10 adds one per decoder. Otherwise they go to `Known issues` with #26 named.
