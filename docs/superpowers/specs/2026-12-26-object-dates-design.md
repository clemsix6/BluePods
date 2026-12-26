# Object dates and network time

**Goal:** The network agrees on the time of each round it decides. Every object carries the date it was created and the date it last changed. The protocol writes both, and whatever vouches for the object's content vouches for its dates, so a pod can rely on them.

**Why now:** An object says how many times it changed, never when. A pod has no notion of time at all, so it cannot hold a deadline, a waiting period or an expiry. Nodes are about to forget old rounds (`2026-12-26-forgetting-history-design.md`): from then on, the object is the only place left that can say when it was created. And an epoch no longer has a stable length, so whatever must last for people waits for a clock: name leases, issuance, the return of a stake.

**Guiding principle:** The date is the network's. No pod, no sender and no single validator chooses it, and two honest nodes never give two.

---

## 1. Today

- Each vertex carries its producer's clock. It is signed, and nothing reads it. The economic layer design landed the field early so as not to break the format later, and left the rest to the first feature that needs it (its section 8). This is that feature.
- A pod receives the transaction, its sender and the objects it names. It gets no clock, on purpose: all the holders must compute the same result.

## 2. Scope

In scope: the time of a decided round, the two dates of an object, and what a pod and a client see of them.

Out of scope:

- **A log, or the past versions of an object.** An application that wants a lasting record creates an object for it. The deposit is its price, and the object is now dated.
- **What uses the time.** Name leases, issuance, the limit on validator changes, the return of a stake and sanctions will be counted in network time, each in its own work. Epochs and transaction lifetimes keep counting rounds.
- **Proving a date to a client that trusts no node.** For a replicated object a client can already check the signatures of its holders. For a singleton the provable state allows it, and the message that asks for it is separate work.
- **Precision.** A date is right to within a few seconds, and late after a stop of the whole network (section 4). A pod must not hang anything on a few seconds, nor use the time as a source of randomness.

It would be a failure, even if everything else worked, that:

- a validator, a pod or a sender could choose a date;
- two honest nodes disagreed on one;
- the time could jump, and end every deadline and every lease at once;
- a failed call moved one.

## 3. Approaches

**Where the time comes from**

| Source | What it trades off |
|---|---|
| **The median of the clocks signed in the anchor's parents** (chosen) | It lies between honest clocks as long as less than a third of the stake is faulty. It reads only what the commit rule already reads, and adds no message. Sui derives the time of its commits this way ([linearizer.rs](https://github.com/MystenLabs/sui/blob/main/consensus/core/src/linearizer.rs)) |
| The clock of the anchor's producer | One line of code, and one validator picks the time of its rounds |
| The round number | Free and exact, but a round lasts between 50 and 500 ms depending on the load, so a delay counted in rounds varies tenfold |
| The pod or the sender writes it | Needs nothing and proves nothing |

**Where the dates live**

| Place | What it trades off |
|---|---|
| **Two fields of the object** (chosen) | Covered by the hash its holders sign and the state root contains, and read by a pod together with the object |
| The entry every node keeps for each object | Every node would know the date. But a node that does not hold an object never learns whether a call on it failed, so the date would have to move on failure too |
| An index beside the objects | One more structure to sign, send and check |

## 4. The time of a round

```
time(N) = time(N-1)                              round N is skipped, or its anchor has no parent
time(N) = median(N), kept between time(N-1)
          and time(N-1) + time_step              otherwise
```

Before the first decided round, the time is the birth date of the network (below). The step applies from the first round on. Without it there, two badly set clocks out of four at launch would put the date years ahead, for good.

`time_step` is **two seconds**, four times the pace of a network at rest. It bounds what false clocks can do (below).

`median(N)` is taken over the parents of the anchor of round N, which all sit at round N-1:

- **One clock per producer:** that of the first of its vertices in the anchor's list of parents. The producer is read from the vertex itself, never from the link.
- **Weighed by stake:** each clock weighs the capped stake its producer has in the committee of round N-1, resolved as the commit rule resolves it. A producer outside that committee weighs nothing.
- **The median** is the lowest clock such that the producers at or below it hold at least half of the weight counted.

Vertices sign nanoseconds. The time of a round is in milliseconds since the Unix epoch, rounded down.

What follows:

- **Every node computes the same time.** All of it is fixed by the anchor's hash and by a committee that every node deciding round N resolves identically (three-round commit design, section 4.6).
- **It lies between honest clocks.** An anchor commits only if its parents carry two thirds of the weight of their round. With less than a third faulty, honest producers hold more than half of what is counted, so the median can be neither below nor above all of their clocks. The step can only hold the time back.
- **It never goes back, and it can repeat.** Two rounds may have the same time.
- **A batch has one time.** Every transaction an anchor applies sees the time of that anchor's round, whatever the round of the vertex that carries it. The epoch change that follows a round uses the time of that round.
- **It runs late** by the time it takes to decide a round, about a second and a half at rest and less under load.

**No vertex is refused for its clock.** Two nodes receive a vertex at two moments and have two clocks, so one would refuse what the other stores and cites, which is how a chain halts (three-round commit design, section 3.6). A wrong clock weighs its producer's stake in the median and nothing more.

**Where it is kept:** with the commit cursor, in the same write, together with the clock that the anchor of that round signed (zero when the round is skipped). Both are the same on every node, so both go in the record of the provable state (its section 4), and a joining node receives them proven. If this lands before the provable state, today's snapshot carries the time beside the round it describes. It needs nothing more, since it also carries the vertices.

**Why that one clock.** A node that joins through a cut never receives the vertices already applied, only their producers and their hashes. An anchor is the only vertex applied at its own round, and the next anchor almost always cites it. Without its clock, the newcomer would count one producer less in its first median, and could end with other dates, hence another state root, than everyone else.

### What false clocks can do

The time will guard leases, stakes and deadlines, so here is what it is worth. A clock that is wrong counts like one that lies, and on a small network two badly set machines out of four are likelier than an attack.

| Stake with false clocks | At rest | At full load |
|---|---|---|
| A third or less | Nothing | Nothing |
| A little more than a third | 1.4 hours pass in one | 14 hours pass in one |
| Half | 4 hours pass in one, or the time stands still | 40 hours pass in one, or the time stands still |

Simulated with 99 equal validators, the false ones choosing whom their anchors cite. Without the step, a little more than a third is enough to set any date, in one round.

- **What a duration is worth.** Under full load without a break, a delay of 30 days holds for at least two days against a little more than a third of the stake, and eighteen hours against half. Whoever picks a duration picks it knowing that.
- **A lead is kept** until real time catches up with it, since the time never goes back. Meanwhile no lease ends and no delay runs out.
- **Who relies on the step:** the end of name leases, the daily limit on validator changes, and later the return of a stake and the length of sanctions. Issuance does not, since it never counts more than the rounds allow. Changing the step changes what all the others protect from.
- Solana bounds its own median by the number of slots elapsed, for the same reason ([stake_weighted_timestamp.rs](https://github.com/anza-xyz/agave/blob/master/runtime/src/stake_weighted_timestamp.rs)).

### After a stop of the whole network

Nothing in the DAG tells a long stop from lying clocks: in both cases most clocks are suddenly far ahead. So the step applies too, and the time runs late until it has caught up. At rest that takes a third of the length of the stop: 20 minutes for an hour, 8 hours for a day. Dates are late meanwhile, never ahead.

This has a good side. A lease that ended during the stop does not end at the first round, so its owner has time to renew it. That time is short, though: while it catches up, the time runs four times faster than real time at rest, and up to forty times under full load, so what was left of a delay melts as fast. Nothing ever ends before its date on a real clock.

If rounds took longer than two seconds for long, the time would run late for as long, and every duration would stretch.

### A node alerts, and never refuses to sign

While it follows the network, a node compares the time of each round with its own clock. When the gap passes one minute, it emits an event with the gap, and with the share of the counted stake whose clocks are within a minute of its own. That share tells its operator whether to set their own clock or to call the others. A node that is catching up decides old rounds, so it compares nothing.

It goes on signing whatever the gap:

- **Refusing would come too late.** The time is already decided, and never goes back.
- **It would tie the chain to the clocks of its machines.** A clock failure on more than a third of the stake would stop the network, where the step turns it into a slow drift.

Not voting for an anchor whose median runs ahead of one's own clock would raise the stake needed from a third to two thirds, without changing any format. It is left aside for the second reason.

### Two fields in the network file

```json
"born_at": 1798318800000,
"time_step": 2000
```

Both are in milliseconds. The command that assembles the file writes the step at its default, and the date from its own clock unless it is given the date of the launch. Loading refuses a file where either is missing or zero.

- **The birth date** is that of everything that exists before the first decided round. It should be the planned launch: a network that starts two days after it begins two days late, and catches up like after a stop. The forgetting design also uses it to date the founding committee.
- **The step** is in the file because every node must share it, and because a test network lifts it to move its clocks by days.

## 5. The dates of an object

`Object` gains two fields, `created_at` and `updated_at`, in milliseconds. The protocol alone writes them, like the deposit.

| What happens | `created_at` | `updated_at` |
|---|---|---|
| The object is created, by a pod or at genesis | time of the round, or birth date | same as `created_at` |
| A call succeeds and returns the object | unchanged | time of the round, even if the content is identical |
| A call fails, or succeeds without returning the object | unchanged | unchanged, although the version advances |
| Its owner or its parent changes | unchanged | time of the round |
| The protocol debits or credits a coin: fee, refund, reward, stake | unchanged | time of the round |
| A stake position grows, by a delegation or a reward | unchanged | time of the round |
| Another object is attached under it, or leaves it | unchanged | unchanged |
| A node receives the body from its holders | as attested | as attested |

**A failed call leaves the date alone, although it advances the version.** The version moves on every node, including those that never run the call and cannot know it failed. The date lives in the body, which only the nodes that run the call hold. If it moved, a pod that imposes a wait since the last change would see each early attempt start the wait again.

**What a pod returns in these fields is ignored,** on creation as on update.

**A stake position keeps its creation date.** The protocol builds it again from nothing at each change today, so the date has to be carried over. A position that empties is deleted, and the next one is a new object.

**What vouches for the dates.** `attest.ComputeObjectHash` covers both fields, and the existing test that walks the schema fails until it does. From there:

- **Replicated object:** the quorum of its holders signs the dates with the content. A transaction carrying a copy with another date is refused.
- **Singleton:** the state root contains the same hash (provable state design, section 4). Until that lands, a joining node takes a singleton's dates on trust, like its content.

## 6. What a pod sees

- `PodExecuteInput` gains `time`, the time of the round being applied. The commit loop hands it to the executor with the transaction. It is input like the rest: the host interface does not grow, and a pod still cannot read the clock of the machine.
- In the SDK, `Context::now()` returns it, and `ObjectMeta` gains `created_at` and `updated_at`:

```rust
let Some(meta) = ctx.object_meta(0) else {
    return ExecuteResult::err(ERR_MISSING_OBJECT);
};
if ctx.now() < meta.updated_at + ONE_DAY_MS {
    return ExecuteResult::err(ERR_TOO_EARLY);
}
```

The dates are those before the call. The one exception is the coin that pays for the transaction: it was debited first, so it already has the date of the round.

The behaviour of the system pod does not change. It is rebuilt on the new SDK, so its identity changes.

## 7. What others see

- The client library returns the two dates of an object, and the command line prints them.
- The node status gives the time of the last decided round. After a stop of the network it is behind the real time, which is how a screen can say that the network is catching up instead of looking broken.
- The event `consensus.anchor.committed` gains the attribute `round_time`. The name `time` is taken: it is the date of the log line itself, and the test harness reads it as such.
- The event `node.clock.drifted` is emitted when the gap of section 4 passes one minute, and again when it closes.

## 8. Decisions

Decided by the supervisor:

- Every object carries its creation date and its last-update date, written in the object and proven, for pods to use.
- There is no log system. Objects are enough.
- What lasts for people is counted in network time: name leases, issuance, the return of a stake, sanctions. Epochs stay in rounds.

Calls of this design:

- The time advances by two seconds per decided round at most.
- A node alerts when the network's time and its own clock part, and never refuses to sign.

- Pods also receive the time of the round. A date is of little use to them without a present to compare it with.
- A failed call does not move the date.
- A coin that was charged or credited has changed, so its date moves.
- The network file carries the birth date and the step.

Left to the builder: the names of storage keys, and how the time travels inside the commit loop.

## 9. What it touches, and what it waits for

| Area | Change |
|---|---|
| `types/object.fbs`, `types/podio.fbs` | Three fields, the Go and Rust code generated from them, and `internal/validation/shapes.go` once it exists |
| `internal/consensus` | The time computed at each decided round and saved with the cursor; every write the protocol makes on a coin, a position or an owner |
| `internal/state` | Creation and update; the executor receives the time |
| `internal/attest` | The object hash |
| `internal/genesis`, `cmd/cli`, network file | The birth date and the step |
| `cmd/node`, `internal/network` | The status, the alert, and a message reserved to `--test-hooks` that shifts the clock a node signs with |
| `internal/sync` | The time beside the round, if today's snapshot still exists |
| `pods/` | The SDK, and the system pod rebuilt |
| `pkg/client`, `cmd/cli`, `internal/events`, `test/` | Display, event attribute, scenario |

| Work | Why this waits for it |
|---|---|
| Three-round commit (#16) | It defines what an anchor and its parents are, and the committee that weighs them |
| Object kind (#19) and size limit (#31) | Same schema, same generated files, same functions in the state and the SDK |
| Network file (#33) | It holds the birth date and the step |
| Provable state (#58) | Not required. Whichever lands second adds the two values of section 4 to the record |

**Order.** The time comes first, alone: the network file, the median and its step, the status, the events. Issuance and name leases wait for it as much as the dates do. Then the dates, then what a pod sees.

## 10. Tests

- **Median:** unequal stakes; an exact half; a producer with two vertices in the round; a link that lies about its producer; a producer outside the committee; a clock at zero and one at the maximum. With just under a third of the weight lying, in either direction, the result stays between honest clocks.
- **Never back:** a median lower than the previous time, a skipped round, and an anchor at round 0 leave the time where it was.
- **Step:** a median far ahead moves the time by the step and no more; the same at the first round, with false clocks at launch; after a stop of a day, the time catches up without a jump and ends on the real one. With more than a third of false clocks, then half, it goes no faster than the table of section 4 says.
- **Alert:** the gap that passes one minute, ahead and behind, then closes; the share of the stake that agrees; nothing from a node that is catching up; a node with a wrong clock goes on signing.
- **Same everywhere:** nodes that receive the same vertices in random orders give every round the same time. So do a restarted node and a node that joined, whose first round after the cut is tested apart, with an anchor that cites the anchor of the cut.
- **Each row of the table in section 5,** for a singleton and for a replicated object, read back from storage and not from the return value. A second holder ends with the same hash.
- **Epoch boundary:** a reward moves the date of a coin and of a position to the time of the round that closed the epoch, and the position keeps its creation date.
- **A pod that lies:** dates returned on creation and on update are ignored.
- **A changed copy:** a transaction carrying an object with another date is refused, and the genuine one still passes.
- **In a pod:** a test pod reads the time and the dates, and applies a waiting period: refused before, accepted after, and a refused attempt does not extend it.
- **Scenario:** create, wait, update and transfer an object on a cluster. Every node gives the same dates, before and after one of them restarts.

## 11. Observable changes

- **Breaking, formats:** the object and its hash, the input of a pod, the identity of the system pod, the network file (two mandatory fields). No public network runs, and existing data directories are recreated.
- **Additive:** the event and the event attribute, the status, the client library and the command line.

**Documents of record.** They change in the same work as the code, once it is certain, and not before.

| Where | What |
|---|---|
| Whitepaper, section 2 "Objects" | The two fields |
| Whitepaper, section 5 "The DAG structure" and "Commit rule and finality" | What a producer's timestamp is for, and the time of a round |
| Whitepaper, section 7 "Post-execution" | The sentence saying that the DAG holds the trace of the creation of an object, already false for a node that joined |
| Whitepaper, section 8 "Host interface", "Input and output", "SDK and developer experience" | A pod still cannot read the machine's clock, and receives the time of the round |
| Whitepaper, section 10 "Monetary policy" | "Money never reads a clock" stays true until issuance reads this one. The work on issuance then changes the sentence: a clock can lower issuance, never raise it above what the rounds allow |
| Whitepaper, section 12 | What false clocks can do, and what the step leaves them |
| `test/TESTING.md` | The event and the event attribute, the test-only message |
| `pods/` guide and SDK documentation | `now()`, the two dates, and their precision |
