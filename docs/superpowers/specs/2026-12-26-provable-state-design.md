# Provable state

**Goal:** A node that receives the state of the network checks every byte of it against what a stake quorum signed, before using any of it, whatever the size of the state.

**Why now:** A joining node believes its source. One relay that changes a single balance in an otherwise genuine snapshot gets it adopted, with a genuine trust checkpoint pinned (reproduced by a test, section 10). The same snapshot stops fitting in a message at about 110,000 coins. And the network is about to forget old vertices: from then on, nothing but the state itself can prove the state.

## 1. What is wrong today

- **The signed root covers four trees**: domains, parent edges, children, validators with their capped stakes. A source can lie about everything else and still pass the join gate: object contents, versions, replication, deposits, supply counters, issuance rate, the executed transactions, epoch state, validator addresses, and which vertices were already applied.
- **The vertices of a snapshot are stored unchecked**, signature included. A source can slip in votes nobody cast.
- **It carries the BLS signatures of its source**, which the joiner then serves as its own. Its attestations are worth nothing.
- **The snapshot is one message**, limited to 16 MB compressed, that one byte is enough to request. Its decompressed size is bounded only by a provisional 1 GiB. Every node rebuilds it every 10 seconds from a full read of the state.

Measured on one node (Apple M3 Max, coins of 136 bytes):

| Coins | Snapshot | Compressed | Time to build and compress | Memory allocated |
|---|---|---|---|---|
| 10,000 | 3.0 MB | 0.7 MB | 18 ms | 54 MiB |
| 100,000 | 30 MB | 13.3 MB | 330 ms | 246 MiB |
| 1,000,000 | 300 MB | 146 MB | 2.0 s | 2.9 GiB |

## 2. Scope

In scope: what producers sign about the state, how a state is served and checked, how a node joins, and how a node returns over its own directory.

Out of scope:

- **How long vertices are kept**, and the file in which an operator gives a trusted committee. Section 8 states what this design needs from that work.
- **Proving one object to a client.** The format allows it. No client message is added.
- **Moving the four existing trees out of memory.** Section 3 says when it becomes necessary.

## 3. Approaches

Three ways to fingerprint the state, beside a tree like the existing ones. Times are for one whole round of changes at random objects, median of 21 rounds, storage on a memory disk.

| | Tree in memory (as today) | **Tree over stored leaves** | Tree with stored nodes | Additive hash (LtHash) |
|---|---|---|---|---|
| 1 change, 10,000 objects | 4 µs | 18 µs | 16 µs | 10 µs |
| 1 change, 1,000,000 objects | 7 µs | 57 µs | 46 µs | 57 µs |
| 1,000 changes, 10,000 objects | 1.7 ms | 9 ms | 15 ms | 8 ms |
| 1,000 changes, 1,000,000 objects | 5 ms | 39 ms | 76 ms | 21 ms |
| Memory, 1,000,000 objects | 645 MiB | 11 MiB | storage cache | 2 KiB |
| Extra bytes written | none | about 70 B per change | 3 to 6 KB per change | 2 KB per round |
| Rebuilt at start, 1,000,000 objects | 2.8 s | 0.8 s | no | no |
| Proof of one object, 10,000 objects | 468 B | 468 B | 468 B | impossible |
| Proof of one object, 1,000,000 objects | 680 B | 680 B | 680 B | impossible |
| A chunk is checked | on arrival | on arrival | on arrival | at the very end |

The additive hash is the cheapest to maintain, and Solana chose it for that reason. Two costs matter more here. A joiner learns that something is wrong only once everything is downloaded, without knowing which part or whom to blame. And it can never prove a single object, which rules out proving a balance or a date to a third party. Sui has the first cost too. Aptos, NEAR and Ethereum use trees and check each piece as it arrives.

A fifth tree in memory like the others is the smallest change, and adds 645 MiB per million objects.

**Chosen: a tree whose leaves stay in storage.** Only the levels above groups of at most 16 leaves live in memory. Changing an object reads its group back, 12 leaves on average, and rehashes up to the root: about 40 µs per changed object in a large round, the cost of one Ed25519 verification on the same machine. Groups are independent, so a round could spread them over several cores; this was not measured. The root depends on the leaves alone, so the size of a group is a local choice no other node can observe.

The levels in memory are never modified in place. An old version of the tree is a pointer to its root, and keeps only what changed since. Ten old versions with 50,000 changes between each take 78 MiB in total for a million objects, and rounds are no slower.

### Where the trees live, and how far that goes

| Memory per object | 10 objects per owner | 1 object per owner |
|---|---|---|
| The four existing trees | 1,086 B | 1,854 B |
| The state tree | 12 B | 12 B |

The state tree is on disk from the start. It takes 56 MiB at 5 million objects, measured, and grows in proportion.

The four others stay in memory for now, and they are what limits a node: 16 GiB are full between 9 and 16 million objects, before counting anything else the node holds. They can move to the same structure. That is a separate change, to be done **before the network reaches 4 million objects**: at one object per owner, they then fill almost half of those 16 GiB.

## 4. What producers sign

### A second root in the header

The vertex header gains the **state root** at the producer's committed frontier, beside the index root: 32 bytes, 152 in all. It is checked like the index root at reception, production and commit, so two nodes that diverge know it at the next round. A zero state root follows the rule of a zero index root: tolerated during epoch 0 only, before a producer has decided anything, and never counted towards a quorum.

It is a field of its own, not a fifth component of the index root. It changes at every round, while a client's verified read needs its answer and a quorum to name the same index root. Clients ignore it.

Once round `F` is applied, epoch change included:

```
state(F) = blake3("bluepods/state/v1" || F || objects || domains || transactions || record)
```

| Section | Leaf key | Leaf value |
|---|---|---|
| `objects` | object ID | version, replication, deposit, parent kind, parent, child count, content hash |
| `domains` | hash of the name | as in the existing domain tree |
| `transactions` | last epoch, then transaction hash | status |
| `record` | name of the entry | every other shared value (below) |

- **Every object has a leaf**: every tracked object, and every stored singleton. Delegation positions have no tracking entry, so nothing would cover them, while rewards are shared out from them. Their leaf takes zeros for the tracking fields.
- **Leaves are stored apart**, each as the hash of its value and the size of what it stands for, under a family of keys that only the tree writes. The formats of objects and domains do not change, a tracking entry gains one hash (next point but one), and the whole family can be computed again from them.
- **Hash rules** are those of the existing trees, with one difference: an object ID and a transaction hash are already hash outputs, so they are the position themselves. Leaves are then stored in tree order. A domain's leaf also keeps its name, since its position is the hash of it.
- **Content hash of a singleton:** `attest.ComputeObjectHash`, the hash holders attest. It covers the fields and not the bytes of their encoding, so a different layout cannot split the network.
- **Content hash of a replicated object:** the hash of its kind and its content alone, from its creation until a transaction first hands it to a pod to modify, and zero from then on. Every node runs a creation, so every node knows what the object holds. A transfer or a change of parent is applied by every node and touches neither, and the leaf already covers the version, the owner and the deposit. A pod that modifies replicated objects only runs on their holders: the other nodes know neither what it wrote nor whether it failed, and every node must compute the same root. The hash takes 32 bytes at the end of the tracking entry, since a node without the body could not compute it again.
- **Transactions** form one tree per last epoch; the section root hashes the sorted list of (epoch, root). Forgetting an epoch drops one tree. An epoch is forgotten **one epoch after it ends**, not when it ends: a transaction applied in the last round of its last epoch would otherwise be in no signed root, and nobody could prove what became of it.

### The status of a transaction

The leaf of a transaction is one byte, which says what every node knows of its outcome:

| Status | When |
|---|---|
| Refused | Remembered, and refused before any execution: version conflict, fees, owner, declared operation, registration, forbidden deletion |
| Succeeded | Every node ran it, or applied its declared operations, and it succeeded |
| Failed | Every node ran it, and it failed |
| Entrusted | Only the holders of its objects ran it, so not every node knows how it ended |

- **Two values would split the network.** A node that holds none of the objects a transaction modifies does not run it. If it wrote "succeeded" while the holders wrote "failed", their roots would differ at the first pod that fails.
- **The case comes from the transaction, never from what one node did.** Every node runs a transaction that creates an object, modifies nothing, or modifies at least one singleton. Any other one is entrusted, and a holder writes that too, whatever result it saw. A payment always has a plain outcome, since coins are singletons.
- **Entrusted is a passing state.** A later design makes the holders' results common knowledge and writes the outcome over it. Nothing here assumes that a status is written once: a leaf may change as long as the transaction is remembered. An outcome never changes again.
- **A transaction refused for its form, its signature, its dates or its proofs has no leaf.** It is not remembered today either, since its author can send it again.

### The record

A sorted list of named entries for everything shared that is neither an object, a domain nor an executed transaction: total supply, coins total, issuance rate, epoch number, the holder and eligibility sets of the previous, current and next epoch, the produced set, unsettled fees and liveness, additions and removals waiting for a boundary, members whose stake is not returned yet, and the live validators with address, BLS key, stakes, jail flag and reward coin. The strict-regime latch, its first round and the committed member set are entries too, for as long as they exist (section 8). If the network records the time of its last decided round, it goes here.

Two entries are new:

- **The vertices already applied** at or above the floor of the common depth, one entry per round, each vertex as (producer, hash). Every round from the floor to the last decided one has its entry, empty if need be, so a gap is visible. The list is written with each decided round and does not depend on where the node is in the DAG. Today those flags are the source's word, and a false one makes the joiner skip transactions.
- **The last cut** strictly before `F`: its round and its state root (below), zeros if there is none.

The section root hashes the list of (name, entry hash), so a round rehashes only the entries it changed. Sets are sorted by key, so two nodes that learned them in a different order encode the same bytes; the existing encoders follow the order of arrival and cannot be reused as they are. Waiting lines keep their order, which decides who enters first. Anything local stays out, a node's own unconfirmed registration first. With 200 validators the record is about 1 MB; an entry above 1 MiB is cut every 1 MiB, each piece being an entry named after it with its number.

### Cuts

A **cut** is the state after a round that every node keeps for serving: the first decided round, then every multiple of **500** (25 seconds at 20 rounds per second, 4 minutes at 2). The interval is part of the network file, so tests can shorten it.

Cuts are common so that a joiner can change source in the middle of a download. They are named in the record because no particular round is sure to get a quorum: a producer anchors the round it has reached, and can skip one. With the last cut inside the state, a quorum on any later round proves that cut.

### Nothing can be left out

The set of changed entries is **read from the write batch of the round**, just before it is committed, and never reported by the code that makes a change. A write cannot bypass the root. A range deletion is listed there by its two bounds, without its keys. It is accepted for whole epochs of transactions only, whose tree is dropped; anywhere else in the shared state it stops the node.

Every family of storage keys, and every single key of the consensus metadata, is declared as one of three: *proven* (in a section), *derived* (rebuilt from proven data), or *local* (never sent, never adopted). A round that writes a key of no declared family stops the node, so a test catches the omission before a network does.

### When a node disagrees

Today a balance that differs on one node goes unnoticed. With the state root, that node's vertices are no longer cited. If a quorum attests another state root than its own for a round it has decided, the node is the one that diverged: it marks its directory as syncing, says so, and stops. Its next start follows section 7, which downloads only what differs.

If nodes holding more than a third of the stake diverge, no quorum forms and the network stops. This is the rule, not a side effect: with zero rollback, stopping is better than deciding on a state nobody can vouch for.

## 5. Serving

A node keeps the last **ten** cuts, 5,000 rounds: for each, a storage snapshot and a pointer to the tree. On disk, that retains one old copy of each object changed between two cuts, about 300 bytes for a coin. Once nodes erase old rounds, it also retains those erased since the oldest cut, as storage frees nothing an open snapshot still sees: up to 5,000 rounds, 4.5 GB with 100 validators. The periodic snapshot disappears.

**One cut outlives a restart.** The ten cuts live in the memory of the process. If every node still running restarts while the network is stopped, nobody has a cut left, and nobody will make one, since a cut takes a decided round. A validator that was away longer than rounds are kept could then never come back, and if the others need its stake, the network would stay stopped for good. So each node also keeps one cut on disk:

- **One cut in ten**, every 5,000 rounds, as a copy of the state by hard links. Which one depends on the node's key, so that nodes do not all copy at the same time.
- **With all that proves it**: the signed headers of a later round, the four section roots of that round and the list of its record entries, about 35 KB. That round cannot be computed again after a restart.
- **The previous copy goes** once the new one is proven, so the oldest is a little more than ten intervals old.
- **What it costs.** Commits wait while the copy is made, or it would hold part of a later round. Measured while rounds were written: 0.05 to 0.3 s for 250,000 to 4 million objects when disk flushes cost nothing, 0.4 to 1.3 s with real ones, on a busy machine whose system flushes everything to the disk. The others go on meanwhile. The copy keeps 50 to 400 MB that nothing else needs.

Two requests replace `GetSnapshot`:

- **`GetCut(judge)`** names the committee the caller trusts, as a list of keys and already capped weights, 1,000 at most, none twice. The server takes the highest round of its anchor window (16 rounds today) where that committee reaches two thirds, and returns every signed header it holds for it, the four section roots of that round, the list of its record entries with their hashes, the last-cut entry, and the same for the cut: its four section roots, its record entries and its transaction epochs. About 35 KB with 100 validators. When it cannot answer, it says why: it has no cut yet, that committee reaches two thirds on none of these rounds, or it stores its state in another format than the caller, whose request carries its own. Without that last reason, a node of another version would look like a liar. A refusal proves nothing, so it never stops the caller, which asks again. The signatures of each round are gathered once per decided round, whoever asks, so a request only costs a sum of weights.
- **`GetState(cut, section, prefixes, hashes)`** returns what sits under each prefix, in order, until the answer reaches **1 MiB**. A prefix whose leaves fit in that limit gets its leaves, each singleton with its body, unless the caller asked for hashes. Otherwise it gets the 16 hashes four levels down, each marked empty, single leaf or subtree. For the record, a prefix is the name of an entry. A request names 256 prefixes at most, sorted, none inside another.

The server knows the size of an answer before reading anything. A stored leaf keeps the size of what it stands for and the tree keeps the total of each subtree, and neither is hashed: they only guide the server. With objects limited to 4 KB, a group of 16 leaves always fits.

An answer is compressed on its own and decompressed into a buffer of the fixed limit, so its claimed size does not matter. A state request counts against the caller's per-address allowance for what it makes the server read: the size of its answer before compression, plus one group of leaves per prefix. Counting the bytes sent would not do, since an object full of zeros compresses to almost nothing.

## 6. Joining

1. **Take the judge.** It is a committee this node already holds, never one the source supplies: the founders in the network file, or a more recent committee given by the operator. Until that file exists, the committee whose root `--trust-checkpoint` pins: the node asks for its list with the existing `GetValidatorTree` and compares its root. That only works while the pinned epoch is the server's current one, which is one more reason for the file. The founders are a judge during the first seven days of a network. After that a newcomer also needs the file its operator gives, and refuses to start without it (`2026-12-26-forgetting-history-design.md`). No option joins without a judge: `--insecure-bootstrap` goes away with the old snapshot.
2. **Get a root.** Ask several known nodes for `GetCut`. An answer counts if two thirds of the judge's stake signed its state root, whatever the current epoch. Unfold it down to the root of the cut, and keep the highest valid cut. Nothing has been written yet.
3. **Mark the directory** as syncing towards that cut. While the mark is there, the node does nothing but sync, including after a restart.
4. **Fetch the record**, then **set the following rounds aside**: whole rounds from the floor of the common depth below the cut, plus what arrives by gossip. Starting at the cut would not do: some vertices of the rounds just below it are not applied yet. Those the record lists as applied are skipped, and if their bodies arrive anyway they stay marked as applied, or they would be applied twice. The node lacks these bodies for good, so it never presents those rounds as complete to its peers. The record also gives the committees that say which producers are known. These are ordinary vertices under the ordinary checks, signature and form included. A cut carries none.
5. **Descend from the root.** For each prefix, compare the hash of what is stored locally with the expected one. On a directory that already held a state, every leaf is first computed again from the data it stands for: a leaf can be right while the body beside it is not. Equal: skip. Different: request the leaves, or the hashes if there is already something substantial to compare. Check the answer against the expected hash, then replace what is under that prefix in one write. A singleton's body is encoded again from its fields, so nothing the hash does not cover is stored.
6. **Adopt.** Recompute the state root from the node's own storage, bodies included, and compare: this catches a value received, proven, and then not stored. Then install the record, the commit cursor and the end of the mark in one write, and rebuild the derived data.
7. **Catch up** from the first round after the cut, decided locally. The node goes live as today, once a quorum of the committee of a later round, which the adopted state proves, attests the two roots the node computed itself.

Several requests can be in flight at once, all to one source. The node changes source on the first wrong answer or timeout.

**Interrupted downloads need no journal.** After a restart, step 5 finds what is already there by comparing hashes.

**The rounds set aside live on disk**, with room for 2,000 rounds. A round takes about 1 MB with 100 validators and grows with the square of their number, so that is about 2 GB, or 32 GB with 400 validators. The room is shared equally between producers: one that signs many vertices only fills its own share, and a vertex left out is asked for by hash if it turns out to be needed.

**Changing cut.** The node takes the newest cut when its own is no longer served, when the rounds set aside reach their limit, or when no source returns a single vertex of one of those rounds. A missing parent alone is not a reason, since a validator can invent one. If the gap only shows while catching up, the node marks its directory again and starts over from step 2. It then only requests what differs, and drops the rounds it no longer needs. That is also how a state too large for one pass gets through. Simulated on a million objects, where a full pass is 223 MB:

| Objects changed since | Downloaded | Prefixes asked |
|---|---|---|
| 1,000 | 4 MB | 2,200 |
| 10,000 | 35 MB | 13,200 |
| 100,000 | 178 MB | 54,500 |

This ends as long as the state changes more slowly than the node downloads. A change spread at random costs up to 4 KB, so 60 MB per second keeps up with about 15,000 changed objects per second. A cut that lasts longer than a full download is therefore a comfort, not a condition: the node then changes cut less often.

**What a lie costs the joiner:**

| The source | Detected | Lost |
|---|---|---|
| Changes, hides or adds a leaf, or a hash | when the answer arrives | that answer, 1 MiB at most |
| Invents a root or a committee | at step 2 | nothing written |
| Sends a vertex nobody signed | at reception, like from any peer | that vertex |
| Claims a huge decompressed size | at the limit | 1 MiB of memory |
| Stops answering | at the timeout | the wait, then another source |

Simulated with one million coins and a source that lies in a quarter of its answers: all 94 lies were refused on arrival. The 273 useful answers carry 223 MB of leaves for 9 KB of hashes, the largest is 0.9 MB, and checking takes 0.6 s in total.

### Replicated objects

Their leaves are proven like the others; their bodies never travel in the state. What a node must hold follows from the record:

- **Which epoch and which holders.** The epoch of the cut, and the frozen holder sets of the record, which the state root proves. Once the node has caught up, its own boundaries take over. A node that enters the committee later follows the ordinary path of a new holder.
- **How a body is accepted.** When the leaf has a content hash, one copy that matches it is enough, whoever gives it: the node takes the kind and the content from the copy, and every other field from the leaf. Otherwise, as for any new holder: a quorum of the holders attests its hash at the version of the leaf, and a single node is never enough.
- **Why the leaf has that hash.** A holder that was away used to replay the round and get its copy. Once old rounds are forgotten it comes back through a cut, and a quorum of holders may never exist: with 10 copies and 4 holders away at the creation, 6 have the object and 7 are needed. Nobody could ever use it again. With 100 validators, that is 11% of the objects created while 20 of them are away, and 49% with 3 copies.
- **When the quorum does not answer.** The join completes anyway, or one lost object would close the network to newcomers. The node records the object as missing, answers that it does not have it, never attests it, and keeps asking. If the object changes in the meantime, it asks for the new version.

## 7. Returning over an existing directory

A node away for longer than vertices are kept follows the same steps over its own directory. Its judge is **the last committee it knew**, read before the first write. It returns alone after an absence of **seven days at most**. Beyond, it adopts no state until its operator gives it a recent committee. If it still has its own state, it stays up meanwhile, goes on asking for the rounds it lacks, and reports `committee_expired`. Only a directory already marked as syncing refuses to start.

It keeps four local things: **the highest round it has signed**, the vertices it signed above the cut, the bodies of replicated objects whose version still matches their leaf, and its own object signatures. The vertices matter if the network is waiting for one the others never received: the node never signs that round again, so nobody else could give it. The other vertices, applied flags, quarantine marks and round indexes are dropped with the adoption.

The rule on signing once per round is the one of the three-round commit (its section 3.7), kept whole: a record of its own that reaches the disk before the vertex leaves the node, the node's own stored vertices, and those of its key that others send back. The proven list of applied vertices adds one more witness: the node never signs at or below its own highest entry there. This helps a validator that lost its disk, without covering it entirely.

If more than a third of the stake of its judge has left since, no answer can pass step 2. The node says so and waits for a recent committee from its operator. It keeps asking meanwhile, since a refusal is only the word of the peers it reached.

## 8. What it needs from other work

| Work | What this design needs or changes |
|---|---|
| #23, #32, #48 | Base: atomic rounds, adoption in one write, single join path. The rule "applied on an empty storage" gives way to the syncing mark |
| #27 | Structural checks of outside bytes, extended to the new messages. Its 1 GiB decompression limit goes away |
| #28, #40 | The executed transactions and their last epoch. The key already sorts as this design needs. Their record already holds one byte that nothing reads: the status takes its place. An epoch is forgotten one epoch later than #40 does |
| #17, #19 | The object hash that covers every field, and the object kind it must include |
| #31 | No object above 4 KB, which bounds the smallest answer |
| #35 | The quorum of holders, reused for replicated bodies |
| #33 | The founders as judge, and the cut interval as a setting. Removes the strict-regime latch from the record |
| #54 | Frozen delegations enter the holder sets: the record then grows with the number of delegators |
| Common depth (50 rounds) | Bounds the list of applied vertices. This design replaces its rule 3, since the snapshot carries no vertex, and relies on its rules 4 and 5. An applied vertex counts as a stored parent without its body: the two checks that look a parent up only need its round and its producer, which the list gives |
| Validator entry and exit | No validator enters the live set outside a committed round. Removes the committed member set from the record, and adds the waiting lines and the stakes not returned yet |
| Forgetting vertices | Every node holds the rounds after the oldest cut it serves, plus the common depth: 5,550 rounds, since the cut on disk can be older than the ten others, against the 10,000 planned. That work also decides when a running node must return, how the age of a committee is measured, and the file an operator gives. Erasing starts after section 7 is built |

**Before the state root enters the header:** #17, #40, #33, the common depth, and the end of a node's early registration of itself. Until then two honest nodes can still differ, for good, on a deposit or on the first committee. Today nobody notices; with the state root, one of them would stop.

**Order:** the tree, tested against the existing reference computation, which must first learn about delegation positions; the state root in the commit loop and the header; serving; joining. Those four deliver the goal. Replicated bodies can be built in parallel once the record exists. Returning (section 7) comes before vertices start being forgotten: from then on, a node that cannot return is lost. A node that diverged needs it as well.

Removing the source's signatures from today's snapshot does not wait for any of this. It is a small fix after #32.

## 9. What stays open

- **An object a pod has modified, once fewer than a quorum of its holders still have it.** Its leaf has no content hash, so a holder that lost its copy needs a quorum of the others. With 10 copies that takes four losses. With 3 copies or fewer the quorum is all of them: one lost disk, and nobody can use the object again. This is already the case today. The promised minimum is 10 copies, and nothing in the code enforces it yet.
- **Freshness.** Every step proves that a state is genuine, none that it is recent. Asking several nodes narrows it. A joiner whose every contact is controlled can still be shown an old state.
- **Old committees.** The planned exit returns a stake two boundaries after the seat is lost. Two thirds of a committee older than that can sign a false state and lose nothing. The longer a node may stay away and return alone, the more it relies on people who no longer have a stake. The supervisor settled on seven days, knowing this. It becomes a real protection once stakes stay locked for longer than that after a departure.
- **A stopped network that needs a validator without its directory.** A validator that comes back with its directory can start the network again: its cut is proven by a later round, which the others still hold, and it goes live on the signatures of that round once it has caught up to it. One that lost its directory no longer knows which rounds it signed. What it may sign then follows the rule of the three-round commit (section 7), and it may have to stay silent.
- **Speed limit of a large state.** Passes shrink only if changes download faster than they happen. At about 4 KB per changed object, 3,000 changed objects per second cost 100 Mbit/s. That comes on top of following the rounds, which takes about 160 Mbit/s before compression with 100 validators at 20 rounds per second. With that bandwidth to spare, any size gets there.
- **Executed transactions can outweigh objects.** Each one is remembered until one epoch after its last, 33 bytes in the state. At 100 per second, a day of validity is 8.6 million leaves, 285 MB. The lifetime clients sign for decides the size.

## 10. Tests

- **The reported attack**: a relay changes one balance under a genuine trust checkpoint. The join must fail with that source, and succeed with an honest one.
- **One lie per field**: every field of every leaf, every entry of the record, an applied vertex, a delegation position, a hidden object, an added one, a hash, a vertex with a false signature. Each is refused, and the test enumerates the fields so that a new one cannot be forgotten.
- **Objects created while holders are away**: with 10 copies and 4 holders away, the 4 come back through a cut, take the object from a single peer, and it can be used again. A copy with another content, or with a genuine content and another owner, is refused. The hash is the same on every node after a transfer, and gone on every node after a pod was given the object, whether the pod failed or not.
- **Same root**: random operations against the reference computation; two nodes fed the same transactions in a different arrival order; a joiner and its source at every round after the join.
- **Status**: a holder and a node that holds nothing, a pod that fails, and the same root on both. The test must fail if each node writes the result it saw. One case per way out of a transaction. A status written over in a later round changes the root on every node alike.
- **Quorum**: producers that skip the round of a cut still prove it. A judge that is now a minority of the committee gets a round that satisfies it.
- **Waiting lines**: more entries than the cap, and a joiner seats the same validators as the others.
- **Key families**: an undeclared family, an undeclared metadata key, or a range deletion outside the transactions stops the round.
- **Divergence**: two balances are altered on disk and only one is spent. The node stops by itself, and its next start repairs both and downloads nothing else.
- **Applied vertices**: the body of a listed vertex arrives after the join, and is not applied again.
- **Interruptions**: a node killed at each step restarts and finishes; a source that stops halfway; two sources in turn; a cut that expires during the download; a round set aside that nobody has any more.
- **Bounds**: an answer over the limit, a compressed bomb, a branch that never ends, a state larger than 16 MB, the bytes a server reads for a small answer, a producer that floods the rounds set aside.
- **Returning**: a validator adopts a new state over its directory, keeps its signed round, and never signs a round twice. With too much stake gone, it refuses and says why.
- **A stopped network**: five validators, one away for longer than rounds are kept, one dead, the last three restarted. The one that was away takes the cut on disk of another, goes live without any new round, and the network decides again. A node killed during a copy, or before the copy is proven, still serves the previous one.
- **On a cluster**: `TestScenarioJoining` through a lying relay, `TestScenarioColdRestart`, and a check that compares the state root of every node at each cut.

## 11. Observable changes

- **Breaking, formats:** the vertex header, the sync messages, the order in which epoch sets are encoded on disk, a new family of keys for the leaves. No public network runs; existing data directories are recreated.
- **Breaking, operators:** `--insecure-bootstrap` is gone.
- **Breaking, clients:** signed headers are 32 bytes longer. An old client refuses every anchor bundle.
- **Breaking, events:** `sync.snapshot.created` becomes `sync.cut.created` and `sync.snapshot.applied` becomes `sync.cut.adopted`, both with the round and the state root. New: `sync.source.refused`, with the reason, and `consensus.state.diverged`, with the round and both roots.

**Whitepaper:** section 5, the state root in the header and what each root is for; section 11, "Snapshot and synchronization" rewritten, including the statement that nothing Merkle-shaped travels on the wire; section 12, what a joiner still trusts; section 13, the measured costs.

## 12. Measurements

Apple M3 Max, Go 1.26, storage on a memory disk with the node's settings. Reads that miss the cache cost more on a real disk. A leaf was measured at 87 bytes plus its 32-byte key, more than the 36 bytes finally stored, and changes hit objects at random, which is the worst case for the cache. The benchmarks are throwaway prototypes of each structure, not the final code. Times were taken on a machine shared with other work: under heavy load, 1,000 changes among a million objects took 61 ms instead of 39. Counts, sizes and memory were measured again by a second reader and match. They measure the structure alone, not a running cluster, and downloads were simulated in memory without a network.
