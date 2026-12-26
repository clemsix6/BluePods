# Provable state: implementation plan

> **For agentic workers:** execute one task at a time, test first. One task is one commit. Never amend, rebase or move `HEAD`. The spec wins over this plan; report any contradiction instead of choosing.

**Goal:** a node that receives the state checks every byte of it against what a stake quorum signed, before using any of it, whatever the size of the state.

**Architecture:** a new package `internal/provable` watches what each round writes, keeps a tree over leaves that live in storage, and gives one state root per round. Producers sign it in a new header field. Every 500 rounds nodes keep a cut, served in chunks that a joiner checks on arrival.

**Tech stack:** Go, Pebble through `internal/storage`, FlatBuffers for the vertex, BLAKE3, zstd.

**Spec:** `docs/superpowers/specs/2026-12-26-provable-state-design.md`.

## Where the code starts from

| Needed before | What must be in `main` |
|---|---|
| Batch 1 | #23, #32, #48, #17, #19, #31, #40 |
| Batch 2 | #33, the three-round commit and common depth of #16, and the end of a node's early registration of itself |
| Batch 5 | #35 |

- Batch 2 is written against `a756d4d` of `fix/consensus-three-round-commit`. That commit gives a vertex a single accepted form (`internal/consensus/vertex_form.go`, `sealVertex`): the new header field enters it, and nothing else may write a vertex.
- The names `causalFloor`, `storageFloor` and `CheckSnapshotWindow` come from the common depth plan. If the merged code differs, follow the code and report it.
- Batch 1 may start before the others are merged. Its root is computed and compared by tests, and signed by nobody.

## Global constraints

- Cut interval: 500 rounds, `cut_interval` in the network file, accepted from 1 to 500. A node keeps the last 10 cuts.
- Answer limit: 1 MiB before compression. A request names 256 prefixes at most, sorted, none inside another. A judge has 1,000 members at most, keys strictly increasing.
- Groups of at most 16 leaves below the levels kept in memory.
- Rounds set aside: room for 2,000 rounds, shared equally between producers.
- Common depth D = 50 rounds, read from the consensus constant, never copied.
- Everything a round writes to shared state goes through `storage.Ledger`.
- A new state mutation gets an `internal/events` constructor. A renamed event is called out in its commit as breaking.
- Unit tests run with `-race` and a bounded `-timeout`, in the foreground. Cluster scenarios run after the commit.
- Go rules of the repository: every function documented, short functions, files under 400 lines, comments that state intent and never a value.

## Review focus

What the spec implies without a test, most likely first. Each line has its test in the task named.

- The disk fills up during a join: the node stops with the storage error, and resumes the download at its next start (Task 17).
- Every source is honest but slow, and cuts expire one after the other: each pass keeps what the previous one proved, and the log says how much is left (Task 17).
- A source that does not know the new requests, or refuses because of its rate limit: the first is dropped, the second is waited for, and neither is reported as a liar (Task 14).
- A node joins a network that has just started: the first decided round is a cut, so it does not wait for 500 rounds (Task 9).
- A node is killed between a cut and the next round: it still names that cut, with the same root as the others (Task 9).

---

## Batch 1: the root of the state (`review`, complex: `model: opus`)

Marked `review` because every later batch builds on this definition of the root, and a wrong one still compiles and still agrees with itself.

### Task 1: A tree over leaves kept in storage

**Files:** Create `internal/index/stored_tree.go`, `internal/index/stored_prefix.go`, `internal/index/stored_tree_test.go`.

**Interfaces produced:**

```go
type Prefix struct { Key [32]byte; Depth uint16 }            // Depth in bits, a multiple of 4; the bits past it are zero
type StoredLeaf struct { Key, ValueHash [32]byte; Size uint32 }
type LeafSource interface { Leaves(under Prefix, fn func(StoredLeaf) error) error } // in key order
type SubtreeKind uint8                                       // SubtreeEmpty, SubtreeLeaf, SubtreeNode
type Subtree struct { Kind SubtreeKind; Hash [32]byte; Size, Leaves uint64 }

func BuildStored(src LeafSource) (StoredTree, error)
func (t StoredTree) Update(src LeafSource, changed [][32]byte) (StoredTree, error)
func (t StoredTree) Root() [32]byte
func (t StoredTree) Under(src LeafSource, p Prefix) (Subtree, error)
func SubtreeRoot(p Prefix, leaves []StoredLeaf) ([32]byte, error)
func FoldChildren(children [16]Subtree) [32]byte
```

- `StoredTree` is immutable: `Update` returns a new version that shares what did not change. The zero value is the empty tree.
- `leafHash`, `internalHash` and `defaultHashes` of `smt.go` are reused. The position of a leaf is its key, not the hash of its key. A subtree with a single leaf has the hash of that leaf, at any depth.
- `src` given to `Update` already holds the new leaves. A key that is no longer there is a removal.

- [ ] **Test** `TestStoredTreeMatchesReference`: 5,000 random insertions, changes and removals over 2,000 keys, in batches of 1 to 200; after each batch the root equals the one of a recursive reference written in the test from the spec's rules alone, and equals `BuildStored` over the same leaves.
- [ ] **Test** `TestStoredTreeOldVersionKeepsItsRoot`: a version kept aside still answers `Under` with its own hashes after 50 updates.
- [ ] **Test** `TestSubtreeRootRefuses`: a leaf outside the prefix, two leaves in the wrong order, a repeated key.
- [ ] **Test** `TestFoldChildrenMatchesUnder`: for random trees and prefixes, folding the 16 subtrees four levels down gives the hash of the prefix, including when a single leaf remains. A leaf announced as a node never makes a wrong state pass: it changes the fold, or leaves the hash of the child as it was.
- [ ] **Run** `go test ./internal/index -race -run 'TestStored|TestSubtree|TestFold' -timeout 5m`, expect FAIL, implement, expect PASS.
- [ ] **Commit:** `A tree over leaves that stay in storage`

### Task 2: What is shared, what is derived, what is local

**Files:** Create `internal/provable/families.go`, `internal/provable/leaves.go`, their tests. Modify `internal/storage/ledger.go`, `internal/storage/ledger_test.go`.

**Interfaces produced:**

```go
// package storage
type Change struct { Key, End []byte }                       // End is set for a range deletion only
func (l *Ledger) Changes(fn func(Change) error) error        // what the open round wrote, in order

// package provable
type Class uint8                                             // Proven, Derived, Local
type Section uint8                                           // Objects, Domains, Transactions, Record
func Classify(key []byte) (class Class, section Section, known bool)
func RebuildLeaves(db *storage.Storage) error                // drops the leaf family and computes it again
```

| Keys | Class |
|---|---|
| `o:` `t:` | Proven, objects |
| `d:` | Proven, domains |
| `c:` | Proven, transactions |
| `m:` followed by a name of the record (Task 3) | Proven, record |
| `l:` the stored leaves | Derived |
| `vc/`, `m:commitCursor`, `m:latestRound` | Derived |
| `v:` `r:` `vq/` `fault/` `objsig:`, the record of the last signed round, `m:stateAdopted`, `m:syncing`, `aside/` | Local |
| Anything else, an unlisted `m:` name included | Unknown |

- Leaf of an object, hashed as one string: version (8 bytes), replication (2), deposit (8), parent kind (1), parent (32), child count (4), content hash (32), integers big-endian. The first six come from `t:`, zeros when there is none. The content hash is `attest.ComputeObjectHash` when the replication is zero, zeros otherwise.
- Leaf of a domain: `index` domain leaf bytes, under `blake3(name)`. Leaf of a transaction: empty value, read from `c:` itself.
- `l:` record: `l:o` + object ID or `l:d` + position, then value hash (32), size (4), and the name for a domain. The size counts the leaf value, its key, and the body of a singleton.

- [ ] **Test** `TestEveryKeyIsClassified`: runs the history of `round_crash_fixture_test.go` (move the fixture's builder to an exported test helper if it is not reachable), scans the whole storage, and fails on any key `Classify` does not know. The table above is checked entry by entry.
- [ ] **Test** `TestLeafCoversEveryField`: one object, one domain, one delegation position; changing any single field listed above changes the leaf. The test enumerates the fields of `types.Object` by reflection over its accessors, so a field added later fails it until it is covered.
- [ ] **Test** `TestReplicatedLeafIgnoresBody`: a holder and a node without the body compute the same leaf.
- [ ] **Test** `TestLedgerChanges`: a set, a deletion, a range deletion with both bounds, in order; nothing outside a round.
- [ ] **Run** `go test ./internal/provable ./internal/storage -race -timeout 5m`, FAIL, implement, PASS.
- [ ] **Commit:** `Every key is declared shared, derived or local`

### Task 3: The record, one encoding for everyone

**Files:** Create `internal/provable/record.go`, `internal/consensus/applied.go`, their tests. Modify `internal/consensus/epoch_persist.go`, `internal/consensus/epoch_accumulators.go`, `internal/consensus/commit.go`.

**Interfaces produced:**

```go
// package provable
type RecordEntry struct { Name string; Hash [32]byte }
func RecordEntries(src Reader) ([]RecordEntry, error)        // sorted by name
func RecordRoot(entries []RecordEntry) [32]byte
func SplitEntry(name string, value []byte) []Piece           // Piece{Name string; Data []byte}

// package consensus
func (d *DAG) markApplied(batchRound uint64, vertices []appliedVertex) // writes the entries of the round being decided
type appliedVertex struct { round uint64; producer, hash Hash }
```

- Entries are the values stored under these `m:` names, byte for byte: `supply`, `coins_total`, `issuanceRate`, `currentEpoch`, `epochHolders`, `prevEpochHolders`, `nextEpochHolders`, `producedMembers`, `eligibleHolders`, `prevEligibleHolders`, `nextEligibleHolders`, `liveValidators`, `epochFees`, `epochRoundsProduced`, `epochAdditions`, `pendingRemovals`, `applied/` + round (8 bytes big-endian), `lastCut`, and `committedMembers` and `strictStartRound` if they still exist. Names added by the entry and exit work join the list with it.
- `RecordRoot` is `blake3("bluepods/state/record/v1" || count (4) || for each: name length (2), name, hash)`. A value above 1 MiB becomes pieces named `name#0`, `name#1` and so on; `#` appears in no other name.
- Every encoder of a set sorts by key. Lists whose order decides something keep it: say which in the encoder's comment.
- `applied/R` holds the vertices of round R applied so far, as (producer, hash) sorted by producer then hash. Deciding round N adds its batch to the entries of their rounds, creates `applied/N` even when empty, and deletes the entry just below `causalFloor(N + 1)`.

- [ ] **Test** `TestRecordEncodingIgnoresArrivalOrder`: two DAGs that learn the same members, additions and holders in two orders write the same bytes for every entry.
- [ ] **Test** `TestAppliedListHasNoGap`: over 200 rounds with skipped rounds and late vertices, every round from the floor to the last decided one has its entry, its content equals the committed flags, and nothing remains below the floor. The same after a restart in the middle.
- [ ] **Test** `TestSplitEntry`: 1 MiB, 1 MiB + 1 byte, empty.
- [ ] **Run** `go test ./internal/provable ./internal/consensus -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `Shared epoch state has one encoding, and names what was applied`

### Task 4: Integration, one root per decided round

**Files:** Create `internal/provable/keeper.go`, `internal/provable/roots.go`, their tests, `internal/consensus/state_root.go`, `internal/consensus/state_root_test.go`. Modify `internal/consensus/commit.go` (`commitNextRound`), `internal/consensus/dag.go`, `internal/genesis/state.go`, `cmd/node/init.go`, `internal/consensus/round_crash_test.go`.

**Interfaces produced:**

```go
// package provable
type Roots struct { Objects, Domains, Transactions, Record [32]byte }
func (r Roots) State(round uint64) [32]byte                  // the formula of the spec, section 4
type EpochRoot struct { Epoch uint64; Root [32]byte }
func TransactionsRoot(epochs []EpochRoot) [32]byte           // "bluepods/state/transactions/v1", sorted by epoch
func OpenKeeper(db *storage.Storage) (*Keeper, error)        // builds the trees from l: and c:
func (k *Keeper) CloseRound(round uint64) [32]byte           // inside the open ledger round, last write before it closes
func (k *Keeper) RootAt(round uint64) ([32]byte, bool)       // as far back as the index history

// package consensus
type StateKeeper interface { CloseRound(uint64) [32]byte; RootAt(uint64) ([32]byte, bool) }
func WithStateKeeper(k StateKeeper) Option
```

- `commitNextRound` calls `CloseRound` after `advanceCommitCursor` and before the ledger commits, never for a stalled round.
- `CloseRound` reads `Changes`, maps each proven key to its leaf, rewrites those leaves in the same round, and updates the trees. An unknown key, or a range deletion outside `c:` or not aligned on whole epochs, stops the node the way a failing disk does, with reason `undeclared_state`.
- Genesis ends with `RebuildLeaves`. `OpenKeeper` on a stopped node gives back `RootAt` for its last decided round.

- [ ] **Test** `TestIncrementalRootMatchesReference`: over the crash test history, after every round, the keeper's root equals one computed from the storage alone by a reference in the test that shares no code with the keeper.
- [ ] **Test** `TestSameRootInAnotherArrivalOrder`: two nodes fed the same vertices in two orders agree on every round, epoch boundaries included.
- [ ] **Test** `TestRootSurvivesRestart`: the crash test kills the node after every write; its root after the restart equals the one of a node that never stopped.
- [ ] **Test** `TestUndeclaredWriteStopsTheNode`: an unknown family, an unlisted `m:` name, a range deletion over `o:`.
- [ ] **Run** the unit suite with `-race`. Then compare the time per round with and without the keeper on the crash test history, and write both numbers in the PR.
- [ ] **Commit:** `Every decided round has one root for the whole state`

---

## Batch 2: the root is signed (`review`, complex: `model: opus`)

Marked `review` because it changes the bytes every validator signs.

### Task 5: A state root in the vertex header

**Files:** Modify `types/vertex.fbs` and the generated files (`types/generate.sh`), `internal/consensus/header.go`, `internal/consensus/vertex_form.go`, `internal/consensus/anchor*.go` where the anchored pair is read for production, `internal/network` (`IndexAnchorHeaderSize`), `pkg/client/anchorheader.go`, and their tests.

**Interfaces produced:** `vertexHeader.stateRoot Hash`; `headerSize` is 152; layout after `frontier_round`: `index_root` at 56, `state_root` at 88, `body_hash` at 120. A quorum record is 216 bytes.

- `state_root:[ubyte]` is the last field of the `Vertex` table. `sealVertex` writes its vector right after the one of the index root, always 32 bytes.

- [ ] **Test:** the golden vectors of `TestVertexHeader_GoldenLayout` are written again by hand from the layout, not copied from the output. A vertex whose state root was changed after signature is refused. A vertex without the field, or with one of 31 or 33 bytes, is refused by the canonical form.
- [ ] **Test** (`pkg/client`): a record of 184 bytes is refused, one of 216 is read with its three hashes at the right offsets.
- [ ] **Run** `go test ./internal/consensus ./internal/network ./pkg/... ./cmd/... -race -timeout 9m`, FAIL, implement, PASS. `cargo check` on `pods/` if its generated types changed.
- [ ] **Commit:** `Producers sign the root of the whole state`. Body calls out the breaking header.

### Task 6: A false state root is treated like a false index root

**Files:** Modify `internal/consensus/rootcheck.go`, `anchorbundle.go`, `anchorquorum.go`, `fault.go`, and their tests.

**Interfaces produced:** `AnchorBundle.StateRoot Hash`; `anchorLie` compares both roots of the header with this node's own at the same frontier.

- Same three stages as today: quarantine at reception, never cited, recorded as a fault at commit. A tally only counts a header when both roots match.
- `toleratesZeroAnchor` accepts zeros for both roots together, in epoch 0 only. A header with zeros never enters a tally.

- [ ] **Test:** each existing case of `rootcheck_test.go` and `anchorquorum_test.go` is run a second time with a genuine index root and a false state root. One zero root beside a genuine one is a lie.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A vertex that signs a false state is set aside`

### Task 7: A node that a quorum contradicts stops

**Files:** Create `internal/consensus/divergence.go`, its test. Modify `internal/events/catalog.go`, `internal/events/consensus.go`, `cmd/node/init.go`, `cmd/node/node.go`.

**Interfaces produced:**

```go
func (d *DAG) OnStateDiverged(fn func(round uint64, own, attested Hash)) // called once, outside commitMu
func StateDiverged(round uint64, own, attested [32]byte)                 // event consensus.state.diverged
```

- After each decided round, for the frontiers of the anchor window: if distinct producers holding a stake quorum of the committee of that round sign the same pair and it is not this node's own, the node diverged.
- `m:syncing` starts with one byte, joining or diverged, then a round and a state root. The node writes it as diverged with `SetBatchSync`, emits `node.stopping` with reason `state_diverged`, and exits with an error. Until Task 21, a start that finds it diverged refuses to run and says that the directory must be recreated.

- [ ] **Test:** a balance altered in storage behind a node's back, then spent: the node stops at the round after the quorum signs. A third of the stake or less signing another root changes nothing. Producers of a future frontier count for nothing.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A node contradicted by a quorum stops`

### Task 8: Integration, a network that agrees on its state

**Files:** Create `internal/consensus/state_root_network_test.go`. Modify `test/harness/invariants.go`, `test/TESTING.md`.

- [ ] **Test:** the in-process network of `causal_depth_network_test.go` with transfers, delegations, registrations and epoch changes, over 20 seeds: same state root on every node at every round, no quarantine, no stop.
- [ ] **Harness:** the convergence check also compares the state root the nodes signed for the same round.
- [ ] **Run** the unit suite, commit, then `TestScenarioEpochs`, `TestScenarioCrash` and `TestScenarioColdRestart`, three passes each.
- [ ] **Commit:** `Scenarios compare the state every node signs`

---

## Batch 3: serving cuts

### Task 9: Cuts

**Files:** Create `internal/provable/cuts.go`, its test. Modify `internal/provable/keeper.go`, `internal/genesis/network.go`, `internal/events/sync.go`, `internal/events/catalog.go`, `internal/consensus/commit.go`.

**Interfaces produced:**

```go
func (k *Keeper) RoundCommitted(round uint64)                // after the ledger closed: takes a cut when due
func (k *Keeper) Cut(round uint64) (*Cut, bool)              // nil once it is no longer kept
func (k *Keeper) LatestCut() (*Cut, bool)
type Cut struct { Round uint64; Roots Roots; Epochs []EpochRoot; Record []RecordEntry } // plus its storage snapshot and trees
func (c *Cut) Acquire() (release func())                     // an answer in progress outlives the eviction
```

- A round is a cut when it is the first decided one, or a multiple of `CutInterval`.
- `m:lastCut` holds the round and the state root of the last cut strictly before the round being closed. `CloseRound` writes it in the first round after the cut.
- `Network.CutInterval` (`cut_interval`) is refused outside 1 to 500. The network template writes 500.
- Event `sync.cut.created` with `round` and `state_root`.

- [ ] **Test:** the eleventh cut closes the snapshot of the first, unless an answer still reads it. The state after round C does not name C, the one after C + 1 does. A node killed between the two writes the same `lastCut` as the others. The first decided round is a cut. A reader of an old cut sees none of the later writes.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `Nodes keep common cuts of the state`

### Task 10: The two requests

**Files:** Create `internal/network/cutmessages.go`, its test. Modify `internal/network/messages.go` (next free tags), the fuzz targets of outside bytes.

**Interfaces produced:**

```go
type JudgeMember struct { Key [32]byte; Weight uint64 }
type GetCutRequest struct { Judge []JudgeMember }
type GetCutResponse struct {
	Found       bool
	Frontier    uint64
	Headers     [][]byte               // 216 bytes each
	Sections    [4][32]byte            // at Frontier
	Record      []provable.RecordEntry // at Frontier
	Cut         uint64
	CutSections [4][32]byte
	CutEpochs   []provable.EpochRoot   // what CutSections' transactions root is made of
}
type StatePrefix struct { Epoch uint64; Prefix index.Prefix } // Epoch for transactions only
type GetStateRequest struct { Cut uint64; Section provable.Section; Prefixes []StatePrefix; Names []string; Hashes bool }
type StateAnswer struct { Leaves []StateLeaf; Children []index.Subtree } // one of the two
type StateLeaf struct { Key [32]byte; Value, Body []byte }
type GetStateResponse struct { Found bool; Answers []StateAnswer } // may stop before the last prefix asked, never empty when Found
```

- Decoders refuse trailing bytes, lengths past the message, a judge out of order, repeated or above 1,000, prefixes out of order, nested, above 256 or with a depth that is not a multiple of 4.
- A state response is compressed as one block. The decoder gives up past 1 MiB plus the fixed cost of its framing, whatever size is announced.

- [ ] **Test:** round trips, one case per refusal above, a compressed block that expands without end stops at the limit, a fuzz target for each of the four decoders.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `Requests for a proven cut and for its chunks`

### Task 11: Answering them

**Files:** Create `internal/sync/cutserver.go`, its test, `internal/consensus/anchor_records.go`, its test. Modify `internal/network/clientconn.go`, `internal/network/guests.go`.

**Interfaces produced:**

```go
func (d *DAG) AnchorRecords(frontier uint64) map[Hash][]byte // every signed record whose two roots match, gathered once per decided round
func NewCutServer(k *provable.Keeper, anchors AnchorSource) *CutServer
func (s *CutServer) HandleGetCut(data []byte) ([]byte, error)
func (s *CutServer) HandleGetState(data []byte) (resp []byte, read int, err error)
func (n *Node) Charge(peer *Peer, read int)                  // package network
```

- `HandleGetCut` tries the frontiers of the anchor window from the highest and stops at the first where the judge's members present hold two thirds of its weight.
- `HandleGetState` takes sizes from the tree and never opens a body it will not send. `read` is the size of the answer before compression plus 4 KiB per prefix.
- `Charge` takes one request from the caller's allowance per 64 KiB read, rounded up, so 256 requests per second allow about 16 MiB per second.

- [ ] **Test:** a judge that is a minority of the committee gets a lower round that satisfies it, or `Found` false. A hundred different judges cause one gathering. The bodies read are counted through a wrapper around the snapshot: zero for an answer made of hashes. An answer never exceeds 1 MiB before compression, with coins, with objects of 4 KB and with 256 prefixes. A cut no longer kept gives `Found` false. A caller that repeats an expensive request is slowed down.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A node serves its cuts chunk by chunk`

### Task 12: Integration, a cut that can be fetched over the network

**Files:** Modify `cmd/node/handlers.go`, `cmd/node/init.go`. Create `cmd/node/cutserve_test.go`. Modify `test/TESTING.md`.

- [ ] **Test:** a node with 20,000 coins, some domains and a delegation serves its cut over a loopback connection; the test walks every prefix with raw requests and rebuilds the four section roots from the answers alone. A second connection from the same address, a client without a certificate and a validator are all served.
- [ ] **Run** the unit suite, commit, then `TestScenarioJoining` once: the old path still works beside the new one.
- [ ] **Commit:** `Nodes answer requests for the state`

---

## Batch 4: joining (complex: `model: opus`)

### Task 13: From a judge to a proven cut

**Files:** Create `internal/sync/cutproof.go`, its test, `cmd/node/judge.go`, its test.

**Interfaces produced:**

```go
type Judge struct { Members []network.JudgeMember }
func NewJudge(set *consensus.ValidatorSet) Judge             // weights capped once, here
type ProvenCut struct { Round uint64; State [32]byte; Sections provable.Roots; Epochs []provable.EpochRoot }
func VerifyCut(resp *network.GetCutResponse, judge Judge) (ProvenCut, error)
type Source interface { GetCut(context.Context, Judge) (*network.GetCutResponse, error); GetState(context.Context, *network.GetStateRequest) (*network.GetStateResponse, error); Name() string }
func ChooseCut(ctx context.Context, sources []Source, judge Judge) (ProvenCut, error)
func (n *Node) joinJudge(ctx context.Context) (Judge, error)
```

- `VerifyCut` counts each member once, checks its signature and the state root of its header, requires more than two thirds of the weight as the light client does, then folds the sections and the record at the frontier, finds `lastCut` in the record, and folds the cut's own sections against it.
- `joinJudge`: the committee given by the operator, else the founders of the network file. While `--trust-checkpoint` exists, the leaves come from `GetValidatorTree` and must give the pinned root.
- `ChooseCut` asks every source it knows, up to 8, and keeps the highest valid cut.

- [ ] **Test:** one lie at a time, each refused: every field of the response, a header of a stranger, a repeated member, a signature over another root, a quorum reached only by counting twice, a record without `lastCut`, a cut above its frontier. A genuine older cut loses against a newer one.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A joining node proves a cut before it writes anything`

### Task 14: Downloading only what differs

**Files:** Create `internal/sync/descent.go`, `internal/sync/descent_apply.go`, their tests.

**Interfaces produced:**

```go
type Descent struct { ... }
func NewDescent(db *storage.Storage, cut ProvenCut, sources *SourcePool) *Descent
func (d *Descent) Run(ctx context.Context) error             // resumes by comparing what is stored
type SourcePool struct { ... }                               // one source at a time, four requests in flight; drops a source with a reason
```

- Order: the record, then transactions, domains, objects. The mark `m:syncing` holds the round and state root of the cut and is written, on disk, before anything else.
- A leaf is checked by building its value from the fields received and its body again from the object's fields, then hashing both. What is stored is what was rebuilt, never the bytes received.
- Everything under a prefix changes in one write: what the answer does not contain is deleted.
- A wrong answer drops the source with the event `sync.source.refused` (`source`, `reason`). An unknown request or a closed connection drops it without that event. A refusal for its rate is waited for, with growing pauses.

- [ ] **Test** `TestDescentOneLiePerField`: every field of every kind of leaf, a hidden leaf, an added one, a swapped body, a false child hash, an answer to another prefix. Each time the source is dropped, nothing false is stored, and the next source finishes. The fields come from the enumeration of Task 2.
- [ ] **Test** `TestDescentResumes`: killed after each write, over 5,000 objects; it ends on the right root and never asks twice for a finished prefix.
- [ ] **Test** `TestDescentFetchesOnlyDifferences`: 100,000 objects of which 100 changed; less than 1 MB travels.
- [ ] **Test:** an old server, a rate refusal, a source that stops halfway.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `The state is downloaded in chunks checked on arrival`

### Task 15: The rounds that follow the cut

**Files:** Create `internal/sync/aside.go`, its test, `internal/consensus/vertex_alone.go`, its test.

**Interfaces produced:**

```go
func CheckVertexAlone(data []byte, known func(Hash) bool) (VertexInfo, error) // header hash, signature, body, form; no parent, no state
type VertexInfo struct { Hash, Producer Hash; Round uint64 }
func NewAside(db *storage.Storage, committee int) *Aside
func (a *Aside) Add(data []byte, info VertexInfo) bool       // false once the producer's share is full
func (a *Aside) FillFrom(ctx context.Context, from uint64, sources *SourcePool) error
func (a *Aside) Drain(fn func(data []byte)) error            // by round, then forgets
```

- Kept under `aside/` + round + hash. The share of a producer is the larger of 16 MiB and 2,000 × 128 bytes × committee size: a parent link takes about 100 bytes and an honest vertex cites the whole committee.
- `FillFrom` asks for whole rounds from `causalFloor(cut + 1)`, skips what the applied list names, and keeps going until it meets what gossip brings.
- It returns `ErrRoundLost` when every source answered and none gave a single vertex of a round.

- [ ] **Test:** a vertex with a false signature, from a stranger, or in another form is not kept. A producer that signs without end fills its share and nobody else's. A lost round is reported, a round whose vertices cite an invented parent is not. What was set aside survives a restart.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A joining node keeps the rounds that follow its cut`

### Task 16: An applied vertex is a parent without a body

**Files:** Modify `internal/consensus/applied.go`, `validate.go` (`validateParentLink`), `admissible.go` (`parentProducers`), `anchor.go` (the walks), `internal/consensus/store.go`. Create `internal/consensus/applied_parent_test.go`.

**Interfaces produced:** `func (d *DAG) parentAt(hash Hash) (round uint64, producer Hash, ok bool)`, which looks in the store, then in the applied list. Both readers of a parent go through it.

- This is where this design meets the common depth: the test file states both rules, and its author runs it past whoever owns the depth rule before the batch is closed.
- A body that arrives later for a listed vertex is stored and stays applied. A walk stops at a listed vertex. The answer to a range request says nothing of the bodies this node lacks, and the asker's sweep already moves to another peer.

- [ ] **Test:** a node with full history and one that has only the applied list decide the same 200 rounds, over 20 seeds, with skipped rounds, late vertices and a vertex of the cut's own round that nobody had applied. No vertex is applied twice when the missing bodies arrive one by one. A vertex that cites a listed parent at the wrong round is refused.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A vertex applied before the cut counts as a known parent`

### Task 17: Integration, the new way to join

**Files:** Create `cmd/node/join.go`, `cmd/node/join_test.go`. Modify `cmd/node/sync.go` (`runJoin`, `performSync` and what they call go away), `cmd/node/checkpoint.go`, `cmd/node/resume.go`, `internal/provable/keeper.go`, `internal/events/sync.go`.

**Interfaces produced:** `func (n *Node) adopt(cut sync.ProvenCut) error`.

- The sequence is the one of the spec, section 6. `adopt` rebuilds the leaves from the stored data, compares the state root, then writes the commit cursor, the applied flags and the adoption mark, and deletes `m:syncing`, in one durable write.
- The node goes live when a quorum of the committee of a later round, taken from the adopted state, signs its own two roots.
- A start that finds `m:syncing` as joining resumes the join whatever the flags say, and refuses to do anything else. As diverged, it still refuses to run (Task 21).
- The node changes cut for the three reasons of the spec. Each pass logs what is left to fetch.
- Event `sync.cut.adopted` with `round` and `state_root`.

- [ ] **Test** `TestJoinerRefusesFalseBalance`: the reported attack, one coin changed by a relay under a genuine trust checkpoint. With that relay alone the join fails and nothing is adopted; with an honest source beside it, it succeeds with the genuine balance.
- [ ] **Test:** the node killed at each step finishes at its next start. A disk that fills up stops it with the storage error, and it resumes. A cut that expires twice during the download still ends. A state above 16 MB joins. After the join, the node signs the same state root as its source for 100 rounds, across an epoch boundary.
- [ ] **Run** the unit suite, commit, then `TestScenarioJoining`, `TestScenarioListener` and `TestScenarioColdRestart`, three passes each.
- [ ] **Commit:** `A node joins on proven state only`

---

## Batch 5: what the old path leaves, and replicated objects

### Task 18: The old snapshot goes away

**Files:** Delete `internal/sync/snapshot.go`, `internal/sync/manager.go`, `internal/sync/buffer.go`, `internal/sync/protocol.go`, `types/snapshot.fbs` and its generated files, with their tests. Modify `cmd/node/handlers.go`, `internal/network/messages.go`, `internal/consensus/regime_sync.go`, `internal/consensus/store.go`, `internal/events/catalog.go`, `internal/storage/storage.go`.

- Also removed: `GetSnapshot`, `ExportConsistentCut`, `CheckSnapshotWindow`, the import options of the DAG, `Storage.Replace` if nothing else calls it, the 10 second loop.
- Breaking events, called out in the commit: `sync.snapshot.created` and `sync.snapshot.applied` are gone.
- What a deleted test protected and nothing else covers moves to the new path. The commit body lists these tests.

- [ ] **Run** `go vet ./...`, the unit suite, and a search for the removed names in the code, the harness and the documents. Expect no hit outside the specs and plans.
- [ ] **Commit:** `The single-message snapshot is gone`

### Task 19: Objects held by a quorum only

**Files:** Create `cmd/node/missing_objects.go`, its test. Modify `cmd/node/epochobjects.go`, `cmd/node/clienthandlers.go`, `internal/aggregation/handler.go`.

**Interfaces consumed:** `attestedHash` and `fetchAttested` of `cmd/node/epochobjects.go` (#35).

**Interfaces produced:** `func (n *Node) fetchMissingObjects(ctx context.Context)`, started when the node goes live.

- Reads the leaves with a replication above zero, the epoch and the frozen holder sets from the adopted state, and lists the objects this node must hold and does not hold at the version of the leaf.
- A body is stored when a quorum of holders attests its hash at that version. Otherwise the object stays listed, is asked for again with growing pauses, and its new version replaces it in the list when it changes.
- For a listed object, the node answers that it does not have it, and never signs an attestation.

- [ ] **Test:** a fresh node owes nothing before the boundary that seats it. One lying holder does not get its copy accepted. An object without a quorum lets the join finish, is never attested, and is fetched once the holders are back.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A node says which objects it lacks, and keeps asking`

### Task 20: Integration, hostile sources on a cluster

**Files:** Create `test/scenarios/scenario_provable_join_test.go`. Modify `test/harness/node.go`, `test/harness/options.go`, `test/TESTING.md`.

- [ ] **Scenario** `TestScenarioProvableJoin`, with a cut interval of 20 rounds: a joiner given a relay that falsifies a balance and an honest node goes live with the genuine balance, and its journal holds `sync.source.refused`. A joiner given the relay alone never becomes ready. A joiner killed twice during its download finishes. A node that joined serves the next one. A replicated object whose holders are stopped does not prevent a join.
- [ ] **Run** three passes, with `TestScenarioJoining`, `TestScenarioObjects` and `TestScenarioEpochs`.
- [ ] **Commit:** `Scenario: a node joins among liars`

---

## Batch 6: returning over an existing directory (complex: `model: opus`)

### Task 21: What a returning node keeps

**Files:** Create `internal/sync/readopt.go`, its test. Modify `internal/sync/descent_apply.go`, `cmd/node/join.go`, `internal/consensus` where the last signed round is restored.

- Before the descent, `RebuildLeaves` computes every leaf from the data beside it. That is what lets a directory marked as diverged start again: from here on it takes this path instead of refusing to run.
- Kept: the record of the last signed round, the bodies of replicated objects whose version matches their leaf, the node's own object signatures for those versions. Dropped with the adoption, in the same write: `v:`, `r:`, `vc/`, `vq/` and the round indexes.
- The last signed round is the highest of its own record, its own stored vertices, and its own entries in the applied list.

- [ ] **Test:** two balances altered on disk and one spent: the node stops, and its next start repairs both and downloads nothing but their two groups. A validator that lost its directory never signs a round the applied list shows it signed. A replicated body at an old version is not kept.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A returning node repairs what differs and keeps what is its own`

### Task 22: Knowing when to return this way

**Files:** Modify `cmd/node/resume.go`, `cmd/node/judge.go`, and their tests.

**Interfaces produced:** `func (n *Node) returnJudge() (Judge, error)`, the committee of the last decided round, read from storage before anything is written.

- At start, a node with an adopted state asks for the newest cut. It takes this path when `m:syncing` is set, or when that cut is further above its cursor than the rounds its peers keep. Otherwise, or when nobody answers, it resumes as today: a whole network that restarts must not wait for a cut.
- When no answer satisfies its judge because more than a third of that stake is gone, it stops with reason `committee_too_old` and says that the operator must give a recent committee. The longest absence allowed follows the decision recorded in the spec.

- [ ] **Test:** each branch above, with the marks and the messages. A cluster where every node restarts goes on without any cut.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A node back after a long absence takes the proven state`

### Task 23: Integration and documents

**Files:** Modify `docs/WHITEPAPER.md` (sections 5, 11, 12, 13), `docs/ROADMAP.md`, `test/TESTING.md`, `site/` where it quotes a changed claim. Create `test/scenarios/scenario_return_test.go`.

- [ ] **Scenario** `TestScenarioReturn`: a validator stopped for longer than its peers keep rounds comes back over its directory, holds its seat and never signs a round twice. A validator whose balance was altered on disk stops, restarts and agrees again.
- [ ] **Whitepaper:** the state root and what each root is for; "Snapshot and synchronization" written again; what a joiner still trusts; the measured costs, taken again on the final code with 10,000 and 1,000,000 objects. No sentence says that nothing Merkle-shaped travels.
- [ ] **Run** the unit suite, commit, then the new scenarios and `TestScenarioColdRestart`, three passes each.
- [ ] **Commit:** `A returning node, and the documents that describe it`
