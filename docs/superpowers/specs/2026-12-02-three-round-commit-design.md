# Admissible vertices, three-round commit and paced production design

**Goal:** Make the commit rule agree on every honest node whatever subset of the DAG it holds, and let rounds advance on evidence rather than on a fixed tick. Three corrections, in dependency order:

1. **Admissible vertices.** A vertex counts in the commit rule (as an anchor candidate, a vote, a non-vote, a certificate or a resolving anchor) only if its stored parents carry a stake quorum of the previous round. Thin vertices stay stored and relayed and are committed as history, but they never weigh in a decision.
2. **Three-round commit.** The two-round anchor decision is replaced by the Mysticeti rule: propose at round N, vote at N+1, certify at N+2, decide directly from a quorum of certificates or a quorum of non-votes, and decide an undecided round from the first later committed anchor at round N+3 or above.
3. **Paced production.** A vertex is produced when the previous round holds a stake quorum, the previous round's designated anchor has arrived or a short timeout has expired, and a minimum delay has passed since this node's own last vertex. An idle heartbeat keeps the network alive at today's cadence.

**Why now:** `anchorStatus` (`internal/consensus/anchor_decision.go:74`) resolves an undecided round through the first later certified anchor, including the round immediately above (`anchor_decision.go:83-84`), while the round's own direct verdict can still form from vertices not yet received. Two honest nodes holding the same DAG, one completely and one partially, return opposite verdicts for the same round, in both directions, and `commitNextRound` (`internal/consensus/commit.go:98`) advances the cursor irreversibly on either. The reproduction (two tests inserting vertices straight into the store) fails on current code. Separately, vertex ingress enforces no parent stake quorum (`validateParentsQuorum`, `internal/consensus/validate.go:346`, is a one-known-parent presence check), and every quorum-intersection argument for a DAG commit rule, the current one included, rests on one. The fixed 500 ms production tick (`dag.go:20`, `shouldTriggerProduction` at `dag.go:1046`) hides both problems by letting every node collect a full round before producing; network-speed production would expose them, which is why the rule and the admissibility predicate land and are proven before production changes.

These failures also happen on live five-node clusters running current code:

- **Fork.** In a 4|1 partition, the four-node side skipped a round that the isolated node committed after the heal. The four nodes held three citations of the round's anchor and resolved it through the anchor one round above, which did not cite it; the isolated node held its own vertex, the fourth citation, and committed directly. The scenario ended green because its rollback check reads committed anchors only.
- **Permanent halt.** With one validator of five dead, the commit cursor stops for good a few rounds after the strict regime starts while production runs on. Bootstrap production lets each validator advance on a single parent, so validators drift apart by several rounds and the leading one cites only itself. That drift spills into the first strict rounds, where one live validator that does not cite the anchor is enough to leave a round undecided. When the round above it is undecided too and only the dead validator's silence rules its certification out, `scanPastUndecided` (`anchor_decision.go:117`) waits for vertices that will never exist. Every node holds the whole DAG; nothing is missing.

- **Fork during bootstrap.** On a loaded machine, with no crash and no partition, the registration of the fifth validator committed at round 113 on two nodes and at round 116 on the three others. Each registration refreezes the epoch-0 committee, so the two groups designated different producers from the next round on, and ninety rounds were decided differently.

The last one is out of reach of any commit rule: nodes that disagree on the committee cannot agree on a decision. The bootstrap regime therefore goes away. The committee of epoch 0 is a list given to every node at construction and frozen there, every round is strict, and registrations and bonds count from the first boundary, as in every later epoch.

Replaying the halted cluster's DAG through a prototype of the rule below decides every round up to the last two, identically on the four live nodes.

**Guiding principle:** Safety is a function of the DAG alone. Every predicate the commit rule evaluates is a deterministic function of signed vertex bytes and of a stake snapshot every node deciding the same round resolves identically; when a node lacks the evidence, it waits, it never guesses. Production timing decides only when vertices appear and which parents they cite, never what the committed log says.

---

## 1. Scope and non-goals

In scope:

- An admissibility predicate evaluated by the commit rule, and the production gate that keeps honest vertices admissible.
- Ingress whose outcome never depends on the receiver's progress: a vertex waits for every parent it lists, and nothing a receiver could decide differently refuses one for good (section 3.6).
- One vertex per validator per round across restarts, and a lagging validator that rejoins the frontier (section 3.7). The safety argument assumes the first; the quorum of a small committee needs the second.
- The three-round decision rule, its safety and liveness arguments, and the removal of the two-round rule with its guards.
- The removal of the bootstrap regime from the commit rule and from production. The committee given at construction, the frozen epoch 0, and the flags and persisted state of the regime are a separate change; the two share one interface, `consensus.New` taking the founding committee (section 4.10).
- One change of the vertex format, so that the signed bytes are the bytes that travel (section 3.8).
- Production conditions, the round cursor, and the round-denominated parameters whose wall-clock meaning the new cadence changes enough to break a feature.
- Events, unit regression tests, a randomized-delivery property test, scenario extension, and alignment of the whitepaper and README.

Non-goals:

- **No admissibility check at ingress.** Admissibility is a decision-time property (section 3.2 explains why). The only change to `validateVertex` (`validate.go:55`) is section 3.6.
- Attestation proof binding, holder assignment, gas metering, pod deployment.
- Pre-existing issues found on the way are reported in section 10, not fixed.

---

## 2. Reference: the Mysticeti rule and where BluePods differs

Taken from the paper (arXiv 2310.14821, v6), not from memory:

- **Vote (support).** A block B' supports a past block B = (A, r, h) "if, in the depth-first search performed starting at B' and recursively following all blocks in the sequence of blocks hashed, block B is the first block encountered for validator A at round r" (section II-C; `IsVote`/`SupportedBlock`, Algorithm 2). A correct validator therefore supports at most one block per slot (Lemma 4).
- **Certificate.** "At least 2f + 1 blocks at round r + 1 support a block B... Any subsequent block (illustrated at r + 2) that contains in its history such a pattern is called a certificate for the block B" (section II-C). Algorithmically, `IsCert(b_cert, b_proposer)` counts the votes among `b_cert.parents` (Algorithm 2, lines 24-26).
- **Direct rule.** To-commit when the slot accumulates 2f + 1 certificate blocks at the decision round r + 2; to-skip when 2f + 1 blocks at r + 1 "do not support it or support no proposal" (section III-B); algorithmically, blocks with no parent authored by the proposer (`SkippedProposer`, Algorithm 2, lines 27-32).
- **Indirect rule.** The anchor is "the first slot with the round number (r' > r + 2) that is already marked as either undecided or to-commit". An undecided anchor leaves the slot undecided; a committed anchor commits the slot if it causally references a certificate for it, and skips it otherwise (section III-B; `TryIndirectDecide`, `CertifiedLink`, Algorithm 3).
- **Commit sequence.** Slots are committed in order and the sequence stops at the first undecided slot (section III-B, step 3).
- **Block validity.** A block carries "at least 2f + 1 distinct hashes of blocks from the previous round" and is valid only if "within the sequence of past blocks, there are 2f + 1 blocks from the previous round" (section II-C).
- **Leader timeout.** Validators at r + 1 wait a timeout for the primary block of r before broadcasting; "if the block is in the view of a validator at r + 1 we further require the validator to wait another timeout for r + 2 or until there are 2f + 1 votes for the primary block of r" (section II-C, liveness intuition). Liveness after GST is proven with that double wait (Lemmas 8-10, 12).
- **Equivocation.** "At most one of these equivocating blocks can gather support from 2f + 1 validators" (section II-C, Lemma 5); a certified block is processed even if its author equivocated.

Where BluePods differs, and why safety still holds:

| Mysticeti | BluePods | Why it is safe |
|---|---|---|
| 2f + 1 blocks | Capped-stake quorum `3 x capped_sum >= 2 x capped_total` (`stake.go:48`, `stake.go:64`), distinct producers | Any two quorums over one weight function intersect in at least a third of the capped total, which exceeds the faulty stake under the assumption below. Counting is per distinct producer, so an equivocator contributes its weight once per set. |
| Several proposer slots per round, round-robin | One designated anchor per round, drawn by hash among eligible committed members, by capped stake (`anchorProducerFor`, `anchor.go:26`; section 4.12) | The paper's proofs are per slot; a single slot per round is the special case `numOfProposers = 1`. Designation is a deterministic function of committed state, identical on every node deciding the round. |
| Vote by depth-first search | Vote = the first parent link that names the designated producer | BluePods parents are exactly the previous round (`collectParents`, `dag.go:1449`; `validateParentLink` rejects other rounds when it runs, `validate.go:331`), so a round-N+1 vertex reaches round N only through its direct parents, and the depth-first search reduces to "first parent of that author". Reading the producer from the link makes the vote a function of the voter's own bytes. |
| Validity rule at ingress: 2f + 1 parents | Admissibility evaluated by the commit rule (section 3) | Every lemma that uses the validity rule is applied only to vertices the rule has proven admissible. |

**Fault assumption.** For every round x a decision consults, the capped stake (under the weights W(x) of section 4.6) of validators that are Byzantine or whose round-x vertex is not admissible is below a third of the capped total. Honest validators sign at most one vertex per round, restarts included (section 3.7), and write truthful parent links.

---

## 3. Correction 1: admissible vertices

### 3.1 Definition

A stored vertex v at round r is **admissible** when:

- r = 0, or
- every parent hash v lists is stored locally, and the distinct producers of the parents that sit at round r - 1, read from the stored parent vertices themselves (not from the producer field of the link), carry the capped-stake quorum under W(r - 1).

A vertex with a parent not yet stored is **not yet admissible**: it counts nowhere until its parents arrive. A vertex whose parents are all stored and fall short of the quorum is **thin**, and stays thin forever. A complete vertex's admissibility is a function of its own parent links, the bytes of those parents (fixed by their hashes) and W(r - 1), so two nodes deciding the same round never disagree on it once both hold the parents. Only the round-(r-1) parents count, so a vertex citing one parent, its producer's own previous vertex, or parents below the stake quorum is thin.

### 3.2 Where it is evaluated, and why not at ingress

The predicate is evaluated by the commit rule only, inside the decision of a round, against the weights that decision uses. Thin vertices are stored, relayed, citable, and applied as ordinary history when a committed anchor's causal batch reaches them; they are never an anchor candidate that commits, a vote, a non-vote, a certificate or a resolving anchor.

Ingress rejection was rejected. A receiver whose commit cursor lags cannot resolve the snapshot for a far-ahead vertex's round, so it would have to buffer or accept, while a caught-up receiver rejects. A vertex some nodes refuse and others store and cite leaves the refusing nodes unable to complete any causal batch that reaches it, the wedge the whitepaper's "Enforcing the anchor" doctrine and the quarantine path (`validate.go:96-110`) exist to avoid. Quarantine (stored, never referenced) was rejected for the same reason: it is an arrival-time verdict, so two nodes would quarantine differently, and "never referenced" is a node-local production filter that buys nothing for safety (section 4.7 shows a thin parent is harmless to its child).

The decision-time predicate cannot fork: every node deciding round N resolves W identically (section 4.6), and a vertex counts only when it is complete, so a node with fewer parents under-counts and waits. Under-counting is conservative in every role: commit and skip both require a quorum of counted vertices, and the indirect rule reads a resolving anchor's full causal history, where admissibility is exact. It cannot wedge on its own: an honest vertex has all its parents somewhere in the network, and the existing fetch paths (`onWaitStall`, `requestMissingFrontier`, `commit.go:174`, `commit.go:219`) retrieve them; a vertex whose parent does not exist never enters the store (section 3.6).

### 3.3 Production keeps honest vertices admissible

A vertex at round r is produced only when the round-(r-1) vertices it will cite carry the stake quorum under the producer's own resolution of W(r - 1), the same predicate the commit rule applies. Three exceptions of current code go:

- **The live-set fallback.** `hasQuorumFromRound` falls back to `d.validators` when no snapshot resolves (`dag.go:1367-1370`). A producer that cannot resolve the snapshot does not produce and re-announces its frontier leaf instead (`frontierLeafToRebroadcast`, `dag.go:1171`). A snapshot fails to resolve only when the round is more than one epoch ahead of the producer's commit cursor (`HoldersForEpoch`, `epoch.go:698`), so this is backpressure: production resumes once the cursor catches up, which needs no new production because the rounds it decides already exist.
- **The node-local relaxations.** `hasQuorumFromRound` accepts one producer inside the transition and convergence windows (`dag.go:1355`), which read node-local state. They served the bootstrap regime and leave with it. Without the gate, validators that drifted apart keep producing thin vertices, no round ever gathers admissible certificates, and the rule waits forever.
- **The parent filter of a synced node.** After a snapshot import, `collectParents` keeps only producers present in the snapshot until the node's first production (`dag.go:1457`). A producer that registered since is left out, and the joiner can stay below the quorum for good (confirmed by a test).

### 3.4 Choosing parents

A vertex names a bounded number of parents (section 3.6), so production chooses when more are stored. The order keeps the quorum and the vote whatever a faulty validator sends: the node's own previous vertex, then one vertex per member of the previous round's committee as the snapshot gives it, then one per other registered validator, then one per unknown producer, then further vertices of producers already cited. Below the limit the list is the one of today.

### 3.5 Private chains

One validator can chain vertices citing only its own previous vertex up to any height: ingress accepts them and they raise `store.latestRound`. Every such vertex above the honest frontier is thin, because the round below it holds no stake quorum of stored vertices. Consequences under this design:

- They count in no decision.
- The rule reads no highest-stored-round predicate. Its forward search stops at the **quorum frontier**: the first round above the cursor whose stored producers lack the stake quorum (section 4.5). An admissible vertex at round x + 1 implies a stored quorum at x, so no round at or above the quorum frontier minus two can be committed on this view. One validator cannot move that frontier. The round cursor, the next round to produce and the range request of a lagging node are all read from it, so a round left without a quorum is seen, and filled, by everyone.
- The round cursor `d.round` is that frontier: it advances to x + 1 only when round x holds the stake quorum, instead of jumping to any received round (`updateRound`, `dag.go:1054`, called from `onVertexAdded`, `dag.go:1033`). It is re-evaluated when a vertex is stored and on every production attempt, because an epoch transition can make a snapshot resolve without any vertex arriving. A private chain, or a stranger's vertex announcing a huge round, no longer moves the production round, the dashboard round, or `consensus.round.advanced` (`announceRoundAdvances`, `commit.go:68`).

### 3.6 Storing a vertex never depends on the receiver's progress

A vertex that some nodes store and cite while another refuses it for good freezes the node that refuses: it can never complete a causal batch that reaches the vertex. Current code has several ways to get there, each confirmed by a test unless stated:

- `validateParentLink` (`validate.go:301`) admits a vertex whose parent is absent when the link names an unknown producer, and `validateVertex` skips `validateParents` altogether inside the bootstrap convergence window (`validate.go:76`). One registered validator halts the whole chain by citing a hash that does not exist: honest validators store the vertex and cite it, and no node can ever complete a batch that reaches it.
- `validateProducer` reads the live validator set. A validator removed at an epoch boundary leaves it at once (`epoch.go:409`), so a node that commits the boundary before receiving that validator's last vertex refuses it, while its peers stored and cited it.
- `validateParentsQuorum` (`validate.go:346`) refuses for good a vertex none of whose parents has a producer the receiver knows, which is the same dependence.
- `validateFeeSummary` (`validate.go:390`) recomputes the summary from the receiver's current validator count (`calculateTxFee`, `commit.go:1344`), so a vertex carrying a transaction on a replicated object is refused by a node that committed a registration its producer had not.

The rule is one sentence: a refusal for good is a function of the vertex's bytes and of its parents' bytes, and everything else is a wait that ends.

- **Identity and signature come first**, before the producer or the parents are looked at, and the signature before the body: the identity is computed over the header with the body hash it declares, so a stranger's forgery costs one signature check, not the rebuild of a full-size body. Nothing unsigned or carrying another vertex's identity is ever set aside. Today a corrupted copy sent before the genuine vertex takes its place in the buffer, and the genuine one is lost.
- **One accepted form.** A vertex is accepted only as the exact bytes its producer's code writes. Bytes appended to a vertex, or slipped between its fields, are covered by neither its identity nor its signature, so any relay can swell another validator's vertex up to the network's message limit and have it stored and served that way (confirmed by a test). The producer emits its vertex through the same function the receiver compares against, or the two could drift and an honest vertex be refused everywhere. Section 3.8 makes the rule unnecessary.
- **An absent parent is a wait**, whatever its producer. The child sits in the pending buffer, is checked again when that parent is stored or a producer registers, and has its parents fetched. A fabricated parent never arrives, so the vertex is never stored and never cited.
- **An unknown producer is a wait** that ends when the producer registers, or as soon as the vertex is named: a known producer's vertex, waiting or stored, has it in its history. The second case is what makes the outcome the same everywhere: whatever one honest node stored and cited, every other node can store, however far apart their commits are. It covers a joiner whose registration the receiver has not committed and a validator the receiver has already removed, with no window to tune. Such a vertex carries no weight: every quorum reads stake from the epoch's snapshot.
- **No refusal reads live state.** The one-known-parent refusal goes: the admissibility predicate is the authoritative check. The fee summary check goes, and the field with it: no other code reads it, fees are computed at commit, and a signed figure nobody verifies would end up trusted by someone. The vertex format is free to change, since no network runs.
- **A vertex names a bounded number of parents.** The limit is a constant, so it is a function of the bytes. Without it the rule above lets one known validator make every node store as many strangers' vertices as it cares to cite in one vertex. The constant sits above the largest committee the network is sized for, since a vertex must be able to cite every holder. Production obeys the same limit (section 3.4), or a flood of double signatures would push honest vertices over it.
- **A vertex names its parents as a parent list may be.** Three more refusals read the bytes alone. A round-zero vertex names no parent: nothing lies below, nobody asks for such a parent, and one validator could halt the chain with an invented one, at any time (confirmed by a test). A vertex above round zero names at least one. No parent is named twice: the repetition says nothing and is paid at each check.
- **A vertex is small enough to be served.** Its size has a constant limit well under the network's message limit, checked before anything else. At the message limit a vertex is stored by whoever received it, then no response can carry it to a node that missed it (confirmed by a test). Production fills a vertex up to that limit only.
- **An arrival costs what waits for it.** A waiting vertex remembers the first parent it lacks and is listed under it. Storing a vertex wakes the ones listed under it and nothing else, and each goes on from the parent it lacked, so every parent is checked once whatever the order they come in. Checking a parent reads the round index, never the parent. If each arrival went over everything that waits, one validator would slow down each honest arrival with vertices that never complete, and with no attacker at all a node a few rounds behind a large committee would never draw level (both confirmed by a test). A full pass still runs on the liveness tick.
- **A node holds its own vertices to the same checks.** One that signs a vertex its peers refuse for good is silenced, because they refuse whatever it builds on it.
- **Only committed members leave a mark in the committed state.** A committed batch can hold the vertex of a producer that never registered, since a validator may name it. Such a producer is neither recorded among the members that produced nor credited a round: the state every node keeps would otherwise grow with invented names.
- **History below a snapshot's window is not exempted.** A node that joined from a snapshot waits for the parents of a late vertex like any other. Exempting them looks natural, since the causal walk never goes below the window, and it is wrong: one validator signs a vertex at the edge of the window with a parent that does not exist, then a private chain up to the frontier; the joiner stores the chain and cites its tip, nodes with full history never can, and the chain halts (confirmed by a test). Without the exemption, a chain withheld from below the window sends a joiner back towards genesis, as today. Section 10 names the cure.

**A snapshot covers every round its source has yet to decide.** `ExportConsistentCut` (`regime_sync.go:102`) counts its window back from the round cursor. When the source's commits trail by more than the window, the joiner sets its commit floor above rounds nobody has decided yet, decides them later without the vertices under the floor, and reaches the same round as its source with part of the history never applied and no error (confirmed by a test). The window counts back from the lower of the commit cursor and the round cursor.

**The buffer is bounded, and nobody can fill another's share.** Every absent parent goes through the pending buffer, so one validator could fill it with vertices that never complete. Bounding it per signer is not enough: a faulty validator fills its own share with noise, its genuine vertex, which honest vertices cite, is dropped at each fetch, and the honest chain above it is never stored (confirmed by a test). Shares follow the history instead:

- Each known producer has one share. It holds the producer's waiting vertices and every waiting vertex those name, at any depth. A vertex several producers name is held in each of their shares, with one copy of its bytes.
- Vertices of unknown producers that nobody known names share one common allotment.
- A share is bounded in entries and in bytes. When it is full its highest round goes, newcomer included: the lowest rounds are the ones that complete first, and the fetch paths bring the others back.
- Naming is a fact about a hash. It is recorded when the vertex that names it is set aside, so it holds even if that vertex is dropped before the named one arrives. A hash the commit loop asks for is named too, which covers a stored vertex that lacks a parent. When a producer registers, its waiting vertices start naming at that moment; when it leaves the set, its share goes, and what others name stays in theirs.
- A share keeps a bounded number of names, those of the lowest rounds first, since names outlive the vertices that made them.
- A stalled node asks for a bounded number of missing parents per share, lowest rounds first, and takes the shares in turn, starting from another one each time. The fetcher accepts a bounded number of requests at once: sorted by round across shares, two validators inventing parents at round 0 would take every slot.
- Working out what to ask for reads every name the shares hold, and a share can be filled with invented ones. The node then lets go by a number of stalled ticks in proportion to what it read, so the commit loop spends a bounded part of its time on it. Only a request sets that rest: if arrivals did too, a peer could put the requests off for ever.
- Nothing a stranger's vertex names is recorded or asked for while no known producer answers for that vertex. Keys cost nothing, and the names would be read at each request.
- A vertex at or below a snapshot's commit floor is set aside only if it is named. A validator that returns after a long absence announces its old last vertex again, and a joiner would otherwise walk back towards genesis for its parents. Dropping it is a local decision, never a refusal: nothing above the floor needs a vertex nobody names.

An honest validator stores everything its vertices name, so its share only ever holds vertices that exist and can be fetched, and nothing a faulty validator signs enters it unless an honest vertex names it. The lowest rounds are kept, so they reach the stored history and complete upwards: progress on honest history does not depend on what others send.

**A lagging node asks for the rounds it lacks.** The range request (`requestDeepGapRange`, `commit.go:245`) starts at the commit cursor, and a response carries a bounded number of vertices from the lowest round up. The three-round rule leaves about three full rounds above the cursor, so past some committee size the response holds nothing the node lacks and it never catches up (simulated at a hundred validators). The request starts at the quorum frontier, the first round at or above the cursor whose stored vertices lack the stake quorum, and spans no more rounds than one response can carry, so an announced round never sizes it. Only known producers' vertices trigger it.

**A silent peer costs a short wait, not the request.** A peer that accepts a request and never answers holds it for the whole timeout. Asked one after the other, a third of silent peers in a large network is enough for a late node to fall further behind (confirmed by a test). The next peer is asked after a short wait without giving up on the one before, and the first full answer ends the search. The wait doubles each time, so that a slow link downloading a large answer does not have it sent by everyone at once. Validators are asked before strangers, since keys cost nothing. The whole search lasts one timeout, then the next stalled tick starts another over the peers connected by then.

### 3.7 One vertex per round across restarts, and rejoining the frontier

Section 4.7 assumes an honest validator signs at most one vertex per round. Current code breaks this on restart: neither `d.round` nor `lastProducedRound` is restored, so a restarted node signs new vertices for rounds it already produced until gossip moves it forward. When the whole committee restarts, a quorum of honest validators can vote both ways.

- **Restored position.** The last round a node signed is a record of its own, under a storage prefix nothing else uses, so replacing the node's state with a snapshot can spare it. At construction, after every option has run, the node restores the higher of that record and of the highest round at which its store holds a vertex it signed itself, and seeds `d.round` with the quorum frontier above its commit cursor. It never produces at or below that restored round. Its frontier leaf re-announcement (`frontierLeafToRebroadcast`) uses the restored round too, so a committee that stopped in the middle of a round can complete it after a cold restart.
- **Signed means on disk.** A node's own vertex, its round entry, the store's highest round and the record of the last signed round are written in one batch that has reached the disk (`Storage.SetBatchSync`) before the vertex is broadcast. If the write fails, the vertex is not broadcast, its transactions go back to the pending queue and the round stays unsigned. Without this, a power cut can erase a vertex the network already counted, and the restored position with it. The cost is one disk sync per round, held under the production lock, so a local submission can wait for it.
- **Rejoining the frontier.** A node produces at the first round above its last signed one that does not already hold a stake quorum. Rounds that hold one are passed over: the direct rule skips the ones it was designated for. Today it replays one round at the network's own pace, keeps its distance forever, and none of its vertices is ever cited: the committee has lost it although it is alive. A node's first production follows the same rule from its commit cursor.
- **Only a settled quorum lets a round be passed over.** Rounds of the next epoch are weighed with the current committee until the boundary commits (section 4.6). A quorum read that way can vanish at the boundary, and the round can then no longer be filled by the members that passed it. So a round counts as filled only in an epoch the node has really entered; beyond, it goes one round at a time.
- **The first unfilled round, not one above the highest filled one.** The two differ only across a boundary. A joiner that signs the second round of the new epoch and never the first leaves the first short of a quorum under the new weights while the second has one. A slow member that jumps over both leaves the hole for good, and neither the commit rule nor the range request gets past it.

Both conditions come from simulations of random committee changes with slow, dead and faulty members. Passing over unsettled rounds halted 69 runs of 6,000. Jumping above the highest filled round left a hole in 21 of 3,000 with one faulty joiner. The rule above did neither.

- **A vertex of its own key that it does not hold.** A node that receives one learns that its key signed that round before, from an older disk or another machine. The signature is enough: the vertex may still wait for its parents. If it has signed nothing since it started, that round becomes its last signed one, on disk too, when it is higher than the one it holds; the position never goes down. If it has, and the round is at or above the first one it signed since its start, a second node runs under the same key: it stops producing and reports it. An older round proves nothing, since any peer can send back a genuine vertex from below the window of a node that joined from a snapshot.

### 3.8 The signed bytes are the bytes that travel

Today a receiver rebuilds the body of every vertex with the FlatBuffers library to compute the hash the signature covers. The library's output is thereby part of the protocol, a stranger's message costs a rebuild, and bytes outside the rebuilt fields are covered by nothing.

A vertex becomes three parts in a row: the fixed-size header (`headerSize`, `header.go`), the signature, and the body. The body hash is taken over the body's bytes as received, the identity over the header, and the signature over the identity. Nothing is rebuilt, an added byte changes the hash, and section 3.6's single accepted form needs no rule of its own. The header keeps the layout light clients verify. The body loses the fee summary. What is signed already carries the network's identity, a separate change that this one keeps. Today a vertex travels without a tag, and a message is told apart from a gossiped transaction by its first byte, which a FlatBuffer never takes. The first byte of a vertex becomes a byte of its producer's key, so a vertex gets its own tag on the stream; without it, one key in 256 could not be heard.

This comes after the ingress, the rule and production, once the changes that regenerate the shared types have landed. No network runs, so there is no old format to read.

---

## 4. Correction 2: the three-round commit rule

### 4.1 Definitions

For round N with designated producer D (`anchorProducerFor(N)`), within one decision:

- **Candidates:** D's stored round-N vertices (`store.getByRoundProducer`, `store.go:155`). A candidate can commit only if it is admissible.
- **Vote:** an admissible round-(N+1) vertex v votes for the hash of the first parent link in v whose producer field is D. It votes for that hash and nothing else. It is a **non-vote** when no link names D.
- **Certificate for B:** an admissible round-(N+2) vertex c whose stored round-(N+1) parents that vote for B have distinct producers carrying the quorum under W(N + 1).

This replaces `tallyCitations` (`anchor_decision.go:226`), which unions an equivocating voter's citations and makes a vertex citing two of D's vertices a supporter of both (`citationsByProducer`, `anchor_decision.go:267`). An honest producer cites every previous-round vertex it holds (`collectParents`, `dag.go:1449`), including both halves of an equivocation, so under the union rule two equivocating candidates can each gather an honest quorum; the current code survives that only by a hash-ascending tie-break (`verdictFromTally`, `anchor_decision.go:309`). Under the first-link rule an honest vertex votes once, which is what the uniqueness argument needs.

### 4.2 Direct rule

- **Direct commit of B:** admissible certificates for B at round N + 2 whose distinct producers carry the quorum under W(N + 2), and B admissible.
- **Direct skip:** admissible non-votes at round N + 1 whose distinct producers carry the quorum under W(N + 1).
- Otherwise **undecided**. When a needed snapshot does not resolve, **wait**, as today (`directAnchorVerdict`, `anchor_decision.go:213-216`).

Per-producer counting: a producer counts toward a set if any of its counted vertices qualifies; an equivocating producer may sit in several sets, which only Byzantine stake can do.

### 4.3 Indirect rule

An undecided round N is resolved by the first round r >= N + 3, ascending, whose status is not skip:

- status(r) undecided or wait: round N waits.
- status(r) = commit of M: walk M's causal history down to round N + 2 (bounded below by N + 2; the whole range must be stored, otherwise wait and request M's missing ancestry through `requestMissingAncestors`, `commit.go:266`). The same holds for any vertex of that range, or candidate, that is **not yet admissible**: the walk waits and requests what is missing, and never reads it as a skip. Section 3.6 makes the case rare, but a snapshot import stores vertices without validating them, and a data directory written by earlier code can hold a vertex without its parents. Commit B if that history holds an admissible certificate for an admissible candidate B; otherwise skip. Section 4.7 shows at most one B can have any certificate; if a view ever holds two, the lowest hash is taken and the fault assumption is broken.

status(r) is the same rule applied to round r, recursively, with the weights of the current decision. Rounds N + 1 and N + 2 are never resolvers. That minimum distance is what removes the defect: today the round immediately above can resolve N through an anchor whose history may omit N's candidate while N's own verdict is still forming (`adjacentCertifyAgrees` exists to patch exactly that, `anchor_decision.go:137`).

### 4.4 Commit sequence and the cursor

Unchanged in shape: `commitNextRound` decides the round at the cursor, applies the batch on commit (`commitAnchorBatch`, `commit.go:335`), emits a skip on skip, and stops on wait (`commit.go:98-123`). The decision returns whether it was direct, which the events report (section 7). `markQuorumIfDirect` (`commit.go:370`) and the `fullQuorumAchieved` latch it fires go: ingress no longer reads the latch (section 3.6), and production no longer relaxes (section 3.3).

### 4.5 Evaluation cost and memoization

status(r) recursion is memoized per `commitNextRound` call (a decision pass), as are admissibility verdicts, because both depend on the weights resolved at the cursor. The forward search stops at the quorum frontier (section 3.5), so the cost of a pass is bounded by the distance from the cursor to the honest frontier, not by the highest stored round. Nothing is cached across passes: an epoch transition between passes changes the weights.

### 4.6 Stake snapshots across an epoch boundary

W(x) = `HoldersForEpoch(commitEpochForRound(x))` (`epoch.go:661`, `epoch.go:698`) as resolved during the decision of round N. Votes and non-votes weigh under W(N + 1), certificates under W(N + 2), a vertex's admissibility under W(round - 1). When N is decided, the current epoch is `commitEpochForRound(N)`, because the transition runs in `advanceCommitCursor` only after a boundary round is decided (`commit.go:302-303`). Every node deciding N therefore holds the identical epoch state and resolves W identically: the decision is deterministic across nodes.

Rounds of the next epoch resolve to the forward proxy, which is the current epoch's frozen holders (`epoch.go:95`). Two consequences, both shared with today's rule, whose round-N+1 votes already weigh under the same proxy at an epoch tail:

- A resolving anchor's status computed for N under the proxy may differ from that round's own decision later under the real snapshot. Agreement is unaffected: every node decides N under the same weights and every node decides the later round under the same weights.
- An honest vertex produced against the real next-epoch snapshot can be thin under the proxy when the boundary moved stake or membership. The fault assumption absorbs it, up to the stake that moved. Section 10 reports this and the follow-up that removes it (freezing the next committee one epoch ahead).

Within an epoch the snapshot is fixed. The founding committee is frozen at construction, and every later one at the boundary that opens its epoch.

### 4.7 Safety

Agreement claim: if two honest nodes holding any two subsets of the same DAG both decide round N, they decide the same outcome with the same vertex. The arguments follow the paper's Lemmas 1-7 with the substitutions of section 2; each quorum is over one weight function W(x) of the decision.

**L1 (one certified candidate).** An honest round-(N+1) vertex votes for at most one hash (first link). If certificates existed for B and for B', vote quorums for both would exist under W(N + 1); they intersect in more than the faulty stake, so an honest producer voted for both with its single vertex. Contradiction. So at most one candidate has any certificate, and two nodes that both commit N directly commit the same B.

**L2 (skip excludes certificates).** A direct skip is a quorum of admissible non-votes at N + 1. A certificate needs a quorum of votes for some B at N + 1. The two quorums share an honest producer whose single vertex both names D and names no D. Contradiction. So once any node directly skips N, no certificate for any candidate exists anywhere.

**L3 (certificates propagate).** If admissible certificates for B carry the quorum at N + 2, every admissible vertex at a round x >= N + 3 holds a certificate for B in its causal history. For x = N + 3: v's round-(N+2) parents carry the quorum under W(N + 2) and so share an honest producer with the certificate quorum; that producer has one round-(N+2) vertex, which is both v's parent and a certificate (admissible, being honest). For x > N + 3: v's round-(x-1) parents carry the quorum and therefore include an honest producer, whose vertex is admissible by the fault assumption and holds a certificate by induction. This lemma is the one that needs admissibility: with a thin vertex at N + 3 the first step fails.

**Cases.** Let X and Y decide N.

- Both direct: same outcome and same B by L1 and L2.
- X commits B directly, Y resolves indirectly through committed M at round r >= N + 3: M is admissible (a commit requires it), so by L3 M's history holds a certificate for B, and B is admissible (X verified it, and admissibility of a complete vertex is view-independent). Y commits B.
- X skips directly, Y resolves indirectly: by L2 no certificate exists, so M's history holds none and Y skips.
- Both indirect: induction on rounds from the top, as in the paper's Lemma 6. Assume X and Y agree on every round above N that both decide. Each uses the first non-skip round r >= N + 3; by hypothesis they agree on every status in [N + 3, r], so they pick the same r and the same committed M (L1). Both read M's full causal history down to N + 2, which is the same vertex set on both, and admissibility is exact there, so they decide identically.

The commit sequence stops at the first undecided round (section 4.4), so the committed sequences of X and Y are prefixes of one another, and the causal batch of each committed vertex is a pure function of hash links (`causalBatch`, `anchor.go:58`), so the applied logs agree.

Arrival order is a special case: one node's view at two instants is two subsets of the same DAG, so a decision taken on a partial view is never contradicted by a later, fuller one. That is the property the two reproductions violate today.

### 4.8 Liveness

After GST, with the production timeout of section 5 above the network delay:

- **Crashed or unreachable anchor producer.** D has no vertex at N, so every admissible round-(N+1) vertex is a non-vote. Once live producers holding the quorum have produced round N + 1, N is skipped directly. No silence span and no timing assumption.
- **Crashed validators whose stake never produces.** Progress needs live stake at the quorum, as for any BFT protocol. This is the halt described at the top: with four live validators of five, a round split by drift waits only for the first direct commit above it, never for the dead one. A round whose N + 1 frontier split (some live producers saw D's vertex, some did not) is undecided; it resolves through the next committed round three or more above it. An honest, timely designated producer's round commits directly (the paper's Lemmas 9-10: every honest round-(N+1) producer waits the anchor timeout and so votes for it, and every honest round-(N+2) producer waits for the vote quorum or the timeout and so is a certificate). Designation is uniform over eligible members, so such rounds recur; each one decides every undecided round below it by recursion (the paper's Lemma 12).
- **Equivocating anchor producer.** Votes may split between its vertices; at most one is certified (L1). The round commits that one, skips, or resolves indirectly.
- **Joiner behind a gap.** The rule waits on missing evidence, and each wait already triggers a fetch: `onWaitStall` fetches the missing frontier and the deep gap range (`commit.go:174`, `commit.go:245`), `onCausalStall` fetches a committed anchor's ancestry (`commit.go:147`). The indirect walk adds one trigger: when M's history down to N + 2 is incomplete, request M's missing ancestry.

### 4.9 Fate of each existing guard

The two-round rule and everything that patched it are deleted, not kept beside the new one.

| Guard | Where | Why it can go |
|---|---|---|
| Blame grade | `certImpossibility`, `anchor_decision.go:449-452` | Its evidence, a quorum of stored vertices that do not cite, is now the direct skip itself. |
| Silence grade, silence span | `silentHolders`, `anchorSilenceSpanRounds`, `deadDesignatedProducer` (`:481`, `:472`, `:376`) | They let the forward scan pass an undecided round. Anchors now start at N + 3 and an undecided one makes N wait, so nothing is passed. The span was a timing assumption; the rule no longer has one. |
| Combined impossibility | `certificationRuledOut`, `mergeMemberSets`, `anchorCertImpossible`, `scanPastUndecided` (`:505`, `:517`, `:354`, `:111`) | Only the two grades above used them. |
| Adjacent-round agreement | `adjacentCertifyAgrees`, `designatedRoundVertices`, `vertexCitesCandidate` (`:137`, `:173`, `:184`) | The adjacent round is never a resolver. |
| Relaxed certificate and waits | relaxed branches of `verdictFromTally` and `resolveIndirect`, `relaxedSupporterStillPossible` (`:316`, `:556`, `:601`) | No round is relaxed (section 4.10). |

### 4.10 The bootstrap regime goes away

A relaxed round certified on one supporter, had no quorum intersection, and was safe only with bounded delivery skew. The committee itself moved with each registration, at whatever round the node committed it. A loaded machine is enough to break both (see "Why now").

`consensus.New` receives the founding committee, a list that may hold one member. Epoch 0 is frozen from it before any loop starts, identically on every node, restarted and synced ones included, and nothing refreezes it. What this buys and costs:

- **Every round is strict**, from round 0, and sections 3 to 5 have a single case.
- **A network can be born with one founder.** It is then a quorum by itself, and the chain depends on it until the first boundary and the few rounds that decide it. Naming several founders removes that dependence.
- **The first boundary can multiply the committee.** It is the largest change of weights a network sees. Members registered during epoch 0 produce without weight until then, so they are at the frontier when they start to count, and section 3.7 keeps them from leaving holes across the boundary. This passage is proven by its own test (section 8).

The new rule is written and proven before the regime is gone. Until then a node configured with a bootstrap threshold keeps the old rule whole, and a node without one uses the new rule for every round: no mixed case is ever written.

### 4.11 What else assumes the two-round shape

| Place | Assumption | Change |
|---|---|---|
| Producer anchoring of its committed frontier (`committedFrontier`, `build.go:68`), whitepaper "structural lag of about two rounds" (`WHITEPAPER.md:192`, `:218`) | Commit trails production by about two rounds | About three rounds; no code change. |
| `anchorScanSlack` comment, "anchors its frontier at roughly R-2" (`anchorbundle.go:22`) | Same | Comment updated; the constants keep ample slack. |
| Forward proxy comments, "round-N+1 producers" (`epoch.go:91`, `epoch.go:717`) | Votes are the only next-epoch weights | Comments name rounds N + 1 and N + 2. |
| Sync snapshot and commit floor (`internal/sync/manager.go:132`, `store_committed.go`) | Cursor semantics | Unchanged: the cursor is still the next round to decide; history length is addressed in section 5.6. |
| Vertex fetch paths (`commit.go:147`, `:174`, `:219`, `:245`) | Wait means a missing frontier | One added trigger (section 4.8). |

---

### 4.12 The designated producer is drawn by stake

`anchorProducerFor` gives every eligible member of the committee the same chance, whatever its stake. A round whose designated producer is silent is skipped, so many small validators, crashed or hostile, can have most rounds skipped while they hold almost no stake. Agreement does not depend on it, but finality does, and so does the length of a run of skipped rounds, which the common depth has to exceed.

The draw uses the weight that already counts in votes: the capped stake, over the committee frozen for the epoch. The hash of the round picks a point in the total weight of the eligible members, and the member whose share covers it, in key order, is designated. A member that weighs nothing is never designated. When no eligible member weighs anything, the draw runs over the whole committee, as it does today when no member is eligible, and a committee without any stake designates nobody: no quorum exists there either. Under a third of the stake faulty and every member eligible, a round then falls on a faulty producer less than one time in three.

## 5. Correction 3: paced production

### 5.1 Today

| Trigger or gate | Where | Behaviour |
|---|---|---|
| Vertex arrival | `onVertexAdded`, `dag.go:1033` | Advances `d.round` to any received round; triggers production only when `minValidators == 0` (`shouldTriggerProduction`, `dag.go:1046`). |
| Local submission | `SubmitTx`, `dag.go:552` | Always triggers a production attempt. |
| Liveness tick | `livenessLoop`, `dag.go:1770`, every `livenessTimeout` (500 ms, `dag.go:20`) | Retries pending vertices and production. |
| Quorum gate | `canProduceVertex`, `dag.go:1331`; `hasQuorumFromRound`, `dag.go:1353` | Bootstrap alone: one vertex; transition or convergence window: one vertex; else stake quorum with live-set fallback. |
| Sequential round | `nextProductionRound`, `dag.go:1203` | Never skips a round after the first production. |

With `minValidators > 0`, every cluster's rounds advance at the tick, about two per second, and the tick is what stopped the cascade of empty rounds at network speed. With `minValidators == 0` production is already vertex-triggered and unpaced.

### 5.2 Production conditions

Every trigger (vertex arrival, local submission, the heartbeat tick, a retry timer) runs the same gate. Round r is produced when all of the following hold, with p = r - 1:

1. **Quorum:** the stored round-p vertices the node would cite carry the stake quorum under its resolution of W(p), with no live-set fallback (section 3.3).
2. **Anchor wait:** the designated producer of round p has a stored round-p vertex, or `anchorTimeout` has elapsed since this node first saw condition 1 hold for round p.
3. **Vote wait:** if the designated producer of round p - 1 has a stored round-(p-1) vertex, the stored round-p vertices voting for one of its vertices carry the stake quorum, or `anchorTimeout` has elapsed since the same instant. This is the paper's second wait (section 2); it is there because the paper's liveness proof needs it: without it a round-(p+1) producer may cite a quorum of round-p vertices that holds too few votes to form a certificate, and a timely honest anchor can fail to commit directly.
4. **Minimum delay:** `minRoundDelay` has elapsed since this node's own last vertex.
5. **Heartbeat when idle:** if the node is idle, `heartbeat` has elapsed since its own last vertex. The node is busy when it holds pending transactions or the DAG holds a transaction-bearing vertex at a round between the commit cursor and the round cursor; otherwise it is idle. Rounds above the round cursor are ignored, or one validator could keep the network busy for good with one transaction at the top of a private chain.

When a gate fails only on time (conditions 2, 3, 4, 5), one retry timer is armed for the earliest deadline. The designated producer is computed lock-free from the epoch mirror, which grows the eligible sets (`anchorProducerFor` reads `eligibleForEpoch`, guarded by `commitMu`, `eligible.go:50`).

### 5.3 Defaults, and constants rather than configuration

| Parameter | Default | Rationale |
|---|---|---|
| `minRoundDelay` | 50 ms | Caps each node at 20 rounds per second under load, which bounds the vertex rate and storage growth while keeping a round well below any human-visible latency. |
| `anchorTimeout` | 250 ms | Above inter-validator delivery on a regional network, so a timely honest anchor is waited for; below the heartbeat, so idle rounds never wait on it. The paper proves liveness for a timeout of 4 delta. |
| `heartbeat` | 500 ms | Today's `livenessTimeout`: an idle network keeps today's cadence and storage growth. |

They are package constants, not `cmd/node/config.go` flags. They are local by construction, so per-node values could not fork anything, but no operator or test needs to tune them yet. Unit tests in the package set the fields directly.

### 5.4 Why the cascade cannot return

A node produces round r only after holding a stake quorum of round r - 1 under the snapshot, so rounds advance only as fast as a quorum of the network produces. Each node's own rate is capped by `minRoundDelay` when busy and by `heartbeat` when idle. An idle cluster therefore produces at today's rate; a busy one at most twenty rounds per second per node. A node that is behind moves to the round cursor in one step rather than replaying the rounds it missed (section 3.7), so catching up creates no burst of vertices either.

### 5.5 Timing never reaches the committed log

Every input of the gate (clocks, timers, idleness, arrival instants) decides when a vertex is signed and which already-stored parents it cites. The commit rule reads only signed bytes and snapshot weights; none of sections 3-4's arguments uses time. A vertex produced early, late, or with an unusual parent set is either admissible, and then counted by its bytes, or thin, and then counted nowhere. Liveness, not safety, depends on the timeouts.

### 5.6 Round-denominated parameters

Rounds stop being a clock: under load they run up to ten times faster than the tick. Each round-denominated parameter was checked:

| Parameter | Value | Decision |
|---|---|---|
| `vertexHistoryRounds` (`internal/sync/manager.go:132`) | 100 | Removed by the common depth: a snapshot covers every undecided round and the depth below them. |
| `--epoch-length` default (`cmd/node/config.go:114`) | 1000 | Unchanged by decision: epochs stay counted in rounds, and now last between about 50 s under sustained load and about 8 min idle. |
| `EpochGraceRounds` (`epoch.go:16`) | 50 | Unchanged; the late-attestation window shrinks to about 2.5 s under load. |
| `bundleWindow`, `anchorScanSlack` (`anchorbundle.go:17`, `:34`) | 16, 32 | Unchanged: relative to the serving node's own frontier, they cover the three-round lag at any cadence. |
| `deepGapRangeThreshold` (`commit.go:26`) | 10 | Unchanged: a depth, not a duration. |
| Shortest usable epoch | None stated | Many times the three rounds of a decision. Production stops one epoch ahead of the commit cursor, so a boundary that finds no directly committed anchor in the whole next epoch would stop the chain. With a third of the committee dead that chance falls by about three with each round of the epoch: negligible at the default, real at a handful of rounds. The network file that names the founding committee refuses an epoch shorter than `EpochGraceRounds`, which leaves a wide margin; that check belongs to the founding-committee change. |
| Scenario epoch lengths (`test/scenarios/*`) | 20 to 100 | Recalibrated where a scenario's stated wall-clock intent breaks (plan batch 7). |

### 5.7 Vertex size

A vertex takes pending transactions in order of arrival up to the size limit of section 3.6, and the rest waits for the next one. A transaction no vertex can carry is dropped with a warning, or it would block the queue. Refusing it where it enters the node would tell its sender: the whitepaper states a maximum size there, and no code checks it.

Resending an expired or executed transaction costs its sender nothing, and a producer that includes whatever it receives fills its vertices with it. So production leaves out the transactions that are past their last epoch, already executed, or unable to pay by the producer's own state. This is a local choice and never a validity rule: two nodes at different points of the log would judge such a vertex differently.

---

## 6. Observable behaviour

| What | Today | After |
|---|---|---|
| Finality, in rounds | Committed when round N + 1 certifies it | Committed when round N + 2 holds a certificate quorum: three message delays, one round more |
| Finality, wall clock, busy cluster | About one 500 ms tick per round plus the 50 ms commit check | Two rounds at network speed bounded below by 50 ms, plus the commit check: well under today's |
| Round cadence | About 2 per second | About 2 per second idle; up to 20 per second per node busy |
| Thin vertices | Count as citations and certificates | Stored, relayed, committed as history; never counted |
| Restart | Signs again for rounds already produced | Resumes above the last round it signed |
| Validator behind the network | Replays one round per tick and stays behind | Resumes at the network's frontier, except across a boundary not yet committed |
| Vertex with an absent parent | Stored during bootstrap or when the parent's producer is unknown | Always set aside until the parent arrives |
| Vertex of an unknown producer | Refused until its producer registers, for good after a removal | Stored as soon as a known producer's vertex has it in its history |
| Vertex in another form than its producer's | Accepted, stored and served with its extra bytes | Refused |
| Fee summary in a vertex | Recomputed by the receiver, refused on a difference | Removed from the format |
| Parents per vertex | Unlimited | At most a constant above the largest committee, holders cited first |
| Snapshot window | Counted back from the round cursor | Counted back from the commit cursor when it is lower |
| Pending vertices | Unlimited, set aside before the signature is checked | Signature first, one bounded share per known producer, which holds the history its vertices name |
| Range request of a lagging node | From the commit cursor to any announced round | From the first round it lacks, at most what one response carries |
| Bootstrap | One supporter certifies, one parent is enough to produce, the committee moves with each registration | None: strict from round 0 on a committee given at construction |
| Own key signing elsewhere | Unnoticed | Position adopted at start, production stopped once running |
| Transactions per vertex | All pending ones | Up to a byte budget, the rest in the next round |
| Production while far behind | Live-set fallback | Pauses when its round is more than one epoch ahead of its own commit cursor |
| `d.Round()`, `consensus.round.advanced` | Follow any received round | Follow the stake-quorum frontier; a private chain no longer moves them |
| `consensus.anchor.committed`, `consensus.round.skipped` | No decision kind | New attribute `rule`: `direct` or `indirect` |
| `consensus.vertex.rejected` | Reasons `parent_quorum`, `fee_summary` | Both gone; new `too_many_parents`, `repeated_parent`, `too_large`, `not_canonical` |
| Vertex format | FlatBuffers, hash over a rebuilt body, fee summary | Header, signature and body as they travel; no fee summary |
| Snapshot vertex history | 100 rounds | 300 rounds |
| Configuration | None | None |
| Documents of record | Two inconsistent rule descriptions, two-round finality | One description, three-round finality, paced production (section 9) |

---

## 7. Events

No new state mutation: admissibility and decision memos are derived and in memory, the transaction-round watermark is a mirror of existing state. One additive attribute, `rule` (`direct` | `indirect`), on `consensus.anchor.committed` and `consensus.round.skipped` (`internal/events/consensus.go:46`, `:55`), recorded in `internal/events/catalog.go` and the `test/TESTING.md` event table. No event or attribute is renamed or removed. The reasons of `consensus.vertex.rejected` change: `parent_quorum` and `fee_summary` disappear with their checks, `too_many_parents`, `repeated_parent`, `too_large` and `not_canonical` appear; the commits that do it call it out. `consensus.round.advanced` keeps its name and attributes but changes when it fires (section 3.5); the commit that makes that change calls it out as a semantic change for scenarios that count it.

---

## 8. Tests

Unit regression tests in `internal/consensus`:

- **The two partial-view reproductions,** made permanent. On the fixtures as written, both nodes return wait. Each is extended with a committed anchor at round N + 3 or above, delivered to both nodes, and both must then reach the same decision.
- **The two live failures:** the halt with drifted producers and one crash decides once healthy rounds exist above it; the 4|1 partition fork gives one decision on the side missing the isolated node's vertex and on the isolated node.
- **Ingress:** a vertex with a fabricated parent is never stored nor cited and the chain keeps committing, whether the link names an unknown producer, a known one, or a removed one. A removed validator's vertex received late is stored once a known producer names it, at the boundary that removes it and at the following one. Two overlapping joiners commit the same rounds as the founders. A vertex carrying a transaction on a replicated object is stored by a node with a different validator count. An unknown producer's vertex nobody names is never stored. A vertex signed at the edge of a snapshot's window over an invented parent, with a private chain above it, halts neither the chain nor the joiner's later vertices.
- **Pending buffer:** a corrupted copy never displaces the genuine vertex. A known validator that fills its own share does not keep its genuine vertex from completing when an honest vertex names it; a chain longer than a share and a round wider than one both complete; a naming outlives the vertex that made it; a missing parent the commit loop asks for is accepted from a removed producer. Invented parents never crowd real ones out of a request, even when two validators invent hundreds of them at the lowest rounds. The old last vertex of a returning validator starts no walk on a node that joined from a snapshot.
- **Form and size:** a vertex with bytes appended, or with a gap between its fields, is refused, and the genuine one is still accepted; every vertex production emits is accepted by another node, transactions of every kind included. A vertex over the parent limit is refused, one at the limit is stored, and a producer facing a flood of double signatures stays under the limit, cites its own previous vertex and the whole committee, and keeps its vote.
- **Catching up:** a node far behind completes with a committee whose rounds fill a range response, and a huge announced round changes no request. A node that joins from a source whose commits trail by more than the window commits exactly what its source commits, compared vertex by vertex.
- **Restart and lag:** a restarted node never signs twice for a round, after a synced start holding its own past vertices, and when the whole committee restarts in the middle of a round; a vertex whose durable write fails is not broadcast and leaves its transactions pending; a node behind resumes at the frontier; a node that receives a vertex of its own key adopts the round before its first production, never a lower one, and stops after it, except for a round older than what it signed since its start.
- **Across a boundary that changes the committee:** in-process nodes that produce for themselves, drifted by several rounds, keep producing and deciding identically when the committee goes from one member to several, grows, shrinks and moves stake, with all alive, with one dead, and after a full restart just before the boundary. One member may be faulty and sign only the rounds it chooses. The same runs must fail on some seeds with the unsettled jump allowed, and on some with the jump above the highest filled round, so the test can fail.
- **Thin vertices:** a thin candidate never commits (directly or indirectly); a thin vote and a thin non-vote do not count; a thin certificate does not count; a thin round-(N+3) anchor that is otherwise committed cannot resolve N; a vertex with a missing parent counts nowhere until the parent arrives and then counts exactly as on a node that had it.
- **Private chain:** one validator chains thin vertices far above the frontier; no decision changes, the forward search stops at the quorum frontier, `d.Round()` and `consensus.round.advanced` do not move.
- **Equivocation:** an honest voter citing both of an equivocator's vertices votes for its first link only; two candidates never both certify; equivocating voters count once per set.
- **Liveness cases:** crashed designated producer skipped directly; split frontier resolved by a later commit; the old wedge fixtures (`commit_wedge_test.go`, `anchor_silence_sim_test.go`) re-expressed against the new rule; the relaxed ones leave with the regime.
- **Randomized delivery:** several nodes receive the same generated DAG (with a crashed producer, an equivocating anchor that also signs the thin vertices, a split frontier, parent links that lie about their producer, and an epoch boundary that moves stake) under independent random permutations, run the commit loop after every delivery, and must produce identical decided sequences, each node's sequence a prefix of the others at every step. Random generation alone rarely meets the shapes that need the N + 3 distance, so directed tests pin them: rounds N + 1 and N + 2 never resolve N. Every test asserts the kind and the hash of each decision, never the cursor alone, since a rule that skips everything also moves the cursor. The existing `TestDivergence_IdenticalLogsUnderDeliveryPermutations` (`divergence_test.go:405`) delivers the whole DAG before deciding and does not cover interleaved decisions.
- **Vertex size:** pending transactions beyond the byte budget stay queued in order and leave with the next rounds.
- **Production:** each gate condition in isolation with an injected clock; production never emits a vertex the commit-rule predicate calls thin; no production on an unresolved snapshot; a multi-node in-process run shows idle cadence near the heartbeat, busy cadence bounded by the minimum delay, and one vertex per node per round.

Scenarios: `test/scenarios/scenario_consensus_test.go` is extended to assert that under steady traffic in a healthy cluster committed rounds are decided `direct`, and `scenario_anchor_crash_test.go` that a crashed designated producer's rounds are skipped `direct`. The corpus is then run one scenario at a time and round-denominated parameters recalibrated where a scenario's stated wall-clock intent broke.

---

## 9. Documents of record

`docs/WHITEPAPER.md`:

- Abstract (`:5`): finality in two rounds becomes three.
- Section 5, "Rounds and quorum" (`:154`, `:158`): the admissibility rule replaces the parenthetical that defers the stake quorum to production and commit; the 500 ms liveness timer paragraph becomes the production conditions.
- Section 5, "Commit rule and finality" (`:164`, `:168`): the two-round description is replaced by the three-round rule, votes as first links, the N + 3 minimum resolver distance.
- Section 5, "Anchoring the index root" (`:192`, `:218`): the structural lag becomes about three rounds.
- Section 5, "Bootstrap and convergence" (`:229`): written by the founding-committee change; this one checks that nothing about relaxed rounds is left.
- Section 5, vertex layout (`:147`) and "Fee summary verification" (`:474`): the three parts of a vertex, and fees computed at commit only.
- Section 7, "Consensus and commit" (`:285`) and "Post-execution" (`:329`): "two rounds later" and "finality in 2 rounds" align with section 5.
- Section 13, "Latency factors" (`:722`): two DAG rounds become three.

`README.md:5`: "acknowledged it two rounds later" becomes the three-round statement. `docs/VISION.md` makes no round-count claim and is untouched. `docs/ROADMAP.md` does not exist on this branch's base; nothing to align there.

---

## 10. Reported, not fixed

- **History below a snapshot's window.** A validator that publishes an old private chain late sends every node that joined from a snapshot back towards genesis for its parents, one round at a time. If the joiner has already decided past it, nodes with full history apply vertices the joiner leaves out, and their states can differ. The cure for both is a depth common to the whole network, below which no batch reaches and no parent is required. It has its own spec, `2026-12-26-common-dag-depth-design.md`, and lands before the three-round rule. The walk back is confirmed by a test, the difference in state was read in the code.
- **A round wider than a range response.** Past a few hundred validators, or with that many double signatures in one round, a response holds part of a round only, and the request has no way to ask for the rest. It needs a continuation in the message.
- **Memory of the pending buffer in a large committee.** A share must hold a few vertices of the largest size, so the worst case grows with the number of faulty validators.
- **Cost of checking a crafted body.** A body can be written so that rebuilding it costs about fifty times the usual price per byte. The size limit bounds the total. Section 3.8 removes the rebuild.
- **No cap on the committee.** A committee much larger than the parent limit could not cite its own quorum. Nothing refuses a registration past that size.
- **Storage a known validator can still force.** The parent limit bounds what one vertex brings in, not what a deep chain of such vertices or repeated double signatures bring in over time. The common depth above limits the first; the second needs a sanction.
- **Transactions in a vertex nobody cites.** A vertex signed during a partition or a lag is not cited by the rest of the network, and its transactions are not put back in the pending queue. The client has to submit them again. Pre-existing.
- **Lost or older data directory.** A validator that loses its disk, or starts over an older copy of it, and rejoins under the same key does not remember what it signed since. Section 3.7 stops it as soon as it receives one of those vertices, which may be after it has signed a round again. Operators must treat that key as compromised for the rounds in between; the protocol cannot tell the difference.
- **Unbounded vertices per producer per round.** Nothing limits equivocation volume; `collectParents` cites every stored previous-round vertex. A resource issue, not a safety one under the per-producer counting above.
- **Forward proxy at epoch boundaries.** Weights for next-epoch rounds come from the current committee (section 4.6). Safety at an epoch tail holds up to the stake the boundary moves; with unlimited churn (`--max-churn` 0 by default) the margin is not bounded. Removing it means freezing each committee one epoch ahead, which is kept for later by decision.
- **Go toolchain.** The module is on Go 1.26 (`go.mod`); the house standard is 1.27, which deserves its own change.

---

## 11. Implementation order (for the plan)

1. Ingress independent of the receiver, bounded pending buffer, one accepted form, parent limit, snapshot window, admissibility predicate.
2. The three-round rule, with the reproductions.
3. Proof by delivery order: randomized interleaved delivery, thin and private-chain cases at the commit-loop level.
4. The bootstrap regime leaves the rule and production; stake quorum without exception, round cursor, resumed position, decision kind in events. Needs the founding committee.
5. Paced production and vertex size, with the longer snapshot history it calls for.
6. Vertex format. Needs the changes that regenerate the shared types and the network identity.
7. Round-denominated parameters, comment sweep, scenarios.
8. Documents of record.

The rule and its predicate land and are proven (1-3) before production changes (4, 5), because faster rounds make partial views the common case. They are proven on DAGs built with a given committee, so they wait for nothing.
