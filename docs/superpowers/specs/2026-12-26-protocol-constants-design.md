# Protocol constants design

**Goal:** Every value of the protocol has a written reason, and the values hold together: changing one that breaks another fails a test.

**Why now:** Most values were set one at a time, and the fees are marked as placeholders. The calculation checks twenty-eight relations between them, and fifteen are broken. At 100 validators and full pace, vertices with no transaction in them exceed a 1 Gbit/s link. Seven seats, 0.7% of the money, are enough to hold an object, where attacking consensus takes 15%.

**Guiding principle:** A few hypotheses, and everything else computed from them. The relations matter more than the values: a value can move, a relation has to survive the move.

---

## 1. Scope

In scope: the hypotheses, the values that follow, the relations between them, where each value lives, and how one changes on a running network.

Out of scope:

- **The code behind each value.** It stays with the work that owns it. Section 5 names what each owner receives.
- **Values already approved**, kept as they are: the issuance curve, names rented in days, the two round paces, the common depth of the DAG, forgetting old rounds, and two keys per validator.
- **The draw of holders.** Its repair has its own spec. The replication computed here assumes that nobody can choose what they hold.

## 2. Hypotheses

| Hypothesis | Value | Where it comes from |
|---|---|---|
| Machine | 12 cores, 64 GB, two 960 GB NVMe drives, 255 USD a month | Public price of a dedicated server |
| Link | 1 Gbit/s, half of it for consensus | What Sui asks of a validator |
| Validators | 100 at launch, everything still holds at 200 | Choice. Sui has about 125 |
| Latency | 75 ms one way to a quorum, 130 ms to the farthest | Public measurements between cloud regions. The first is an estimate drawn from them |
| Load | 100 transactions per second, sustained | Choice |
| Live objects | 100 million | Choice |
| Signature | 64 bytes, and the signatures of the holders merged into one of 96 bytes | Ed25519 and BLS, today. Section 6 redoes the calculation for larger ones |
| One token | 1 USD | Choice, for the calculations only |
| Money staked | 30% of the supply | Middle of the approved band |
| Dilution | 5% a year in the long run | Choice, inside the approved bounds |
| Hostile seats an object must survive | 20% | Choice |
| Attempts of a cheater | One billion objects created | Choice. At full capacity the network takes about 35 days to run them |

Execution speed, proof verification, transaction sizes and vertex sizes were measured on the code. Processor times come from one laptop, so they are orders of magnitude for a server.

## 3. Relations

Each becomes a test (section 8). "Today" is `main` and the open pull requests.

| Relation | Today | With the values of section 4 |
|---|---|---|
| Empty vertices at full pace fit in half the link | 1.5 Gbit/s | 5 Mbit/s |
| A third of the validators filling their vertices does not cost the leader its turn | 23 s, for a wait of 250 ms | 104 ms at 100 validators, 210 ms at 200 |
| A full vertex leaves for every peer before a send is cut | 2.7 s, cut at 2 s | 0.3 s |
| A vertex carries the largest transaction and its parents | Holds | Holds |
| The largest useful transaction, 40 objects of 4 KB, fits the limit | Holds | Holds |
| Execution takes at most half a core, on every validator | No limit | Half a core |
| Updating the state tree takes at most half a core, at worst | No limit | Half a core |
| The state changes slower than a newcomer downloads it, at worst | No limit | 12,500 objects per second, for 15,000 |
| The index of the objects fits in half the memory | 200 GB | Needs the index on disk |
| The wait for the leader covers reaching a quorum, then the farthest validator | 205 ms, for 250 | Same |
| The wait for the leader stays under the pace at rest | Holds | Holds |
| The common depth stays within the shortest epoch | Holds | Holds |
| History covers the cuts being served, plus the common depth | 5,550 rounds, for 10,000 | Same |
| A cut can be downloaded before it is dropped | 234 s, for 337 | Same |
| A validator copies its objects within an epoch, at rest | Holds to 1.4 million objects | Holds to 3.4 million |
| One validator in ten down freezes less than one object in a thousand | 1.3% | 0.05% |
| With 20% of hostile seats, one billion attempts yield no object | One object in 2,550 | None |
| The minimum stakes of all validators fit in the money staked | Holds to 300 validators | Same |
| A stake stays locked for twice the trust given to an old committee | 20 minutes, for 14 days | 21 days |
| The price of a stored copy does not depend on the number of validators | Falls tenfold from 100 to 1,000 | Constant |
| A coin costs no more than an object, which weighs more | Ten times more | Half |
| Verifying a proof is paid at the price of gas | 10, for a cost of 31 | 50, bytes included |
| A day of payments moves less than the whole supply | Ten times the supply | 0.02% of it |

**One relation stays broken.** At 100 million objects, a newcomer needs 29 hours to copy its share at the measured 286 objects per second. If every newcomer is to be ready within an epoch, the network holds about 3.4 million objects at rest, and half a million under load, when the same epoch lasts nine minutes. Fetching objects in groups removes the limit. A late newcomer does not break an object by itself: it counts as one absent holder.

## 4. Values

### Pace and size

| Value | From | To | Calculation |
|---|---|---|---|
| Vertex | 8 MB | 384 KB | A third of 200 validators filling theirs still arrives within the wait for the leader |
| Transaction | 1 MB | 256 KB | 40 objects of 4 KB with their proofs weigh 172 KB, and the rest is for arguments |
| Gas one validator executes per round | No limit | 5,000, of which 2,500 at most for objects | Half a core at 50 ms per round |
| Epoch | 1,000 rounds | 7,200 rounds | One hour at rest, nine minutes under load. Long enough for a newcomer to copy its share of a small network |

**The limit is counted per validator, not for the network.** Every node knows who holds each object, so every node keeps the same counters, one per validator. A payment runs everywhere and adds to all of them. An object call adds only to those of its holders. Adding validators therefore adds room for object calls, not for payments.

**A transaction declares at least 8 gas for each object it changes or creates, and that part counts for every validator.** Each of these objects changes a leaf of the state tree, which every node computes again in 40 µs, holder or not. Without this, a transaction at the minimum of gas could name 40 coins of its sender, and even fail: their versions advance all the same. For 360 USD an hour, an attacker would take 1.6 cores on every node, and change the state faster than a newcomer can download it. A payment changes two objects, 16 gas out of its 100, so its price does not move.

| At 100 gas per payment, and 164 per object call plus 16 for everyone | Rounds of 50 ms | Rounds of 75 ms |
|---|---|---|
| Payments per second, nothing else running | 1,000 | 667 |
| Payments per second, always possible | 500 | 333 |
| Object calls per second, 100 validators, 19 copies | 860 | 580 |
| Object calls per second, 200 validators, 19 copies | 1,320 | 880 |
| The same with 30 copies, 100 validators | 610 | 400 |
| The same with 30 copies, 200 validators | 960 | 640 |
| Calls per second that only read one same object | 280 | 190 |
| Changes per second to one same object | 1 to 2 | 1 to 2 |

**The last line has nothing to do with gas.** A transaction names the version of the object it changes, so the next one has to wait for the result of the one before: 0.6 to 0.7 s on a worldwide network, simulated by the signatures study. An object that many people change is limited by this, whatever its price. An application spreads such a load over several objects.

The two halves exist because a busy object would otherwise block every payment: its holders would be full, and a payment needs all the validators.

A single counter, weighted by the share of nodes that execute, would be simpler and lets a third more calls through. It fails as soon as an object is popular. When half the calls go to one object, its holders receive more than twice their limit at 100 validators, and almost four times at 200. An attacker does the same on purpose, by calling objects held by the same victim.

- **What does not fit waits for the next round**, in the same order. A later transaction on the same object waits behind it.
- **A transaction that declares more than one round allows** runs alone, and the following rounds pay back the excess.
- **The gas counted is the gas declared**, the only figure every node knows before running anything. A client that declares ten times too much takes ten times the room, and pays for it.

Payments stop at 1,000 per second because they run one after the other. Two payments on different coins could run side by side, which would multiply the figure by the number of cores used. That is a feature of its own.

### Objects

| Value | From | To | Calculation |
|---|---|---|---|
| Copies, minimum | 10, never checked | 30, in the network file. 19 once the content hash is in the state | See below, and section 6 for the 19 |

A cheater who holds a quorum of an object's holders writes what it contains. The cheater does not rely on luck: they create objects until one falls into their hands.

| Copies | Seats to add to 100 honest validators | Money to lock | Work per ordinary transaction and node |
|---|---|---|---|
| 10 | 7 | 0.7% of the supply | 1.36 ms |
| 20 | 20 | 2.0% | 1.47 ms |
| 30 | 33 | 3.3% | 1.59 ms |
| 50 | 52 | 5.2% | 1.81 ms |

The seat price is a minimum stake of 0.1% of the supply. Attacking consensus itself means adding 15%. Thirty copies do not close that gap, they reduce it from twenty times cheaper to under five, and it narrows further as validators join. They cost three times the storage and 16% more work on an ordinary transaction, because every node verifies the proof anyway. A pod that computes for long costs three times more to run.

Copies do not protect against silence. With 20% of the seats, a cheater who refuses to sign freezes 3% of the objects at thirty copies and 11% at ten. With a third, about half of them, whatever the number.

A small network cannot place thirty copies, so its file sets a lower minimum.

### Money and prices

One token becomes 1,000,000 units, and the initial supply 100 million tokens. Today the unit is the token, and a day of payments at the target load would move ten times the whole supply. The supply can still grow 180 times before reaching the largest amount the arithmetic allows.

| Value | From | To, in units | Calculation |
|---|---|---|---|
| Gas | 1 | 1 | 100 payments per second at 100 units pay the machines of 100 validators |
| Minimum per transaction | 100 | 100, or 8 per object changed or created if that is more | Same calculation, and the state tree |
| Object referenced | 10 | 50 | 31 for its proof, spread over 8 cores, and the rest for its 4.4 KB |
| 256 bytes of arguments | 0 | 1 | The link, at the same rate of use as the processor |
| Deposit per copy | 1,000 divided by the number of validators | 65 | What 4 KB of disk costs, covered by the 5% a locked deposit loses to dilution each year |
| Deposit per entry | 25 | 800 | The ledger and index lines kept by 200 validators, on the same basis |
| Deposit of a coin | 1,000, plus the entry | 1,000, plus the entry | About 300 bytes on 200 validators |
| Name | 100 per epoch | 13,700 per day, 5 tokens a year | A product choice, not a calculation |
| Minimum stake | 1,000,000 | 100,000 tokens, 0.1% of the supply | Same share as today. At most 0.15%, or 200 validators could not all meet it |
| Return of a stake | Two epochs | 21 days | At least twice the seven days of trust. Cosmos uses the same two figures. The delay covers every way out: departure, partial withdrawal, delegation taken back |

**Why storage stops dividing by the number of validators, and execution does not.** Execution is a flow: with more validators, each runs a smaller share, and the network really does more. Storage is a stock: ten copies stay ten copies, for years, whatever the size of the network.

**A coin and another singleton cannot share a price.** Every node keeps both, but a coin weighs 300 bytes and another singleton can weigh 4 KB. At the price of a coin, someone could fill every node. The deposit of a singleton has to follow its real size. The transactions work decides how.

### Kept as they are

The refund of 95%, no burn, the commission of 10%, the largest gas budget, 40 objects per transaction, 4 KB per object, the lifetime of a transaction, the interval and number of cuts, and the network limits per address. No relation contradicts them. The first three have no calculation behind them: they are product choices.

## 5. What the values depend on

Four pieces of work change the code, not a value. Without them, the values above do not hold.

| Work | Why | Owner |
|---|---|---|
| A producer sends its vertex to every validator, and nobody relays it | Each vertex arrives ten times today, though every validator is connected to all the others | Network |
| A vertex names its parents by one bit each, plus one hash for the set | 88 bytes per parent today, 97% of an empty vertex | Consensus, with the vertex format |
| A transaction travels in a few vertices, three in the calculation | Every validator includes it today | Transactions |
| The index lives on disk | 2 KB of memory per object on every node | Disk |

The second one changes a format, so it has to land before the format is frozen.

Dropping the relay relies on fetching what is missing. A direct link that fails between two validators costs a request to a third one. The simulations check that this is enough.

## 6. If signatures grow

Elliptic curves may have to be replaced. The candidates have much larger signatures, and theirs do not merge: a proof would carry one signature per holder of the quorum, 21 of them at thirty copies.

| Signature | Empty vertex | Link used by empty vertices at full pace | Payment | One object modified | Objects of 4 KB a transaction can name |
|---|---|---|---|---|---|
| Today | 0.3 KB | 5 Mbit/s | 0.4 KB | 4.7 KB | 40 |
| ML-DSA-44, 2,420 bytes | 2.7 KB | 43 Mbit/s | 4.1 KB | 59 KB | 4 |
| SLH-DSA-128s, 7,856 bytes | 8.1 KB | 129 Mbit/s | 8.2 KB | 177 KB | 1 |

Vertices and payments survive either one. Object transactions do not: ten copies instead of thirty would only bring them to 12 objects and 4.

**Another idea under study changes that.** The state would hold the hash of each object's content, announced by its holders in their vertices. A transaction would then carry the object without its proof, and all 40 objects fit again, whatever the signature. If the idea holds, this is what moves here:

| Line | With a proof | With the hash in the state |
|---|---|---|
| Object referenced | 50 | About 25: its bytes, and the announcements of its holders |
| Work per ordinary transaction and node, at thirty copies | 1.59 ms | About 0.3 ms |
| Deposit per entry | 800 | About 900, for 32 more bytes on every node |
| Objects that cannot be read when one validator in ten is down | 0.05% | None: one live holder is enough |
| Copies, minimum | 30 | 30, or 19 with the rule below |

A hostile quorum could still announce a false hash, and silence could still freeze a change. The same study proposes a rule for both: when a holder contradicts the others, or the quorum stays silent, every node executes the transaction. Forging then takes all the holders, not a quorum.

| Copies, with that rule | Resists, over a billion attempts | Seats to add to 100 honest validators | A gigabyte for a year |
|---|---|---|---|
| 13 | 20% of hostile seats | 32 | 21 USD |
| 19 | A third | 60 | 26 USD |

Both hold whatever the number of validators. **Nineteen is the value chosen** if the content hash enters the state: an object then resists the same share of validators as consensus. The same share, not the same money: a third of the seats next to 100 honest validators costs 5% of the supply, a third of consensus 15%. With those 15%, one object in 25,000 falls. For comparison, thirty copies without the rule resist 20% and cost 33 USD. Below sixteen copies, the price of a copy has to rise as well: at thirteen, an object would pay 845 and a coin 1,000, although the coin weighs less.

The rule needs a limit of its own, because at thirteen copies one hostile seat in a hundred can dispute one object in eight, and more with more copies. The calculation gives 1,250 gas per round, taken out of the 5,000: enough for the whole target load to be disputed without waiting. Whoever announced a false hash has to pay for the work it caused, or disputing costs almost nothing.

Nothing in section 4 waits for this idea: only these lines are redone.

## 7. Where a value lives, and how it changes

| Place | What goes there | Examples |
|---|---|---|
| Code | A rule that is the same on every network | Vertex and transaction sizes, quorum, gas per round, common depth |
| Network file | A value every node of a network shares, and that a test network may set differently | Epoch length, minimum copies, prices, supply, minimum stake, interval of cuts |
| Node | A setting that agreement does not depend on | Timeouts, queues, limits per address, history kept above the minimum |

A value defined twice is defined once and read by its name: the largest message and the depth of an ancestry are each written three times today.

**On a running network, nothing says how a value changes.** The network file is sealed in the identity of the network, and a value changed in the code of a few nodes makes them diverge. The proposal:

1. The state holds the version of the rules in force. Version 1 is the code and the network file at launch.
2. A new release knows the next version, and its validators announce it in their vertices.
3. At an epoch boundary, if 80% of the stake announces it, the next epoch runs under it, on every node at once.
4. A node that does not know the version stops and says so. It never continues under the old rules.

Two thirds of the stake must keep deciding after the switch, and the validators that did not update have stopped. At 80%, thirteen points remain for ordinary failures.

This part is a feature of its own, and gets its own plan. Until it exists, changing a value means a new network.

## 8. Tests

- **One test per relation**, reading each value by its name. A comment says what breaks for a user when the relation does. A relation whose values sit in two packages is tested where both are visible.
- **A relation is tested when its values are in the code**, in the pull request that sets them. None is written for a value that does not exist yet.
- **Prices:** the same object costs the same deposit at 10 and 1,000 validators; a megabyte of arguments is refused; an object below the minimum copies is refused, by name.
- **Gas per round:** a round that receives more than its share runs the rest in the following ones, in the same order on every node, after a restart included. A busy object does not delay payments, and no validator goes past its limit when every call goes to the same holders.
- **Objects changed:** a transaction that declares less than 8 gas per object it changes or creates is refused by name. One that fails still pays for the versions it advances, and still counts for every validator.

## 9. Whitepaper

One table lists the values with their reasons, and replaces the fee table marked as placeholders. The minimum of 10 copies (sections 2 and 4), the largest transaction (section 7) and the storage deposit (section 9) change with the code that applies them.

## 10. What stays with the supervisor

1. **Copies of an object:** 19 at least with the content hash in the state, 30 until then. Ten make storage about half as expensive, and forging an object five times cheaper.
2. **Entering as a validator:** 100,000 tokens. Less opens the door wider, and lowers the price of the attack by as much.
3. **The level of prices:** a payment costs a hundredth of a cent. Keeping a gigabyte for a year costs 33 USD with thirty copies, 17 USD with ten. The Internet Computer asks 14 USD for thirteen copies, Amazon S3 0.28 USD.
4. **A name:** 5 tokens a year, like ENS. A `.com` costs about 10 USD.
5. **Who decides a change:** validators, with 80% of the stake.

## 11. What the calculation does not know

- **Nothing here was run on a large network.** Clusters of 4, 10 and 20 nodes receive each vertex 3, 9 and 10 times, as the simulation of the relay says. At 100 validators, the copies are simulated and the bandwidth is computed. The object calls per second come from a simulation as well.
- **The cost of the state tree** was measured on fewer objects than the target, on one core. At 100 million objects, both its time and what a newcomer downloads again will be a little higher. Spreading it over several cores would raise the object calls.
- **The price of storage counts a quarter of the server for its disk.** That is an estimate, and it is high next to the price of a bare drive. It moves the deposits and the 33 USD in proportion.
- **The real price of a token** is unknown. If it is worth ten times more, every price is ten times too high until the rules change.
- **Silence, sanctions and the value held in one object** are not priced. A cheater who gets the stake back loses only the time it was locked.

The simulations and their order are kept apart from this document. They start once these rules are in `main`.
