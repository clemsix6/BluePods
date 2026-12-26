# Rule Changes Implementation Plan

> **For agentic workers:** batches are executed in order, one at a time, one task at a time, **each task ending in exactly one commit**. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A network moves from one version of its rules to the next at the same round on every node, and a node that does not know the next version stops and says so.

**Architecture:** Each vertex announces a version in its signed body. The engine keeps the lowest one per validator and per epoch, beside the counts of produced rounds, and reads them at the boundary that settles that epoch's rewards. They are final everywhere by then, provided every node applies the same vertices, which the common depth of causal batches brings. The decision is state: it is written with the commit cursor and travels to joining nodes. One function gives the rules of a version, and the engine asks it once per epoch.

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
| 1 | The version in the vertex | 5, 12 | Batch 6 of the three-round commit plan (#16), where the signed bytes become the bytes that travel | own pull request |
| 2 | The rules of an epoch | 4 | Batch 4 of the protocol constants | `review`, complex |
| 3 | The count, the decision and the switch | 5, 6, 8 | Batch 2, network time, the common depth (`2026-12-26-common-dag-depth.md`), batch 4 of #16 for strict production, the signed record of provable state (#58) | `review`, complex |
| 4 | What people see, and who is turned away | 6, 8 | Batch 3, the page of the node (#77) | |
| 5 | The switch on a cluster, and the documents | 11, 12 | Batch 4 | |

Batch 1 goes first and alone because it changes a format: it has to land before a network that lasts. The others can follow later without changing the vertex again.

---

# Batch 1: the version in the vertex

### Task 1.1: Every vertex announces a version (integration)

**Files:** `types/vertex.fbs` and its generated files; create `internal/genesis/rules.go`; modify `internal/consensus/build.go`, `internal/consensus/validate.go`, the identity fixtures and coverage tests (`identity_fixture_test.go`, `identity_coverage_test.go`), `internal/consensus/header_test.go`, `docs/WHITEPAPER.md`.

This task is written for the format batch 6 of #16 leaves: a body signed and carried as it is, that nothing rebuilds. If this field has to go in earlier, the task is rewritten first.

- [ ] The body gains `rules:uint64`, last, described as the version of the rules its producer is ready for.
- [ ] `genesis.FirstRules` is 1, the version of the code and the network file at launch. Every node announces it.
- [ ] The field is in the **body**. The header that light clients verify keeps its size.
- [ ] A vertex that announces 0 is refused, by a named error, once its signature is verified. FlatBuffers does not write a zero, so this also catches a vertex made without the field.
- [ ] Any other number is accepted: a node does not know the versions of tomorrow.
- [ ] The golden vector of the body hash changes, and its test says why.
- [ ] Tests: a body whose version is changed after signing is refused; 0 is refused; the largest number is accepted; the coverage test walks the field with the others.
- [ ] Whitepaper section 5: the vertex carries the version its producer is ready for.

---

# Batch 2: the rules of an epoch

Nothing changes on the network in this batch. Every existing test passes unmodified, except where a constructor gains an argument.

### Task 2.1: One function gives the rules

**Files:** `internal/genesis/rules.go`.

- [ ] `Rules` holds the version, the prices, the minimum stake, and the minimum of copies if its batch has landed. It may also carry one function that changes the state when the version enters. The first version has none. `genesis` declares the small interface of reads and writes that function receives, since `internal/state` imports `genesis` and not the reverse. They go through the write of the boundary round. `RulesOf(version, network)` returns those of the network file for the first version, and false for any other.
- [ ] `NextRules(version)` returns the version this release is ready for once `version` is in force: the one that follows it if the release knows one, else `version` itself.
- [ ] A test walks the known versions: each one follows a known one, and none follows itself.

### Task 2.2: The engine reads the rules of the epoch it commits (complex)

**Files:** `internal/consensus/dag.go`, `internal/consensus/domainops.go`, `internal/consensus/commit.go`, `internal/consensus/epoch.go`, `internal/state/state.go`, `cmd/node/indexing.go`, `cmd/node/aggregation.go`, `cmd/node/settings.go`, `cmd/node/clienthandlers.go`.

- [ ] The engine receives the function that gives the rules, in place of the prices. **The minimum stake is in `Rules`, and bonds do not read it yet**: they check none today, and the staked entry of validators is what turns it on. `mustFeeParams` returns the prices of the version in force, and keeps failing loudly when nothing was given.
- [ ] The rules in force and the ones decided are published in `epochSnapshot`, with the committees they go with. Production and client requests read them there, never under `commitMu`, and never pair one epoch with the version of another.
- [ ] The state receives the prices and the instructions per gas with each transaction, instead of keeping its own copy from the start (`initFeeSystem`).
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
- [ ] It is written with the commit cursor, with the four accumulators already there. Its encoding is sorted, so two nodes write the same bytes.
- [ ] It joins the signed record in this task: a node stops when it writes a key the record does not know. A joining node reads it there and nowhere else. Missing or cut short, it is refused by name, never read as an empty count.
- [ ] Production announces `NextRules` of the version in force in the epoch of the vertex's **round**. The epoch field of the header follows the commit cursor, and is not it.
- [ ] Tests: two versions in one epoch, in either order, keep the lowest; two vertices in one round; a vertex of the closing epoch applied after the boundary counts for its own epoch; a restart and a join in the middle of an epoch change nothing; the entry cut at every length is refused.
- [ ] Relation test: the common depth is no longer than the shortest epoch the network file allows. A vertex as late as the depth allows is counted by every node, one that joined included.

### Task 3.2: The decision at a boundary (complex)

**Files:** create `internal/consensus/rules_decision.go`; modify `internal/consensus/epoch.go`, `internal/consensus/epoch_persist.go`, `internal/genesis/network.go`, `cmd/cli/network.go`, `test/harness/network.go`, `internal/events/`.

- [ ] The network file gains `rules_delay`, in milliseconds, required. `bpctl network new` writes three days, and the harness its own value. Zero is allowed, for a test network. A file without it is refused by name.
- [ ] The two thresholds are constants of the engine, in thousandths: 800 to accept, 900 to skip the delay.
- [ ] `decideRules` runs in `transitionEpoch`, once the committee of the new epoch is frozen. It reads the announcements of the epoch whose rewards this boundary settles, weighs them in the **new** committee with `cappedStakeOf`, then forgets them.
- [ ] In order:
  1. if a version is decided for the epoch that opens, it is in force: its function on the state runs, in the write of this round and after the new committee is frozen, so a change to the stakes counts from the next boundary. The accepted version and the decided one are both cleared, and the announcements read are ignored;
  2. if a version is decided for later, nothing else happens;
  3. a version above the one in force, announced by at least the first threshold, is accepted. The network time of the boundary is kept the first time, and stays until **another** version is accepted;
  4. an accepted version still at the threshold is decided if the delay has passed, or at once at the second threshold. It is in force from the epoch after the one that opens.
- [ ] The version in force, the one accepted with its date and the one decided with its epoch are written with the epoch state, and join the signed record in this task.
- [ ] A committee without stake accepts nothing, as `quorumReached` already refuses.
- [ ] Events: `rules.accepted` (version, date), `rules.decided` (version, epoch), `rules.activated` (version, epoch).
- [ ] Tests: each threshold, one unit of weight under and exactly on it; a validator above the voting cap counts for the cap; one that signed nothing, one that announces a version nobody knows, one that left or entered between the announcements and the count; accepted, lost, then accepted again keeps the first date; 90% before, during and after the delay; two versions one after the other; five boundaries after a switch, nothing is accepted nor decided again, and the next version is; a network whose time does not move decides nothing; one that stops during the delay and starts again after the date decides at its first boundary.
- [ ] Test: three engines commit the rounds around a boundary in different batches, one restarts between the count and the switch, and all decide the same version for the same epoch.

### Task 3.3: The node that does not know the version stops (integration, complex)

**Files:** `internal/consensus/epoch.go`, `internal/consensus/commit.go`, the production of vertices, `cmd/node/node.go`, `cmd/node/init.go`, `internal/events/`.

- [ ] Production signs a round only if its epoch is at most the one after `currentEpoch`, and only under rules it knows. The version of an epoch is decided at the boundary that opens the epoch before it, so the first condition ensures that a node never signs without knowing the decision. Strict production (#16, Task 4.2) allows one round more: its committee is that of the previous round. Test at the first round of the epoch after next.
- [ ] **The node stops as soon as it holds a quorum of the last round of an epoch, when the version of the next one is decided and unknown to it.** It checks this when a vertex arrives, when its own vertex is added, once that one is sent, when a boundary is committed, and at start, from its directory, before it opens any connection. The engine tells the node, which leaves with an error naming the version it needs, and a non-zero code.
- [ ] **At start, a node also stops if it does not know the version in force**, quorum or not: its operator went back to an older release after the switch. Same error, same event. Test: cross the switch, then start the old release on the same directory.
- [ ] The commit loop refuses to commit a boundary round that opens an epoch whose rules it does not know. The round and the change of state of the new version stay for the release that knows it, which runs them in one write.
- [ ] Event: `rules.unknown` (version, step), once per step. Here, the step is `stopped`.
- [ ] Tests, on the node left behind: nothing is signed for the next epoch; the last round is not committed; a second start stops the same way, without opening a connection. Given a function that knows the version and changes the state at its entry, the same directory resumes, runs that change once, and reaches the state of the others.
- [ ] Test: the new version changes the form of vertices, so the node refuses all those of the next epoch. It stops all the same.
- [ ] Test: the last round before and the first after follow their own rules, on a node ahead of the others, one that lags by several rounds, and one that replays from its directory.

---

# Batch 4: what people see, and who is turned away

### Task 4.1: The status and the warnings

**Files:** `internal/network/` (status response), `cmd/node/clienthandlers.go`, `cmd/cli/commands.go`, `pkg/client/`, the page of the node, `internal/events/`.

- [ ] The status gives the version in force and its prices, the highest version this release knows, the one accepted with the date from which it may be decided, and the one decided with its epoch.
- [ ] It also gives the share of the stake that announces another version, over the epoch being committed. This figure is information: nothing is decided on it.
- [ ] A node says that a release exists as soon as one member of the committee announces a version it does not know. It names the unknown version with the most weight, and says it again when that one changes, so that an absurd number announced by one validator does not hide the real one. It then says that a version is accepted, with its date, then decided, with its epoch. Each step emits `rules.unknown` once, writes in the log at each boundary, and shows in a banner on the page of the node. `bpctl status` prints it first, with what to install.
- [ ] Test: each of the three steps, an absurd version announced before the real one, and none on a node that knows the version.

### Task 4.2: Joining and signing (integration)

**Files:** `internal/sync/`, `cmd/node/sync.go`, `pkg/client/client.go`.

- [ ] A joining node reads the versions in the signed record before it applies anything it received, and refuses by name a network whose version it does not know, in force or decided.
- [ ] The client library takes the version from the same reading of the status as the epoch (`currentEpoch`), which it already asks again once it is no longer fresh, and after a refusal. It signs nothing under a version it does not know, and its error names it. Prices come from the status, not from the network file.
- [ ] A vertex or a transaction in a form that only a later version allows is a matter for the release that brings it. This batch adds no such form.
- [ ] Tests: a joiner facing each of the two cases; **a peer that lies about the version**, in both directions; a node that joined between the count and the switch, and switches with the others; a client whose session crosses the switch, to a version it knows and to one it does not.

---

# Batch 5: the switch on a cluster, and the documents

### Task 5.1: A second release in the harness

**Files:** `test/harness/build.go`, `test/harness/cluster.go`, `internal/genesis/`.

- [ ] A build tag that only the harness uses adds a version 2, which changes one price and writes one mark in the state at its entry. A test of the ordinary build checks that version 2 does not exist there.
- [ ] The harness builds that second binary on demand, and restarts one node with it, on the same directory.

### Task 5.2: The scenario

- [ ] `TestScenarioRuleChange`: five nodes with a delay of a few seconds, while transactions flow. Updated one by one, the version is accepted at the fourth. The delay passes, the version is decided, and the price changes at the same round on the four. The fifth warns at each step, signs nothing past its last epoch, stops with its message, stops again when restarted, then returns with the new release and ends in the same state, mark included.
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
- **No second version is published before the content hash is in the state** (#95, spec §12): until then, the late validators could freeze objects.
- Breaking for clients: the status response in batch 4.

## What this plan leaves out

Out of scope in the spec (§2): choosing values by vote, changing the length of an epoch, going back to an earlier version, and starting a stopped network again under new rules.
