# A common depth for causal batches

## 1. Problem

A committed anchor applies every vertex of its causal history that no earlier anchor applied. Nothing bounds how far down that history goes, so an old chain that nobody cited can enter the log at once, long after its rounds were decided. A node with full history applies all of it. A node that joined from a snapshot stops at the bottom of the window it imported, applies fewer vertices, and reports nothing.

This happened on a real cluster with no attacker. One validator's vertices went uncited for 195 rounds, then one anchor reached them all. Six nodes applied 226 vertices, the four that had joined from snapshots between 155 and 221. The state stayed equal by luck: every missing transaction was a duplicate. A malicious validator can build the same chain on purpose, with transactions found nowhere else.

The same chain has a second cost. A vertex waits until its parents are stored, so a late chain sends a joiner back towards genesis one round at a time, for history it can never apply.

## 2. Rule

`D` is a protocol constant, the same on every node.

1. **Batch.** The batch of the anchor of round N holds the vertices of its causal history whose round is at least N - D and that no earlier batch applied. No node ever applies a vertex below that.
2. **Storage.** A node about to decide round N calls N - D its floor. A vertex below the floor is neither stored nor set aside. A vertex at or above it is stored once its parents at or above the floor are stored. The round of a parent is the one its child implies, one below. A parent link that implies a round below the floor is never looked at: the parent is not required, not requested, and not compared with a vertex this node may hold under the same hash.
3. **Snapshot.** A snapshot carries every vertex its source stores from the floor up to its cursor at least, with the flag that says whether it was applied. A joiner refuses a snapshot whose lowest round is above the floor, or that lacks a parent at or above it.
4. **No silent gap.** A node that lacks a vertex at or above the floor waits and requests it. It never applies a batch without it. A gap in a snapshot is refused instead of filled: the missing vertex may already be applied in the state that came with it, and a node that fetched it later would apply it twice.
5. **Catching up.** A node whose cursor has not moved for a while asks for whole rounds, one round per request, from its floor up to the first round where it lacks a quorum, then starts again. This comes beside the requests for the parents it knows are missing.

The commit floor a snapshot import sets today goes away. It was a property of one node, which is what let two nodes apply different batches.

## 3. Why every node applies the same batch

Parents sit exactly one round below their child, so a history cut at a round is cut at the same vertices everywhere, and hashes fix its content. Anchors commit in round order, so floors only rise. By induction on the decided rounds, two nodes that agree on the anchors agree on the applied set:

- A vertex applied by the batch of round N has its parents at or above N - D in that batch or an earlier one. Its other parents sit below every later floor. The walk can therefore stop at applied vertices.
- A joiner starts from its source's cursor C. No later batch reaches below C - D, and it received everything the source stored from there up, with the applied flags.

## 4. Why waiting on the floor cannot halt the chain

The floor depends on how far a node has decided, so two nodes can treat one vertex differently for a while. An earlier proposal exempted the parents below the window a joiner had imported, for that node alone and for ever. One validator could then halt the chain: a private chain resting on a parent that does not exist was storable by the joiner, which cited it, and by nobody else.

With a floor that follows the cursor, the difference always ends:

- Everything a node stored before it decided round N has its history complete down to N - D.
- A node that lags at round N has the same floor its peer had when it decided N. It can store everything that peer relied on once it receives it, and decide N in turn.
- By induction it reaches the highest cursor. There every honest node has the same floor, so whatever one of them stored and cited, all can store.

The second point needs rule 5. A peer can decide a round thanks to a vertex that arrived late and that nobody cites. The lagging node holds a quorum of that round, so nothing tells it that it lacks one more, and nothing it receives names it. It cannot always go around by deciding from higher rounds: those can rest on a parent its peers never asked for, because their floor had already passed it. Without the depth rule the parent would still be asked for and found; with it the node stays blocked until it receives that one vertex. Each part of rule 5 answers a schedule that halted a model of the rule:

- **The time spent stuck triggers it, not the distance to the frontier.** The blocked node may be one of those the quorum needs. The whole network then stops a few rounds above its cursor, and the distance never grows.
- **It starts at the floor, not at the cursor.** An honest vertex may rest on parents that do not exist, below its producer's floor and above that of a node behind. A node asks for a bounded number of parents by name at a time, lowest rounds first, so enough invented parents hide the genuine ones for ever. Whole rounds received from the floor up need no name: the parents of each vertex are already there.
- **One round per request.** A response carries a bounded number of vertices, and a validator can sign any number of them in one round. In a request over several rounds, a round it filled hides the next ones at every pass.

A round wider than a response is served from a random vertex on, so that asking again brings what the last response left out. A response is bounded in bytes too, or a few large vertices would make it impossible to send.

A parent link below the floor must not be looked at even when this node holds a vertex under that hash. The link may lie about the round. The nodes that hold the vertex would see the lie and refuse the child for good, while the others store it and cite it: one validator could halt the chain that way.

A vertex below the floor is a wait or a local choice, never a refusal: no `consensus.vertex.rejected` event is emitted for it.

## 5. Choosing D

**D is 50 rounds.**

It must be large enough that no ordinary vertex falls below it. An anchor picks up the rounds since the last committed anchor, so D must exceed any run of skipped rounds the network can meet. The longest gap between two committed anchors in the recorded runs is 9 rounds, partitions included. With a third of the designated producers dead, a run of 50 skipped rounds has a chance of about 10^-24. With half of them dead, about 10^-15. These figures count chances of being designated, which follow stake once the three-round spec's section 4.12 lands, in the batch right after this one; until then many small dead validators can weigh more.

It must be no larger than the shortest epoch. Fees and liveness are credited to the epoch of a vertex's round, and an epoch is settled at the end of the next one, on the ground that none of its vertices can still be applied. With D no larger than an epoch that is true; past it, late fees would land in a settled bucket and never be paid out. The network file refuses an epoch shorter than 50 rounds. That check arrives with the founding committee, which lands later on the same branch; until then a node started with a shorter epoch, as one scenario does, is outside the rule. The same bound means a batch never spans more than two epochs, and the node keeps the committees of both.

Within these bounds a smaller D costs less: a joiner downloads D decided rounds, close to a megabyte each before compression in a committee of a hundred, and a late chain makes a node store at most D rounds of it. Sui, whose consensus follows the same protocol, collects its DAG below 60 rounds with the same rule (`consensus_gc_depth`). It is not derived from wall-clock time, because rounds are not a clock: 50 rounds last about 25 seconds on an idle network and a few seconds under load.

## 6. What users see

A transaction in a vertex that falls below the floor is not applied through that vertex. It is not lost with it: a node forwards each transaction it receives to the other validators, which include it in their own vertices. Only a transaction submitted to a node cut off from all others has to be submitted again. Sending the same bytes again is safe, since a transaction is applied once at most, and the whitepaper says so. Its status is what it is today, unknown until a batch applies it.

## 7. Changes

- `internal/consensus/anchor.go`: the walks take the floor of the deciding round instead of the store's commit floor.
- `internal/consensus/validate.go`, `known_producer.go`, `pending_names.go`: parents below the floor are neither required nor named; a vertex below it is dropped, named or not.
- `internal/consensus/store.go`, `store_committed.go`: the commit floor and its stored key are removed.
- `internal/consensus/regime_sync.go`, `internal/sync/manager.go`: the exported window goes from the floor to the round cursor, or to the commit cursor when that one is higher, as it is on a node that has just restarted. The history length stops being a parameter of the sync manager.
- `cmd/node/sync.go`: a joiner checks the window before it builds its state, and no longer purges its pending buffer below it.
- `internal/consensus/deep_gap.go`: the sweep of whole rounds, beside the request at the quorum frontier. It is paced, since most of what it brings is already held, and stops as soon as the cursor moves.
- `internal/consensus/store.go`: a range response starts at a random vertex of each round and stops at a number of bytes as well as of vertices.
- The floor is published with the cursor and read without the commit lock, since a vertex can arrive during a commit. An older value is only stricter.

No format changes and no migration: no network runs.

## 8. Tests

- The recorded case: a chain nobody cites for more than D rounds, then cited. A node with full history and a node that joined from a snapshot apply the same vertices, compared one by one.
- The edges: a vertex exactly at N - D is applied, one round below is not. A chain that starts below genesis plus D is applied whole.
- A link that lies about its round, below the floor, to a vertex only some nodes hold: all of them store the child.
- The halting attack: a private chain over an invented parent, from below the floor up to the frontier, against a joiner and nodes with full history. All of them store it in the end, and the chain keeps deciding.
- A vertex nobody cites decided a round for the others: a node that comes back without it asks for the round and decides the same way, also when the network stops a few rounds above it, when invented parents fill its requests by name, and when a validator signed more vertices in a round than a response carries.
- Lagging nodes: the same attack while honest cursors are spread over several rounds, over many seeds.
- A snapshot with a gap at or above the floor, or that starts too high, is refused. A gap below the floor changes nothing. A source that has just restarted gives a whole snapshot, and no joiner applies a vertex twice.
- A restart: the floor is the one of the restored cursor.
- Settlement: a vertex as late as the rule allows is credited before its epoch is settled, with the shortest epoch the network file accepts.
- On a cluster: `TestScenarioEpochs` and `TestScenarioJoining`, with the check that compares the vertices applied by each node.

## 9. Evidence before code

Two models of the rule with four validators, one of them under the three-round rule, ran more than 4,000 random schedules with hostile chains, a snapshot joiner and absent nodes: no halt and no divergence. The halts of section 4 were built by hand, and each one goes away with the part of the rule that answers it. Cutting the snapshot at half of D gave 9 divergences in 40 runs. For every round of twelve epochs, a depth of 50 reaches no settled epoch when epochs last 50 rounds or more, and a depth of 51 does. The models are not the node's code: the tests of section 8 are what proves the implementation.

## 10. Out of scope

- How long history is kept, what is kept apart, and how a node absent for longer comes back. That work must keep at least D rounds below the cursor of the slowest node it means to serve.
- The number of vertices one validator can sign in a round and have stored. Nothing bounds it. The more there are, the longer a node takes to receive the one it lacks.
- Checking the vertices of a snapshot. An import stores them without verifying their signature or their form. It belongs to the work on what a joiner must verify.
