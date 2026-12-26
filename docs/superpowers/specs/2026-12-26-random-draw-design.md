# The draw of holders and leaders

**Goal:** The network draws who keeps an object and who leads a round, once everything that could influence the draw is fixed. Nobody can foresee a draw, choose it, or have it done again.

**Why now:** Today both follow from values that are known in advance, and some of them are picked by the people concerned. The whitepaper says otherwise (section 12). The content hash design rests on this: it holds only if nobody can choose which validators an object falls on. No public network runs, so nothing is at stake yet and the formats can still change.

**Guiding principle:** Fix everything, wait fifty rounds, then draw. What comes after a draw has no part in it.

---

## 1. What changes

| | Today | With this design |
|---|---|---|
| Holders of an object | The first validators by hash of the object ID and of their key | The first by hash of a value drawn for that object, among those who were there at the draw |
| When they are known | Before the object exists | Fifty rounds after its creation, 3 to 25 seconds |
| How long they last | As long as they stay validators | 21 days at most, then the object is drawn again |
| A new validator | Copies its share of all objects on arrival | Receives it over 21 days |
| Leaders of an epoch | Anyone can compute them for any round to come | Known fifty rounds before the epoch starts |
| Committee of an epoch | Fixed when the epoch starts | Fixed a hundred rounds before |

People and applications see no difference. A new object can be used at once, as today.

## 2. Scope

In scope: where randomness comes from, who keeps an object, who leads a round, and when the committee of an epoch is fixed.

Out of scope:

- **How a call is settled, and who replaces a silent validator.** That is the content hash design. This one gives the order it uses.
- **Who may enter and leave.** That is the design of validators' entry and exit. This one says from when it counts.
- **Secret leaders.** The leaders of an epoch stay public before it starts.
- **Proving that a holder still has an object.** The whitepaper keeps storage challenges among its open problems.
- **Randomness for pods.** Section 9 says how it can come later without a new format.

It would be a failure, even if everything else worked, that:

- someone could know who will keep an object before it exists;
- a validator could leave and come back to try its luck again;
- the chain could stop for want of a random value;
- two honest nodes gave different holders to the same object.

## 3. Approaches

**Where randomness comes from**

| Source | What it trades off |
|---|---|
| **Each leader shows the next link of a chain of hashes, fixed when it registered** (chosen) | One hash to check and no elliptic curve. A leader can stay silent, which gives it a choice between two values (section 7) |
| A signature of an imposed message by each leader | The silent leader has the same choice. The signatures that allow only one value rest on a curve, which the content hash design removes from the protocol |
| The hash of the leader's vertex | Its author tries as many vertices as it wants before sending one |
| One link per validator and per epoch, instead of one per round | Every hostile validator that has not shown its link yet gets a choice. With 10 of 100, that makes a thousand draws to choose from at each epoch, with 20 a million |
| A value that two thirds of the validators compute together | Silence no longer gives a choice. It takes a ceremony at every change of committee, and a curve |
| A function that is slow to compute | Same benefit. It is safe only if nobody owns much faster hardware |
| A public source outside the network | The network would depend on others, and stop with them |

Ethereum has a draft that replaces its signatures by the same chains, for the same reason ([EIP-8321](https://eips.ethereum.org/EIPS/eip-8321)).

**Who keeps an object**

| Rule | What it trades off |
|---|---|
| **The validators that were there at its draw. Each object is drawn again every 21 days** (chosen) | A newcomer takes 21 days to receive its full share |
| Every validator, each with a value drawn when it arrives | A newcomer has its share at once, and copies a fifth of all objects at once. Leaving and coming back tries again: with a third of the places, a chosen object falls in about four years. Preventing it means drawing each object again before a stake is returned, and it fails if a stake on its way back can be sold |
| Drawing an object again when it is modified, if its draw is old | Nothing to copy. On a quiet network, up to 27 % of the calls would be run by every node |
| Several places for a large stake | The largest validator would take part in nearly every call. The network would stay near 300 calls per second whatever its size |

## 4. The beacon

The **beacon** is a value of 32 bytes in the shared state, that changes at almost every round.

```
link 0 = a secret of the validator       link i = H(validator, link i-1)
chain  = the last link, registered       the links are then shown from the end to the start

beacon(N) = H(beacon(N-1), link)         round N is decided for its leader's vertex,
                                         and H(leader, link) is the last link this leader showed
beacon(N) = beacon(N-1)                  otherwise
```

`H` is BLAKE3 with a label of its own for each use. A validator is named by its identity: its key today, and what stays when its key changes once the design on signatures says so. The beacon starts from the identity of the network.

- **A leader has one valid link for each round.** The state holds the last link each validator showed, `chain` at first. Its next one is the only value that gives it back, and its author has been bound to it since it registered.
- **A link that is missing or wrong never makes a vertex invalid.** The right one depends on the rounds decided before, which a node may not know yet when it receives the vertex. The vertex counts, and the beacon does not move.
- **A link shown in a skipped round does not count**, and stays the next one to show.
- **A leader that leads again before its previous round is decided** shows the link that follows, as if the first one had counted. If it did not, neither does the second.

**Why nobody can foresee it.** To know the beacon fifty rounds ahead, one has to know every link in between. A single honest leader is enough to prevent it. With a third of the stake hostile, fifty rounds without one have a chance of 10^-24. The common depth already rests on the same assumption.

**The secret** is 32 random bytes. The command that prints a validator's entry creates them and keeps them beside the node key. They do not come from the key, which may one day live in a device that never gives it out, or be replaced. The command makes a chain of 2^28 links: more than four years at full pace for a validator with a tenth of the stake, computed once in about a minute. The length is the business of the node, since the protocol only sees `chain`.

**Losing the secret, or reaching the end of the chain, breaks nothing.** The validator adds nothing to the beacon until its owner registers a new entry. A new chain counts from the next committee (section 6). Otherwise a validator could pick it after the others have shown their links.

## 5. Who keeps an object

### The first draw

An object created in round m is drawn in round m + 50:

```
draw       = the first 8 bytes of H(beacon, object ID)
draw_epoch = the epoch of the round
```

Until then every node keeps it and runs the calls that modify it. Every node already runs its creation, and the content hash design already covers calls run by all. Nobody waits.

An object held by every validator is never drawn.

### The order

Each object ranks all the members of the committee, one place each whatever their stake:

1. **First, the validators that were there at the draw**: they took their place at `draw_epoch` or before.
2. **Then, those that arrived since.**

Inside each group, they are ranked by `H(draw, validator)`. The first ones in the order keep the object, as many as it has copies.

- **Only the first group speaks for an object.** The content hash design takes its voices and their replacements there. If the group is too small to give them all, every node runs the call.
- **The second group only stores.** It keeps an object when too few of the first are left, which takes a small network or many departures in three weeks. It can do no harm, since any copy is checked with the hash in the state.
- **Stake has no part in the order.** The owner of a validator would otherwise see where an object falls, then add money there.
- **A validator keeps its seniority as long as it is a member.** A new address, more stake, a new key, a cancelled departure or a sanction do not change it. If a sanction did, cutting honest validators off for long enough would push them out of the first group. Only leaving for good ends it, and coming back starts again from the last place.

### Drawn again every 21 days

The network goes through all object IDs in order, at the pace of its own time: the whole range in 21 days. In each decided round, the objects it goes past get a new `draw` and a new `draw_epoch`, with the same formula.

- **Why.** Newcomers receive their share. An object that fell by luck on hostile validators leaves them. And departures do not wear down the group that was there at the draw.
- **Why 21 days.** It is a balance: no attack opens above or below it, only the odds move. With less, newcomers fill up sooner and an unlucky object is freed sooner. With more, there is less to copy, and fewer draws for luck to strike.
- **100 objects per round at most.** At 100 million objects, it takes 3 per round under load and 28 at rest. Without a limit, someone could create a million objects with neighbouring IDs, and every node would stop at the round that reaches them. Past the limit the sweep runs late and catches up, which harms nothing.
- **An object still waiting for its first draw is left alone.**

### Changing hands

A new holder asks any node that has the content for it, and checks it with the hash in the state. If a call on the object is in progress, it waits for its outcome, since the hash is not known until then. A node that a draw no longer names keeps its copy until the end of the next epoch, then erases it in the background. A validator that leaves serves its objects for the same time. Today nothing ever erases them.

Nobody waits for the copy to arrive:

- **To modify the object**, a transaction carries its content. A holder without a copy can run the call like the others.
- **To read it**, a node that does not have it passes the request to another holder, old or new.
- **A call in progress** keeps the voices already called. A replacement is taken in the order of the moment, skipping those already called.

### When in the round

At the very start of each decided round, skipped ones included, before any transaction: the link, then the first draws, then the sweep. All the calls of a round therefore see the same holders.

## 6. Committees and leaders

| Round | What happens |
|---|---|
| 100 before the epoch, at its end | The committee of the epoch is closed: its members, their capped stake, who may lead, their chains, and the epoch when each one took its place |
| 50 before the epoch, at its start | The seed of its leaders is drawn: `H(beacon, epoch)` |
| First round of the epoch | Both are used |

What is applied after the closing counts for the following epoch. A validator therefore registers, leaves or changes its stake at least 100 rounds before the epoch where it counts: 5 to 50 seconds.

**The leader of a round** is designated as in the three-round commit design (section 4.12): a point in the capped stake of the committee, in key order. The hash that gives the point now takes in the seed. When the seed is drawn, keys and stakes are closed.

**An epoch lasts at least 100 rounds**, against 50 in the network file as designed. The committee of an epoch would otherwise close before the previous one starts.

**The end of an epoch gets safer.** Today the last rounds of an epoch weigh the votes of the next one with the old committee, since the new one is not known yet. The three-round commit design reports it and leaves the cure for later (its section 10). Closing 100 rounds ahead is that cure.

**A long bad moment never stops the chain.** If more than fifty rounds in a row are still undecided, a node may need leaders whose seed is not drawn. It then takes both the committee and the leaders of the current epoch for those rounds, as the three-round commit design does today (its section 4.6). The choice depends only on the rounds already decided, so all the nodes that decide the same round make the same one.

**The founders** have their `chain` in the network file. The objects of the file are drawn at round 50 like any other. The leaders of the first epoch come from the identity of the network. Whoever assembles the file could try many files to pick them, but that person already picks the founders.

## 7. What it resists, and what stays possible

**The attacks were replayed** on a model of the rule, small enough for successes to be counted: 12 honest validators, 6 hostile ones, 2 copies, 80,000 tries each. Luck alone gives 9.80 %.

| Attack | Success |
|---|---|
| Make keys that come first for an object already drawn | None |
| The same keys, at the next draw of that object | 9.76 % |
| Pick the ID of a new object so that it falls on one's own validators | 9.83 % |

Someone who picks their keys no longer picks the rounds they lead. Leading fifty rounds in a row, which the common depth assumes impossible, takes 10^17 epochs with a third of the stake, even for someone who picks the best of a thousand draws.

Four things stay possible.

### Luck, paid in stake

A place costs the minimum stake, 0.1 % of the supply. Next to 100 honest validators who lock 30 % of it, with 19 copies, this is the chance that an object falls to an attacker, who can then write what it contains:

| Supply locked | Share of the places | Share of the stake | By luck | If they also cut off any honest validator they like |
|---|---|---|---|---|
| 5 % | 33 % | 14 % | 1 in 18 billion | 1 in 7.7 billion |
| 7.5 % | 43 % | 20 % | 1 in 43 million | 1 in 6 million |
| 10 % | 50 % | 25 % | 1 in 1.3 million | 1 in 65,000 |
| 15 %, where consensus gives way | 60 % | 33 % | 1 in 27,000 | 1 in 170 |

The last column relies on the rule that three validators replace each silent one (content hash design).

- **They do not choose which objects.** Out of 100 million, someone who locks 10 % of the supply holds 74 at any time, or 1,500 if they cut others off. Each one leaves them within 21 days, and others come.
- **Waiting for a chosen object is hopeless**: at 10 %, one chance in two takes 50,000 years, or 2,600.
- **They can create objects until one falls to them.** At 10 %, that takes 1.3 million creations on average, or 65,000. They then have 21 days at most to draw people to it.
- **They can also refuse to give an object** when they hold every copy of it, with the odds of the column "By luck". Whoever kept its content can still use it.

### A leader that stays silent

A validator knows its own links. When it leads the last rounds before a draw, it can show them or not, and keep the result it prefers. This is the number of draws it chooses from:

| Its share of the stake | On average | Once in a thousand draws | At the best round of an epoch |
|---|---|---|---|
| 10 % | 2 | 16 | 16 |
| 20 % | 4 | 64 | 64 |
| 33 % | 33 | 1,024 | 512 |

Its chances in the previous table are multiplied by that number, for what is drawn in that round. Someone who locks 10 % of the supply has 25 % of the stake. If they create their objects fifty rounds before the best round of an epoch, 10,500 creations are enough instead of 1.3 million, or 500 instead of 65,000. Silence costs them nothing, since a vertex without its link still counts. What limits them is how rare such moments are, and that it shows: an event names each leader whose link is missing (section 13).

Someone who can also cut honest leaders off gets more: once the beacon suits them, silencing every leader left before the draw keeps it there. Each of the last leaders silenced that way gives them one more look.

On the leaders themselves, this choice brings little. With a third of the stake, the best seed out of a thousand gives 35 % of the rounds.

### Leaders known in advance

The leaders of an epoch are public from fifty rounds before it starts. Whoever can cut a machine off the network knows when to do it. This is already true today, for every round to come.

### A small network

The draw is only as good as the number of honest validators. For someone who locks 5 % of the supply, an object falls once in 18 billion next to 100 honest validators, once in 4 million next to 50, and once in 2,000 next to 20, or once in 13 if they also cut others off. A young network rests on its founders more than on the draw.

## 8. What it costs

For 100 validators and 100 million objects. Processor times are measured on one core of a busy Apple M3 Max.

| | |
|---|---|
| The beacon, per round | 0.3 µs |
| The whole order of one object | 16 µs, or 39 µs with 200 validators |
| Knowing whether one holds an object | 5 µs |
| Objects drawn again | 55 per second |
| Content to copy, per node | 5 KB per second for objects of 500 bytes, 10 for 1 KB, 43 for 4 KB |
| State | 12 bytes per object, 68 per validator |
| A newcomer | 10 objects per second for 21 days |
| A departure | 19 million objects to share among the 99 others: 190 MB each for objects of 1 KB, about 11 minutes. Finding them takes each node 8 minutes of one core, in the background |

**Nobody pays for drawing again.** The work grows with the number of objects, whether they are used or not. At 100 million, it takes less than a hundredth of the link and of the leaves that a round may rewrite. This is a choice: it is part of what keeping an object costs a validator, like its disk. Above 360 million objects, a network at rest reaches the limit of 100 per round, and a full sweep takes longer than 21 days.

## 9. What others see

- **A new validator** enters at the next epoch if it registered at least 100 rounds before. It votes and earns from its first round, and receives its objects over 21 days.
- **A client** asks any node for an object and checks it with the state. To show who keeps it, it needs the leaf of the object and the committee, both proven by the state root. The function that ranks them is the one the node uses.
- **The price of a call** uses the share of the network that runs it. The holders now depend on the state, so this share becomes the one a draw gives on average, rounded up: 1 − Π (1 − copies / validators), over the objects the call modifies. A wallet can show it without knowing who holds what, and the average price does not change.
- **An operator** keeps one more secret beside the node key.

**Randomness for pods, later.** A pod could be given the draw of an object it created. Nobody could know or choose it when the object was created, and it comes a few seconds later. A card game would mix it with the secrets its players fixed beforehand, so that nobody chooses the cards. The pod must note it before the sweep changes it. What a silent leader can do applies here too: a player who is also a large validator sometimes picks between several deals. Nothing in the formats has to change.

## 10. Decisions

Decided by the supervisor: every object has the hash of its content in the state, with 19 copies. This design rests on it.

Decided for the project beforehand: one place per validator whatever its stake, and randomness that rests on hashes, never on a curve.

Calls of this design:

- Fifty rounds between what is fixed and the draw, and a hundred between a committee and its epoch.
- A validator has a part only in the draws that come after its arrival.
- Each object is drawn again every 21 days, 100 per round at most.
- A missing link costs its leader nothing but its part in the beacon.

The 21 days and the limit of 100 are balances, to be adjusted by simulation.

Left to the builder: the labels, the names of storage keys, how a node finds a link again without computing its chain from the start, and the pace of erasing.

## 11. What it touches, and what it waits for

| Format | Change |
|---|---|
| Vertex body | `link`, 32 bytes, only when its producer leads the round |
| Entry of a validator, founders in the network file | `chain`, 32 bytes |
| Member of a closed committee | `chain`, and `since` (4 bytes), the epoch when it took its place |
| Tracking entry and leaf of a replicated object | `draw` (8 bytes) and `draw_epoch` (4 bytes), zero before the first draw |
| Record of the state | The beacon, the last link of each member, the seeds of the current and next epochs, the objects not drawn yet by round of creation, the place the sweep has reached |
| Network file | `draw_period`, 21 days in milliseconds. A test network sets a few seconds |

The tracking entry, the leaf and the member change in the same batch as in the content hash design, so that each format changes once.

| Area | Change |
|---|---|
| `internal/consensus` | The beacon, the closing and the seed; `anchorProducerFor`; the draws and the sweep; the share used by fees |
| `internal/attest`, `internal/aggregation` | One function gives the order, for the node and the client library. `ComputeHolders` goes |
| `internal/state` | Every node stores a new object until it is drawn |
| `cmd/node` | Fetching on a draw and at a departure, erasing, passing on a request |
| `internal/genesis`, `cmd/cli` | The chain of each founder, the secret beside the key, the period, the shortest epoch |
| `pkg/client`, `internal/events`, `test/` | The order, the events, the scenarios |

| Work | Why this waits for it |
|---|---|
| Three-round commit (#16) | Leaders drawn by stake, decided rounds, and the rule for the end of an epoch |
| Network file (#33) | Founders and settings |
| Network time (#79) | The pace of the sweep |
| Provable state (#58) | The record and the leaves |
| Content hash (#95) | One copy is enough to fetch an object, and any node can run a call. Without it, neither the first fifty rounds nor the changes of hands are safe |
| Entry and exit of validators | The entry that carries `chain` |

**Order.** First the beacon, the closing of committees and the seed: they need neither the content hash nor the time. Then the first draw and the order, with the formats of the content hash design. Then the sweep, the changes of hands and the erasing.

## 12. Tests

- **Beacon:** a right link, a wrong one, a missing one, one shown in a skipped round then again, two rounds led in a row with the first one skipped. A chain copied from another validator. A chain at its end. A new chain before and after the committee that takes it in.
- **Same everywhere:** nodes that receive the same vertices in random orders have the same beacon, seeds, draws and holders at every round. So do a restarted node, and one that joined during the first fifty rounds of an object or in the middle of a sweep.
- **First draw:** at m + 50 and not before, when that round is skipped, when it falls in the next epoch, when the object was deleted meanwhile, and for the objects of the network file. A call in the round of the draw uses the same holders on every node.
- **Order:** a validator that arrives, that leaves and comes back, that changes its address, its stake or its key, that comes back from a sanction; one more copy than there are validators; so many departures that newcomers store an object without speaking for it.
- **The attacks of section 7** on the real functions, against what luck gives.
- **Sweep:** every object once per period, across the end of the range; a million neighbouring IDs; the time that stands still, then catches up after a stop.
- **Changing hands:** an object stays readable and can be modified while none of its new holders has it. The old copy is erased after the end of the next epoch and not before. A departure in the middle.
- **Leaders:** drawn by stake with the seed; the last rounds of an epoch with a committee that changes entirely; more than fifty undecided rounds across a boundary, then the chain goes on and all nodes agree.
- **Shortest epoch:** 100 rounds work, 99 are refused.
- **Price:** the average share against the real one over random draws, for one to forty objects.
- **Newcomer:** at the largest number of objects planned, its share arrives slower than it copies.
- **Scenario:** on a cluster with a short period, a validator joins and ends up with its share. Another leaves, and no object is lost.

## 13. Observable changes

- **Breaking, formats:** section 11.
- **Breaking, behaviour:** a registration, a departure or a change of stake applied in the last 100 rounds of an epoch counts one epoch later. `epoch.validators.frozen` comes 100 rounds before the epoch it names. An epoch shorter than 100 rounds is refused.
- **Events, additive:** `state.object.drawn` (object, round, epoch) at each draw, `consensus.link.missing` (round, producer, reason) when a round is decided for a leader whose link does not count, `epoch.leaders.drawn` (epoch, seed). `consensus.anchor.committed` gains `beacon`.

**Documents of record.** They change in the same work as the code.

| Where | What |
|---|---|
| Whitepaper, section 2 "Objects" | Who stores a standard object |
| Whitepaper, section 4 "Rendezvous hashing" | The draw, the order in two groups, the sweep. Computing holders takes the leaf of the object |
| Whitepaper, section 5 | The designation of the anchor's producer, the beacon, and when the validator tree is rebuilt |
| Whitepaper, section 7 | Holder changes, and where a created object is stored |
| Whitepaper, section 9 | The share of the network used by the price |
| Whitepaper, section 10 | When a committee is fixed, the entry of a validator |
| Whitepaper, section 12 | "Object attestation security": why nobody chooses what they hold, and what stays possible, with its price |
| `test/TESTING.md` | The events, the setting of a test network |
