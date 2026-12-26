# Admissible vertices, three-round commit and paced production design

**Goal:** Make the strict commit rule agree on every honest node whatever subset of the DAG it holds, and let rounds advance on evidence rather than on a fixed tick. Three corrections, in dependency order:

1. **Admissible vertices.** A vertex counts in the commit rule (as an anchor candidate, a vote, a non-vote, a certificate or a resolving anchor) only if its stored parents carry a stake quorum of the previous round. Thin vertices stay stored and relayed and are committed as history, but they never weigh in a decision.
2. **Three-round commit.** The two-round anchor decision is replaced by the Mysticeti rule: propose at round N, vote at N+1, certify at N+2, decide directly from a quorum of certificates or a quorum of non-votes, and decide an undecided round from the first later committed anchor at round N+3 or above.
3. **Paced production.** In strict rounds a vertex is produced when the previous round holds a stake quorum, the previous round's designated anchor has arrived or a short timeout has expired, and a minimum delay has passed since this node's own last vertex. An idle heartbeat keeps the network alive at today's cadence.

**Why now:** `anchorStatus` (`internal/consensus/anchor_decision.go:74`) resolves an undecided round through the first later certified anchor, including the round immediately above (`anchor_decision.go:83-84`), while the round's own direct verdict can still form from vertices not yet received. Two honest nodes holding the same DAG, one completely and one partially, return opposite verdicts for the same round, in both directions, and `commitNextRound` (`internal/consensus/commit.go:98`) advances the cursor irreversibly on either. The reproduction (two tests inserting vertices straight into the store) fails on current code. Separately, vertex ingress enforces no parent stake quorum (`validateParentsQuorum`, `internal/consensus/validate.go:346`, is a one-known-parent presence check), and every quorum-intersection argument for a DAG commit rule, the current one included, rests on one. The fixed 500 ms production tick (`dag.go:20`, `shouldTriggerProduction` at `dag.go:1046`) hides both problems by letting every node collect a full round before producing; network-speed production would expose them, which is why the rule and the admissibility predicate land and are proven before production changes.

Both failures also happen on live five-node clusters running current code:

- **Fork.** In a 4|1 partition, the four-node side skipped a round that the isolated node committed after the heal. The four nodes held three citations of the round's anchor and resolved it through the anchor one round above, which did not cite it; the isolated node held its own vertex, the fourth citation, and committed directly. The scenario ended green because its rollback check reads committed anchors only.
- **Permanent halt.** With one validator of five dead, the commit cursor stops for good a few rounds after the strict regime starts while production runs on. Bootstrap production lets each validator advance on a single parent, so validators drift apart by several rounds and the leading one cites only itself. That drift spills into the first strict rounds, where one live validator that does not cite the anchor is enough to leave a round undecided. When the round above it is undecided too and only the dead validator's silence rules its certification out, `scanPastUndecided` (`anchor_decision.go:117`) waits for vertices that will never exist. Every node holds the whole DAG; nothing is missing.

Replaying the halted cluster's DAG through a prototype of the rule below decides every round up to the last two, identically on the four live nodes.

**Guiding principle:** Safety is a function of the DAG alone. Every predicate the commit rule evaluates is a deterministic function of signed vertex bytes and of a stake snapshot every node deciding the same round resolves identically; when a node lacks the evidence, it waits, it never guesses. Production timing decides only when vertices appear and which parents they cite, never what the committed log says.

---

## 1. Scope and non-goals

In scope:

- An admissibility predicate evaluated by the commit rule, and the production gate that keeps honest strict-round vertices admissible.
- Ingress whose outcome never depends on the receiver's progress: a vertex waits for every parent it lists, and nothing a receiver could decide differently refuses one for good (section 3.6).
- One vertex per validator per round across restarts, and a lagging validator that rejoins the strict frontier (section 3.7). The safety argument assumes the first; the quorum of a small committee needs the second.
- The three-round decision rule for strict rounds, its safety and liveness arguments, the removal of the guards it makes unnecessary, and the rewiring of the relaxed bootstrap path around it.
- Production conditions for strict rounds, the round cursor, and the round-denominated parameters whose wall-clock meaning the new cadence changes enough to break a feature.
- Events, unit regression tests, a randomized-delivery property test, scenario extension, and alignment of the whitepaper and README.

Non-goals:

- **No admissibility check at ingress.** Admissibility is a decision-time property (section 3.2 explains why). The only change to `validateVertex` (`validate.go:55`) is section 3.6.
- **No redesign of the relaxed bootstrap regime.** Its decision function is kept as it is (section 4.10). The new rule does not need it changed.
- **No wire or persisted format change.** The node's own vertex is written durably, in the same keys. Votes are read from existing parent links; no snapshot version bump.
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
| Several proposer slots per round, round-robin | One designated anchor per round, chosen by hash over eligible committed members (`anchorProducerFor`, `anchor.go:26`) | The paper's proofs are per slot; a single slot per round is the special case `numOfProposers = 1`. Designation is a deterministic function of committed state, identical on every node deciding the round. |
| Vote by depth-first search | Vote = the first parent link that names the designated producer | BluePods parents are exactly the previous round (`collectParents`, `dag.go:1449`; `validateParentLink` rejects other rounds when it runs, `validate.go:331`), so a round-N+1 vertex reaches round N only through its direct parents, and the depth-first search reduces to "first parent of that author". Reading the producer from the link makes the vote a function of the voter's own bytes. |
| Validity rule at ingress: 2f + 1 parents | Admissibility evaluated by the commit rule (section 3) | Every lemma that uses the validity rule is applied only to vertices the rule has proven admissible. |
| No bootstrap phase | Relaxed bootstrap regime, one-supporter certificate | Unchanged and kept apart (section 4.10); strict decisions never consult relaxed rounds' votes. |

**Fault assumption.** For every round x a decision consults, the capped stake (under the weights W(x) of section 4.6) of validators that are Byzantine or whose round-x vertex is not admissible is below a third of the capped total. Honest validators sign at most one vertex per round, restarts included (section 3.7), and write truthful parent links.

---

## 3. Correction 1: admissible vertices

### 3.1 Definition

A stored vertex v at round r is **admissible** when:

- r = 0, or
- every parent hash v lists is stored locally, and the distinct producers of the parents that sit at round r - 1, read from the stored parent vertices themselves (not from the producer field of the link), carry the capped-stake quorum under W(r - 1).

A vertex with a parent not yet stored is **not yet admissible**: it counts nowhere until its parents arrive. A vertex whose parents are all stored and fall short of the quorum is **thin**, and stays thin forever. A complete vertex's admissibility is a function of its own parent links, the bytes of those parents (fixed by their hashes) and W(r - 1), so two nodes deciding the same round never disagree on it once both hold the parents. Only the round-(r-1) parents count, so a vertex citing one parent, its producer's own previous vertex, or parents below the stake quorum is thin.

### 3.2 Where it is evaluated, and why not at ingress

The predicate is evaluated by the commit rule only, inside the decision of a strict round, against the weights that decision uses. Thin vertices are stored, relayed, citable, and applied as ordinary history when a committed anchor's causal batch reaches them; they are never an anchor candidate that commits, a vote, a non-vote, a certificate or a resolving anchor.

Ingress rejection was rejected. A receiver whose commit cursor lags cannot resolve the snapshot for a far-ahead vertex's round, so it would have to buffer or accept, while a caught-up receiver rejects. A vertex some nodes refuse and others store and cite leaves the refusing nodes unable to complete any causal batch that reaches it, the wedge the whitepaper's "Enforcing the anchor" doctrine and the quarantine path (`validate.go:96-110`) exist to avoid. Quarantine (stored, never referenced) was rejected for the same reason: it is an arrival-time verdict, so two nodes would quarantine differently, and "never referenced" is a node-local production filter that buys nothing for safety (section 4.7 shows a thin parent is harmless to its child).

The decision-time predicate cannot fork: every node deciding round N resolves W identically (section 4.6), and a vertex counts only when it is complete, so a node with fewer parents under-counts and waits. Under-counting is conservative in every role: commit and skip both require a quorum of counted vertices, and the indirect rule reads a resolving anchor's full causal history, where admissibility is exact. It cannot wedge on its own: an honest vertex has all its parents somewhere in the network, and the existing fetch paths (`onWaitStall`, `requestMissingFrontier`, `commit.go:174`, `commit.go:219`) retrieve them; a vertex whose parent does not exist never enters the store (section 3.6).

### 3.3 Production keeps honest strict-round vertices admissible

A strict-round vertex is produced only when the round-(r-1) vertices it will cite carry the stake quorum under the producer's own resolution of W(r - 1), the same predicate the commit rule applies:

- **The live-set fallback goes for strict rounds.** `hasQuorumFromRound` falls back to `d.validators` when no snapshot resolves (`dag.go:1367-1370`). In strict rounds a producer that cannot resolve the snapshot does not produce and re-announces its frontier leaf instead (`frontierLeafToRebroadcast`, `dag.go:1171`). A snapshot fails to resolve only when the round is more than one epoch ahead of the producer's commit cursor (`HoldersForEpoch`, `epoch.go:698`), so this is backpressure: production resumes once the cursor catches up, which needs no new production because the rounds it decides already exist. It requires an epoch longer than the relaxed silence span plus the rounds that decide (section 5.6): a relaxed round designated to a dead member waits for that whole span above it, which production must be able to reach.
- **The node-local relaxations go for strict rounds.** `hasQuorumFromRound` relaxes to one producer while `isInTransitionOrBuffer` or `isRoundInTransitionOrBuffer` holds (`dag.go:1355`), and both read node-local state (`transitionRound`, set by `enterTransition` at `dag.go:364`, `dag.go:647`, `commit.go:1596`; `fullQuorumAchieved`). A joiner enters that window at import, so it would produce thin vertices in strict rounds. The production regime is now keyed on the committed latch (`roundIsRelaxed`, `regime.go:19`), published through a lock-free mirror; the node-local windows keep governing relaxed production only.

This gate is also what ends the bootstrap drift, so the rule depends on it for liveness and not only for safety. A leading validator stops at the first strict round until a stake quorum of the round below has arrived, and the committee realigns there. Without the gate, drifted validators keep producing thin vertices, no strict round ever gathers admissible certificates, and the rule waits forever: today's node-local convergence window (`isRoundInTransitionOrBuffer`) closes only on a direct strict commit, which the drift itself prevents.

A node whose commit cursor has not yet reached the round that armed the strict latch does not know a round is strict. The latch sets `strictStartRound` the grace plus buffer windows above the arming round (`latchStrictRegime`, `regime.go:133`), so a node that never produces a relaxed round further than those windows above its own cursor cannot sign a strict round without knowing it. That bound becomes part of the relaxed gate. It is never smaller than the silence span plus the rounds that decide, so it cannot starve the span. It also stops a member isolated during bootstrap from signing hundreds of rounds alone, as the isolated node of the live partition runs did.

### 3.4 Inside the relaxed bootstrap window

Admissibility is a strict-regime predicate. Relaxed rounds keep one-producer production (`hasQuorumFromRound` with its relaxations, the tick) under the bound of section 3.3, ingress applies the same rules there as everywhere (section 3.6), and relaxed rounds are decided by the relaxed function, which never consults admissibility. A strict decision consults vertices at rounds N - 1 and above only as parents of the round-N candidate, so the predicate's weights for those parents come from W(N - 1) as resolved by the decision, whichever regime round N - 1 was produced under.

### 3.5 Private chains

One validator can chain vertices citing only its own previous vertex up to any height: ingress accepts them and they raise `store.latestRound`. Every such vertex above the honest frontier is thin, because the round below it holds no stake quorum of stored vertices. Consequences under this design:

- They count in no decision.
- The strict rule reads no highest-stored-round predicate. Its forward search stops at the **quorum frontier**: the first round above the cursor whose stored producers lack the stake quorum (section 4.5). An admissible vertex at round x + 1 implies a stored quorum at x, so no round at or above the quorum frontier minus two can be committed on this view. One validator cannot move that frontier.
- The round cursor `d.round` advances to x + 1 only when round x holds the production quorum for its regime, instead of jumping to any received round (`updateRound`, `dag.go:1054`, called from `onVertexAdded`, `dag.go:1033`). It is re-evaluated when a vertex is stored and on every production attempt, because an epoch transition can make a snapshot resolve without any vertex arriving. A private chain, or a stranger's vertex announcing a huge round, no longer moves the production round, the dashboard round, or `consensus.round.advanced` (`announceRoundAdvances`, `commit.go:68`).
- The relaxed path still reads `store.highestRound()` (`silentHolders`, `anchor_decision.go:481`, and its scan bound, `anchor_decision.go:75`). In the relaxed regime one member certifies a round by design, so a single member moving rounds is within the trust that regime already concedes; it is reported in section 10, not changed.

### 3.6 Storing a vertex never depends on the receiver's progress

A vertex that some nodes store and cite while another refuses it for good freezes the node that refuses: it can never complete a causal batch that reaches the vertex. Current code has several ways to get there, each confirmed by a test unless stated:

- `validateParentLink` (`validate.go:301`) admits a vertex whose parent is absent when the link names an unknown producer, and `validateVertex` skips `validateParents` altogether inside the bootstrap convergence window (`validate.go:76`). One registered validator halts the whole chain by citing a hash that does not exist: honest validators store the vertex and cite it, and no node can ever complete a batch that reaches it.
- `validateProducer` reads the live validator set. A validator removed at an epoch boundary leaves it at once (`epoch.go:409`), so a node that commits the boundary before receiving that validator's last vertex refuses it, while its peers stored and cited it.
- `validateParentsQuorum` (`validate.go:346`) refuses for good a vertex none of whose parents has a producer the receiver knows, which is the same dependence.
- `validateFeeSummary` (`validate.go:390`) recomputes the summary from the receiver's current validator count (`calculateTxFee`, `commit.go:1344`), so a vertex carrying a transaction on a replicated object is refused by a node that committed a registration its producer had not. The differing value is confirmed by a test; the refusal was read in the code.

The rule is one sentence: a refusal for good is a function of the vertex's bytes and of its parents' bytes, and everything else is a wait that ends.

- **Identity and signature come first**, before the producer or the parents are looked at. Nothing unsigned or carrying another vertex's identity is ever set aside. Today a corrupted copy sent before the genuine vertex takes its place in the buffer, and the genuine one is lost.
- **An absent parent is a wait**, whatever its producer and whatever the regime. The child sits in the pending buffer, is retried when a vertex is stored or a producer registers, and has its parents fetched. A fabricated parent never arrives, so the vertex is never stored and never cited.
- **An unknown producer is a wait** that ends when the producer registers, or as soon as the vertex is in the history of a vertex signed by a known producer. The second case is what makes the outcome the same everywhere: whatever one honest node stored and cited, every other node can store, however far apart their commits are. It covers a joiner whose registration the receiver has not committed and a validator the receiver has already removed, with no window to tune. Such a vertex carries no weight: every quorum reads stake from the epoch's snapshot.
- **No refusal reads live state.** The one-known-parent refusal goes: the admissibility predicate is the authoritative check. The fee summary check goes, and the field with it: no other code reads it, fees are computed at commit, and a signed figure nobody verifies would end up trusted by someone. The vertex format is free to change, since no network runs.
- **A vertex names a bounded number of parents.** The limit is a constant, so it is a function of the bytes. Without it the rule above lets one known validator make every node store as many strangers' vertices as it cares to cite in one vertex. The constant sits above the largest committee the network is sized for, since a vertex must be able to cite every holder. Production obeys the same limit, or a flood of double signatures would push honest vertices over it: `collectParents` takes one vertex per epoch holder first, then the other producers, then further vertices of a producer already cited.
- **Below the commit floor of a snapshot, parents are not required.** A node that joined from a snapshot has no history below its floor, and the causal walk never goes there (`collectCausal`, `anchor.go:82`). Requiring parents at or below it would send such a node back towards genesis, one round at a time, whenever an old vertex surfaces late.

**A snapshot covers every round its source has yet to decide.** `ExportConsistentCut` (`regime_sync.go:102`) counts its window back from the round cursor. When the source's commits trail by more than the window, the joiner sets its commit floor above rounds nobody has decided yet, decides them later without the vertices under the floor, and reaches the same round as its source with part of the history never applied and no error (confirmed by a test). The window counts back from the lower of the commit cursor and the round cursor.

**The buffer is bounded.** Every absent parent now goes through it, so one validator could fill it with vertices that never complete. Each known producer has its own share, in entries and in bytes, and all unknown producers together have one. When a share is full its highest round goes, whether that is the newcomer or a buffered vertex, because the lowest rounds are the ones that complete first and the fetch paths bring the others back. A vertex waited for by a known producer's vertex is never evicted by one nobody waits for. Only known producers' vertices count in `highestPendingRound`, which sizes the range a lagging node requests.

### 3.7 One vertex per round across restarts, and rejoining the frontier

Section 4.7 assumes an honest validator signs at most one vertex per round. Current code breaks this on restart: neither `d.round` nor `lastProducedRound` is restored, so a restarted node signs new vertices for rounds it already produced until gossip moves it forward. When the whole committee restarts, a quorum of honest validators can vote both ways.

- **Restored position.** At construction, after every option has run, the node restores the highest round at which its store holds a vertex it signed itself, and seeds `d.round` from the highest stored round that holds the production quorum of its regime. It never produces at or below that restored round. Its frontier leaf re-announcement (`frontierLeafToRebroadcast`) uses the restored round too, so a committee that stopped in the middle of a round can complete it after a cold restart.
- **Signed means on disk.** A node's own vertex, its round entry and the store's highest round are written in one batch that has reached the disk (`Storage.SetBatchSync`) before the vertex is broadcast. If the write fails, the vertex is not broadcast, its transactions go back to the pending queue and the round stays unsigned. Without this, a power cut can erase a vertex the network already counted, and the restored position with it. The cost is one disk sync per round, held under the production lock, so a local submission can wait for it.
- **Sequential up to the first strict round, included.** A node that has signed a vertex produces the round after its last signed one, restored or not, until it has signed `strictStartRound`. Two things break if it jumps earlier. The last relaxed round loses the vertices that would give it the stake quorum the first strict round needs, and nobody can fill it any more. And a relaxed round whose designated producer is alive but absent from the round above never decides, because the relaxed rule keeps waiting for that live member's citation. A node's first ever production keeps today's behaviour.
- **Rejoining in strict rounds.** Past that point, a node that fell behind produces one above the highest round that holds a strict stake quorum, provided it is above its last signed round, and otherwise the round after its last signed one. Today it replays one round at the network's own pace, keeps its distance forever, and none of its vertices is ever cited: the committee has lost it although it is alive. The rounds it leaves out already hold a stake quorum, and the direct rule skips the ones it was designated for. The target is read from the strict quorum itself, not from `d.round`, which a relaxed lead may have pushed further.

---

## 4. Correction 2: the three-round commit rule (strict rounds)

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

Unchanged in shape: `commitNextRound` decides the round at the cursor, applies the batch on commit (`commitAnchorBatch`, `commit.go:335`), emits a skip on skip, and stops on wait (`commit.go:98-123`). The decision returns whether it was direct, which `markQuorumIfDirect` (`commit.go:370`) uses to latch `fullQuorumAchieved` on the first strict direct commit; that latch fires one round later than today. Ingress no longer reads it (section 3.6) and strict production reads the committed latch instead (section 3.3).

### 4.5 Evaluation cost and memoization

status(r) recursion is memoized per `commitNextRound` call (a decision pass), as are admissibility verdicts, because both depend on the weights resolved at the cursor. The forward search stops at the quorum frontier (section 3.5), so the cost of a pass is bounded by the distance from the cursor to the honest frontier, not by the highest stored round. Nothing is cached across passes: an epoch transition between passes changes the weights.

### 4.6 Stake snapshots across an epoch boundary

W(x) = `HoldersForEpoch(commitEpochForRound(x))` (`epoch.go:661`, `epoch.go:698`) as resolved during the decision of round N. Votes and non-votes weigh under W(N + 1), certificates under W(N + 2), a vertex's admissibility under W(round - 1). When N is decided, the current epoch is `commitEpochForRound(N)`, because the transition runs in `advanceCommitCursor` only after a boundary round is decided (`commit.go:302-303`). Every node deciding N therefore holds the identical epoch state and resolves W identically: the decision is deterministic across nodes.

Rounds of the next epoch resolve to the forward proxy, which is the current epoch's frozen holders (`epoch.go:95`). Two consequences, both shared with today's rule, whose round-N+1 votes already weigh under the same proxy at an epoch tail:

- A resolving anchor's status computed for N under the proxy may differ from that round's own decision later under the real snapshot. Agreement is unaffected: every node decides N under the same weights and every node decides the later round under the same weights.
- An honest vertex produced against the real next-epoch snapshot can be thin under the proxy when the boundary moved stake or membership. The fault assumption absorbs it, up to the stake that moved. Section 10 reports this and the follow-up that removes it (freezing the next committee one epoch ahead).

Within an epoch the snapshot is fixed once the strict latch has armed: `refreezeGenesisRegime` stops refreezing epoch 0 at the latch (`regime.go:65-68`), and strict rounds start after it.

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

| Guard | Fate | Reason |
|---|---|---|
| `certImpossibility` blame grade (`anchor_decision.go:449-452`) | Removed for strict rounds | Its evidence (a quorum of stored non-citers) is now the direct skip verdict itself. |
| `certImpossibility` silence grade, `silentHolders` for strict rounds (`anchor_decision.go:454-461`, `:481`) | Removed for strict rounds | It existed so the forward scan could pass an undecided later round. Strict anchors start at N + 3 and an undecided anchor makes N wait, so nothing is passed; a split round resolves through a later commit that needs only live stake. The silence span was a timing assumption (R4 of the bug-fix campaign); the strict rule no longer has one. |
| `certificationRuledOut`, `mergeMemberSets`, `anchorCertImpossible` (`:505`, `:517`, `:354`) | Removed | Only the strict grades used them. |
| `adjacentCertifyAgrees`, `designatedRoundVertices`, `vertexCitesCandidate` (`:137`, `:173`, `:184`) | Kept for the relaxed path only | In strict rounds the adjacent round is never a resolver. The relaxed scan still resolves through round N + 1 (section 4.10). |
| `deadDesignatedProducer`, `silentHolders`, `anchorSilenceSpanRounds` (`:376`, `:481`, `:472`) | Kept for the relaxed path only | The relaxed regime never skips directly (`verdictFromTally`, `:316`), so a dead producer there still needs the span. |
| `relaxedSupporterStillPossible` (`:601`), relaxed branches of `resolveIndirect` (`:556`) | Kept | Relaxed regime, unchanged. |
| `scanPastUndecided` (`:111`) | Kept, relaxed only, reduced | With the strict grades gone, relaxed impossibility is the dead-producer grade alone. |

### 4.10 The relaxed bootstrap regime

What it guarantees today: a relaxed round certifies on one member supporter at N + 1 and is never directly blamed (`certifies`, `anchor_decision.go:329`; `verdictFromTally`); undecided relaxed rounds resolve through the first later certified round, guarded by waits that settle on evidence every honest node shares under the silence-span timing assumption. It has no quorum intersection, so it is safe only with honest members and bounded delivery skew. The harness waits for every node to pass `strictStartRound` before scenario traffic (`test/harness/setup.go:70`, `:85`).

What the new rule does to it: nothing in its decision function. `anchorStatus` dispatches on `roundIsRelaxed(round)`: relaxed rounds keep the current function; strict rounds use the new rule. The relaxed forward scan meets strict rounds near `strictStartRound`; there it reads the strict status instead of a two-round strict verdict: a strict commit of M resolves the relaxed round through `resolveIndirect(round, M)` with its relaxed waits, a strict skip is passed, an undecided or waiting strict round makes the relaxed round wait. Strict decisions never consult relaxed rounds' votes. No redesign is needed.

### 4.11 What else assumes the two-round shape

| Place | Assumption | Change |
|---|---|---|
| `markQuorumIfDirect` (`commit.go:370`) | Direct certification at N + 1 | Fires on a strict direct commit. |
| Producer anchoring of its committed frontier (`committedFrontier`, `build.go:68`), whitepaper "structural lag of about two rounds" (`WHITEPAPER.md:192`, `:218`) | Commit trails production by about two rounds | About three rounds; no code change. |
| `anchorScanSlack` comment, "anchors its frontier at roughly R-2" (`anchorbundle.go:22`) | Same | Comment updated; the constants keep ample slack. |
| Forward proxy comments, "round-N+1 producers" (`epoch.go:91`, `epoch.go:717`) | Votes are the only next-epoch weights | Comments name rounds N + 1 and N + 2. |
| Sync snapshot and commit floor (`internal/sync/manager.go:132`, `store_committed.go`) | Cursor semantics | Unchanged: the cursor is still the next round to decide; history length is addressed in section 5.6. |
| Vertex fetch paths (`commit.go:147`, `:174`, `:219`, `:245`) | Wait means a missing frontier | One added trigger (section 4.8). |

---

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

### 5.2 Production modes

The mode follows the round being produced, r, through the committed latch (lock-free mirror of `strictLatched`, `strictStartRound`, `minValidators`):

- **Relaxed rounds: unchanged.** Today's triggers and gate, including the tick pacing and the node-local relaxations. Bootstrap convergence is tuned in rounds of that cadence (grace and buffer windows, `dag.go:36`, `dag.go:41`), and pacing it differently is out of scope.
- **Strict rounds: paced.** Every trigger (vertex arrival, local submission, the heartbeat tick, a retry timer) runs the same gate. Round r is produced when all of the following hold, with p = r - 1:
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
| `vertexHistoryRounds` (`internal/sync/manager.go:132`) | 100 | **Raised to 300.** It must cover the joiner's sync buffer (`--sync-buffer`, 12 s default, `cmd/node/config.go:113`); at 20 rounds per second that is 240 rounds, and 100 would leave every joiner under load behind a gap. |
| Grace and buffer windows (`dag.go:36`, `:41`) | 20, 10 | Unchanged: relaxed rounds keep the tick. |
| `anchorSilenceSpanRounds` (`anchor_decision.go:472`) | 20 | Unchanged: relaxed only, tick-paced. |
| `--epoch-length` default (`cmd/node/config.go:114`) | 1000 | Unchanged by decision: epochs stay counted in rounds, and now last between about 50 s under sustained load and about 8 min idle. |
| `EpochGraceRounds` (`epoch.go:16`) | 50 | Unchanged; the late-attestation window shrinks to about 2.5 s under load. |
| `bundleWindow`, `anchorScanSlack` (`anchorbundle.go:17`, `:34`) | 16, 32 | Unchanged: relative to the serving node's own frontier, they cover the three-round lag at any cadence. |
| `deepGapRangeThreshold` (`commit.go:26`) | 10 | Unchanged: a depth, not a duration. |
| Shortest usable epoch | None stated | Longer than `anchorSilenceSpanRounds` plus the three rounds of a decision, with a margin. Below that, two dead designated producers in a row at an epoch tail can leave production waiting for the commit cursor and the cursor waiting for production. The `--epoch-length` help states it. By reasoning, not observed. |
| Scenario epoch lengths (`test/scenarios/*`) | 20 to 100 | Raised where they fall under that minimum, and recalibrated where a scenario's stated wall-clock intent breaks (plan batch 5). |

### 5.7 Vertex size

`takePendingTxs` puts every pending transaction in one vertex. Past the network's message limit the vertex is stored by its producer and can never be sent, so the producer cites its own vertices alone from then on. A vertex takes pending transactions in order up to a byte budget well under that limit, and the rest waits for the next round. A single transaction always fits, because its size is bounded where it enters the node.

---

## 6. Observable behaviour

| What | Today | After |
|---|---|---|
| Finality, in rounds | Committed when round N + 1 certifies it | Committed when round N + 2 holds a certificate quorum: three message delays, one round more |
| Finality, wall clock, busy cluster | About one 500 ms tick per round plus the 50 ms commit check | Two rounds at network speed bounded below by 50 ms, plus the commit check: well under today's |
| Round cadence | About 2 per second | About 2 per second idle; up to 20 per second per node busy |
| Thin vertices | Count as citations and certificates | Stored, relayed, committed as history; never counted |
| Restart | Signs again for rounds already produced | Resumes above the last round it signed |
| Validator behind the network, strict rounds | Replays one round per tick and stays behind | Resumes at the network's frontier once it has signed the first strict round |
| Vertex with an absent parent | Stored during bootstrap or when the parent's producer is unknown | Always buffered until the parent arrives |
| Vertex of an unknown producer | Refused until its producer registers, for good after a removal | Stored as soon as a known producer's vertex has it in its history |
| Fee summary in a vertex | Recomputed by the receiver, refused on a difference | Removed from the format |
| Parents per vertex | Unlimited | At most a constant above the largest committee, holders cited first |
| Snapshot window | Counted back from the round cursor | Counted back from the commit cursor when it is lower |
| Pending vertices | Unlimited, set aside before the signature is checked | Signature first, one bounded share per producer |
| Relaxed production | Unbounded lead over the node's own commits | At most the grace and buffer windows above its commit cursor |
| Transactions per vertex | All pending ones | Up to a byte budget, the rest in the next round |
| Production while far behind | Live-set fallback | Pauses when its round is more than one epoch ahead of its own commit cursor (strict rounds) |
| `d.Round()`, `consensus.round.advanced` | Follow any received round | Follow the stake-quorum frontier; a private chain no longer moves them |
| `consensus.anchor.committed`, `consensus.round.skipped` | No decision kind | New attribute `rule`: `direct`, `indirect`, or `relaxed` |
| Snapshot vertex history | 100 rounds | 300 rounds |
| Configuration | None | None |
| Documents of record | Two inconsistent rule descriptions, two-round finality | One description, three-round finality, paced production (section 9) |

---

## 7. Events

No new state mutation: admissibility and decision memos are derived and in memory, the regime mirror and the transaction-round watermark are mirrors of existing state. One additive attribute, `rule` (`direct` | `indirect` | `relaxed`), on `consensus.anchor.committed` and `consensus.round.skipped` (`internal/events/consensus.go:46`, `:55`), recorded in `internal/events/catalog.go` and the `test/TESTING.md` event table. No event or attribute is renamed or removed. `consensus.round.advanced` keeps its name and attributes but changes when it fires (section 3.5); the commit that makes that change calls it out as a semantic change for scenarios that count it.

---

## 8. Tests

Unit regression tests in `internal/consensus`:

- **The two partial-view reproductions,** made permanent. On the fixtures as written, both nodes return wait. Each is extended with a committed anchor at round N + 3 or above, delivered to both nodes, and both must then reach the same decision.
- **The two live failures:** the halt with drifted producers and one crash decides once healthy rounds exist above it; the 4|1 partition fork gives one decision on the side missing the isolated node's vertex and on the isolated node.
- **Ingress:** a vertex with a fabricated parent is never stored nor cited and the chain keeps committing, whether the link names an unknown producer, a known one, or a removed one, in the strict regime and during bootstrap. A removed validator's vertex received late is stored once a known producer cites it, at the boundary that removes it and at the following one. Two overlapping joiners with a committee larger than the bootstrap threshold all commit the same rounds. A vertex carrying a transaction on a replicated object is stored by a node with a different validator count. A vertex over the parent limit is refused, one at the limit is stored, and a producer facing a flood of double signatures stays under the limit, keeps the quorum and keeps its vote. A node that joins from a source whose commits trail by more than the window commits exactly what its source commits. An unknown producer's vertex nobody cites is never stored. A snapshot joiner survives a chain withheld from before its window. A corrupted copy never displaces the genuine vertex, a flood from unknown producers never evicts a known producer's vertex, and a huge announced round moves nothing.
- **Restart and lag:** a restarted node never signs twice for a round, in both regimes, after a synced start holding its own past vertices, and when the whole committee restarts in the middle of a round; a vertex whose durable write fails is not broadcast and leaves its transactions pending; a node behind in strict rounds resumes at the frontier.
- **Crossing into the strict regime:** five in-process nodes drifted by several rounds cross the first strict round and keep committing, with all alive, with one dead, and after a full restart a few rounds before it; no live node leaves out a round up to the first strict one; a node that has not committed the arming round never signs a strict round.
- **Thin vertices:** a thin candidate never commits (directly or indirectly); a thin vote and a thin non-vote do not count; a thin certificate does not count; a thin round-(N+3) anchor that is otherwise committed cannot resolve N; a vertex with a missing parent counts nowhere until the parent arrives and then counts exactly as on a node that had it.
- **Private chain:** one validator chains thin vertices far above the frontier; no decision changes, the forward search stops at the quorum frontier, `d.Round()` and `consensus.round.advanced` do not move.
- **Equivocation:** an honest voter citing both of an equivocator's vertices votes for its first link only; two candidates never both certify; equivocating voters count once per set.
- **Liveness cases:** crashed designated producer skipped directly; split frontier resolved by a later commit; the old wedge fixtures (`commit_wedge_test.go`, `commit_wedge_relaxed_test.go`, `anchor_silence_sim_test.go`) re-expressed against the new rule where they are strict, kept as they are where relaxed.
- **Randomized delivery:** several nodes receive the same generated DAG (with a crashed producer, an equivocating anchor that also signs the thin vertices, a split frontier, parent links that lie about their producer, and an epoch boundary that moves stake) under independent random permutations, run the commit loop after every delivery, and must produce identical decided sequences, each node's sequence a prefix of the others at every step. Random generation alone rarely meets the shapes that need the N + 3 distance, so directed tests pin them: rounds N + 1 and N + 2 never resolve N, and a relaxed round reads a strict commit, a strict skip and a strict wait as section 4.10 says. Every test asserts the kind and the hash of each decision, never the cursor alone, since a rule that skips everything also moves the cursor. The existing `TestDivergence_IdenticalLogsUnderDeliveryPermutations` (`divergence_test.go:405`) delivers the whole DAG before deciding and does not cover interleaved decisions.
- **Vertex size:** pending transactions beyond the byte budget stay queued in order and leave with the next rounds.
- **Production:** each gate condition in isolation with an injected clock; strict production never emits a vertex the commit-rule predicate calls thin; no production on an unresolved snapshot; relaxed production unchanged; a multi-node in-process run shows idle cadence near the heartbeat, busy cadence bounded by the minimum delay, and one vertex per node per round.

Scenarios: `test/scenarios/scenario_consensus_test.go` is extended to assert that under steady traffic in a healthy cluster committed rounds are decided `direct`, and `scenario_anchor_crash_test.go` that a crashed designated producer's rounds are skipped `direct`. The corpus is then run one scenario at a time and round-denominated parameters recalibrated where a scenario's stated wall-clock intent broke.

---

## 9. Documents of record

`docs/WHITEPAPER.md`:

- Abstract (`:5`): finality in two rounds becomes three.
- Section 5, "Rounds and quorum" (`:154`, `:158`): the admissibility rule replaces the parenthetical that defers the stake quorum to production and commit; the 500 ms liveness timer paragraph becomes the production conditions.
- Section 5, "Commit rule and finality" (`:164`, `:168`): the two-round description is replaced by the three-round rule, votes as first links, the N + 3 minimum resolver distance.
- Section 5, "Anchoring the index root" (`:192`, `:218`): the structural lag becomes about three rounds.
- Section 5, "Bootstrap and convergence" (`:229`): relaxed rounds keep their certificate; strict rounds use the three-round rule.
- Section 7, "Consensus and commit" (`:285`) and "Post-execution" (`:329`): "two rounds later" and "finality in 2 rounds" align with section 5.
- Section 13, "Latency factors" (`:722`): two DAG rounds become three.

`README.md:5`: "acknowledged it two rounds later" becomes the three-round statement. `docs/VISION.md` makes no round-count claim and is untouched. `docs/ROADMAP.md` does not exist on this branch's base; nothing to align there.

---

## 10. Reported, not fixed

- **First production of a joiner in relaxed rounds.** A validator that registers during bootstrap leaves the relaxed rounds before its first vertex without one. An undecided relaxed round in that gap can wait for its citation for good. Pre-existing, and only for a candidate nobody cited, its own producer included.
- **Vertices withheld from before a snapshot window.** A validator that publishes an old private chain late gets it committed by nodes with full history, while a node that joined from a snapshot leaves out the part at or below its floor. Their states can then differ. The cure is a depth common to the whole network below which no batch reaches, which also bounds the stored DAG. It is the next change after this one, with its own spec. Read in the code, not reproduced.
- **Storage a known validator can still force.** The parent limit bounds what one vertex brings in, not what a deep chain of such vertices or repeated double signatures bring in over time. The common depth above limits the first; the second needs a sanction.
- **Transactions in a vertex nobody cites.** A vertex signed during a partition or a lag is not cited by the rest of the network, and its transactions are not put back in the pending queue. The client has to submit them again. Pre-existing.
- **Lost data directory.** A validator that loses its disk and rejoins under the same key does not remember what it signed after the snapshot it adopts. Operators must treat that key as compromised for the rounds in between; the protocol cannot tell the difference.
- **Unbounded vertices per producer per round.** Nothing limits equivocation volume; `collectParents` cites every stored previous-round vertex. A resource issue, not a safety one under the per-producer counting above.
- **Forward proxy at epoch boundaries.** Weights for next-epoch rounds come from the current committee (section 4.6). Safety at an epoch tail holds up to the stake the boundary moves; with unlimited churn (`--max-churn` 0 by default) the margin is not bounded. Removing it means freezing each committee one epoch ahead, which is kept for later by decision.
- **Relaxed regime and `store.highestRound()`.** One member can move the relaxed silence horizon; within the regime's trust model.
- **Go toolchain.** The module is on Go 1.26 (`go.mod`); the house standard is 1.27, which deserves its own change.

---

## 11. Implementation order (for the plan)

1. Ingress independent of the receiver, bounded pending buffer, admissibility predicate, strict production quorum without fallback, quorum-driven round cursor, resumed production position.
2. The three-round rule for strict rounds, relaxed dispatch, guard removal, event attribute, the reproductions.
3. Proof by delivery order: randomized interleaved delivery, thin and private-chain cases at the commit-loop level.
4. Paced production and vertex size.
5. Round-denominated parameters, comment sweep, scenarios.
6. Documents of record.

The rule and its predicate land and are proven (1-3) before rounds run at network speed (4), because faster rounds make partial views the common case.
