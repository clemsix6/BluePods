# Network File Implementation Plan

> **For agentic workers:** this plan is executed one batch at a time, tasks in order, one fresh implementation subagent per task, **each task ends in exactly one commit**. Never amend, rebase, checkout, pull or force-push. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement the spec: one file names a network's founders, starting coins and shared settings; every node starts from it with the same frozen committee and strict rounds; every signature and every connection carries its fingerprint.

**Architecture:** The file and its checks first, on their own. Then the consensus engine takes its founding committee at construction, genesis and adoption become one write, and the node is rewired around the file. Batch 3 gives the file to clients, then binds signatures and connections to its fingerprint.

**Tech stack:** Go 1.26 (`go.mod`), Pebble through `storage.Ledger`, QUIC (`quic-go`), BLS (`internal/attest`), the scenario environment (`test/harness`, `test/scenarios`, document of record `test/TESTING.md`).

**Spec:** `docs/superpowers/specs/2026-12-26-network-file-design.md`. Section numbers below (§) refer to it.

**Branch:** `feat/network-file`, on top of `fix/snapshot-residue`, itself on `fix/atomic-round-write`; the merges it needs are listed under the execution model. Every path is relative to the repository root; the dispatch gives the worktree's absolute path.

## Global constraints

- Go rules (the project's Go style): functions 15-25 lines, new files under 300 lines, minimal unexported API, a docstring on every function, type and struct field, errors wrapped `fmt.Errorf("...:\n%w", err)`. Comments state intent and invariants, never values or time.
- Everything that decides consensus comes from the file or from a protocol constant. No fallback value: a missing setting is a refusal.
- **Every task leaves `go build ./... && go vet ./...` green.** From Task 1.2 to the end of batch 2 a real cluster is not expected to work; no scenario runs before that.
- **Tests run in the foreground, one package at a time, bounded:** `-count=1 -timeout 600s`, with the command the dispatch gives in place of `go test`. If it refuses to run, stop there and report which tests were not run. **Scenarios are run by the orchestrator, never by an implementer.**
- **Cover the neighbouring cases** of every change: limits, refusals, restart, a lagging node, a malicious node. A test that only pins the removed regime is deleted; a test that states a property still wanted is rewritten for the strict regime, never dropped. The commit body lists the deleted ones.
- **Files owned by others:** `anchor_decision.go`, `validate.go`, and production in `dag.go` belong to the consensus work. The only production change allowed here is the re-announcement of Task 1.3. Dead relaxed-regime code in those files stays for that work to remove.
- **Shell:** no command that deletes files, in any form, even quoted inside a text. To delete a tracked file, report it: the orchestrator does it. Stop only processes you started, by PID.
- The repository is public: no personal name, path or secret in code, tests, commits or documents.
- Commits: title line with no prefix, body lines `[+] [-] [&] [!]`, no footer. Comments and test messages never cite plan task numbers.

## Execution model (batches)

The spec's first delivery is batches 1 and 2, its second is batch 3. The consensus work rebases once batch 2 is pushed.

| Batch | Subject | Spec § | Tasks | Marks |
|---|---|---|---|---|
| 1 | The file and the founding committee | 1, 3 | 3 | `review`, complex (opus) |
| 2 | Starting from the file | 2, 4 | 3 | `review`, complex (opus) |
| 3 | The identity in signatures and connections | 5, 6 | 5 | complex (opus) |

Batch 1 fixes a file format and the constructor everything else calls. Batch 2 fixes a persisted record and the rule that keeps a founder from signing twice. In both, a wrong version still compiles and passes its own tests. Nothing builds on batch 3, so the final review is its review.

**Merged into the branch beforehand:** `main`, `fix/registration-bounds`, and `fix/atomic-round-write`, for its holders fix: holders are read from the frozen committee at each call (`holdersOf`), and `Start` comes last on every path. Keep both. Merged since, before Task 2.1: `fix/listener-mode`, which carries `fix/snapshot-residue` (the joined state adopted in one write) and gives listeners the validators' own start path.

**Not merged, but near:** `fix/object-kind` rewrites `buildGenesisCoin` (`internal/genesis/state.go`). Keep that function where it is, with its signature and its body, and create every starting coin through it, so that the two changes merge without one losing the other.

---

# Batch 1: the file and the founding committee

### Task 1.1: The network file and the commands that build it (§1)

**Files:** Create `internal/genesis/network.go` (type, loading, checks), `internal/genesis/founder.go` (entry of one founder), `internal/genesis/hex.go` if the JSON hex type does not fit in the first, and their tests; `cmd/cli/network.go`. Modify `cmd/cli/main.go` (dispatch, usage), `cmd/node/config.go`.

**Produces:**
- `type Network struct` with the fields of §1, plus the fingerprint of the bytes it was read from; `type Founder struct`; `type Coin struct`.
- `func ParseNetwork(data []byte) (*Network, error)` and `func LoadNetwork(path string) (*Network, error)`: strict decoding, then every check of §1. `func (n *Network) ID() [32]byte`: BLAKE3 of the exact bytes.
- `func (n *Network) Validators() *validators.ValidatorSet`: the founders with address, BLS key, stake **and reward coin**, which is the founder's own starting coin (`GenesisCoinID`). `AddWithStake` leaves the reward coin out, and a founder without it would be paid into its stake without a word. A new set at each call: the engine takes ownership of what it receives.
- `func NewFounder(key ed25519.PrivateKey, address string, stake uint64) (Founder, error)`: derives the BLS key as the node does (`attest.DeriveFromED25519`) and proves its possession (`ProveKeyPossession`).
- `const MinValidatorStake uint64 = 1_000_000`, a protocol constant, and a maximum length for a validator address, applied to every founder here and by registration later. The engine's own minimum (`WithMinStake`) stays unset: enforcing it on bonds belongs to the staked entry work.
- `const MinEpochLength uint64 = 50`, with the two reasons of §1 in its comment. A test in `internal/consensus` fails if `EpochGraceRounds` exceeds it. It rests on that constant and not on the silence span, which the consensus work removes.
- The supply bound: every per-mille product on the total supply fits in 64 bits. The comment names the voting cap as the reason.
- `bpctl network founder --key <file> --quic <addr> --stake <n>` prints one JSON entry. `bpctl network new --name <s> --system-pod <wasm> [--epoch-length n] [--max-churn n] --founder <entry.json>... --coin <pubkey-hex>=<amount>...` writes the file on standard output and its fingerprint on standard error. Neither connects to a node.
- `--network` read by the node into `Config.Network *genesis.Network`. It is optional until Task 2.2, so that the tasks in between have a file to work from; the old flags stay until then.

- [x] **Test:** a valid file with one founder and with four; each refusal of §1 alone, at the exact limit and one past it (stake, supply, epoch length, address length); an unknown field, trailing data, a truncated hex value, a proof made by another identity, a proof for another BLS key; two files that differ by one space have two identities; every founder of `Validators()` has its starting coin as reward coin, and two calls share nothing; the output of `new` loads; `founder` then `new` gives a file whose founder key matches the node key.
- [x] **Run, expect FAIL → implement → PASS** (`internal/genesis`, `cmd/cli`, `cmd/node`).
- [x] **Commit:** `A network is described by one file`.

### Task 1.2: The founding committee is given at construction, and the relaxed regime goes (complex, §3)

**Files:** Modify `internal/consensus/dag.go` (`New`, options, `AddValidator`, `shouldTriggerProduction`), `regime.go`, `regime_sync.go`, `epoch_persist.go`, `epoch.go` (`HoldersForEpoch` docstring), `commit.go` (the calls at the bond and registration sites only), `internal/network/messages.go` (status), `cmd/node/{init,sync,aggregation,clienthandlers}.go` as far as it takes, `test/harness/{setup,diagnostics}.go` for the status fields. Create `internal/consensus/founding.go` (+ test).

**Produces:**
- `New(db, founders *ValidatorSet, broadcaster, systemPod, epoch, privKey, executor, opts...)`. `New` takes ownership of `founders`.
- In `founding.go`, after every option and before the index is rebuilt: the frozen copy of the founders becomes `epochHolders` when the epoch is 0 and `prevEpochHolders` when it is 1, **whatever the disk or the snapshot said**. The eligible set that goes with it is empty, so the whole committee is designated. The mirror is published.
- `committedMembers` starts from the founders on a fresh chain, and from disk or snapshot otherwise. `recordCommittedMember` only records and marks for persistence. The fallback that rebuilt it from the epoch 0 snapshot is gone.
- Removed: `strictLatched`, `strictStartRound`, their disk key, their bytes in the sync state, `StrictRegime`, the two status fields, `refreezeGenesisRegime`, `freezeGenesisHolders`, `committedStakedMemberCount`, `latchStrictRegime`, `WithBootstrap`, `WithMinValidators`, `WithTransitionGrace`, `WithTransitionBuffer`, `enterTransition` and its callers.
- The sync state loses the latch bytes: the length guard and every fixed offset of `applyRegimeState` move with them (`regime_sync.go:141`).
- `decodePerEpochCounters` (`epoch_accumulators.go`), which reads a part of that state sent by a peer, refuses a number of epochs that the remaining bytes cannot hold, before it reserves memory for them.
- `roundIsRelaxed` returns false. `shouldTriggerProduction` returns false. Both keep their callers. `validate.go` still reads `minValidators`, and production still reads `transitionRound`: both fields stay for the consensus work to remove, `minValidators` at zero and `transitionRound` still initialised to "never", because its zero value would relax the first rounds.
- `WithSyncedValidators(infos []*ValidatorInfo)` gives the live set a snapshot carries, apart from the founders. It replaces `InitEpochHolders` and the builders the node had for it.
- `func CheckRegimeState(blob []byte) error` lets the node refuse a sync state before it builds anything on it: it decodes, encodes again and compares, so whatever adds a field to that state must write it back byte for byte.
- An eligible set that is absent stays absent across a boundary. It means "the whole committee is designated", which an empty set does not.
- The node passes `Config.Network.Validators()` when it has a file. The storage deposit reads the **live** set, `n.dag.ValidatorSet()`, and never the founders or the frozen holders: both compile there, and both give a wrong count after a registration.

- [x] **Test, epoch 0:** the committee has the same content before and after a registration, a bond, a delegation, a restart in epoch 0 and in epoch 1, a sync whose snapshot claims another epoch 0 committee (the claim is ignored); two nodes given the same registrations at different rounds hold the same committee and the same index root for the same frontier; a registrant enters at the first boundary.
- [x] **Test, start:** one founder alone commits rounds from round 0; four equal founders commit once three produce, and never with two; unequal stakes under the voting cap.
- [x] **Test, sync state:** a truncated blob and one with the former length are refused; a blob of a few bytes that announces a huge number of epochs is refused without reserving memory for them, and the exact limit is accepted.
- [x] **Migrate the tests.** Some 270 constructor calls in 60 files give a validator set to `New`. Stakes, addresses and reward coins are set **before** the call: set after it, they leave a founding committee without stake, and the test passes for the wrong reason. `freezeGenesis` (`dag_test.go`) stays only for a test that changes the committee after construction on purpose. The tests of the relaxed regime follow the rule of the global constraints: `regime_test.go`, `commit_wedge_relaxed_test.go`, `anchor_relaxed_resolve_test.go`, `divergence_test.go` (relaxed case), `regime_committed_persist_test.go`, `commit_registration_test.go`.
- [x] **Run, expect FAIL → implement → PASS** (`internal/consensus`, `internal/network`, `internal/sync`, `cmd/node`).
- [x] **Commit:** `The founding committee is fixed before the first round`. Body: `[!]` two nodes could freeze two committees for the same epoch and split; `[!]` a hostile peer could exhaust the memory of a joining node with a few bytes; `[-]` relaxed bootstrap regime (breaking: sync state, persisted state, node status).

### Task 1.3: The live set, and the first vertex (complex, integration, §3)

**Files:** Modify `internal/consensus/founding.go`, `dag.go` (`SeedGenesisValidator` removed, `frontierLeafToRebroadcast`), `live_validators_test.go`, `cmd/node/{init,sync}.go`, `cmd/node/{init,restart,sync}_test.go`.

**Produces:**
- The live set is the one given by `WithSyncedValidators`, or the one on disk (`loadLiveValidators`, now private to the engine, reward coins included), or `founders` itself on a fresh chain. Only the absence of a persisted set means a fresh chain: a set persisted empty is what the chain made of it. The callers in `cmd/node` stop building it.
- `SeedGenesisValidator` is gone: the founders' stake is read once. `SeedGenesisLedger` is folded into `SeedGenesis`, which writes the coin and the two counters only.
- `frontierLeafToRebroadcast` announces the node's own vertex at its last round, round 0 included. It reads that round from the store (`lastRoundOf`), which keeps the highest round of each producer and rebuilds it at boot: `lastProducedRound` goes back to zero at each restart.

- [x] **Test, no stake from nowhere:** a founder unbonds its whole stake, then restarts: its stake stays at zero, and the bonded total and the supply identity are unchanged, over several restarts. This one fails today.
- [x] **Test, live set:** a restart keeps the stakes, reward coins and addresses of the last committed round (existing test adapted); a registrant in epoch 0 is in the live set and not in the committee; after a sync the live set is the snapshot's; the storage deposit of an object created after a registration, on a node that restarted and on one that did not, is the same.
- [x] **Test, first vertex:** a founder that produced round 0 before any peer existed announces it again; a node that produced nothing announces nothing.
- [x] **Run, expect FAIL → implement → PASS**, then the four packages of Task 1.2 again and `go vet ./...`.
- [x] **Commit:** `The live validator set is restored, never seeded twice`. Body: `[!]` a founder that had withdrawn its stake got it back at each restart, out of nothing; `[!]` a founder alone at round 0 never announced its vertex again.

---

# Batch 2: starting from the file

### Task 2.1: Genesis and adoption are one write (complex, §2)

**Files:** Modify `internal/genesis/state.go` and `genesis.go` (`InitialState` for several coins, `Config` removed), `internal/consensus/dag.go` (`SeedGenesis*` moved out to `internal/consensus/genesis_seed.go`), `adopted.go`, `cmd/node/{init,node,resume,sync}.go`, `internal/events/{state,catalog}.go`, `internal/sync/manager.go`, `test/TESTING.md` (event table). Reproduction given by the dispatch: genesis in one write.

**Produces:**
- `func (n *Network) InitialState() InitialState`: the coins (one object each through `buildGenesisCoin`, ID from `GenesisCoinID`), the supply, the bonded total. The genesis built from flags is gone; the node seeds from `Config.Network`.
- `func (d *DAG) SeedGenesis(is genesis.InitialState, network [32]byte)`, the same function with the adoption record added, called between `New` and `Start`: under `commitMu`, one `Begin` and one `Commit` of `store.ledger` around the coins, both counters, the tracker entries and the adoption record. It emits `genesis.seeded` after the write.
- The adoption record: commit cursor, `epochStateKVs`, live validators, and one key holding the fingerprint. `AdoptState` already writes the first three with a mark in one batch at the end of a verified sync; it becomes `func (d *DAG) AdoptState(network [32]byte)`, the fingerprint takes the place of the mark, and genesis writes the same record. `ApplySnapshot` already replaces the whole storage in one write, so nothing written before it survives, a former fingerprint included: do not change that part, and write the record only after it and after `CheckRegimeState`, which runs on storage already replaced.
- `func AdoptedNetwork(db *storage.Storage) (id [32]byte, ok bool)` replaces `HasAdoptedState` and `MarkStateAdopted`. The record is complete whenever the key is there, so nothing else is checked.
- `func (s *Storage) Empty() bool`: nothing at all is stored. A read error stops the node, it never passes for an empty directory.
- The snapshot manager cuts nothing while no round is decided. Its format says "last decided round", and has no value for "none": a node that joined on such a snapshot would skip round 0 and pay other rewards at the first settlement. A joiner that finds no snapshot asks again, within its existing bound.

- [x] **Test:** genesis takes one write (reproduction) for one and for four founders; killed before it, the next start finds nothing and seeds everything; killed right after, before any committed round, it does not seed again, the founders are the live set and the counters are exact; the supply identity holds with coins and stakes; every coin is tracked and in the convergence fingerprint; a sync killed right after adoption resumes with the snapshot's live set and cursor; a refused sync leaves no fingerprint; no snapshot exists before the first decided round, and the first one counts round 0 in the rounds produced.
- [x] **Run, expect FAIL → implement → PASS** (`internal/genesis`, `internal/consensus`, `internal/sync`, `cmd/node`).
- [x] **Commit:** `Genesis and adoption reach the disk as one write`. Body: `[!]` a node killed just after its genesis would have written it again over its state; `[!]` a node that joined before the first decided round skipped it.

**As built:**
- The key is `m:adoptedNetwork`, and only a value of exactly 32 bytes counts. `genesis.Config`, `BuildInitialState` and `foundingBLSKey` are gone.
- `NewNode` already refuses to start without a network file. `(n *Node) seedGenesisState() error` seeds an empty directory, resumes an adopted one, and refuses one that holds state never adopted. Task 2.2 keeps these three outcomes in its table.
- `--initial-mint` still parses and does nothing, until Task 2.2 removes it. `test/harness/setup.go` still assumes a founder's stake is a tenth of it.
- A joiner whose peer has no snapshot asks again every second within its request timeout, and only when the peer closed the stream without an answer.

### Added to this batch: two registration bugs found by reviews of other branches

Both are on `main`. They are fixed here, each in its own commit, because the scenarios of this batch exercise them.
- [x] `A registration the pod would fail no longer admits its sender`: a registration must declare exactly the one singleton it creates (`createsOneSingleton`), or it is refused as `malformed_args`.
- [x] `A joining node counts itself when its peers do`: the node no longer adds itself to its own validator set when it submits its registration. `DAG.AddValidator` is gone. The node produces its first vertex once the round holding its registration is committed on its side.

### Task 2.2: A node starts from the file (complex, §2, §4)

**Two commits, two agents.** First everything but the first start of a founder (2.2a, `Nodes start from the network file`): a founder with an empty directory and no upstream then starts from the file at once. Then its first start with the question (2.2b, `A founder that lost its disk does not start again`), in `cmd/node/founder.go`. The harness tests pass after each.

**Files:** Create `cmd/node/founder.go` (first start of a founder), `cmd/node/settings.go` (options read from the file), and their tests. Modify `cmd/node/{config,node,init,sync,resume,checkpoint,main}.go` and their tests, `test/harness/{node,cluster}.go` and `node_test.go` for the launch arguments: the harness's own tests start real nodes, and must pass at the end of this task.

**Produces:**
- `--network <file>`, now mandatory. Removed flags: `--bootstrap`, `--initial-mint`, `--min-validators`, `--epoch-length`, `--max-churn`, `--transition-grace`, `--transition-buffer`, `--insecure-bootstrap`.
- Refusals before anything else: the local system pod does not hash to the file's; the adopted fingerprint is another one; the file lists another BLS key for this node's key.
- `func (n *Node) consensusOptions() []consensus.Option`: the only place that builds options, called by the start, resume, sync and listener paths. A path adds only what describes its own state (snapshot, listener mode).
- One function decides how the node starts, from the adoption record, the emptiness of the database, the upstream and the founder list, exactly as the table of §2. `NewNode` builds the engine only for a resume: a sync replaces the storage first, and a founder's first start asks its question first.
- **The listener follows the table too.** `fix/listener-mode` already makes it join, resume and stay a listener through the validators' code. What is left is its rows of the table, and the flag checks that name removed flags.
- **The network layer knows the founders before it connects**, so that it can keep room for validators in the mesh: the founders of the file until the engine exists, its live validators afterwards. The network layer owns the interface and every decision about connections; this task only plugs the two sources in. **Waits for `fix/mesh-limits`:** until that branch is merged here, the predicate decides who enters the mesh at all, and naming only the founders would shut everyone else out. The bullet and its test land with that merge.
- **First start of a founder, in this order:** (1) one handler installed, for vertex range requests, answering that it holds nothing; (2) network up; (3) the question; (4) the engine built, genesis written; (5) the other handlers installed, `Start`, the usual connections to the committee. Before step 4 nothing is signed, accepted or written: a submission makes a node produce, and round 0 is always open.
- **The question.** One bounded round of connections to the other founders. The key at the address must be the founder's. Each peer reached is read page by page from round 0 to its last vertex, the next page starting at the last round received, since a page can stop in the middle of a round. The node refuses to start, names `--bootstrap-addr`, the peer (key and address) and which of these it met:
  - a vertex signed by its own key, whatever its round: that is proof;
  - a lowest held round above 0: that is the peer's word;
  - another key at the address, an error, a timeout or an unreadable answer after a few tries, or one round that fills a whole page: that is not an absence, and nothing can be concluded.

  An unreachable peer, or one that holds nothing, is not an obstacle. `requestRangeFrom` returns the same thing for an error and for an empty answer, so it cannot be used as is. A vertex whose signature does not verify proves nothing and is ignored.
- `--faucet`, off by default. Without it `handleFaucet` signs nothing and answers with a fixed text saying that the faucet is disabled, which `bpctl` prints as it is. The harness and the README turn it on.
- Without `--trust-checkpoint`, a join is judged by the founders as epoch 0. Whether that is allowed is decided on the epoch of the snapshot, read before the replay: with short epochs, a join begun in epoch 1 ends in epoch 2. A snapshot past epoch 1 is refused, and the refusal asks for a checkpoint.

- [x] **Test, start:** each row of the table, for a node and for a listener; the four paths give the engine the same epoch length, churn cap and fee schedule, read back from the built engine; each refusal.
- [x] **Test, question:** a peer that holds this founder's vertex at round 0; one that holds it only past the first page; one running without round 0; one that has nothing yet; two founders asking each other at the same time, who both start; a peer that lies with a wrong signature or a malformed answer; one that accepts the connection and never answers; another key at the address; no peer at all. The error names the right peer among several. A client submission, a faucet request, a gossiped transaction and a gossiped vertex received during the question sign and write nothing, and a node killed during it starts normally afterwards.
- [x] **Test, faucet:** without the option, the request is refused with that text, nothing is submitted, and the node's coin keeps its version and balance; with it, the request is served as before.
- [ ] **Test, validators known to the network layer** (with the merge of `fix/mesh-limits`): the founders before the engine exists, the live validators after it, a founder that left included.
- [x] **Test, join:** without a checkpoint, a snapshot of epoch 0 and of epoch 1 (accepted, a replay that crosses a boundary included) and of epoch 2 (refused); a snapshot that claims another epoch 0 committee is joined with the founders; one that claims another epoch 1 committee is refused.
- [ ] **Run, expect FAIL → implement → PASS** (`cmd/node`, `test/harness`), then `go test -short ./... -timeout 300s`.
- [ ] **Commit:** `Nodes start from the network file`. Body: `[!]` two nodes started with different flags split; `[!]` a listener crashed while joining; `[!]` anyone could empty a founder's coin through its own node; `[+]` `--faucet`, off by default (breaking); `[-]` the eight flags (breaking).

**2.2a as built:**
- `decideStart()` in `cmd/node/start.go` returns `startResume`, `startSync` or `startFound`, and `goLive()` calls `runResume`, `runJoin` or `runFound`. `NewNode` checks the BLS key and the pod before the data directory exists, and decides the start before the state is read or a socket opened.
- `initConsensus` became `buildConsensus` (no loop runs), `resumeConsensus` and `foundConsensus` (build, genesis, `Start`). `enterMesh()` installs the handlers, listens, connects and cuts snapshots.
- The epoch that allows a join without a checkpoint is read from the engine once the snapshot is installed and before its loops start. `verifySyncedState` and `verifyJoin` take it as first argument.
- In the harness, `test/harness/network.go` writes the file, node 0 is its only founder, and every first joiner pins node 0's checkpoint: a founder alone cannot judge a late joiner when epochs are short. Task 2.3 removes both.
- `TestScenarioDomains` fails until Task 2.3: it asks for epochs under the minimum of the file.

**2.2b as built:**
- `cmd/node/founder.go`: `runFound()` calls `answerHoldingNothing()`, starts the network, calls `askOtherFounders(limits)`, and only then builds the engine. `enterMesh()` serves the resume alone.
- `consensus.VertexAuthor(data)` returns the author and the round of a vertex whose signature verifies, through the engine's own check. Task 3.3 changes that check, so nothing else has to follow in `founder.go`.
- `network.DecodeWholeVertexRangeResp(data, limit)` refuses an answer that is cut, malformed or too long, where the catch-up reader keeps what it can.
- A page shorter than the range limit is the end of what a peer holds. If answers are ever cut by size, this rule changes with them.
- A full page that brings no later round is a refusal.
- A founder whose address cannot be dialed, but that has a connection open to this node, counts as reached.
- In `internal/network`, a message received while nobody handles messages is no longer recorded as seen: the same vertex, sent again just after the question, was dropped as a duplicate.
- With a founder down, the others start about five seconds later: the timeout of the handshake.

### Task 2.2c: Each founder names its owner (§1)

**Files:** Modify `internal/genesis/{founder,network}.go`, `cmd/cli/{main,network}.go`, `test/harness/network.go`, their tests, and the tests that write a founder by hand (`cmd/node`, `internal/consensus`, `internal/sync`).

**Produces:**
- `Founder.Owner Hex32`, `json:"owner"`, mandatory. `NewFounder(key, owner, address, stake)`. An entry is refused when its owner is missing or is the node key itself, and says why. Two founders may have the same owner.
- The coin a founder must own at the start is its owner's: `checkFounders` looks the owner up, and `Validators()` sets the reward coin to `GenesisCoinID(f.Owner)`. The node key may have a coin or not.
- `bpctl network founder --key <file> --owner <pubkey-hex> --quic <addr> --stake <n>`.
- `bpctl --key <file> pubkey` prints the public key of a wallet without connecting to a node. Before a network exists, nothing else gives it. It refuses a missing `--key`: an ephemeral key would own coins nobody can spend.
- In the harness, the founder has an owner key of its own, with a starting coin taken out of the reserve, so that the supply does not move.

The owner is not in the validator set yet: nothing reads it after genesis, and the formats of the epoch state and of the snapshot do not move. Staked entry and exit adds it there.

- [x] **Test:** an entry without owner, and one whose owner is the node key, refused by the command and by the file; a founder whose owner has no coin, refused even when its node key has one; two founders with one owner, accepted, and both rewards reach the one coin with the supply unchanged; the reward of an epoch reaches the owner's coin and leaves the node's untouched; `pubkey` prints the key of the file, creates a missing file, and refuses no file.
- [x] **Run, expect FAIL → implement → PASS** (`internal/genesis`, `cmd/cli`, `internal/consensus`, `internal/sync`, `cmd/node`, `test/harness`).
- [x] **Commit:** `A founder names the owner of its stake`. Body: `[+]` owner of a founder in the network file (breaking); `[+]` `bpctl pubkey`; `[&]` the rewards of a founder go to its owner's coin.

**As built:** the harness owner's coin is 1,000,000, out of the reserve, and the default stake target leaves room for it. The harness does not keep the owner's private key: a scenario that signs as the owner has to save it. In `cmd/node` tests an owner gets an empty coin, so the supply figures stay. The tests on shared rewards are in `internal/consensus/owner_reward_test.go`.

### Task 2.2d: The birth date of the network (§1)

Same agent as Task 2.2c, in a commit of its own.

**Files:** Modify `internal/genesis/network.go`, `cmd/cli/{main,network}.go`, `test/harness/network.go`, their tests, and the tests that write a network by hand.

**Produces:**
- `Network.BornAt uint64`, `json:"born_at"`, in milliseconds since the Unix epoch. A file where it is missing or zero is refused, and says so.
- `bpctl network new [--born-at <date>]`, the date in RFC 3339 form, so that nobody writes seconds in place of milliseconds. Without it, the clock of the machine. The harness writes its own clock.

Nothing in the node reads it.

- [x] **Test:** a file without the date, and with zero, refused; the command with a date writes exactly that instant, a time zone other than UTC included; without one, a value between the clocks read before and after; a date that does not parse, or before 1970, refused with nothing written.
- [x] **Run, expect FAIL → implement → PASS**, the same packages.
- [x] **Commit:** `The network file states when the network is born`. Body: `[+]` `born_at`, mandatory in the network file (breaking).

**As built:** `--born-at` refuses any date before 1970, and 1970 itself, which is zero.

### Task 2.2e: The question asks for one vertex (complex, §2)

**Why:** 2.2b reads all that a peer holds, page by page, and takes a short page for the end. The consensus work is about to cut range answers by size, each round starting at a vertex drawn at random: a page would then be short anywhere, and a founder that lost its disk would start again without an error. A node already knows the last round of each producer (`store.lastRoundOf`), so one request answers the question whatever the length of the history.

**Files:** Modify `cmd/node/{founder,founder_test,founder_start_test,clienthandlers,vertexfetch,vertexfetch_test}.go`, `internal/network/{messages,messages_test}.go`, `internal/consensus/store.go` or a file beside it (+ test).

**Produces:**
- Request `MsgTagGetLastVertex = 0x27`: the tag and the producer's key, nothing more. Response `0x28`: whether the node holds any vertex, its lowest round, and the raw bytes of the last vertex it holds from that producer, or none. Both decoders refuse anything that is not exactly what the encoder writes.
- `func (d *DAG) LastVertexOf(producer Hash) []byte` and `func (d *DAG) LowestRound() (round uint64, held bool)`. The handler reads the vertex first and the lowest round after: rounds only ever leave by the bottom, so an absence is always judged on what is left.
- `askFounder` asks once, with the same tries and time limit per request. It refuses on: a vertex signed by this node's key; a lowest round above 0; an answer that is unreadable, or that shows a vertex this node did not sign, since that is not an absence. `answerHoldingNothing` answers this request, and no longer the range request.
- Gone: `readFounder`, `checkPage`, the total time limit, `DecodeWholeVertexRangeResp`, and the sentence about the first start on `vertexRangeChunk`.

- [x] **Test:** the tables of 2.2b follow, with their page cases replaced by: a vertex of this founder far above round 0 in a long history; a producer with several vertices at its last round; a vertex in this node's name that another key signed, refused; a peer that holds vertices but none of this founder. On the engine: the last vertex of a producer after a restart, of an unknown producer, and the lowest round of an empty store. On the messages: cut, too long, another tag. The tests of the start (together, one missing, alone, what enters during the question, killed during it) keep their assertions.
- [x] **Run, expect FAIL → implement → PASS** (`internal/network`, `internal/consensus`, `cmd/node`).
- [x] **Commit:** `A founder asks for its last vertex, not for the whole history`.

**As built:**
- The messages are in `internal/network/lastvertex.go`, the engine side in `internal/consensus/last_vertex.go`, and the handler beside the question, in `cmd/node/founder.go`. A node whose engine is not built yet answers an error: it cannot say what it holds, and must not say nothing.
- **`LowestRound` is the first round above the commit floor when a snapshot set one.** The lowest vertex held was not enough: any node accepts a round 0 vertex from a validator it knows, so a node that joined on a snapshot claimed to go back to round 0 as soon as a late founder sent its first vertex, and a founder that had lost its disk could start again.
- A founder reached on an older version gives no usable answer, so the start is refused.

### Task 2.3: Harness and scenarios (integration)

**In a pull request of its own,** on branch `feat/founded-clusters`, based on `feat/network-file`. Until it lands, seven scenarios are red on this branch alone, because their cluster has a single founder: it is alone in the committee of epoch 0, so it holds every object and leads every round (`Objects`, `ConsensusBasics`, `CLI`, `AnchorCrash`), decides as fast as its traffic asks (`JoinLoad`, `FullDisk`), and one asks for an epoch below the minimum (`Domains`). It is merged into this branch once reviewed, and the whole enters `main` at once.

**Files:** Modify `test/harness/{cluster,setup,node,options,diagnostics}.go` and their tests, the scenarios listed below, `test/TESTING.md`, `.github/workflows/` if a flag appears there. The whitepaper and the README went with the first pull request, their commands run as written. Create `test/scenarios/scenario_founders_test.go`.

**Produces:**
- `NewCluster` creates the keys, builds the file in process with `internal/genesis`, starts every node at once as a founder with an equal stake, and waits until every node is ready and has committed a round. Node 0 holds the reserve coin; every founder has an owner key apart from its own, whose coin receives its rewards. The stake setup, the strict regime wait, `WithoutStakeSetup` and the bootstrap role of node 0 are gone. A file can be built with more founders than nodes started, for the late founder.
- Until now every scenario went through a sync, a registration and a bond while its cluster formed. What only that passage exercised moves to a scenario written beforehand, on its own branch, that holds before and after this work: a node joins a very young cluster, registers, bonds, enters the committee at a boundary, becomes an anchor, and the quorum needs it once a founder stops. Merge it before removing the passage.
- `Restart` is the same for every node. `Spawn` is unchanged, with its checkpoint.
- `TestScenarioFounders`: three of four founders start and commit past the snapshot window; the fourth starts, catches up without a sync and reaches the same fingerprint; a founder restarted on an empty directory is refused and names the flag; the committee of epoch 0 is identical on all nodes after a validator joins during it.
- `TestScenarioChurn` starts from two equal founders. Every other scenario that relied on node 0 being the founder, or on the setup's registrations, is corrected. `TestScenarioDomains` moves to the shortest epoch the file accepts, and its waits, counted in epochs, follow.

- [ ] **Compile and run** the harness's own unit tests; `go vet ./test/...`.
- [ ] **Commit:** `Scenario clusters are founded from a network file`.
- [ ] **Orchestrator, after the push:** `TestScenarioFounders`, `Bootstrap`, `Joining`, `Churn`, `Epochs`, `ColdRestart`, `Consensus`, `Stake`, `Partition`, one at a time, then the rest of the corpus.

---

# Batch 3: the identity in signatures and connections

**In a pull request of its own,** after the first one is in `main`.

Starts once the change that makes an attestation cover the whole object is in the branch.

### Task 3.1: Clients read the network from their file (§5)

**Files:** Modify `pkg/client/{client,wallet,quic,holders}.go`, `pkg/daemon/daemon.go`, `cmd/cli/{main,commands}.go`, `test/harness/cluster.go`, callers in `test/scenarios/`.

**Produces:**
- `client.LoadNetwork(path) (*client.Network, error)`, giving the identity and the system pod. `client.NewClient(nodeAddr, network)`, `client.NewQUICTransport(nodeAddr, network)` and `daemon.New(nodeAddrs, network)` take it.
- `bpctl --network <file>`, mandatory for every command that connects. The system pod is no longer read from the node's status.
- A wallet file records the identity it was used with. Loading it for another network is refused.

- [ ] **Test:** a node that announces another system pod does not change what the client signs; a wallet of another network is refused; a wallet file without an identity loads and records it when saved.
- [ ] **Commit:** `Clients take the network from their own file`. Body: `[!]` a node could choose the pod a user signed for.

### Task 3.2: One signing function, and transactions (complex, §5)

**Files:** Create `internal/signing/signing.go` (+ test). Modify `internal/genesis/{transaction,declared_op,split}.go`, `internal/validation/validate.go`, `internal/consensus/txauth.go` and `New`'s options, `pkg/client/{transactions,sponsored,domain}.go`, `cmd/node` callers (registration, faucet).

**Produces:**
- `type Label byte` with one constant per row of §5, and `func Digest(label Label, network [32]byte, message []byte) [32]byte`: BLAKE3 of the label, the identity and the message, in that order. The first two have a fixed size, so the encoding is unambiguous.
- The transaction hash is `Digest(Transaction, network, body)` at every site that builds or checks one. `WithNetworkID` gives the identity to the engine, through `consensusOptions`.

- [ ] **Test:** the payment captured on one network is refused on the other, at submission and at commit (existing failing test); the same for a sponsored transaction, on both signatures; a hash without identity is refused; a transaction altered by one byte is still refused.
- [ ] **Commit:** `A transaction is signed for one network`.

### Task 3.3: Vertices and attestations (complex, §5)

**Files:** Modify `internal/consensus/{header,build,anchorbundle,anchorquorum,fault,validate}.go` where a header is hashed, `cmd/node/founder.go` (it verifies vertex signatures), `pkg/client/anchorheader.go`, `internal/attest/hash.go`, `internal/aggregation/{handler,verify}.go`, `cmd/node/aggregation.go`, `pkg/daemon/aggregation.go`.

**Produces:** the header identity and the object attestation go through `Digest` with their own label. The body hash keeps its own tag: it is never signed.

- [ ] **Test:** a vertex and an attestation of another network are refused (existing failing test for the vertex); for each ordered pair of labels, a signature made under one is refused under the other; a client refuses an anchor bundle of another network; a fault record still convicts, and one built from a vertex of another network does not.
- [ ] **Commit:** `Vertices and attestations are signed for one network`.

### Task 3.4: Refusal at connection (§6)

**Files:** Modify `internal/network/node.go` (`Config`, `NewNode`), `cmd/node/{init,registration}.go`, `pkg/client/quic.go`, `pkg/daemon/daemon.go`. Create `internal/network/alpn.go` (+ test).

**Produces:** one exported function in `internal/network` gives the protocol name of a network, `bluepods/<version>/<identity>`; the four fixed names are gone. The version is one constant beside it. A test hashes the protocol constants that nodes must share (fee schedule, commission, voting cap, minimum stake, shortest epoch, grace window, silence span, default gas limit) and compares the result with a recorded value: its failure message says to raise the version and record the new value. Several are unexported in `internal/consensus`, so the test lives there. `network.Config` carries the identity, and `NewNode` fails without it. A failed negotiation is reported as "another network or another version".

- [ ] **Test:** two networks: a node is refused by a node and a client by a node, during the handshake, with that error; the same network connects; two versions with the same file refuse each other; `NewNode` without an identity fails.
- [ ] **Commit:** `A connection from another network is refused at the handshake`.

### Task 3.5: Scenario and documents (integration)

**Files:** Create `test/scenarios/scenario_two_networks_test.go`. Modify `test/TESTING.md`, `docs/WHITEPAPER.md` (sections 5, 6, 11 and 12), `README.md`, `cmd/cli` usage.

**Produces:** two clusters whose files share their keys and coins and differ by their name. A client and a node of one are refused by the other. A payment captured on the first, sent over a connection that carries the second's name, changes nothing there: same balance, same fingerprint on every node.

- [ ] **Compile;** the orchestrator runs the scenario, then the full corpus.
- [ ] **Commit:** `Scenario: nothing crosses from one network to another`.

---

## Deployment notes

- A chain started before this change cannot be continued: formats and signatures differ.
- Every node needs the same file, and its eight former flags must leave the service definitions.
- Order with the other branches: on top of the atomic round write and the snapshot residue fix; the stream release fix before Task 3.4; the whole-object attestation before Task 3.3. The consensus work rebases on batch 2.
