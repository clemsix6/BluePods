# Rule Changes Implementation Plan

> **For agentic workers:** batches are executed in order, one at a time, one task at a time, **each task ending in exactly one commit**. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A network moves from one version of its rules to the next at the same round on every node, and a node that does not know the next version stops and says so.

**Architecture:** Each vertex announces a version in its signed body. The engine keeps the lowest one per validator and per epoch, beside the counts of produced rounds, and reads them at the boundary that settles that epoch's rewards, when they are final everywhere. The decision is state: it is written with the commit cursor and travels to joining nodes. One function gives the rules of a version, and the engine asks it once per epoch.

**Spec:** `docs/superpowers/specs/2026-12-26-rule-changes-design.md`. Section numbers below (§) refer to it.

## Global constraints

- **Two nodes never disagree on the version of an epoch.** Everything the count reads comes from committed history: never the live validator set, never a clock, never what is merely received.
- A threshold, a delay or a version is defined once, with a name, and a test reads it by that name. No comment states a figure the code holds.
- Every new state change has its constructor in `internal/events`.
- Consensus tests run in the foreground, one package at a time, bounded. Scenarios are run by the session, on GitHub, never by an implementer.
- The repository is public: no personal name, path or secret. Commits: title with no prefix, body lines `[+] [-] [&] [!]`, no footer.

## Batches

| Batch | Subject | Spec § | Starts after | Marks |
|---|---|---|---|---|
| 1 | The version in the vertex | 5, 12 | The consensus fixes that touch the canonical body (#71, #16, #94) | own pull request |
| 2 | The rules of an epoch | 4 | Batch 4 of the protocol constants | `review`, complex |
| 3 | The count, the decision and the switch | 5, 6, 8 | Batch 2, network time | `review`, complex |
| 4 | What people see, and who is turned away | 6, 8 | Batch 3 | |
| 5 | The switch on a cluster, and the documents | 11, 12 | Batch 4 | |

Batch 1 goes first and alone because it changes a format: it has to land before a network that lasts. The others can follow later without changing the vertex again.

---

# Batch 1: the version in the vertex

### Task 1.1: Every vertex announces a version (integration)

**Files:** `types/vertex.fbs` and its generated files; create `internal/genesis/rules.go`; modify `internal/consensus/build.go`, `internal/consensus/vertex_form.go`, the checks that `AddVertex` runs, `internal/consensus/header_test.go`, `docs/WHITEPAPER.md`.

- [ ] The table gains `rules:uint64`, last, described as the version of the rules its producer is ready for.
- [ ] `genesis.FirstRules` is 1, the version of the code and the network file at launch. Every node announces it.
- [ ] The field is part of the **body**: `buildUnsignedVertex` writes it, `rebuildBody` carries it, `addTo` writes it. The header that light clients verify keeps its size.
- [ ] A vertex that announces 0 is refused, by a named error, once its signature is verified. FlatBuffers does not write a zero, so this also catches a vertex made without the field.
- [ ] Any other number is accepted: a node does not know the versions of tomorrow.
- [ ] The golden vector of the body hash changes, and its test says why.
- [ ] Tests: a body whose version is changed after signing is refused; 0 is refused; the largest number is accepted; a vertex rebuilt from its bytes is identical.
- [ ] Whitepaper section 5: the vertex carries the version its producer is ready for.

---

# Batch 2: the rules of an epoch

Nothing changes on the network in this batch. Every existing test passes unmodified, except where a constructor gains an argument.

### Task 2.1: One function gives the rules

**Files:** `internal/genesis/rules.go`.

- [ ] `Rules` holds the version, the prices, the minimum stake, and the minimum of copies if its batch has landed. `RulesOf(version, network)` returns those of the network file for the first version, and false for any other.
- [ ] `NextRules(version)` returns the version this release is ready for once `version` is in force: the one that follows it if the release knows one, else `version` itself.
- [ ] A test walks the known versions: each one follows a known one, and none follows itself.

### Task 2.2: The engine reads the rules of the epoch it commits (complex)

**Files:** `internal/consensus/dag.go`, `internal/consensus/domainops.go`, `internal/consensus/commit.go`, `internal/consensus/epoch.go`, `internal/state/state.go`, `cmd/node/indexing.go`, `cmd/node/settings.go`, `cmd/node/clienthandlers.go`.

- [ ] The engine receives the function that gives the rules, in place of the prices and the minimum stake. `mustFeeParams` returns the prices of the version in force, and keeps failing loudly when nothing was given.
- [ ] The state receives the prices with each transaction, instead of keeping its own copy from the start.
- [ ] A transaction reads the rules of the epoch that commits it. A boundary runs under those of the epoch that closes, up to its last step, which sets the version of the epoch that opens.
- [ ] A submission is checked against the version in force at the commit cursor. That check only spares a useless trip: the one at commit decides.
- [ ] Test, with a function given by the test that knows a second version: set in force by hand at a boundary, its prices apply from the first round of the new epoch, and not to the boundary round.

### Task 2.3: Money across a change of prices (integration)

- [ ] Tests, crossing a boundary where every price changes: an object created before and deleted after returns 95% of what was **locked**, not of the new price; a lease paid before keeps its end; the supply is exact at every round.

---

# Batch 3: the count, the decision and the switch

### Task 3.1: Who announced what

**Files:** create `internal/consensus/rules_announced.go`; modify `internal/consensus/commit.go`, `internal/consensus/epoch_accumulators.go`.

- [ ] For each epoch in flight, the lowest version each producer announced. It is updated in `applyBatch`, for **every** vertex applied, in the epoch of its round (`commitEpochForRound`). Counting only the first vertex of a round would let two vertices of one producer give two answers.
- [ ] It is written with the commit cursor and carried to joining nodes, with the four accumulators already there. Its encoding is sorted, so two nodes write the same bytes.
- [ ] Production announces `NextRules` of the version in force in the epoch of the vertex.
- [ ] Tests: two versions in one epoch, in either order, keep the lowest; two vertices in one round; a vertex of the closing epoch applied after the boundary counts for its own epoch; a restart and a join in the middle of an epoch change nothing.

### Task 3.2: The decision at a boundary (complex)

**Files:** create `internal/consensus/rules_decision.go`; modify `internal/consensus/epoch.go`, `internal/consensus/epoch_persist.go`, `internal/genesis/network.go`, `internal/events/`.

- [ ] The network file gains `rules_delay`, in milliseconds, required. `bpctl network new` writes three days. Zero is allowed, for a test network. A file without it is refused by name.
- [ ] The two thresholds are constants of the engine, in thousandths: 800 to accept, 900 to skip the delay.
- [ ] `decideRules` runs in `transitionEpoch`, once the committee of the new epoch is frozen. It reads the announcements of the epoch whose rewards this boundary settles, weighs them in the **new** committee with `cappedStakeOf`, then forgets them.
- [ ] In order:
  1. if a version is decided for the epoch that opens, it is in force, and the announcements read are ignored;
  2. if a version is decided for later, nothing else happens;
  3. a version other than the one in force, announced by at least the first threshold, is accepted. The network time of the boundary is kept the first time, and stays until **another** version is accepted;
  4. an accepted version still at the threshold is decided if the delay has passed, or at once at the second threshold. It is in force from the epoch after the one that opens.
- [ ] The versions and the date are written with the epoch state, and carried to joining nodes. If the signed record of provable state is in the code, they join it: a joining node must not take them from whoever serves it.
- [ ] A committee without stake accepts nothing, as `quorumReached` already refuses.
- [ ] Events: `rules.accepted` (version, date), `rules.decided` (version, epoch), `rules.activated` (version, epoch).
- [ ] Tests: each threshold, one unit of weight under and exactly on it; a validator above the voting cap counts for the cap; one that signed nothing, one that announces a version nobody knows, one that left or entered between the announcements and the count; accepted, lost, then accepted again keeps the first date; 90% before, during and after the delay; two versions one after the other; a network whose time does not move decides nothing.
- [ ] Test: three engines commit the rounds around a boundary in different batches, one restarts between the count and the switch, and all decide the same version for the same epoch.

### Task 3.3: The node that does not know the version stops (integration, complex)

**Files:** `internal/consensus/epoch.go`, `internal/consensus/commit.go`, the production of vertices, `cmd/node/node.go`, `cmd/node/init.go`, `internal/events/`.

- [ ] Production signs nothing for an epoch whose rules it does not know. Since it runs at most one epoch ahead of the commit cursor, the decision is always known in time. A test holds that relation.
- [ ] At the boundary, the node writes the round and the version in force **in the same write**, then the commit loop stops. It decides no later round. The engine tells the node, which leaves with an error naming the version it needs, and a non-zero code.
- [ ] A node that starts reads the version in force from its directory before it opens any connection, and stops with the same error if it does not know it.
- [ ] Event: `rules.unknown` (version, epoch), once.
- [ ] Tests: on the node left behind, the last round is whole on disk, nothing is signed for the next epoch, and a second start stops the same way. Given the function that knows the version, the same directory resumes and reaches the state of the others.
- [ ] Test: a crash between the write and the stop leads to the same place.

---

# Batch 4: what people see, and who is turned away

### Task 4.1: The status and the warnings

**Files:** `internal/network/` (status response), `cmd/node/clienthandlers.go`, `cmd/cli/commands.go`, `pkg/client/`, `cmd/node/` (page of the node, if #77 has landed).

- [ ] The status gives the version in force and its prices, the highest version this release knows, the one accepted with the date from which it may be decided, and the one decided with its epoch.
- [ ] It also gives the share of the stake that announces another version, over the epoch being committed. This figure is information: nothing is decided on it.
- [ ] A node that does not know the accepted or the decided version says so in its log at each boundary, and `bpctl status` prints it first, with what to install.
- [ ] Test: the message at each of the three steps of §6, and none on a node that knows the version.

### Task 4.2: Joining and signing (integration)

**Files:** `internal/sync/`, `cmd/node/sync.go`, `pkg/client/`.

- [ ] A joining node reads the version in force before it applies anything it received, and refuses by name a network whose version it does not know. It also refuses one where such a version is decided: it would stop minutes later.
- [ ] The client library reads the version once per session and again after a refusal. It signs nothing under a version it does not know, and its error names it. Prices come from the status, not from the network file.
- [ ] A vertex or a transaction in a form that only a later version allows is a matter for the release that brings it. This batch adds no such form.
- [ ] Tests: a joiner facing each of the two cases; a client facing an unknown version.

---

# Batch 5: the switch on a cluster, and the documents

### Task 5.1: A second release in the harness

**Files:** `test/harness/build.go`, `test/harness/cluster.go`, `internal/genesis/`.

- [ ] A build tag that only the harness uses adds a version 2, which changes one price and nothing else. A test of the ordinary build checks that version 2 does not exist there.
- [ ] The harness builds that second binary on demand, and restarts one node with it, on the same directory.

### Task 5.2: The scenario

- [ ] `TestScenarioRuleChange`: five nodes with a delay of a few seconds, while transactions flow. Updated one by one, the version is accepted at the fourth. The delay passes, the version is decided, and the price changes at the same round on the four. The fifth warns at each step, signs nothing past its last epoch, stops with its message, stops again when restarted, then returns with the new release and ends in the same state.
- [ ] The harness checks that every node saw the same `rules.activated`, at the same epoch. The money is conserved throughout.
- [ ] The scenario runs on GitHub.

### Task 5.3: The documents (integration)

- [ ] Whitepaper: a section on changing the rules, in place of the lines that mention governance without saying how. The table of values says which ones a version can change.
- [ ] `test/TESTING.md`: the new events, the second binary, the scenario.
- [ ] The roadmap loses the entry, if it has one, and gains the restart of a stopped network under new rules (§7).

---

## Deployment notes

- **Batch 1** changes the vertex: every node of a network moves together, and test networks start again.
- **Batch 3** adds a required field to the network file. An older file is refused by name.
- Breaking for clients: the status response in batch 4.

## What this plan leaves out

Out of scope in the spec (§2): choosing values by vote, changing the length of an epoch, going back to an earlier version, and starting a stopped network again under new rules.
