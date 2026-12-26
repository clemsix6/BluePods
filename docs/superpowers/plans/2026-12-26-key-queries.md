# The page of a key Implementation Plan

> **For agentic workers:** this plan is executed one batch at a time by `pipeline-implement`, in order. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** From a public key alone, a client finds its objects, balance, names, stake and recent activity, learns of a payment as it arrives, and finds the key to pay behind a name.

**Architecture:** Lists come from the versions of the index that #78 publishes, one subtree of the children tree per page, each page checked by the client. Summaries, names and stake are read from one storage snapshot per request, which holds complete rounds only. Activity and live payments read the window of the first part. No request takes a lock of the commit path.

**Tech Stack:** Go, QUIC (`quic-go`), Pebble, the fixed-field messages of `internal/network`.

**Spec:** `docs/superpowers/specs/2026-12-26-key-queries-design.md`, approved at `c6b3e27`.

## Global Constraints

- A commit takes at most 5% longer with 64 readers that list, search and watch, one of them stuck, than with none. No write of the commit waits for a reader.
- Maximums per answer: `ListChildren` 128, `GetObjects` 128, `ListNames` 50, `ListStake` 128 validators examined, `ListActivity` 100 found and 20,000 examined, `WatchKey` 100 entries per message.
- No answer exceeds 100 KB. The client stops reading above that, and refuses more items than the maximum.
- A node allows 64 requests at once and 32 per second to one IP, and refuses the others by closing the stream without a word. Whatever asks several requests in a row paces itself (task 4).
- Watches: 16 per IP, 1,024 per node by default, an operator can set the second, 0 included.
- A page of the index is checked down to the root of the parent. Children left out, added or given twice are refused.
- Reads of objects, tracker entries and names go through a storage snapshot, never through the ledger, whose lock the commit waits on.
- The key to pay for a name is returned only with a checked proof and a lease that is not over. Otherwise an error, never a key.
- A client that has checked a round never accepts an older one afterwards.
- What a node says without proof is documented as such on the method that returns it. The node never says what its own answer is worth.
- One record per name is added on disk. Nothing is added per key or per object.
- The state fingerprint and the snapshot format do not change. No event and no attribute is renamed or removed.
- `pkg/client` and `internal/index` import neither `internal/consensus`, `internal/state`, `internal/recent` nor `internal/storage`: the browser library compiles them.
- The computation of an object's holders stays in the one place where it is. Nothing here computes holders.
- Every commit builds: `go build ./... && go vet ./...` pass at the end of each task, scenarios included.
- Every number read from a message is bounded before it is used to reserve memory or to index.
- Tests run through the wrapper the dispatch names, in the foreground, with a `-timeout`. Scenarios are run by the orchestrator, never by a batch.
- Commits follow the repository convention, without a footer. No `amend`, no `rebase`, no `checkout`, no `rm` nor `git rm` in a shell.

## Review Focus

1. **Every round moves the index.** At 20 rounds per second, an answer taken at the latest round is never the one whose signatures the client can check. Proved reads must still succeed at the first or second try, and the client must still follow the committee from one epoch to the next. (Tasks 2 and 4)
2. **A node that has just restarted.** It keeps no earlier version and has no signed anchor yet: a proved read fails with a clear error, an unproved one works. (Task 4)
3. **Dust.** 100,000 coins of one unit sent to a key, some with identifiers chosen to share a long start: the balance starts with the coins the wallet knows, progresses at the pace a node allows, and says it is not finished. (Tasks 1, 4 and 9)
4. **A name handed over or removed while its owner lists its names.** It shows under one owner, never under two, and never with a proof that says otherwise. (Task 7)
5. **An identifier that is not what the reader thinks:** an object given as a key, a key nobody used, a key that is both a validator and a delegator. An empty or complete answer, never an error. (Tasks 7, 8 and 11)

## Batches and what they wait for

| Batch | Content | Waits for | Model |
|---|---|---|---|
| 1 `review` | Lists by pages, proved at a signed round | nothing | opus, for tasks 1, 2 and 4 |
| 2 `review` | Summaries, names, stake | batch 1 | sonnet |
| 3 | Balance, key to pay, `bpctl key` | batch 2 | opus, for task 10 |
| 4 | Recent activity | batch 3 of `2026-12-26-node-queries.md` | sonnet |
| 5 | Payments live | batch 5 of the same | opus |
| 6 | Speed, scenario, documents | batch 5, and batch 6 of the same | sonnet |

**Two pull requests.** Batches 1 to 3 depend on nothing unmerged and stand on their own: they are merged first, with the documents they make true. Batches 4 to 6 follow in a second one. Before batch 4 the orchestrator merges `origin/main`, or the branch of the first part, and rereads the line references below.

---

## Batch 1: lists by pages (`review`)

Every later list copies its way of proving a page, and a check that lets a child be hidden still compiles and passes on an honest node.

**Before task 1,** write `TestLightClient_ReadsWhileEveryRoundMovesTheIndex` and `TestLightClient_FollowsEpochsWhileTheIndexMoves` (task 4) against the code as it is, run them, and keep their output for the report. They show the defect that tasks 2 and 4 remove. They are committed with task 4, so that every commit stays green.

### Task 1: A page of a tree, and its check (complex)

**Files:**
- Create: `internal/index/page.go`
- Test: `internal/index/page_test.go`

**Interfaces:**

```go
const MaxPage = 128

// Page is the largest subtree of a parent's children that holds a position and at most MaxPage children.
type Page struct {
	Siblings [][32]byte // deepest first, like Proof.Siblings; their number is the depth of the subtree
	Children [][32]byte // raw child IDs
}

func Position(child [32]byte) [32]byte       // where a child sits: the hash of its ID
func (s childSet) page(from [32]byte) Page

// CheckPage returns the children at or after from, in the order of their positions, and where the next page starts.
func CheckPage(root, from [32]byte, p Page) (children [][32]byte, next [32]byte, more bool, err error)
```

**Decisions:**

- `page` goes down from the root toward `from`, counting at each level and stopping the count at `MaxPage+1`, and stops at the first subtree that fits. It hashes nothing: a published version has all its hashes.
- `CheckPage` rebuilds the subtree with `insertNode` at the depth given by the number of siblings, takes `nodeHash` at that depth, and folds it with `foldPath` along the bits of `from`.
- It refuses more than 256 siblings, more than `MaxPage` children, a child given twice, and a child whose position does not share the first bits of `from`. The last one is checked by itself, before the fold.
- **The next position is computed, not received.** It is the first position after the subtree. A sibling that is the empty subtree of its depth (`defaultHashes`) is skipped with no request. `more` is false when nothing is left on the right.
- An empty page with `more` true is normal: `from` can fall in an empty part of the tree, on the left of everything. Each common first bit costs one at most.
- Children before `from` are checked with the page, then left out of the result. A tree that changed between two pages can give a wider subtree than expected, and those children were already given.

- [ ] **Step 1: Write the failing tests**

```go
func TestPage_NoneOneFullAndOneMore(t *testing.T)               // 0, 1, 128 and 129 children: 1, 1, 1 and several pages
func TestPage_TogetherGiveTheWholeSet(t *testing.T)             // 200 random sets of 0 to 5,000: joined pages == childSet.ids(), nothing twice
func TestPage_IdentifiersThatShareALongStart(t *testing.T)      // 200 real identifiers whose positions share 12 bits, found by trying: complete, at most 12 empty pages, none on the right
func TestPage_NeverMoreThanTheMaximum(t *testing.T)
func TestPage_StartsAnywhere(t *testing.T)                      // a random from: exactly the children whose position is at or after it
func TestCheckPage_RefusesALie(t *testing.T)                    // one child removed, added, replaced, given twice; siblings one short, one more, swapped; another from; the root of another parent
func TestCheckPage_RefusesMoreThanItReserves(t *testing.T)      // 129 children, 257 siblings
func TestPage_AChildThatStaysIsSeenOnce(t *testing.T)           // 2,000 children, 50 random writes between two pages, 100 seeds: each child present from start to end appears exactly once
```

- [ ] **Step 2:** Run `go test ./internal/index/ -run 'Page' -count=1 -timeout 5m`. Expected: FAIL, undefined `page`.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Same command. Expected: PASS.
- [ ] **Step 5:** Commit "A page of a children tree and its check".

### Task 2: Versions kept, and answers at a given round (complex)

**Files:**
- Modify: `internal/index/manager.go` (`published`, `publish`, `BuildFromState`), `internal/index/query.go` (`ResolveDomain`, `ValidatorSet`, `Ancestors`), `cmd/node/indexqueries.go:20,75,118`, `internal/network/indexqueries.go` (`GetValidatorTreeRequest`, `GetAncestorsRequest`)
- Test: `internal/index/versions_test.go`, `cmd/node/indexqueries_test.go`; adapt `pkg/client/fixture_test.go:183`

**Interfaces:**

```go
const keptVersions = 32
func (m *Manager) at(round uint64) *version                            // recorded at round, or the latest when round is 0 or no longer kept
func (m *Manager) ResolveDomain(round uint64, name string) DomainAnswer
func (m *Manager) ResolveDomains(round uint64, names []string) DomainsAnswer // {Anchor; Values [][]byte; Proofs []Proof}, all from one version
func (m *Manager) ValidatorSet(round uint64) ValidatorAnswer
func (m *Manager) Ancestors(round uint64, objectID [32]byte) AncestorAnswer
// GetValidatorTreeRequest and GetAncestorsRequest gain Round uint64, 0 for the latest.
```

**Why:** the signatures a client can check are those of a round slightly in the past, and an answer at the latest round folds to a root nobody has signed yet. Today such a read succeeds only if the index stands still for as long as an answer takes. Run on `main` with a round every 50 ms that each changes the index: 17 reads refused out of 50 when an answer takes 5 ms, 50 out of 50 when it takes 200 ms, none with a round every 500 ms. The committee of a new epoch is read in the same way: a hundred anchors read in a row never followed it, and two epochs later the client refused everything.

**Decisions:**

- `published` becomes an `atomic.Pointer` to a slice of versions, latest last, replaced at each `publish` and never modified. A reader takes its version and lets go of the slice.
- 32 versions are twice `bundleWindow`, the oldest round a node hands signatures for. Measured with a million objects: 11 MB when 100 objects change per round, 88 MB when 1,000 do.
- A round that is not kept is answered at the latest version, not refused. The client sees it in the anchor.
- `BuildFromState` drops every version kept: they describe rounds that a node restored from elsewhere does not have.
- The epoch beside a validator set is the one of the version served, not `LiveEpoch`: each version keeps the epoch its set was built for, given to `RebuildValidators` and `BuildFromState` by whoever calls them (`internal/consensus/indexer.go:49,156`, `cmd/node/indexing.go`, their tests).
- `Ancestors` answers at a round as well. No page of this spec uses it, but the browser library does, to say who an object belongs to, and it has the same defect as the others.

- [ ] **Step 1: Write the failing tests**

```go
func TestManager_AnswersAtARoundItKeeps(t *testing.T)        // 40 rounds that each move the name: rounds 9 to 40 answer with their own anchor and leaf
func TestManager_AnOlderRoundGetsTheLatest(t *testing.T)     // round 8, round 41 and round 0
func TestManager_KeepsNoMoreThanItSays(t *testing.T)         // len == keptVersions after 100 rounds
func TestManager_AKeptVersionNeverChanges(t *testing.T)      // answers of round 9 taken at round 9 and at round 40 are equal; run with -race beside a writer
func TestManager_BuildDropsTheKeptVersions(t *testing.T)
func TestValidatorTree_AtTheRoundAskedFor(t *testing.T)     // across an epoch: the set before and the set after, each with its own epoch
```

- [ ] **Step 2:** Run `go test ./internal/index/ -race -count=1 -timeout 10m`. Expected: FAIL.
- [ ] **Step 3:** Implement. The existing tests of `versions_test.go` pass a round of 0.
- [ ] **Step 4:** Same command, then `go build ./... && go vet ./...` and `go test ./cmd/node/ ./pkg/client/ ./internal/consensus/ -count=1 -timeout 20m`. Expected: PASS.
- [ ] **Step 5:** Commit "The index answers at a recent round".

### Task 3: `ListChildren` by pages, from the node to the client

One task, because the old request and all its readers go away together.

**Files:**
- Create: `internal/network/fields.go`, `internal/network/childrenpages.go`
- Modify: `internal/network/indexqueries.go` (the old `ListChildren` messages leave), `internal/index/query.go` (`ListChildren`; `ChildrenSubtreeRoot` and `longEnumeration` leave), `internal/index/manager.go` (`listMu` leaves), `cmd/node/indexqueries.go:51`, `pkg/client/provedanswers.go:55`, `pkg/client/provedtransport.go`, `pkg/client/indexreads.go`, `pkg/client/lightclient.go:190`, `pkg/client/recovery.go`, `pkg/client/quic.go:30`
- Test: `internal/network/fields_test.go`, `internal/network/childrenpages_test.go`, `pkg/client/childrenpages_test.go`; adapt `pkg/client/fixture_test.go:193`, `cmd/node/indexqueries_test.go`, `internal/index/versions_test.go`, `internal/index/trees_test.go`, `internal/network/indexqueries_test.go:50`, `pkg/client/recovery_test.go:102`, `pkg/client/lightclient_reads_test.go:109,191`, `test/scenarios/lightclient_helpers_test.go:133`

**Interfaces:**

```go
// internal/network
type fieldReader struct { data []byte; err error } // u8, u16, u32, u64, i64, hash, bytes(max int), count(max, size int) int, done() error
type ListChildrenRequest struct { Parent, From [32]byte; Round uint64 }
type ListChildrenResponse struct {
	Anchor      ProvedIndexAnchor
	Found       bool
	SubtreeRoot [32]byte
	Proof       []byte
	Count       uint64     // children of the parent, on the word of the node
	Siblings    [][32]byte
	Children    [][32]byte
}

// internal/index
func (m *Manager) ListChildren(round uint64, parent, from [32]byte) ChildrenAnswer // Children becomes Page, Count is added

// pkg/client
type ChildrenPage struct {
	IDs   [][32]byte
	Count uint64
	Root  [32]byte // root of the parent's children the page was checked against
	Next  [32]byte
	More  bool
}
type Listing struct {
	IDs      [][32]byte
	OneRound bool // every page had the same root: nothing arrived nor left during the reading
}
func (c *Client) ChildrenPage(parent, from [32]byte) (*ChildrenPage, error)
func (c *Client) ListChildren(parent [32]byte) (Listing, error)
func (lc *LightClient) ChildrenPage(parent, from [32]byte) (*ChildrenPage, error)
func (lc *LightClient) ListChildren(parent [32]byte) (Listing, error)
```

**Decisions:**

- The request keeps its tag. `fields.go` is the one of task 10 of the first part: whichever lands second uses the file it finds. `count(max, size)` refuses a number above `max`, or whose items would not fit in what is left, before anything is reserved. A message with bytes left over is refused.
- One function, `checkChildren(resp, parent, from)`, checks a page for both clients: the proof of `SubtreeRoot` against the `ChildrenRoot` of the answer's own anchor, then `index.CheckPage`. `VerifiedAnchor.VerifyChildren` calls it after having bound the anchor. The plain client gets an answer that holds together, which says nothing about whether the node lies, and its comment says so.
- A parent without children: `Found` false, a proof of absence, and any child or sibling beside it is refused.
- `childrenSource` keeps its single method, which now returns a `Listing`. `ListChildren` reads page after page. A parent that empties during the reading ends the list, with `OneRound` false.
- `RecoverObjects` and `EnumerateSubtree` keep their signatures.
- **A list always ends.** The plain client checks pages against a root the node may have invented, so it could be fed pages without end. `ListChildren` gives up with an error after 256 empty pages in a row, or past 2,000,000 children, and says to read page by page beyond.
- **100 KB at most.** The transport takes the largest answer it accepts from each request: 100 KB for those of this plan, the present maximum for the others. The length is refused before anything is read.

- [ ] **Step 1: Write the failing tests**

```go
func TestFields_EveryTruncationIsRefused(t *testing.T)
func TestFields_AnAnnouncedCountReservesNothing(t *testing.T)     // count = max uint32 in a 40-byte message: error, under 1 KB allocated
func TestListChildren_RoundTripAndSize(t *testing.T)              // full page, 40 siblings, 30-level proof: under 40 KB
func TestListChildren_MoreThanTheMaximumIsRefused(t *testing.T)
func TestClient_ListsSeveralPages(t *testing.T)                   // 1,000 children, both clients: same set, OneRound true
func TestClient_SaysWhenTheListMoved(t *testing.T)                // one child added between two pages: OneRound false, the others there once
func TestLightClient_RefusesALyingPage(t *testing.T)              // child left out, added, twice; page of another position; proof of another parent; children under an absence
func TestClient_AParentThatEmptiesEndsTheList(t *testing.T)
func TestClient_AListWithoutEndIsRefused(t *testing.T)            // a node that invents a deep tree of empty pages: an error after 256
func TestTransport_RefusesAnAnswerThatIsTooLong(t *testing.T)     // 100 KB and one byte, announced and never sent: refused at once
```

- [ ] **Step 2:** Run them. Expected: FAIL. **Step 3:** Implement. Rewrite `TestManager_OnlyLongEnumerationsWaitTheirTurn` out: long enumerations are gone.
- [ ] **Step 4:** Run `go build ./... && go vet ./...` and `go test ./internal/index/ ./internal/network/ ./pkg/... ./cmd/... -count=1 -timeout 20m`. Expected: PASS.
- [ ] **Step 5:** Commit "Children are listed by pages, each one proved". The body says that the old request goes away.

### Task 4: Reading at the round whose signatures were checked (complex)

**Files:**
- Create: `pkg/client/pace.go`
- Modify: `internal/network/messages.go` (`DomainResolveRequest`), `cmd/node/indexqueries.go:20`, `pkg/client/lightclient.go` (`Anchor`, `advance`, `ResolveDomain`, `ListChildren`, `ChildrenPage`), `pkg/client/recovery.go`, `pkg/client/provedtransport.go`, `pkg/client/indexreads.go`
- Test: `pkg/client/lightclient_reads_test.go`, `pkg/client/pace_test.go`, `cmd/node/indexqueries_test.go`

**Interfaces:**

```go
// DomainResolveRequest gains Round uint64, 0 for the latest.
func (lc *LightClient) readAt(anchor *VerifiedAnchor, ask func(round uint64) (network.ProvedIndexAnchor, error)) (VerifiedAnchor, error)
var ErrBackwards error // the node shows a round older than one this client has checked

type pace struct { … } // 48 requests at once, then 24 per second: below what a node allows one IP
func (p *pace) wait(ctx context.Context) error
```

**Decisions:**

- A proved read first checks the signatures (`Anchor`), then asks its question at that round. An answer whose root is the attested one is accepted. Otherwise the node no longer keeps that round: check the signatures again and ask again, three times in all, then `ErrUnanchored`.
- **Never backwards.** `Anchor` refuses a round below the highest one this client has checked. Without it, a node that replays an old bundle with its old proofs could show the former owner of a name after the new one, and signed headers carry no date that would give it away. A node a little behind another one is given the time to catch up: `readAt` tries again every 100 ms, for 5 seconds, before it returns `ErrBackwards`.
- `advance` reads the committee of a new epoch at the round it has just checked.
- A list keeps its anchor from one page to the next as long as the node keeps the round, so that a long list checks signatures about once per kept window, not once per page. A walk (`RecoverObjects`, `EnumerateSubtree`) hands its anchor from one list to the next in the same way. A list or a walk that begins starts with a new anchor.
- `pace` is shared by everything one client asks in a row. A request closed without an answer is asked again after one second, three times. So 100,000 coins take about 40 seconds with the plain client. The light client asks for the children of each object, one by one, since only a proof says that there are none: about an hour for the same key. The comment of `RecoverObjects` says so.
- The node reads `Found` and `ObjectID` of `DomainResolve` in the leaf of the version it proves, with the epoch of that version, and no longer in the state: that read took the ledger's lock, which the commit waits on. Without an index the handler keeps the state, which only tests do.
- `Ancestors` goes through `readAt` like the others, and `attest` goes away.
- `pace.go` sits above the transport and imports nothing of QUIC: the browser library compiles it (#100), and has no retry of its own. It also asks again when a node answers that it is busy, once such an answer exists.
- The browser entry (#72) adds the committee of the caller to the anchor request, and has the same rule against going backwards. Whichever lands second uses the one it finds.

- [ ] **Step 1: Write the failing tests**

```go
func TestLightClient_ReadsWhileEveryRoundMovesTheIndex(t *testing.T) // a fixture that records a new version at each request: name, list and ancestry succeed; it must be seen to fail with ErrUnanchored on the code before task 2, and the report quotes that output
func TestLightClient_AsksAgainWhenTheRoundIsNoLongerKept(t *testing.T) // answered at the latest: second try succeeds, three failures give ErrUnanchored
func TestLightClient_ALongListChecksSignaturesOnce(t *testing.T)     // 20 pages, round kept: one anchor request
func TestLightClient_ANewListStartsWithANewAnchor(t *testing.T)
func TestLightClient_WithoutAnAnchorIsAnError(t *testing.T)          // node just restarted: no bundle, an error that says so; the plain client answers
func TestLightClient_NeverBackwards(t *testing.T)                    // an old bundle replayed with its proofs: ErrBackwards; the same round again: accepted; a node 3 rounds late that catches up: accepted
func TestLightClient_FollowsEpochsWhileTheIndexMoves(t *testing.T)   // 5 epochs, every round moves the index: the committee follows and the reads succeed; seen to fail before task 2 in the same way
func TestLightClient_AWalkChecksSignaturesOnce(t *testing.T)         // 50 objects, round kept: one anchor request
func TestPace_StaysUnderWhatANodeAllows(t *testing.T)                // fake clock: 200 requests against a bucket of 64 and 32 per second, none refused
func TestPace_ARefusedRequestIsAskedAgain(t *testing.T)
func TestDomainResolve_TakesNoLockOfTheCommit(t *testing.T)          // a round open and its lock held through a write that waits: answered within 100 ms
```

- [ ] **Step 2:** Run `go test ./pkg/client/ -run TestLightClient -count=1 -timeout 5m`. Expected: FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./pkg/... ./cmd/... ./internal/network/ -count=1 -timeout 20m`. Expected: PASS.
- [ ] **Step 5:** Commit "Proved reads are asked at a signed round".

### Task 5: Integration, a very long list on a moving node

**Files:** Create `cmd/node/childrenpages_test.go`; modify `internal/index/versions_test.go`

- [ ] **Step 1:** `TestListChildren_SixHundredThousand`: a parent of 600,000 children read to the end by the plain client, through the node's handler without a network. Same set. This is above what one message could carry. `TestListChildren_PastTheAllowance`: 10,000 children over a real QUIC connection with the ordinary limits, so more pages than a node lets through at once.
- [ ] **Step 2:** `TestManager_ReadersBesideTheCommit` gains readers of pages: 16 of them on a parent of 500,000 children while rounds are recorded, with `-race`. `TestManager_CommitNeverWaitsForReaders` covers pages too.
- [ ] **Step 3:** `BenchmarkPage`: serving and checking a page on parents of 1,000, 100,000 and 500,000 children. Report the figures. The spec announces 0.15 ms each way for pages of 256: a page above 1 ms is a defect to report.
- [ ] **Step 4:** Run `go build ./... && go vet ./...` and `go test ./internal/... ./cmd/... ./pkg/... ./test/harness/ -count=1 -timeout 25m`. Expected: PASS. Search the repository for `longEnumeration`, `listMu` and `ChildrenSubtreeRoot`: none left outside specs and plans.
- [ ] **Step 5:** Commit "Very long lists are read by pages beside the commit".

---

## Batch 2: summaries, names and stake (`review`)

It adds a record on disk that every later node writes, and a reader that trusts a stale one still compiles.

### Task 6: Summaries of objects

**Files:**
- Create: `internal/network/summaries.go`, `cmd/node/summaries.go`, `internal/consensus/lookup.go` (or extend it, if the first part brought it), `pkg/client/summaries.go`
- Modify: `internal/storage/storage.go` (`Snapshot.Get`), `internal/state/store.go`, `internal/network/childrenpages.go` (request flag, `Summaries` and `SummaryRound` in the answer), `cmd/node/indexqueries.go`, `cmd/node/clienthandlers.go` (dispatch), `internal/network/messages.go` (tags, `IsClientMessage`), `pkg/client/recovery.go`
- Test: `cmd/node/summaries_test.go`, `internal/network/summaries_test.go`, `pkg/client/summaries_test.go`

**Interfaces:**

```go
// internal/storage
func (s *Snapshot) Get(key []byte) ([]byte, error)
// internal/consensus, internal/state: read a complete round through a snapshot
func TrackedObject(snap *storage.Snapshot, id Hash) (ObjectTrackerEntry, bool)
func StoredObject(snap *storage.Snapshot, id [32]byte) []byte

// internal/network
type ObjectSummary struct {
	ID          [32]byte
	Exists      bool     // false when the object is gone, or was never there
	Held        bool     // this node holds the content: Kind, Amount and Validator are filled
	Version     uint64
	Replication uint16   // 0: every node holds it
	Deposit     uint64
	ParentKind  byte
	Parent      [32]byte
	Children    uint32
	Kind        byte     // as in types.ObjectKind
	Amount      uint64   // balance of a coin, amount of a delegation
	Validator   [32]byte // of a delegation
}
type GetObjectsRequest struct { IDs [][32]byte }
type GetObjectsResponse struct { Round uint64; Objects []ObjectSummary } // in the order asked

// pkg/client
func (c *Client) GetObjects(ids [][32]byte) ([]ObjectSummary, error) // any number of ids, split into requests of 128
// ChildrenPage and Listing gain Summaries []ObjectSummary, in the order of IDs. Nil from ListChildren of the light client.
```

**Decisions:**

- One storage snapshot per request, closed when the answer is built: every summary of an answer is of the same complete round.
- A delegation has no tracker entry: the first line of the table then comes from the object itself. This holds for that kind only. Any other object without an entry is gone, even if a body is still there: a copy fetched at an epoch change can land after the deletion.
- The round is the last decided one written in the same snapshot.
- `Children` is the tracker's `ChildCount`: no reading of the index.
- A content whose kind is unreadable, or whose length is not the one of its kind, gives `Held` true, kind 0 and no amount. Never an error for the whole answer.
- The handler does not ask another node for a content it does not hold.
- The client refuses an answer whose identifiers are not those it asked for, in the same order.
- The walk of `RecoverObjects` does not ask for the children of an object that the plain client is told has none: one request per page instead of one per object. The light client asks each time, since that number is only the word of the node.

- [ ] **Step 1: Write the failing tests**

```go
func TestSummaries_EachKind(t *testing.T)                     // coin, delegation, object created by a pod, object parented to an object with two children
func TestSummaries_AReplicatedObjectNotHeld(t *testing.T)     // Exists, version and holders filled, Held false
func TestSummaries_GoneAndNeverThere(t *testing.T)            // both Exists false
func TestSummaries_OneRoundForTheWholeAnswer(t *testing.T)    // a round written between two objects of a page: both from before
func TestSummaries_WhileARoundIsBeingWritten(t *testing.T)    // a round open with changes not committed: the answer is from the round before
func TestSnapshot_ReadsWhileTheLedgerIsLocked(t *testing.T)   // in internal/storage: lock held, Get and IterateFrom of a snapshot answer within 100 ms
func TestSummaries_ABodyLeftAfterADeletionIsGone(t *testing.T)
func TestSummaries_AnUnreadableContentSparesTheOthers(t *testing.T)
func TestGetObjects_RoundTripAndSize(t *testing.T)            // 128 objects: under 20 KB; a full page of ListChildren with summaries: under 40 KB
func TestClient_RefusesOtherObjectsThanAsked(t *testing.T)
func TestRecover_OneRequestPerPage(t *testing.T)              // 300 childless objects: 3 or more pages, no other request; with the light client: one more per object
```

- [ ] **Step 2:** Run them. Expected: FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./internal/network/ ./internal/storage/ ./internal/state/ ./cmd/node/ ./pkg/client/ -count=1 -timeout 15m`. Expected: PASS.
- [ ] **Step 5:** Commit "Summary of an object, alone and in lists".

### Task 7: Names of a key

**Files:**
- Create: `internal/state/domainowners.go`, `internal/network/names.go`, `cmd/node/names.go`, `pkg/client/names.go`
- Modify: `internal/state/domain.go` (`set`, `delete`, `importBatch`), `internal/storage/storage.go`, `cmd/node/clienthandlers.go`, `internal/network/messages.go`
- Test: `internal/state/domainowners_test.go`, `cmd/node/names_test.go`, `pkg/client/names_test.go`; add `n:` to the prefixes of `internal/state/delegation_test.go:112` and `internal/sync/object_keys_test.go:15`

**Interfaces:**

```go
// internal/storage: pairs from a key included to the end of a prefix; stops when fn returns an error
func (s *Snapshot) IterateFrom(prefix, from []byte, fn func(key, value []byte) error) error
// internal/state
var DomainOwnerPrefix = []byte("n:") // n:<owner><name>, empty value; local, not part of the shared state
func NamesOf(snap *storage.Snapshot, owner [32]byte, after string, limit int) []string

// internal/network
type ListNamesRequest struct { Owner [32]byte; After string; Round uint64 }
type NameEntry struct { Name string; Leaf, Proof []byte }
type ListNamesResponse struct { Anchor ProvedIndexAnchor; Names []NameEntry; Next string; More bool }

// pkg/client
type NamesPage struct { Names []index.DomainLeaf; Next string; More bool }
func (c *Client) ListNames(owner [32]byte, after string) (*NamesPage, error)
func (lc *LightClient) ListNames(owner [32]byte, after string) (*NamesPage, error)
```

**Decisions:**

- `set` reads the entry it replaces: when the owner changes, the old record leaves in the same ledger write as the new one arrives. `delete` reads the entry to know whose record to remove. `importBatch` writes both. Nothing else writes names.
- A legacy entry without an owner gets no record.
- A directory written before this change is not converted: networks are created anew, as the legacy branch of `decodeDomainValue` already assumes.
- `DomainOwnerPrefix` is exported so that the provable state (#58) lists it among its local keys. `internal/sync` neither exports it nor counts it in the fingerprint.
- The handler goes through the records after `After`, 256 at most, then asks the index for all of them in one call (`ResolveDomains`): every proof of an answer comes from one version, under the one anchor it carries. It leaves out a name that this version does not have, or has under another owner, and stops adding at 50 names or 90 KB. `Next` is the last name examined.
- `LightClient.ListNames` checks each proof, that the leaf's owner is the key asked for, and that names strictly increase after `After`. The plain client checks the last two. Both refuse a `Next` that does not advance. The comment of both says that nothing proves the list is complete.
- A name whose lease is over stays in the list, with its end.

- [ ] **Step 1: Write the failing tests**

```go
func TestDomainOwners_FollowTheName(t *testing.T)              // registered, renewed, repointed, handed over, deleted, swept after expiry: records == names of the registry at each step
func TestDomainOwners_ARoundThatIsDroppedLeavesNothing(t *testing.T) // ledger write abandoned: neither name nor record
func TestDomainOwners_SameAfterASnapshot(t *testing.T)         // a node that joins has the records of the others, and the same fingerprint
func TestDomainOwners_TheFingerprintIgnoresThem(t *testing.T)
func TestNamesOf_OrderAndLimits(t *testing.T)                  // 120 names: 50, 50, 20; two owners that differ by their last byte
func TestListNames_LeavesOutWhatTheVersionDoesNotSay(t *testing.T) // handed over after the round asked for: in neither or one list, never both
func TestListNames_FullAnswerFits(t *testing.T)                // 50 names of 253 characters, a million names in depth: under 100 KB
func TestLightClient_RefusesANameOfSomeoneElse(t *testing.T)   // another owner in the leaf, proof of another name, order reversed, a name twice
func TestListNames_OfAnObjectOrOfNobody(t *testing.T)          // empty, no error
```

- [ ] **Step 2:** Run them. Expected: FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./internal/state/ ./internal/storage/ ./internal/sync/ ./internal/consensus/ ./cmd/node/ ./pkg/client/ -count=1 -timeout 20m`. Expected: PASS.
- [ ] **Step 5:** Commit "Names of a key, each one proved".

### Task 8: Stake of a key

**Files:**
- Create: `internal/network/stake.go`, `cmd/node/stake.go`, `pkg/client/stake.go`
- Modify: `internal/consensus/lookup.go`, `internal/consensus/epoch_persist.go:301` (`LoadLiveValidators`), `cmd/node/clienthandlers.go`, `internal/network/messages.go`
- Test: `cmd/node/stake_test.go`, `pkg/client/stake_test.go`

**Interfaces:**

```go
// internal/network
type ListStakeRequest struct { Key, After [32]byte }
type Delegation struct { Validator [32]byte; Amount uint64; ID [32]byte }
type OwnStake struct { Self, Delegated uint64; Jailed bool }
type ListStakeResponse struct { Round uint64; Own *OwnStake; Delegations []Delegation; Next [32]byte; More bool }

// pkg/client
func (c *Client) StakePage(key, after [32]byte) (*network.ListStakeResponse, error)
func (c *Client) ListStake(key [32]byte) (Stake, error) // Stake{Own *network.OwnStake; Delegations []network.Delegation; Total uint64}
```

**Decisions:**

- The validators come from the record written with each round (`liveValidatorsKey`), read in the same storage snapshot as the delegations: `func LiveValidatorsAt(snap *storage.Snapshot) []*ValidatorInfo`. Not from the live set, whose lock a commit takes, and which can be half a round ahead.
- Sorted by key, 128 examined after `After`, each looked up by `consensus.DelegationID`. `Own` comes with every page, when the key is a registered validator.
- `Total` is the delegations plus `Self`. It leaves out what others delegate to the key. A sum that does not fit is an error.
- The client computes each identifier itself (`delegationPositionID`) and refuses one that differs, a validator given twice or out of order, and a `Next` that does not advance.
- The comment says that the amount holds the rewards already received, and that the chain does not know the two shares.

- [ ] **Step 1:** Tests: none; one; 300 validators and 200 delegations over three pages; a validator that delegates to itself and to others; a validator on its way out; one jailed; one that registers between two pages; a key nobody used; a node that gives an identifier of another key, repeats one, or never advances.
- [ ] **Step 2:** Run `go test ./cmd/node/ ./pkg/client/ -run Stake -count=1 -timeout 5m`, FAIL. **Step 3:** Implement. **Step 4:** Same command, PASS.
- [ ] **Step 5:** Commit "Stake of a key".

### Task 9: Integration, the balance over a real connection

**Files:** Create `pkg/client/balance.go`; test `pkg/client/balance_test.go`, `cmd/node/keypage_test.go`

**Interfaces:**

```go
type Balance struct {
	Total uint64
	Coins int
	Done  bool // the whole list was read
}
// Balance gives the sum read so far after each request. known are the coins the wallet already has: they come first.
func (c *Client) Balance(key [32]byte, known [][32]byte) iter.Seq2[Balance, error]
```

**Decisions:** only a coin whose parent is the key itself counts. A known coin counts once, and no longer when it left the key. An error ends the sequence, and `Done` is then never true. A sum that does not fit is an error, not a smaller number. So is a coin that every node should hold and this one says it does not, which would otherwise hide it. The comment says that amounts are read one page after the other: a payment, a fee or a reward in the meantime can count before or after, never both.

- [ ] **Step 1:** Tests, over a fake transport: no coin; the known coins first, then the total without counting them twice; a known coin spent since; 100,000 coins of one unit, where `Done` is false until the last page; a list that fails in the middle; a sum that overflows.
- [ ] **Step 2:** `TestKeyPage_OverARealConnection` in `cmd/node`: one node, real QUIC, a key with coins, objects under objects, a replicated object, 60 names and a delegation. Children, summaries, names, stake and balance match the state, then again after a payment, a name handed over and an epoch.
- [ ] **Step 3:** FAIL, implement, then `go build ./... && go vet ./...` and `go test ./internal/... ./cmd/... ./pkg/... ./test/harness/ -count=1 -timeout 25m`, PASS.
- [ ] **Step 4:** Commit "Balance of a key, as it is read".

---

## Batch 3: the wallet and `bpctl`

### Task 10: The key to pay for a name (complex)

**Files:** Create `pkg/client/payname.go`, test `pkg/client/payname_test.go`

**Interfaces:**

```go
// KeyToPay returns the key that owns name, or an error. It never returns a key it could not prove.
func (lc *LightClient) KeyToPay(name string) ([32]byte, error)
var ErrNameUnknown, ErrNameExpired error
```

**Decisions:**

- It exists on the light client only: the plain client has nothing to check a name with.
- The lease holds while `ExpiryEpoch >= Epoch` of the attested anchor, as in `State.ResolveDomain`. Across the change of an epoch, the anchor may name the one that ends: the owner of the leaf is then still the right one, since the network keeps the name for it during the grace period.
- An owner made of zeros, which a legacy entry gives, is an error.
- A client that starts with an old committee can still be shown an old state by the first node it asks: section 11 of the spec says so, and so does the comment. The date of a round, once headers carry it, will bound this.
- On any error the key returned is zero. The caller shows the name and the key, and builds the transaction with the key.

- [ ] **Step 1:** Tests, each of which checks that the key is zero: a name never registered; a lease over; a legacy entry; the proof of another name; a node that changes the owner, the end of the lease, or the anchor; signatures one short of the quorum; a node with no anchor; a node that gave the new owner, then replays the bundle, the committee and the proof of the former one. Then: a good name; a lease in its last epoch; a name handed over between two calls, which gives the new owner.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./pkg/client/ -count=1 -timeout 5m`, PASS.
- [ ] **Step 5:** Commit "The key to pay for a name".

### Task 11: A wallet restored from its key, and `bpctl key`

**Files:**
- Create: `cmd/cli/key.go`, `cmd/cli/key_test.go`
- Modify: `pkg/client/recovery.go`, `pkg/client/wallet.go`, `pkg/client/lightclient.go` (`indexSource`, `GetObjects`), `pkg/client/fixture_test.go`, `cmd/cli/main.go` (`dispatch`, `usage`), `cmd/cli/tui/dispatch_object.go:73`
- Test: `pkg/client/recovery_test.go`

**Decisions:**

- `RecoverObjects` also tracks the coins it finds, with their balance and version, beside the objects. It removes nothing the wallet already knows. The plain client has the summaries with its lists. The light client asks for them apart: `childrenSource` gains `GetObjects`, which it passes on as the word of the node.
- `bpctl key [key-hex]` prints balance, coins, objects, names with the end of their lease, and stake, each block with what it is worth (`readLabel`). Without an argument, the wallet's own key. The balance is reprinted as it progresses only on a terminal.
- With a trust checkpoint, lists of objects and of names go through the light client.

- [ ] **Step 1:** Tests: a wallet file with only a key finds its coins and can pay with one; a coin under an object is found and tracked; a wallet that knows a coin the node has not seen yet keeps it; the same recovery through the light client; the command for an empty key and for a full one, with and without a checkpoint.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./pkg/client/ ./cmd/cli/... -count=1 -timeout 10m`, PASS.
- [ ] **Step 5:** Commit "A wallet restored from its key, and bpctl key".

### Task 12: Integration, the first three batches

- [ ] **Step 1:** Extend `test/scenarios/scenario_hierarchy_test.go` (`testProvedSubtreeTransferAndRecovery`) with `ListNames` and `KeyToPay` through the same light client, then a payment to the key it returns, and `scenario_cli_test.go` with `bpctl key`.
- [ ] **Step 2:** Run `go build ./... && go vet ./...`, the unit suite, and `-race` on `internal/index`, `internal/state`, `cmd/node` and `pkg/client`, PASS.
- [ ] **Step 3:** Documents of record, for what these three batches make true: the parts of task 21 on lists by pages, names, stake and the key to pay.
- [ ] **Step 4:** Commit "Scenarios list names and pay one". The orchestrator runs `Hierarchy`, `CLI`, `Domains`, `Joining`, `Objects` and `Stake` on the branch.

---

## Batch 4: recent activity

### Task 13: Who received something

**Files:** Modify `internal/consensus/decided.go` and the code that fills it, `internal/recent/transactions.go` (cost of an entry); test beside each

**Interfaces:** `DecidedTx` gains `Receivers []Hash`: the keys that received an object or a name, each once, the sender included when it gave itself something.

**Decisions:**

- Only for a transaction that succeeded: a failed or refused one moved nothing. Three sources: objects created directly under a key, declared moves (kind 0) to a key, names registered (kind 2) or handed over (kind 5).
- Every node computes the same list. A transaction that creates objects is executed everywhere, and declared operations are applied everywhere. When an outcome is not known here, the list is empty.
- An object created or moved under another object has no receiver: the key above it can change, and the window must not.
- 32 bytes per key, counted in the size of the entry.

- [ ] **Step 1:** Tests: a split to another key; a split to oneself; a coin moved; an object moved under an object; a name registered, handed over, renewed; several receivers, one of them twice; a failed transaction; a refused one; `TestDecided_SameOnEveryNode` covers the new field; an entry of the window counts its receivers in its size.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./internal/consensus/ ./internal/recent/ -count=1 -timeout 20m`, PASS. **Step 5:** Commit "A decided transaction names who received something".

### Task 14: Searching the window for a key

**Files:** Create `internal/recent/search.go`, test `internal/recent/search_test.go`

**Interfaces:**

```go
type Reason uint8 // bits: ReasonSigned = 1, ReasonPaid = 2, ReasonReceived = 4
type Match struct { *Tx; Why Reason }
func (t *Tx) Concerns(key consensus.Hash) Reason // 0 when it does not

// Search goes back from before. It stops at limit matches or examine transactions, and says where.
func (w *Window) Search(key consensus.Hash, before Position, limit, examine int) (found []Match, next Position, more bool)
```

**Decisions:** the lock is taken once per round, to copy the references of its transactions, and never while comparing. A round that leaves the window during a search ends it, with `more` false. `next` advances even when nothing was found.

- [ ] **Step 1:** Tests: each reason alone, and the three together; 20,001 transactions of which only the oldest matches, found at the second call; 250 matches in pages of 100, joined with no gap and nothing twice; a round dropped during the search; an empty window; `-race` beside `Decide`. `BenchmarkSearch` over 20,000 transactions: the spec announces 2.2 ms, above 5 ms is a defect to report.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./internal/recent/ -race -count=1 -timeout 5m`, PASS. **Step 5:** Commit "The window finds the transactions of a key".

### Task 15: Integration, `ListActivity`

**Files:** Modify `internal/network/recentqueries.go`, `internal/network/recentanswers.go`, `cmd/node/recenthandlers.go`, `pkg/client/recent.go`, `cmd/cli/key.go`; test beside each

**Interfaces:**

```go
func (c *Client) ListActivity(key [32]byte, before *Position) (*ActivityPage, error)
// ActivityPage: entries of ListTransactions with their Reason, Next, More, and the round the window starts at
```

**Decisions:**

- An entry is the one of `ListTransactions`, encoded by the same function, plus its reason. Unknown outcomes are asked to the holders as for any list.
- Searches run one at a time per node. A request that waits more than 500 ms gets an error, not an empty page.
- The client refuses entries out of order, and a `Next` that does not go back.
- `bpctl key` prints the last 20 and "since round N", never "no activity".

- [ ] **Step 1:** Tests: round trip and every truncation; 100 entries under 60 KB; an empty page that goes on; the window that starts after the position asked for; the client against a node that repeats, or that never goes back; two searches at once.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go build ./... && go vet ./...` and the unit suite, PASS. **Step 5:** Commit "Recent activity of a key".

---

## Batch 5: payments live (opus)

### Task 16: Watches of the window

**Files:** Create `internal/recent/watch.go`, test `internal/recent/watch_test.go`

**Interfaces:**

```go
func (w *Window) Watch(key consensus.Hash) *Watch
func (x *Watch) Woken() <-chan struct{} // something concerns the key, or a new epoch began; holds one signal at most
func (x *Watch) Close()

// Since gives what concerns key in the first round after position that has something, and where the reading now stands.
func (w *Window) Since(key consensus.Hash, after Position, limit, examine int) (found []Match, leftOut int, now Position, behind bool, more bool)
```

**Decisions:**

- A table from key to watches, under its own lock. `Decide`, after its round is linked and its lock released, looks up the sender, the payer and the receivers of each transaction, and signals without waiting. The first round of a new epoch signals every watch. With no watch at all it looks up nothing.
- A signal means "read again", nothing more: two rounds may share one. The reader reads the window from its own position, so a slow reader costs one signal.
- `behind` when the position is older than the window. The reading then starts at the oldest round held.
- A position never seen, above the last decided round, is taken as the last one.

- [ ] **Step 1:** Tests: woken by each of the three reasons, by a new epoch, and by nothing else; three rounds before the first reading, all read; a thousand watches of one key, all woken; a watch closed during a `Decide`; a reader that never reads does not slow `Decide`; a position before the window, at its edge, and in the future; `-race`.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./internal/recent/ -race -count=1 -timeout 5m`, PASS. **Step 5:** Commit "The window wakes who watches a key".

### Task 17: Serving `WatchKey`

**Files:** Create `internal/network/watchmessages.go`, `cmd/node/watch.go`; modify `internal/network/longstream.go`, `internal/network/node.go` (`Config`), `cmd/node/config.go`; test beside each

**Interfaces:**

```go
type WatchKeyRequest struct { Key [32]byte; From Position } // zero From: from now on
type WatchMessage struct {
	Number      uint64 // from 1, acknowledged by the client
	Position    Position
	LastDecided uint64
	Epoch       uint64
	NewEpoch    bool
	Behind      bool   // the position asked for is older than the window: read the lists again
	WindowStart uint64
	Entries     []ActivityEntry
	LeftOut     uint32
}
// Config.MaxWatches int, 0 = none; option --max-watches, default 1024
```

**Decisions:**

- Long streams gain a kind. Watches count against 16 per IP and `MaxWatches`, feeds against their own limits, and neither uses the places of the other.
- Acknowledgements, blocked writes and closing reasons are those of the feed, through `feed.Pace`.
- One loop per watch: woken, or ten seconds without a message. It knows of a new epoch by comparing the one of the window's status with the last it sent. It then reads with `Since` until nothing is left, one message per round that has something.
- The first message leaves at once, even with nothing to say: it carries the position to resume from.
- Reading past the first 20,000 transactions, when a watch opens on an old position, takes the same turn as the searches of task 15.

- [ ] **Step 1:** Tests: a payment announced once, with its outcome, after its round is written; resuming at a position, on another node, with no gap and nothing twice; a position before the window; 150 transactions of one round, 100 given and 50 counted; ten silent seconds; an epoch without any transaction; a reader that stops reading, closed like one of the feed; the 17th of an IP and the 1,025th of a node refused with a reason, feeds still accepted; `MaxWatches` 0; a full message under 60 KB.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go test ./internal/network/ ./internal/recent/ ./cmd/node/ -race -count=1 -timeout 15m`, PASS. **Step 5:** Commit "Watching a key".

### Task 18: Integration, the client and `bpctl watch`

**Files:** Create `pkg/client/watchkey.go`; modify `cmd/cli/watch.go`; test `pkg/client/watchkey_test.go`

**Interfaces:**

```go
type KeyNews struct { Position Position; Entries []ActivityEntry; LeftOut uint32; NewEpoch, Behind bool; LastDecided uint64 }
func (c *Client) WatchKey(ctx context.Context, key [32]byte, from *Position, handle func(KeyNews) error) error
```

**Decisions:** it acknowledges after `handle` returns. After a cut it resumes from the last position handled, after 1 s, doubling up to 30 s, on the same node or on the next one the caller gave. It refuses an entry that does not concern the key, which it can see in the entry, and a position that goes back. `bpctl watch <key>` prints one line per entry, and says when it has to start over.

- [ ] **Step 1:** Tests: a cut in the middle; a restarted node, whose window starts later, which gives `Behind`; a slow `handle`; a node that sends someone else's payment; the context that ends.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** Run `go build ./... && go vet ./...` and the unit suite, PASS. **Step 5:** Commit "A wallet learns of a payment as it arrives".

---

## Batch 6: speed, scenario and documents

### Task 19: Speed of the commit

**Files:** Modify `internal/consensus/readers_bench_test.go`

- [ ] **Step 1:** `BenchmarkCommitWithKeyReaders`: 100 validators, 100 transactions a round, a parent of 100,000 children, `readers=0` and `readers=64`, each reader looping over pages with summaries, names, one resolved name, stake, activity and a watch, one of them stuck.
- [ ] **Step 2:** Run it alone on the machine, 10 times each, alternating, and compare medians. **At most 5% longer.** Above: report the figures and stop. Do not change the threshold.
- [ ] **Step 3:** `TestCommit_NoWriteWaitsForAKeyReader`: a reader stopped by the test in the middle of each request, then a round written within 100 ms.
- [ ] **Step 4:** Commit "Commit speed measured beside readers of keys", with both medians in the body.

### Task 20: `TestScenarioKeyPage`

**Files:** Create `test/scenarios/scenario_key_page_test.go`

- [ ] **Step 1:** A wallet with coins, objects under an object, a name and a delegation. A second wallet made from its key alone finds all of it, and what it shows equals the state of each node.
- [ ] **Step 2:** It watches its key on node 0 and receives a payment. Cut the connection, send a second one, and resume on node 1: received once, with nothing else.
- [ ] **Step 3:** It pays a name through `KeyToPay`, and the owner of the name receives it. An epoch passes: the stake has grown, and the watch says a new epoch began.
- [ ] **Step 4:** `go vet ./test/scenarios/`, then commit. The orchestrator runs it.

### Task 21: Documents of record

- [ ] **Step 1:** `docs/WHITEPAPER.md`: "QUIC client surface" for the six requests, their limits and what an answer is worth. The sections on the index (199, 223) for lists by pages and for answers at a signed round. The registry section for the record of names by owner, local to each node.
- [ ] **Step 2:** `test/TESTING.md`: the new scenario, the options of the harness if any changed, the client methods.
- [ ] **Step 3:** Check each sentence against the code, then commit "Documents of record for the page of a key".

### Task 22: Integration, the whole suite

- [ ] **Step 1:** `go build ./... && go vet ./...`, the unit suite, and `-race` on `internal/index`, `internal/state`, `internal/recent`, `internal/network`, `cmd/node` and `pkg/client`.
- [ ] **Step 2:** The orchestrator runs `KeyPage`, `LiveFeed`, `Hierarchy`, `CLI`, `Domains`, `Joining`, `Stake`, `Epochs` and `Crash` on the branch.

---

## Where each section of the spec lands

| Section | Tasks |
|---|---|
| 4, objects of a key | 1 to 5 |
| 5, summaries and balance | 6, 9 |
| 6, names | 7 |
| 7, stake | 8 |
| 8, activity | 13, 14, 15 |
| 9, payment live | 16, 17, 18 |
| 10, key behind a name | 4, 10, 11 |
| 11, what a line is worth | 3, 4, 6, 7, 10, 11 |
| 12, confidentiality | 15 and 17: one key per request |
| 13, requests | 3, 6, 7, 8, 15, 17 |
| 15, tests | each task, 19 to 22 |
| 16, documents | 21 |

Proofs of a balance, of a delegation and of an outcome wait for the provable state (#58) and the browser entry (#72), as section 11 of the spec says. Until then those lines are the word of the node.

Fuzz targets for the new messages follow the shape of those in #26. If it is merged when a batch starts, the task that adds a decoder adds its target. Otherwise they go to `Known issues` with #26 named.
