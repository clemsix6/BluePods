# Provable state: implementation plan

> **For agentic workers:** execute one task at a time, test first. One task is one commit. Never amend, rebase or move `HEAD`. The spec wins over this plan; report any contradiction instead of choosing.

**Goal:** a node that receives the state checks every byte of it against what a stake quorum signed, before using any of it, whatever the size of the state.

**Architecture:** a new package `internal/provable` watches what each round writes, keeps a tree over leaves that live in storage, and gives one state root per round. Producers sign it in a new header field. Every 500 rounds nodes keep a cut, served in chunks that a joiner checks on arrival.

**Tech stack:** Go, Pebble through `internal/storage`, FlatBuffers for the vertex, BLAKE3, zstd.

**Spec:** `docs/superpowers/specs/2026-12-26-provable-state-design.md`.

## Where the code starts from

| Needed before | What must be in `main` |
|---|---|
| Batch 1 | nothing |
| Batch 2a | #23, #32, #48, #17, #19, #28, #31, #40 |
| Batch 2b | #54, which rewrites the epoch state that Task 5 encodes |
| Batch 3 | the vertex format of the transaction line, #33, the three-round commit and common depth of #16, and the end of a node's early registration of itself |
| Batch 4 | #27 with its fuzz targets, #55 |
| Batch 4 | #83, whose format number the requests carry |
| Batch 6 | nothing more |
| Batch 7 | the content hash design (`2026-12-26-content-hash-in-state-design.md`): Task 24 accepts a body by its hash alone. That design, and the draw it rests on, are built between batches 6 and 7, so this plan is delivered in two halves. Until batch 7, a node that diverged can only be recreated. The erasing of old rounds waits for it, not the other way round |

- Batch 3 is written against the vertex format of the transaction line (its batch 6): the header, its signature and the body travel as separate bytes, and `internal/vertex` is the only place that reads or writes a header.
- The names `causalFloor`, `storageFloor` and `CheckSnapshotWindow` come from the common depth plan. If the merged code differs, follow the code and report it.
- Other designs add entries to the record (spec, section 4). One that lands before batch 2b is listed by Task 5. If it lands later, its own change does: a name the record does not know stops the round.
- **Imports.** `internal/index` holds the pure types and hash rules, so that `internal/network` and `pkg/client` never pull storage in. `internal/provable` imports `index`, `storage`, `attest` and `types` only: tests inside `internal/consensus` use it, so it can import neither `consensus` nor `state`, and reads the stored form of `t:` and `d:` itself.

## Global constraints

- Cut interval: 500 rounds, `cut_interval` in the network file, accepted from 1 to 500. A node keeps the last 10 cuts in memory, and 1 in 10 on disk.
- Answer limit: 1 MiB before compression. A request names 256 prefixes at most, sorted, none inside another. A judge has 1,000 members at most, keys strictly increasing.
- Groups of at most 16 leaves below the levels kept in memory.
- Rounds set aside: room for 2,000 rounds, shared equally between producers.
- Common depth D = 50 rounds, read from the consensus constant, never copied.
- Everything a round writes to shared state goes through `storage.Ledger`.
- A new state mutation gets an `internal/events` constructor. A renamed event is called out in its commit as breaking.
- Every batch leaves a node that works, joining included.
- Unit tests run with `-race` and a bounded `-timeout`, in the foreground. Cluster scenarios run after the commit.
- Go rules of the repository: every function documented, short functions, files under 400 lines, comments that state intent and never a value.

## Review focus

What the spec implies without a test, most likely first. Each line has its test in the task named.

- The disk fills up during a join: the node stops with the storage error, and resumes the download at its next start (Task 22).
- Every source is honest but slow, and cuts expire one after the other: each pass keeps what the previous one proved, and the log says how much is left (Task 22).
- A source that does not know the new requests, or refuses because of its rate limit: the first is dropped, the second is waited for, and neither is reported as a liar (Task 19).
- A node joins a network that has just started: the first decided round is a cut, so it does not wait for 500 rounds (Task 13).
- A node is killed between a cut and the next round: it still names that cut, with the same root as the others (Task 13).

---

## Batch 1: the tree (complex: `model: opus`)

One task, which nothing else waits for. Its tests are its integration: batch 2b is the first to use it.

### Task 1: A tree over leaves kept in storage

**Files:** Create `internal/index/stored_tree.go`, `internal/index/stored_prefix.go`, `internal/index/stored_tree_test.go`.

**Interfaces produced:**

```go
type Prefix struct { Key [32]byte; Depth uint16 }            // Depth in bits; the bits past it are zero
type StoredLeaf struct { Key, ValueHash [32]byte; Size uint32 }
type LeafSource interface { Leaves(under Prefix, fn func(StoredLeaf) error) error } // in key order
type SubtreeKind uint8                                       // SubtreeEmpty, SubtreeLeaf, SubtreeNode
type Subtree struct { Kind SubtreeKind; Hash [32]byte; Size, Leaves uint64 }

func BuildStored(src LeafSource) (StoredTree, error)
func (t StoredTree) Update(src LeafSource, changed [][32]byte) (StoredTree, error)
func (t StoredTree) Root() [32]byte
func (t StoredTree) Under(src LeafSource, p Prefix) (Subtree, error)
func SubtreeRoot(p Prefix, leaves []StoredLeaf) ([32]byte, error)
func FoldChildren(p Prefix, children [16]Subtree) ([32]byte, error)
```

- `StoredTree` is immutable: `Update` returns a new version that shares what did not change. The zero value is the empty tree.
- `leafHash`, `internalHash` and `defaultHashes` of `smt.go` are reused. The position of a leaf is its key, not the hash of its key. A subtree with a single leaf has the hash of that leaf, at any depth.
- `FoldChildren` gives the hash of `p` from its 16 subtrees four levels down. It computes the hash of an empty child from its depth and never reads the one announced: a source that hides a full subtree behind the word empty is caught at once. A depth past the end of the key is refused.
- `src` given to `Update` already holds the new leaves. A key that is no longer there is a removal. A changed key that `changed` does not name goes unnoticed.
- `Under`, `SubtreeRoot` and `FoldChildren` take depths that are multiples of 4. A `LeafSource` is asked for any depth, to the bit: groups are split one bit at a time. All of them refuse leaves outside the prefix or out of order.
- `Under` on an old version needs the leaves of that version: a cut gives it its own storage snapshot. Another source can give a wrong answer without an error.

- [x] **Test** `TestStoredTreeMatchesReference`: 5,000 random insertions, changes and removals over 2,000 keys, in batches of 1 to 200; after each batch the root equals the one of a recursive reference written in the test from the spec's rules alone, and equals `BuildStored` over the same leaves.
- [x] **Test** `TestStoredTreeOldVersionKeepsItsRoot`: a version kept aside still answers `Under` with its own hashes after 50 updates.
- [x] **Test** `TestStoredTreeUpdateIsLocal`: in a tree of 10,000 leaves, changing one reads 32 leaves at most and hashes 100 nodes at most, counted by a wrapper around the source and by `readHashCount`. Growing from 0 to 10,000 leaves then shrinking back to 0 leaves no level in memory.
- [x] **Test** `TestSubtreeRootRefuses`: a leaf outside the prefix, two leaves in the wrong order, a repeated key.
- [x] **Test** `TestFoldChildrenMatchesUnder`: for random trees and prefixes, folding the 16 subtrees four levels down gives the hash of the prefix, including when a single leaf remains. A leaf announced as a node never makes a wrong state pass: it changes the fold, or leaves the hash of the child as it was.
- [x] **Test** `TestFoldChildrenRefuses`: a full subtree announced empty with its true hash gives another hash. A prefix with no room for 16 children is an error.
- [x] **Run** `go test ./internal/index -race -run 'TestStored|TestSubtree|TestFold' -timeout 5m`, expect FAIL, implement, expect PASS.
- [x] **Commit:** `A tree over leaves that stay in storage`

---

## Batch 2a: what every node knows (complex: `model: opus`)

Two tasks that change what a round writes. Each is wired into the commit path as it lands. The review of batch 2b reads them too.

### Task 2: Every remembered transaction has a status

**Files:** Create `internal/consensus/tx_status.go`, `internal/consensus/tx_status_test.go`. Modify `internal/consensus/committed_txs.go`, `internal/consensus/commit.go` (`executeTx`, `shouldExecute`), `internal/consensus/ops.go` (`commitDeclaredOps`), `internal/consensus/epoch.go`, `internal/events/tx.go` and its callers, `internal/sync/snapshot.go`, `internal/sync/fingerprint.go`, `test/harness/invariants_transactions.go`, `test/TESTING.md`.

**Interfaces produced:**

```go
type txStatus byte                                           // 1 refused, 2 succeeded, 3 failed, 4 entrusted; any other byte is invalid
func (ot *objectTracker) setStatus(validUntil uint64, txHash Hash, status txStatus)
func (d *DAG) runByEveryone(tx *types.Transaction) bool      // creates an object, modifies nothing, or modifies a singleton named by its ID
func TxCommitted(tx, vertex [32]byte, round uint64, success bool, reason, status string) // package events: one more attribute
```

- The status is the byte already stored as the value under `c:`. `markCommitted` writes refused, and each later way out writes its own over it, in the same ledger round: a crash keeps both or neither.
- `runByEveryone` reads the transaction and the replications of the tracking entries, which every node has and which `checkAttachedObjects` has matched with the attached copies. Nothing else. `shouldExecute` becomes "run by everyone, or this node holds one of them", so the two cannot drift apart. `buildReplicationMap` stays: the fees read it. When `runByEveryone` is false the status is entrusted, on a holder too, whatever its pod answered.
- It is not `executedByAll`, which answers for a declared deletion: that one wants every mutable object to be a singleton. Say so in both comments.
- Declared operations are applied by every node: succeeded, or refused when the list is rejected.
- `forgetCommitted` drops the epoch before the one that ends, not the one that ends. Nothing at the end of epoch 0: there is no epoch before it, and one less than zero would name keys outside the family. The dates alone already refuse a replay.
- The snapshot carries the byte after each key. An entry whose byte is not a status refuses the snapshot. The format number goes up.
- A second arrival of a remembered transaction, refused as `duplicate`, never touches its status. Its event has an empty one, like that of a transaction that is not remembered. The `success` attribute keeps its meaning, which is local: `TESTING.md` says which of the two to compare between nodes, and the harness compares the status: `protocolVerdict` takes every `execution_error` for an accepted transaction today.
- `TestShouldExecuteNotHolder` names an object nobody tracks, which now counts as a singleton: it tracks one first.
- **As built:** `shouldExecute(tx)` no longer takes the attested transaction and lives in `tx_status.go`, with `recordStatus`, which writes a status and gives its name to the event.

- [x] **Test** `TestStatusPerOutcome`: one case per way out of `executeTx` and `commitDeclaredOps`, the ones that remember nothing included.
- [x] **Test** `TestHolderAndStrangerWriteOneStatus`: a transaction that modifies only replicated objects, a pod that fails, one node that holds them and one that does not: same bytes under `c:`. Red if a holder writes the result it saw.
- [x] **Test** `TestStatusOutlivesItsLastEpoch`: a transaction applied in the last round of its last epoch still has its status during the whole next epoch, and is gone after it. A replay is refused all along. The end of epoch 0 forgets nothing.
- [x] **Test:** a joiner has the status bytes of its source. The crash test history covers a transaction of each status.
- [x] **Run** `go test ./internal/consensus ./internal/sync ./internal/events -race -timeout 9m`, FAIL, implement, PASS.
- [x] **Commit:** `Every remembered transaction has a status`

### Task 3: What every node knows of a replicated object

**Files:** Create `internal/consensus/tracked.go`, its test. Modify `internal/attest/hash.go`, `internal/state/state.go` (`applyCreatedObjects`, `applyUpdatedObjects`), `internal/consensus/tracker.go`, `dag.go` (`TrackObject`), `commit.go`, `ops.go`, `cmd/node/aggregation.go`, `types/snapshot.fbs` and its generated files, `internal/validation/shapes.go` if it exists by then, `internal/sync/snapshot.go`, `internal/sync/fingerprint_hash.go`, and their tests.

**Interfaces produced:**

```go
func ContentHash(kind types.ObjectKind, content []byte) [32]byte // package attest: blake3(kind (1) || content)
type tracked struct {                                        // package consensus: one tracking entry
	version uint64; replication uint16; fees uint64; parentKind byte; parent Hash; childCount uint32
	contentHash Hash; createdAt, updatedAt, draw uint64; drawEpoch uint32 // replicated objects only
}
func (t tracked) encode() []byte
func decodeTracked(value []byte) (tracked, error)            // refuses any length but the exact one
func (d *DAG) TrackObject(id [32]byte, version uint64, replication uint16, fees uint64, parentKind byte, parent, contentHash [32]byte)
func (d *DAG) SetContentHash(id, hash [32]byte)              // called by the state layer when a pod changed a replicated object
func (s *State) SetOnContentChanged(fn func(id, hash [32]byte)) // package state: wires it, beside the callback of a creation
```

- The last five fields take 60 bytes at the end of the entry, there exactly when the replication is above zero. The dates and the draw stay at zero: nothing fills them yet, and the designs that do find their place ready.
- The tracker reads and writes whole entries, so that changing one field cannot lose another. An entry that does not decode means a damaged directory: the node stops, as it does for a failing disk, and names the object.
- `applyCreatedObjects` computes the content hash before it asks whether this node holds the object, and gives zeros for a singleton. `applyUpdatedObjects` gives the hash of the kind it keeps and of the content the pod returned, for each replicated object.
- An entrusted call sets to zero the hash of every replicated object it references mutably, on every node, whatever the pod answered: a node that did not run it cannot tell a failure from a change. A holder that runs it must not write the hash it computed: `executeTx` asks `runByEveryone` once, before the execution, and `SetContentHash` does nothing during an entrusted call, nor for an object without an entry. `advanceVersions` also serves declared operations, which keep the hash. The content hash design writes it back later, when the call is settled.
- A call that every node runs keeps the hash of the objects its pod does not return, and all of them when it fails. A declared operation keeps it, as does a new or lost child.
- The hash comes from the entry and from what the pod returned, never from the stored body: a node that is not a holder may have an old one.
- `ObjectTrackerEntry` gains the five fields, and the convergence fingerprint covers them: it lists its fields by hand.
- The snapshot carries the 60 bytes as they are until Task 23 removes it. An import refuses any other length: today a hash of a wrong length becomes zeros.
- **As built:** `storage.StopOnDamage(err)` stops the node on an entry that does not decode: use it for any damaged shared entry. The tracker has one writer, `update(id, change)`, which reads the entry, applies the change, writes it whole and moves the child counts. The snapshot carries the 60 bytes as one field, `replicated_fields`, through `ReplicatedFields` and `SetReplicatedFields` of `ObjectTrackerEntry`. `sync.ExtractTrackerEntries` returns an error, and refuses an ID or a parent of another length too.
- `types/generate.sh` swaps two `use` lines of `pods/pod-sdk/src/podio_generated.rs`: leave that file as committed.

- [x] **Test** `TestContentHashOutlivesATransfer`: a holder and a node that holds nothing write the same entry at the creation, then after a transfer, a reparent, a child gained and lost, a refused transaction and a refused list of operations: the hash stays, and it is the one of the kind and content the holder stores.
- [x] **Test** `TestContentHashFollowsAPodEveryoneRuns`: a transaction that modifies a singleton and two replicated objects, of which the pod returns one: that one has its new hash and the other keeps its own, on both nodes. When the pod fails, both keep theirs. A singleton never has one.
- [x] **Test** `TestContentHashUnknownWhileEntrusted`: a transaction that modifies only replicated objects, a pod that succeeds then one that fails: zeros on both nodes. Red if a holder writes what it computed.
- [x] **Test** `TestTrackedEntryHasOneLength`: an entry of each kind, cut or lengthened by one byte at a time, is refused. The round trip keeps every field, enumerated by reflection. It replaces the test of the old short entries in `tracker_test.go`.
- [x] **Test** `TestReservedFieldsSurvive`: an entry whose five fields are all set, taken through a version, a parent, a child gained and lost, a new content hash, a snapshot written and read, and the fingerprint of two nodes that differ by one of them. Nothing fills these fields yet, so no other test would see them lost.
- [x] **Test:** a joiner has the tracking entries of its source, byte for byte.
- [x] **Run** `go test ./internal/attest ./internal/state ./internal/consensus ./internal/sync ./cmd/node -race -timeout 15m`, FAIL, implement, PASS. Then `TestScenarioObjects` and `TestScenarioJoining` once each, after the commit.
- [x] **Commit:** `Every node knows what a replicated object holds`

---

## Batch 2b: the root of the state (`review`, complex: `model: opus`)

Marked `review` because every later batch builds on this definition of the root, and a wrong one still compiles and still agrees with itself. The review is given the commits of Task 1 and of batch 2a too, and reads them again with these.

### Task 4: What is shared, what is derived, what is local

**Files:** Create `internal/index/state_root.go`, `internal/provable/families.go`, `internal/provable/leaves.go`, their tests. Modify `internal/storage/ledger.go`, `internal/storage/ledger_test.go`.

**Interfaces produced:**

```go
// package index
type Section uint8                                           // SectionNone, SectionObjects, SectionDomains, SectionTransactions, SectionRecord

// package storage
type Change struct { Key, End []byte }                       // End is set for a range deletion only
func (l *Ledger) Changes(fn func(Change) error) error        // what the open round wrote, in order

// package provable
type Class uint8                                             // Proven, Named, Derived, Local
func Classify(key []byte) (class Class, section index.Section, known bool) // SectionNone unless the key is in a section
func RebuildLeaves(db *storage.Storage) error                // drops the leaf family, computes it again, ends with l:ready
```

| Keys | Class |
|---|---|
| `o:` `t:` | Proven, objects |
| `d:` | Proven, domains |
| `c:` | Proven, transactions |
| `m:` followed by a name of the record, listed in Task 5 and written here | Proven, record |
| `m:time`, the time of the last decided round, 8 bytes in milliseconds, absent until the object dates design writes it | Proven, by the root itself, in no section |
| `l:` the stored leaves, and `l:ready` once they are complete | Derived |
| `vc/`, `m:commitCursor`, `m:latestRound` | Derived |
| `v:` `r:` `vq/` `fault/` `objsig:` `signed/` (the last round signed, #16), `m:commitFloor` while it exists, `m:stateAdopted`, `m:syncing`, `aside/` | Local |
| Nothing yet. What a proven entry names by its hash: the content hash and transaction line designs bring theirs | Named |
| Anything else, an unlisted `m:` name included | Unknown |

- Leaf of an object, hashed as one string: version (8 bytes), replication (2), deposit (8), parent kind (1), parent (32), child count (4), content hash (32), creation date (8), date of the last change (8), draw (8), epoch of the draw (4), integers big-endian. They come from `t:`. For a singleton, the content hash is `attest.ComputeObjectHash` of its body, and the last four are zeros.
- A stored body without a `t:` entry has a leaf only when the body itself has a replication of zero: that is a delegation position, and its tracking fields are zeros. A replicated body without an entry is a leftover: former holders keep their copies, and a node that did not execute a deletion keeps the body. It has no leaf.
- Leaf of a domain: `index` domain leaf bytes, under `blake3(name)`. Leaf of a transaction: its status byte, read from `c:` itself. A joiner refuses a leaf whose byte is not a status.
- The `LeafSource` over `l:` and the one over `c:` compute the bounds of a prefix to the bit, not to the byte.
- `l:` record: `l:o` + object ID or `l:d` + position, then value hash (32), size (4), and the name for a domain. The size counts the leaf value, its key, and the body of a singleton.

- [ ] **Test** `TestEveryKeyIsClassified`: runs the history of `round_crash_fixture_test.go`, inside `internal/consensus` where that fixture lives, scans the whole storage, and fails on any key `Classify` does not know. The table above is checked entry by entry.
- [ ] **Test** `TestLeafCoversEveryField`: one object, one domain, one delegation position; changing any single field listed above changes the leaf. Tracking entries and domains are written by their own packages, so a change of their stored form fails here. The test enumerates the fields of `types.Object` by reflection over its accessors, so a field added later fails it until it is covered.
- [ ] **Test** `TestReplicatedLeafIgnoresBody`: a holder, a node without the body, and a node with an old version of it compute the same leaf, with a content hash and while it is zero. Once the object is deleted, the one that still has the body has no leaf either.
- [ ] **Test** `TestLeafSourceBounds`: for every depth from 0 to 256, the source returns exactly the leaves whose key starts with the prefix, the last key of a range and keys full of ones included.
- [ ] **Test** `TestLedgerChanges`: a set, a deletion, a range deletion with both bounds, in order; nothing outside a round.
- [ ] **Run** `go test ./internal/provable ./internal/storage -race -timeout 5m`, FAIL, implement, PASS.
- [ ] **Commit:** `Every key is declared shared, derived or local`

### Task 5: The record, one encoding for everyone

**Files:** Create `internal/provable/record.go`, its test. Modify `internal/index/state_root.go`, `internal/consensus/epoch_persist.go`, `internal/consensus/epoch_accumulators.go`, `internal/state/supply.go`, and their tests.

**Interfaces produced:**

```go
// package index
type RecordEntry struct { Name string; Hash [32]byte }
func RecordRoot(entries []RecordEntry) [32]byte

// package provable
func RecordEntries(src Reader) ([]index.RecordEntry, error)  // sorted by name
func SplitEntry(name string, value []byte) []Piece           // Piece{Name string; Data []byte}
```

- Entries are the values stored under these `m:` names, byte for byte: `supply`, `coins_total`, `issuanceRate`, `currentEpoch`, `epochHolders`, `prevEpochHolders`, `producedMembers`, `eligibleHolders`, `prevEligibleHolders`, `nextEligibleHolders`, `liveValidators`, `epochFees`, `epochRoundsProduced`, `epochAdditions`, `pendingRemovals`, and `committedMembers` and `strictStartRound` while they exist. Task 8 adds `applied/`, Task 13 adds `lastCut`. `anchorClock` is listed too, 8 bytes in milliseconds: the clock signed by the last anchor, absent until the object dates design writes it.
- The committee of the next epoch is not an entry: it is the current one, or none before the first boundary.
- `RecordRoot` is `blake3("bluepods/state/record/v1" || count (4) || for each: name length (2), name, hash)`. A value above 1 MiB becomes pieces named `name#0`, `name#1` and so on. A name is printable ASCII, and `#` appears in no other one: a round inside a name is written as 16 hexadecimal digits, never as raw bytes, which could contain a `#` and keep the same order.
- Every decoder takes the whole value or returns an error, trailing bytes included. An entry that does not decode stops the node at its start, with its name in the message.
- Every encoder of a set sorts by key. Lists whose order decides something keep it: say which in the encoder's comment.

- [ ] **Test** `TestRecordEncodingIgnoresArrivalOrder`: two DAGs that learn the same members, additions and holders in two orders write the same bytes for every entry.
- [ ] **Test** `TestWaitingLineKeepsItsOrder`: more additions than the cap; the order decides who is seated, survives the encoding, and is the same on two nodes.
- [ ] **Test** `TestDamagedEntryStopsTheStart`: every entry of a node with members, delegations, additions and removals waiting, cut at every length and lengthened by one byte, is refused by its decoder. A node started on one of them stops and names it. The entries come from the list above, so a new one is covered as soon as it is listed.
- [ ] **Test** `TestSplitEntry`: 1 MiB, 1 MiB + 1 byte, empty. Round 35, whose last byte is a `#`, has a valid name and sorts between 34 and 36.
- [ ] **Run** `go test ./internal/provable ./internal/consensus -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `Shared epoch state has one encoding`

### Task 6: One root per decided round

**Files:** Create `internal/provable/keeper.go`, `internal/provable/roots.go`, their tests, `internal/consensus/state_root.go`, `internal/consensus/state_root_test.go`. Modify `internal/index/state_root.go`, `internal/consensus/commit.go` (`commitNextRound`), `internal/consensus/dag.go`, `internal/consensus/round_crash_test.go`.

**Interfaces produced:**

```go
// package index
type StateRoots struct { Objects, Domains, Transactions, Record [32]byte }
func (r StateRoots) At(round, time uint64) [32]byte          // the formula of the spec, section 4
type EpochRoot struct { Epoch uint64; Root [32]byte }
func TransactionsRoot(epochs []EpochRoot) [32]byte           // "bluepods/state/transactions/v1", sorted by epoch

// package provable
func OpenKeeper(db *storage.Storage) (*Keeper, error)        // builds the trees from l: and c:
func (k *Keeper) CloseRound(round uint64) [32]byte           // inside the open ledger round, last write before it closes
func (k *Keeper) RootAt(round uint64) ([32]byte, bool)       // as far back as the index history
type Detail struct { Time uint64; Sections index.StateRoots; Record []index.RecordEntry }
func (k *Keeper) DetailAt(round uint64) (Detail, bool)       // as far back as the anchor window

// package consensus
type StateKeeper interface { CloseRound(uint64) [32]byte; RootAt(uint64) ([32]byte, bool) }
func (d *DAG) SetStateKeeper(k StateKeeper)                  // before Start
```

- `commitNextRound` calls `CloseRound` after `advanceCommitCursor` and before the ledger commits, never for a stalled round.
- The time of the round is read from `m:time`, zero when it is absent. The object dates design writes it in the same round, before `CloseRound`.
- `CloseRound` reads `Changes`, maps each proven key to its leaf, rewrites those leaves in the same round, and updates the trees. A range deletion is accepted when it covers whole epochs of `c:`, or when both bounds are in one family that is not proven: nodes will erase old rounds that way. An unknown key, or any other range deletion, stops the node the way a failing disk does, with reason `undeclared_state`.
- The trees of a large round are updated on several cores: `StoredTree.Update` splits the work between the subtrees of its first levels, and a `LeafSource` can be read from several goroutines. Below a few dozen changes it stays on one. The root is the same either way.
- `OpenKeeper` calls `RebuildLeaves` when `l:ready` is missing: after genesis, after a join, and after a crash in the middle of either. On a node that was stopped, it gives back `RootAt` for its last decided round.
- The keeper reads the state when it opens, then only what rounds write. So it opens **after** the genesis is seeded and **before** `Start`, and from there nothing writes a proven key outside a round, replicated bodies excepted.

- [ ] **Test** `TestIncrementalRootMatchesReference`: over the crash test history, after every round, the keeper's root equals one computed from the storage alone by a reference in the test that shares no code with the keeper.
- [ ] **Test** `TestFailedPodKeepsOneRoot`: a holder and a node that holds nothing, a transaction that modifies only replicated objects, a pod that fails: the same root on both, at that round and the next. Red with two statuses.
- [ ] **Test** `TestStoredTreeUpdateOnSeveralCores`: the random history of Task 1 with batches of 1 to 5,000 changes, `-race`: the same root as on one core, and an error of the source comes out whole.
- [ ] **Test** `TestTimeIsInTheRoot`: two states that differ by `m:time` alone have two roots, and a restarted node finds its own again.
- [ ] **Test** `TestStatusWrittenOver`: an entrusted status replaced by an outcome in a later round changes the root as the reference says, and older versions of the tree still give the old one. A status written in the round that also forgets its epoch leaves nothing behind.
- [ ] **Test** `TestSameRootInAnotherArrivalOrder`: two nodes fed the same vertices in two orders agree on every round, epoch boundaries included.
- [ ] **Test** `TestRootSurvivesRestart`: the crash test kills the node after every write; its root after the restart equals the one of a node that never stopped.
- [ ] **Test** `TestUndeclaredWriteStopsTheNode`: an unknown family, an unlisted `m:` name, a range deletion over `o:`, one that starts in `r:` and ends in `t:`. A range deletion inside `r:` changes no root.
- [ ] **Run** the unit suite with `-race`. Then compare the time per round with and without the keeper on the crash test history, and write both numbers in the PR.
- [ ] **Commit:** `Every decided round has one root for the whole state`

### Task 7: Integration, the same root on every kind of start

**Files:** Modify `cmd/node/init.go`, `cmd/node/sync.go` (`initSyncedConsensus`), `cmd/node/resume.go`, `types/snapshot.fbs` and its generated files, `internal/sync/snapshot.go`, `internal/consensus/regime_sync.go`. Create `cmd/node/state_root_test.go`.

- The three ways to start call `OpenKeeper` and `SetStateKeeper` right before `Start`.
- Until batch 5, nodes keep joining from the snapshot, which carries only part of the record. It gains the whole record, as (name, value) pairs read in the same consistent cut, written as they are in the same `Storage.Replace`. They replace the fields that carried the same values. The time of the round, which is not in the record, goes with them. Task 23 removes it with the rest.
- These pairs come from a source nobody has checked yet, so a snapshot that names anything `Classify` does not put in the record, or the same name twice, is refused whole. Otherwise a source could write the adoption mark itself, and a refused join would resume at the next start as if it had been accepted.
- The commit cursor of the snapshot is written in that same `Storage.Replace`: `OpenKeeper` reads there which round the state is at. Without the adoption mark, it makes nothing resume.

- [ ] **Test** `TestGenesisCoinIsInTheRoot`: the first root of a founder counts the genesis coin, and a restart before and after its first decided round changes nothing.
- [ ] **Test** `TestJoinerHasTheRootOfItsSource`: a node joined from a snapshot, whose time is not zero, has the root of its source at the cut and at each of the 100 rounds that follow, skipped ones included, across an epoch boundary, with more additions waiting than the cap allows.
- [ ] **Test** `TestSnapshotRecordIsOnlyTheRecord`: `stateAdopted`, `commitCursor`, an unknown name and a repeated one are each refused, nothing is written, and the next start joins again.
- [ ] **Run** the unit suite, commit, then `TestScenarioJoining` and `TestScenarioColdRestart` once each.
- [ ] **Commit:** `Every node computes the state root, however it started`

---

## Batch 3: the root is signed (`review`, complex: `model: opus`)

Marked `review` because it changes the bytes every validator signs.

### Task 8: The vertices already applied

**Files:** Create `internal/consensus/applied.go`, its test. Modify `internal/consensus/commit.go`, `internal/provable/record.go`.

**Interfaces produced:**

```go
type appliedVertex struct { round uint64; producer, hash Hash }
func (d *DAG) markApplied(decided uint64, vertices []appliedVertex) // writes the entries of the round being decided
```

- `applied/` + round (16 hexadecimal digits) holds the vertices of that round applied so far, as (producer, hash) sorted by producer then hash. Deciding round N adds its batch to the entries of their rounds, creates the entry of N even when empty, and deletes the entry just below `causalFloor(N + 1)`.

- [ ] **Test** `TestAppliedListHasNoGap`: over 200 rounds with skipped rounds and late vertices, every round from the floor to the last decided one has its entry, its content equals the committed flags, and nothing remains below the floor. The same after a restart in the middle.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `The state names the vertices already applied`

### Task 9: A state root in the vertex header

**Files:** Modify `internal/vertex/vertex.go`, `internal/consensus/build.go` where the anchored pair is read for production, `internal/consensus/anchorbundle.go`, `internal/consensus/fault.go`, `pkg/client/anchorheader.go`, the number of the storage format (#83), and their tests.

**Interfaces produced:** `vertex.Header.StateRoot [32]byte`, after `IndexRoot`; `vertex.HeaderSize` is 152, with `index_root` at 56, `state_root` at 88 and `body_hash` at 120.

- The header is written and read in `internal/vertex` alone: `Split`, `Join` and `Header.ID` cover the new field, and nothing else computes an offset. The body and its table do not change.
- A signed header travels elsewhere as the header, then its signature, which takes the length its algorithm needs.

- [ ] **Test:** the reference vectors of the layout are written again by hand, not copied from the output. The identity changes with the state root, and a vertex whose state root was changed after signature is refused. A vertex with a header of the former size is refused as `malformed`.
- [ ] **Test** (`pkg/client`): a signed header of the former size is refused, one of the new size is read with its three hashes at the right offsets.
- [ ] **Run** `go test ./internal/vertex ./internal/consensus ./internal/network ./pkg/... ./cmd/... -race -timeout 9m`, FAIL, implement, PASS.
- [ ] **Commit:** `Producers sign the root of the whole state`. Body calls out the breaking header.

### Task 10: A false state root is treated like a false index root

**Files:** Modify `internal/consensus/rootcheck.go`, `anchorbundle.go`, `anchorquorum.go`, `fault.go`, and their tests.

**Interfaces produced:** `AnchorBundle.StateRoot Hash`; `anchorLie` compares both roots of the header with this node's own at the same frontier.

- Same three stages as today: quarantine at reception, never cited, recorded as a fault at commit. A tally only counts a header when both roots match.
- `toleratesZeroAnchor` accepts zeros for both roots together, in epoch 0 only. A header with zeros never enters a tally.

- [ ] **Test:** each existing case of `rootcheck_test.go` and `anchorquorum_test.go` is run a second time with a genuine index root and a false state root. One zero root beside a genuine one is a lie.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A vertex that signs a false state is set aside`

### Task 11: A node that a quorum contradicts stops

**Files:** Create `internal/consensus/divergence.go`, its test. Modify `internal/events/catalog.go`, `internal/events/consensus.go`, `cmd/node/init.go`, `cmd/node/node.go`.

**Interfaces produced:**

```go
func (d *DAG) OnStateDiverged(fn func(round uint64, own, attested Hash)) // called once, outside commitMu
func StateDiverged(round uint64, own, attested [32]byte)                 // event consensus.state.diverged
```

- After each decided round, for the frontiers of the anchor window: if distinct producers holding a stake quorum of the committee of that round sign the same pair and it is not this node's own, the node diverged.
- `m:syncing` starts with one byte, joining or diverged, then a round and a state root. The node writes it as diverged with `SetBatchSync`, emits `node.stopping` with reason `state_diverged`, and exits with an error. Until Task 26, a start that finds it diverged refuses to run. Its message says which round differs, that this node's state is wrong and the network's is right, and the two steps to come back: move the data directory away, keeping the key file, and start again with the same options to join from the others.

- [ ] **Test:** a balance altered in storage behind a node's back, then spent: the node stops at the round after the quorum signs. A third of the stake or less signing another root changes nothing. Producers of a future frontier count for nothing. The next start refuses, and its message names the directory and the key file.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A node contradicted by a quorum stops`

### Task 12: Integration, a network that agrees on its state

**Files:** Create `internal/consensus/state_root_network_test.go`. Modify `test/harness/invariants.go`, `test/TESTING.md`.

- [ ] **Test:** the in-process network of `causal_depth_network_test.go` with transfers, delegations, registrations and epoch changes, over 20 seeds: same state root on every node at every round, no quarantine, no stop.
- [ ] **Harness:** the convergence check also compares the state root the nodes signed for the same round.
- [ ] **Run** the unit suite, commit, then `TestScenarioEpochs`, `TestScenarioCrash` and `TestScenarioColdRestart`, three passes each.
- [ ] **Commit:** `Scenarios compare the state every node signs`

---

## Batch 4: serving cuts (complex: `model: opus`)

### Task 13: Cuts

**Files:** Create `internal/provable/cuts.go`, its test. Modify `internal/provable/keeper.go`, its callers in `cmd/node`, `internal/genesis/network.go`, `internal/events/sync.go`, `internal/events/catalog.go`, `internal/consensus/commit.go`.

**Interfaces produced:**

```go
func OpenKeeper(db *storage.Storage, cutInterval uint64) (*Keeper, error)
func (k *Keeper) RoundCommitted(round uint64)                // after the ledger closed: takes a cut when due; joins the StateKeeper interface
func (k *Keeper) Cut(round uint64) (*Cut, bool)              // nil once it is no longer kept
func (k *Keeper) LatestCut() (*Cut, bool)
type Cut struct { Round, Time uint64; Roots index.StateRoots; Epochs []index.EpochRoot; Record []index.RecordEntry } // plus its storage snapshot and trees
func (c *Cut) Acquire() (release func())                     // an answer in progress outlives the eviction
```

- A round is a cut when it is the first decided one, or a multiple of `CutInterval`.
- `m:lastCut` holds the round and the state root of the last cut strictly before the round being closed, zeros before the first one. `OpenKeeper` writes the zeros when no round is decided yet, and `CloseRound` writes a cut in the first round after it, from the root of the round before, which `OpenKeeper` gives back after a restart or a join.
- `Network.CutInterval` (`cut_interval`) is refused outside 1 to 500. The network template writes 500.
- Event `sync.cut.created` with `round` and `state_root`.

- [ ] **Test** `TestCutOutlivesItsDownload`: nine intervals of the network template, at the fastest pace of a loaded network, last longer than the download of 100 million objects over half of a 1 Gbit/s link. The bytes per object are measured on the answers of this design, not taken from the old snapshot (146 once compressed). The failure says what happens: a newcomer has to change cut during its first pass, and downloads again what changed.
- [ ] **Test:** the eleventh cut closes the snapshot of the first, unless an answer still reads it. The state after round C does not name C, the one after C + 1 does. A node killed between the two writes the same `lastCut` as the others. The first decided round is a cut. A node that joined from a snapshot keeps the `lastCut` it received. A reader of an old cut sees none of the later writes.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `Nodes keep common cuts of the state`

### Task 14: The two requests

**Files:** Create `internal/network/cutmessages.go`, its test. Modify `internal/network/messages.go` (next free tags), the fuzz targets of outside bytes.

**Interfaces produced:**

```go
type JudgeMember struct { Key [32]byte; Weight uint64 }
type GetCutRequest struct { Format [8]byte; Judge []JudgeMember }
type CutRefusal byte                 // none, no cut yet, a judge that reaches two thirds on no recent round, or another format
type GetCutResponse struct {
	Refusal     CutRefusal             // nothing below is set when there is one
	Frontier    uint64
	Headers     [][]byte               // signed headers: the header, then its signature
	Sections    [4][32]byte            // at Frontier
	Record      []index.RecordEntry    // at Frontier
	Cut         uint64
	CutSections [4][32]byte
	CutEpochs   []index.EpochRoot      // what the transactions root of the cut is made of
	Time, CutTime uint64               // the time of each of the two rounds
	CutRecord   []index.RecordEntry    // what the record root of the cut is made of: the names to ask for
}
type StatePrefix struct { Epoch uint64; Prefix index.Prefix } // Epoch for transactions only
type GetStateRequest struct { Cut uint64; Section index.Section; Prefixes []StatePrefix; Names []string; Hashes bool }
type StateAnswer struct { Leaves []StateLeaf; Children []index.Subtree } // one of the two
type StateLeaf struct { Key [32]byte; Value, Body []byte }
type GetStateResponse struct { Found bool; Answers []StateAnswer } // may stop before the last prefix asked, never empty when Found
```

- Decoders refuse trailing bytes, lengths past the message, a judge out of order, repeated or above 1,000, prefixes out of order, nested, above 256 or with a depth that is not a multiple of 4.
- `Format` is the one a data directory carries (`internal/storage`, #83). A server in another format refuses, whatever the judge. The caller then asks other nodes, as after any refusal, and when all give that reason it says that its version does not match the network.
- A state response is compressed as one block. The decoder gives up past 1 MiB plus the fixed cost of its framing, whatever size is announced.

- [ ] **Test:** round trips, one case per refusal above, a compressed block that expands without end stops at the limit, a fuzz target for each of the four decoders.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `Requests for a proven cut and for its chunks`

### Task 15: Answering them

**Files:** Create `internal/sync/cutserver.go`, its test, `internal/consensus/anchor_records.go`, its test. Modify `internal/network/clientconn.go`, `internal/network/guests.go`.

**Interfaces produced:**

```go
func (d *DAG) AnchorRecords(frontier uint64) map[Hash][]byte // every signed record whose two roots match, gathered once per decided round
func NewCutServer(k *provable.Keeper, anchors AnchorSource) *CutServer
func (s *CutServer) HandleGetCut(data []byte) ([]byte, error)
func (s *CutServer) HandleGetState(data []byte, charge func(read int) error) ([]byte, error)
type Caller struct { ... }                                   // package network: who sent a request, a peer or a client without a certificate
func (c *Caller) ChargeRead(read int) error                  // refuses once the allowance of its address is spent
```

- `HandleGetCut` tries the frontiers of the anchor window from the highest and stops at the first where the judge's members present hold two thirds of its weight.
- `HandleGetState` takes sizes from the tree and never opens a body it will not send. So it calls `charge` before it reads any, with the size of the answer before compression plus 4 KiB per prefix.
- `ChargeRead` takes one request per 64 KiB, rounded up, from the allowance guests share behind one address: 256 requests per second allow about 16 MiB per second. Known validators have no allowance for their requests today. For this one they are charged like anyone else, on the same counter. A client without a certificate is charged on the allowance clients share behind its address. The network layer gives it no `Peer` and drops its address today, so the request handler receives a `Caller`, made for both kinds of connection.
- Until Task 16, a node that has restarted no longer holds the cut its record names. `HandleGetCut` then answers that it has no cut yet, until its next one.

- [ ] **Test:** a judge that is a minority of the committee gets a lower round that satisfies it, or the refusal that names the judge. A hundred different judges cause one gathering. The bodies read are counted through a wrapper around the snapshot: zero for an answer made of hashes. An answer never exceeds 1 MiB before compression, with coins, with objects of 4 KB and with 256 prefixes. A cut no longer kept gives `Found` false. A caller that repeats an expensive request is refused after its allowance, a known validator and a client without a certificate included, and served again a second later. A node that has just restarted answers that it has no cut yet, and `Found` false to the other request.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A node serves its cuts chunk by chunk`

### Task 16: One cut outlives a restart

**Files:** Create `internal/storage/copy.go`, `internal/provable/saved_cut.go`, their tests. Modify `internal/provable/keeper.go`, `internal/provable/cuts.go`, `internal/sync/cutserver.go`, `cmd/node/init.go`, `cmd/node/sync.go`.

**Interfaces produced:**

```go
// package storage
func (s *Storage) CopyTo(dir string, prefixes ...string) error // these families as they are now, by hard links, on disk when it returns
func WriteBack(dir string, keys [][]byte, from *Snapshot) error // gives these keys of a copy the value they have in from, on disk when it returns
func OpenCopy(dir string) (*Copy, error)                       // read only, with the reads of a storage snapshot

// package provable
func (k *Keeper) SaveCuts(dir string, node [32]byte)           // before Start
func (k *Keeper) CutProven(cut uint64, proof []byte)           // writes the proof beside its copy, then drops the previous copy
func (k *Keeper) SavedCut() (cut *Cut, proof []byte, ok bool)
```

- `CopyTo` is Pebble's `Checkpoint` with a flushed journal, restricted to the families the state root covers, the leaves, and what the record names by its hash alone. It runs in the background, from the cut, while rounds go on: Pebble copies the journal after it has released its locks, so the copy holds a few later rounds, each whole.
- `WriteBack` then gives each key those rounds changed the value it has in the cut, or deletes it. The keeper lists those keys from the same `Ledger.Changes` as the root, from the round after the cut to the last one committed when `CopyTo` returns. A range deletion in between drops the copy, which is made at the next cut instead.
- A node copies the cut of round C when `C / interval` and the first eight bytes of its public key are equal modulo 10. Copies live in `cuts/<round>` of the data directory, beside the storage.
- The proof is an encoded `GetCutResponse` for the first later round that a quorum of the committee of that round signed, with every signature the node holds for it. It is written to a second name, then renamed: a copy without a proof is not a saved cut.
- At start, the node opens the newest copy that has a proof, builds its trees from its leaves in the background, and drops the others. A copy whose root is not the proven one is dropped too, with a warning. `HandleGetCut` tries the live cuts, then the saved one, whose judge is weighed again from the signatures in the proof. `HandleGetState` answers for it like for any other cut.
- A node that adopts a state drops its copies in the same step as the rest: it no longer holds the rounds that follow them.

- [ ] **Test** `TestCopyHoldsOneRound`: rounds that change, create and delete objects are written without a pause while the copy is made: it has the state root of its cut, computed again from its own keys, and no round waited for it. No vertex can be read from it. A range deletion in the middle moves the copy to the next cut.
- [ ] **Test** `TestSavedCutOutlivesARestart`: a node stopped at each step (copy started, copy done, half written back, proof written, previous copy dropped) serves a proven cut at its next start, once a first one was proven. The proof satisfies the committee that signed, and a judge it does not satisfy gets a refusal.
- [ ] **Test:** over 100 cuts, ten nodes with random keys never keep more than two copies, and no copy that can be served is older than eleven intervals. A copy that fails because the disk is full stops the node like any failed write.
- [ ] **Run**, FAIL, implement, PASS. Measure the slowest round with and without a copy, with real flushes, on the final code, and write both in the PR.
- [ ] **Commit:** `A node that restarts still serves a proven cut`

### Task 17: Integration, a cut that can be fetched over the network

**Files:** Modify `cmd/node/handlers.go`, `cmd/node/init.go`. Create `cmd/node/cutserve_test.go`. Modify `test/TESTING.md`.

- [ ] **Test:** a node with 20,000 coins, some domains and a delegation serves its cut over a loopback connection; the test walks every prefix with raw requests and rebuilds the four section roots from the answers alone. A second connection from the same address, a client without a certificate and a validator are all served.
- [ ] **Run** the unit suite, commit, then `TestScenarioJoining` once: the old path still works beside the new one.
- [ ] **Commit:** `Nodes answer requests for the state`

---

## Batch 5: joining (complex: `model: opus`)

### Task 18: From a judge to a proven cut

**Files:** Create `internal/sync/cutproof.go`, its test, `cmd/node/judge.go`, its test.

**Interfaces produced:**

```go
type Judge struct { Members []network.JudgeMember }
func NewJudge(leaves []index.ValidatorLeaf) Judge            // already capped weights
type ProvenCut struct { Round, Time uint64; State [32]byte; Sections index.StateRoots; Epochs []index.EpochRoot; Record []index.RecordEntry }
func VerifyCut(resp *network.GetCutResponse, judge Judge) (ProvenCut, error)
type Source interface {
	Name() string
	GetCut(context.Context, Judge) (*network.GetCutResponse, error)
	GetState(context.Context, *network.GetStateRequest) (*network.GetStateResponse, error)
	GetRounds(ctx context.Context, from, to uint64) ([][]byte, error) // the existing GetVertexRange
}
func ChooseCut(ctx context.Context, sources []Source, judge Judge) (ProvenCut, error)
func (n *Node) joinJudge(ctx context.Context) (Judge, error)
func CommitteeLeaves(set *ValidatorSet) []index.ValidatorLeaf // package consensus: what ValidatorLeaves does, without a DAG
```

- `VerifyCut` counts each member once, checks its signature and the state root of its header, requires at least two thirds of the weight, as the light client and the server do, then folds the sections and the record at the frontier, finds `lastCut` in the record, folds the cut's own sections against it, and checks the epochs and the record of the cut against those sections.
- `joinJudge`: the committee given by the operator, else the founders of the network file. While `--trust-checkpoint` exists, the leaves come from `GetValidatorTree` and must give the pinned root.
- `ChooseCut` asks every source it knows, up to 8, and keeps the highest valid cut.

- [ ] **Test:** one lie at a time, each refused: every field of the response, a header of a stranger, a repeated member, a signature over another root, a quorum reached only by counting twice, a record without `lastCut`, a cut above its frontier, a cut of zeros. Exactly two thirds pass. A genuine older cut loses against a newer one. Producers that all skip the round of a cut still prove it through a later round.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A joining node proves a cut before it writes anything`

### Task 19: Downloading only what differs

**Files:** Create `internal/sync/descent.go`, `internal/sync/descent_apply.go`, their tests.

**Interfaces produced:**

```go
type Descent struct { ... }
func NewDescent(db *storage.Storage, cut ProvenCut, sources *SourcePool) *Descent
func (d *Descent) Run(ctx context.Context) error             // resumes by comparing what is stored
type SourcePool struct { ... }                               // one source at a time, four requests in flight; drops a source with a reason
```

- Order: the record, then transactions, domains, objects. The record is written under `aside/record/`, never under `m:`: until the adoption, the directory keeps the cursor and the committees it had, and a node that returns finds its judge there again after a crash. The mark `m:syncing` holds the round and state root of the cut and is written, on disk, before anything else.
- A leaf is checked by building its value from the fields received and its body again from the object's fields, then hashing both. What is stored is what was rebuilt, never the bytes received.
- The names of the record change from one cut to the next. The write that stores its entries also deletes, under `aside/record/`, every name that `CutRecord` does not list.
- Everything under a prefix changes in one write: what the answer does not contain is deleted.
- A wrong answer drops the source with the event `sync.source.refused` (`source`, `reason`). An unknown request or a closed connection drops it without that event. A refusal for its rate is waited for, with growing pauses.

- [ ] **Test** `TestDescentOneLiePerField`: every field of every kind of leaf, every entry of the record, a hidden leaf, an added one, a swapped body, a false child hash, an answer to another prefix. Each time the source is dropped, nothing false is stored, and the next source finishes. The fields come from the enumeration of Task 4.
- [ ] **Test** `TestDescentResumes`: killed after each write, over 5,000 objects; it ends on the right root and never asks twice for a finished prefix.
- [ ] **Test** `TestDescentFetchesOnlyDifferences`: 100,000 objects of which 100 changed; less than 1 MB travels.
- [ ] **Test:** an old server, a rate refusal, a source that stops halfway, a source that answers hashes forever below a branch: a prefix never goes deeper than its key, and the source is dropped there.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `The state is downloaded in chunks checked on arrival`

### Task 20: The rounds that follow the cut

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

- Kept under `aside/round/` + round + hash, apart from `aside/record/`, which nothing here reads or deletes. The share of a producer is the larger of 16 MiB and 2,000 × 128 bytes × committee size: a parent link takes about 100 bytes and an honest vertex cites the whole committee.
- `FillFrom` asks for whole rounds from `causalFloor(cut + 1)`, skips what the applied list names, and keeps going until it meets what gossip brings.
- It returns `ErrRoundLost` when every source answered and none gave a single vertex of a round.

- [ ] **Test:** a vertex with a false signature, from a stranger, or in another form is not kept. A producer that signs without end fills its share and nobody else's. A lost round is reported, a round whose vertices cite an invented parent is not. What was set aside survives a restart.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A joining node keeps the rounds that follow its cut`

### Task 21: An applied vertex is a parent without a body

**Files:** Modify `internal/consensus/applied.go`, `validate.go` (`validateParentLink`), `admissible.go` (`parentProducers`), `anchor.go` (the walks), `internal/consensus/store.go`. Create `internal/consensus/applied_parent_test.go`.

**Interfaces produced:** `func (d *DAG) parentAt(hash Hash) (parentInfo, bool)`, with the round, the producer and the clock of a parent, which looks in the store, then in the applied list. Every reader of a parent goes through it, the time of a round included.

- The applied list holds no clock. For the leader of the cut's own round, `parentAt` gives the one under `m:anchorClock`; for any other listed parent it says that it has none. No computation of a time may need that one: at the round of the cut its leader alone is applied, and later parents come with their bodies.

- This is where this design meets the common depth: the test file states both rules, and its author runs it past whoever owns the depth rule before the batch is closed.
- A body that arrives later for a listed vertex is stored and stays applied. A walk stops at a listed vertex. The answer to a range request says nothing of the bodies this node lacks, and the asker's sweep already moves to another peer.

- [ ] **Test:** a node with full history and one that has only the applied list decide the same 200 rounds, over 20 seeds, with skipped rounds, late vertices and a vertex of the cut's own round that nobody had applied. No vertex is applied twice when the missing bodies arrive one by one. A vertex that cites a listed parent at the wrong round is refused.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A vertex applied before the cut counts as a known parent`

### Task 22: Integration, the new way to join

**Files:** Create `cmd/node/join.go`, `cmd/node/join_test.go`. Modify `cmd/node/sync.go` (`runJoin`, `performSync` and what they call go away), `cmd/node/checkpoint.go`, `cmd/node/resume.go`, `internal/provable/keeper.go`, `internal/events/sync.go`.

**Interfaces produced:** `func (n *Node) adopt(cut sync.ProvenCut) error`.

- The sequence is the one of the spec, section 6. `adopt` rebuilds the leaves from the stored data and compares the state root, the record read from `aside/record/`. Then one durable write puts the record under `m:`, deletes there every name of the record that the cut does not list, writes the time of the cut under `m:time`, the commit cursor, the applied flags and the adoption mark, and deletes `m:syncing` and `aside/record/`.
- The node goes live when a quorum of the committee of a later round, taken from the adopted state, signs its own two roots.
- A start that finds `m:syncing` as joining resumes the join whatever the flags say, and refuses to do anything else. As diverged, it still refuses to run (Task 26).
- The node changes cut for the three reasons of the spec. Each pass logs what is left to fetch.
- `runJoin` is a loop. If a round turns out to be lost while the node catches up, it closes the DAG, writes `m:syncing` again and takes the next turn from the choice of the cut.
  - The next turn only accepts a cut above the commit cursor, and waits for one, asking again at growing intervals. It never goes back to an older state, nor adopts the same one twice.
  - Vertices received while no DAG runs go to `Aside`. The rounds set aside above the floor of the new cut are kept, the others dropped.
  - Once a state is adopted, a node killed while it catches up starts again through `runResume`, which drains `Aside` and enters the same loop.
- The founders are the judge of a newcomer, so nobody joins without one: the harness stops using `--insecure-bootstrap`. The seven days after which they no longer suffice come with the trust file, in the design of the erasing of rounds.
- Event `sync.cut.adopted` with `round` and `state_root`.

- [ ] **Test** `TestJoinerRefusesFalseBalance`: the reported attack, one coin changed by a relay under a genuine trust checkpoint. With that relay alone the join fails and nothing is adopted; with an honest source beside it, it succeeds with the genuine balance.
- [ ] **Test:** the node killed at each step finishes at its next start. A disk that fills up stops it with the storage error, and it resumes. A cut that expires twice during the download still ends. A round every source has lost, found out while catching up, starts another turn and the join ends, also when the node is killed between the adoption and that discovery. While the newest cut is the one already adopted, the node waits. A second turn leaves no entry of the first one's record. A state above 16 MB joins. After the join, the node signs the same state root as its source for 100 rounds, across an epoch boundary.
- [ ] **Run** the unit suite, commit, then `TestScenarioJoining`, `TestScenarioListener` and `TestScenarioColdRestart`, three passes each.
- [ ] **Test:** the first round after the cut is a skipped one, and the time of the cut is not zero: the joiner has the root of the others. A turn over an older state leaves nothing of its time. Once the object dates design writes clocks, a joiner and a node with full history give the same time to the first round after the cut, with a leader that cites the one of the cut.
- [ ] **Commit:** `A node joins on proven state only`

---

## Batch 6: what the old path leaves (complex: `model: opus`)

### Task 23: The old snapshot goes away

**Files:** Delete `internal/sync/snapshot.go`, `internal/sync/manager.go`, `internal/sync/buffer.go`, `internal/sync/protocol.go`, `types/snapshot.fbs` and its generated files, with their tests. Modify `cmd/node/handlers.go`, `internal/network/messages.go`, `internal/consensus/regime_sync.go`, `internal/consensus/store.go`, `internal/events/catalog.go`, `internal/storage/storage.go`.

- Also removed: `GetSnapshot`, `ExportConsistentCut`, `CheckSnapshotWindow`, the import options of the DAG, `Storage.Replace` if nothing else calls it, the 10 second loop, and `--insecure-bootstrap`: check first that no scenario, no harness option and no tool under `cmd/` still passes it.
- Breaking events, called out in the commit: `sync.snapshot.created` and `sync.snapshot.applied` are gone.
- What a deleted test protected and nothing else covers moves to the new path. The commit body lists these tests.

- [ ] **Run** `go vet ./...`, the unit suite, and a search for the removed names in the code, the harness and the documents. Expect no hit outside the specs and plans.
- [ ] **Commit:** `The single-message snapshot is gone`

### Task 25: Integration, hostile sources on a cluster

**Files:** Create `test/scenarios/scenario_provable_join_test.go`. Modify `cmd/node/testhooks.go`, `test/harness/node.go`, `test/harness/options.go`, `test/TESTING.md`, `docs/WHITEPAPER.md`.

- The lying relay is a node of the cluster. A new command of the test control message, served under `--test-hooks` only, makes its answers to `GetState` carry another balance for one coin.

- [ ] **Scenario** `TestScenarioProvableJoin`, with a cut interval of 20 rounds: a joiner given a relay that falsifies a balance and an honest node goes live with the genuine balance, and its journal holds `sync.source.refused`. A joiner given the relay alone never becomes ready. A joiner killed twice during its download finishes. A node that joined serves the next one.
- [ ] **Whitepaper**, sections 5, 11, 12 and 13: the state root and what each root is for; "Snapshot and synchronization" written again; what a joiner still trusts; the measured costs, taken again on the final code with 10,000 and 1,000,000 objects. No sentence says that nothing Merkle-shaped travels.
- [ ] **Run** three passes, with `TestScenarioJoining`, `TestScenarioObjects` and `TestScenarioEpochs`.
- [ ] **Commit:** `Scenario: a node joins among liars`

---

## Batch 7: replicated objects, and returning over an existing directory (complex: `model: opus`)

### Task 24: Replicated objects a node must hold and lacks

**Files:** Create `cmd/node/missing_objects.go`, its test. Modify `cmd/node/epochobjects.go`, `cmd/node/clienthandlers.go`.

**Interfaces produced:** `func (n *Node) fetchMissingObjects(ctx context.Context)`, started when the node goes live.

- Lists, from the adopted state, the replicated objects this node must hold and whose body it lacks, or whose content does not match the hash of the leaf. Who holds an object is asked to the code of the draw, never computed here.
- A single copy whose kind and content match the hash is enough, whoever gives it. The body is encoded from them and from the fields of the leaf, never from the other fields of the copy.
- A leaf without a hash is being settled: the object is asked for once it has one. An object nobody gives stays listed, is asked for again with growing pauses, and its new content replaces it in the list when it changes.
- For a listed object, the node answers that it does not have it.

- [ ] **Test:** a fresh node owes nothing before the boundary that seats it. A copy with another content is refused, and one with a genuine content and another owner is stored with the owner of the leaf. Ten holders, four of them away at the creation: the four take the object from one peer, and a transaction can use it again. An object being settled is fetched once it is. An object nobody has lets the join finish, and is fetched when a holder comes back.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A node says which objects it lacks, and keeps asking`

### Task 26: What a returning node keeps

**Files:** Create `internal/sync/readopt.go`, its test. Modify `internal/sync/descent_apply.go`, `cmd/node/join.go`, `internal/consensus` where the last signed round is restored.

- Before the descent, `RebuildLeaves` computes every leaf from the data beside it. That is what lets a directory marked as diverged start again: from here on it takes this path instead of refusing to run.
- Kept: the record of the last signed round, the evidence of faults, the bodies of replicated objects whose kind and content match the hash of their leaf, encoded again from the fields of that leaf. Dropped with the adoption, in the same write: `v:`, `r:`, `vc/`, `vq/` and the round indexes.
- The vertices this node signed above the cut are not dropped: the same write moves them to `aside/round/`, and they come back through the ordinary checks. The node never signs those rounds again, so if the others are waiting for one of them and never received it, nobody else can give it and the network would stay stopped for good.
- The last signed round is the highest of its own record, its own stored vertices, and its own entries in the applied list.

- [ ] **Test:** two balances altered on disk and one spent: the node stops, and its next start repairs both and downloads nothing but their two groups. A validator that lost its directory never signs a round the applied list shows it signed. A replicated body with an old content is not kept. An object given to another owner while the node was away keeps its content, and is served with its new owner and version. A vertex this node signed above the cut and nobody else received is served to the peers that ask for its round once the node is back, and one signed on a false state is refused like any other.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A returning node repairs what differs and keeps what is its own`

### Task 27: Entering that path

**Files:** Modify `cmd/node/resume.go`, `cmd/node/judge.go`, `cmd/node/join.go`, and their tests.

**Interfaces produced:**

```go
func (n *Node) returnJudge() (Judge, error)                  // the committee of the last decided round, read from storage before anything is written
func (n *Node) returnThroughCut() error                      // closes the DAG, writes m:syncing, takes the next turn of the loop of Task 22
```

- A start that finds `m:syncing` over an adopted state takes this path, diverged or not. Any other start resumes as today: a whole network that restarts must not wait for a cut.
- Deciding that a running node fell too far behind, the age past which a committee is no longer believed, and the file an operator gives belong to the design of the erasing of rounds. It calls `returnThroughCut`, and puts its age and its file in front of `returnJudge` and `joinJudge`.
- When no answer satisfies its judge because more than a third of that stake is gone, a node that must return reports `committee_gone`, says that the operator must give a recent committee, and asks again at growing intervals. It never stops on a refusal, which proves nothing. When every peer that answers has no cut yet, as after a general upgrade, it says that instead.

- [ ] **Test:** each branch above, with the marks and the messages. `returnThroughCut` on a node that decides nothing any more brings it back with the state root of the others, in the same process, and a node killed right after the mark ends the same way. A cluster where every node restarts goes on without any cut.
- [ ] **Test** `TestStoppedNetworkStartsAgain`: five validators in one process. One is away while the others decide, and they refuse to serve the rounds it lacks, as if erased. Another one stops for good, so nothing is decided any more. The last three restart. The first comes back through the cut one of them kept on disk, goes live on the signatures of rounds it has caught up to, with no new round, and the four decide again with one state root.
- [ ] **Run**, FAIL, implement, PASS.
- [ ] **Commit:** `A node can come back through a proven cut`

### Task 28: Integration and documents

**Files:** Modify `docs/WHITEPAPER.md` (sections 5, 11, 12, 13), `docs/ROADMAP.md`, `test/TESTING.md`, `site/` where it quotes a changed claim. Create `test/scenarios/scenario_return_test.go`.

- [ ] **Scenario** `TestScenarioReturn`: a validator whose balance was altered on disk stops, restarts, agrees again, holds its seat and never signs a round twice. The scenario of a long absence comes with the erasing of rounds.
- [ ] **Whitepaper:** how a node returns, what it keeps, and how it gets the replicated objects it lacks.
- [ ] **Run** the unit suite, commit, then the new scenarios and `TestScenarioColdRestart`, three passes each.
- [ ] **Commit:** `A returning node, and the documents that describe it`
