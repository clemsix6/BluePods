# Protocol constants design

**Goal:** Every value of the protocol has a written reason, and the values hold together: changing one that breaks another fails a test.

**Why now:** Most values were set one at a time, and the fees are marked as placeholders. The calculation checks thirty-six relations between them, and seventeen are broken. At 100 validators and full pace, vertices with no transaction in them exceed a 1 Gbit/s link. Seven seats, 0.7% of the money, are enough to hold an object, where attacking consensus takes 15%.

**Guiding principle:** A few hypotheses, and everything else computed from them. The relations matter more than the values: a value can move, a relation has to survive the move.

---

## 1. Scope

In scope: the hypotheses, the values that follow, the relations between them, where each value lives, and how one changes on a running network.

Out of scope:

- **The code behind each value.** It stays with the work that owns it. Section 5 names what each owner receives.
- **Values already approved**, kept as they are: the issuance curve, names rented in days, the two round paces, the common depth of the DAG, forgetting old rounds, and two keys per validator.
- **The draw of holders.** Its repair has its own spec. The number of copies computed here assumes that nobody can choose what they hold.
- **How a change to an object is settled.** The content hash design says who states it, who replaces a silent holder, and what an attacker gains by disconnecting the others.

## 2. Hypotheses

| Hypothesis | Value | Where it comes from |
|---|---|---|
| Machine | 12 cores, 64 GB, two 960 GB NVMe drives, 255 USD a month | Public price of a dedicated server |
| Link | 1 Gbit/s, half of it for consensus | What Sui asks of a validator |
| Validators | 100 at launch, everything still holds at 200 | Choice. Sui has about 125 |
| Latency | 75 ms one way to a quorum, 130 ms to the farthest | Public measurements between cloud regions. The first is an estimate drawn from them |
| Load | 100 transactions per second, sustained | Choice |
| Live objects | 100 million | Choice |
| Objects | The hash of every object's content is in the state | Approved, with its own spec. A transaction carries the content, and no proof |
| Signature | 64 bytes | Ed25519, today. Section 6 redoes the calculation for larger ones |
| One token | 1 USD | Choice, for the calculations only |
| Money staked | 30% of the supply | Middle of the approved band |
| Dilution | 5% a year in the long run | Choice, inside the approved bounds |
| Hostile seats an object must survive | A third | Choice: the share where consensus gives way when every stake is equal |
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
| Full rounds fit in half the link | No limit on what a round weighs | 423 Mbit/s at 100 validators, 468 at 200, for 500, with the signatures of section 6 |
| Updating the state tree takes under 20 ms of a round, on four cores, at worst | No limit | 19 ms |
| The state changes slower than a newcomer downloads it, at worst | No limit | 12,500 objects per second, for 15,000 |
| The index of the objects fits in half the memory | 200 GB | Needs the index on disk |
| The wait for the leader covers reaching a quorum, then the farthest validator | 205 ms, for 250 | Same |
| The wait for the leader stays under the pace at rest | Holds | Holds |
| The common depth stays within the shortest epoch | Holds | Holds |
| History covers the cuts being served, plus the common depth | 5,550 rounds, for 10,000 | Same |
| A cut can be downloaded before it is dropped | 235 s, for 337 | 294 s, for 337 |
| A transaction fits in half a round | No limit on a round | 2,500 gas, for 2,500 |
| The largest useful transaction pays the part of everyone and can still run an ordinary call | Holds | 1,903 gas, for 2,500 |
| A transaction can be signed a day ahead, even under load | 5 hours | 38 hours |
| A newcomer receives its share slower than it copies | All of it in one epoch: holds to 1.4 million objects | 10 objects per second, for 286 |
| What a departure leaves is copied again within an epoch, at rest | 6 minutes, for 8 | 11 minutes, for an hour |
| One validator in ten down freezes less than one object in a thousand | 1.3% | None |
| With a third of hostile seats, one billion attempts yield no object | One object in 73 | None |
| The minimum stakes of all validators fit in the money staked | Holds to 300 validators | Same |
| The minimum stake is at least a third of an average stake | Holds from 100 validators | Same |
| A stake stays locked for twice the trust given to an old committee | 20 minutes, for 14 days | 21 days |
| Drawing objects again takes under a hundredth of the link | Never drawn again | 43 KB per second, for 625 |
| The price of a stored copy does not depend on the number of validators | Falls tenfold from 100 to 1,000 | Constant |
| A coin costs no more than an object, which weighs more | Ten times more | Two thirds |
| Issuance over a year is the same on an idle and on a busy network | Ten times more on a busy one, once turned on | Same |
| Money still grows when the network is full 20 days a year, at twice its capacity | Nothing is destroyed when it is full | 4.5 million tokens destroyed, for 5 issued |
| A day of payments moves less than the whole supply | Ten times the supply | 0.02% of it |
| Blocking payments for a day costs more than a third of consensus | No limit to fill | 21.8 million tokens, for 15 |

**All of them hold on paper with these values**, provided the work of section 5 is done. The last one to be repaired was the share of a newcomer: at 100 million objects it would need 18 hours to copy it. The draw of holders now gives a validator only what is drawn after it arrives, so its share comes over 21 days.

## 4. Values

### Pace and size

| Value | From | To | Calculation |
|---|---|---|---|
| Vertex | 8 MB | 384 KB | A third of 200 validators filling theirs still arrives within the wait for the leader |
| Transaction | 1 MB | 256 KB | 40 objects of 4 KB weigh 168 KB, and the rest is for arguments |
| Gas one validator executes per round | No limit | 5,000, of which 2,500 at most for objects | Half a core at 50 ms per round |
| Gas one transaction declares, at most | 10,000 | 2,500 | Half a round. Above it, a call could wait forever: it needs all its holders free in the same round. Shuffling a deck and finding the best of ten poker hands takes 568 |
| Epoch | 1,000 rounds | 7,200 rounds | One hour at rest, nine minutes under load. A transaction is valid for 256 epochs at most: at 1,000 rounds, one signed in the evening would be void in the morning. Much longer, and the transactions every node remembers would weigh too much in a cut |

**The limit is counted per validator, not for the network.** Every node knows who holds each object, so every node keeps the same counters, one per validator. A payment runs everywhere and adds to all of them. An object call adds only to those of its holders. Adding validators therefore adds room for object calls, not for payments.

**A transaction pays for the work it gives to every node, and that part counts for every validator:** 8 gas for each leaf of the state tree it changes, and 1 gas for each 160 bytes it weighs, objects and signatures included. It declares at least that, and at least 100. What remains of the gas declared is what its code may run.

| What it changes | Leaves |
|---|---|
| A coin, or any object every node keeps, created or changed | 1 |
| An object kept by its holders, created or changed | 2 |
| Its own result | 1, or 2 when holders run the call |

- **Why two.** The state first records that the holders have the call in hand, then what they answered. A created object is written once, then again when its holders are drawn.
- **The 8 gas are the state tree.** Every node computes each leaf again, holder or not: 30 µs on four cores, measured with 40 million objects. The worst round changes 625 leaves, so 19 ms out of 50. At 6 gas it would take 25. Without this price, a transaction at the minimum of gas could name 40 coins of its sender, and even fail: their versions advance all the same.
- **The 160 bytes are the link.** Full rounds then bring 423 Mbit/s to every node at 100 validators, and 468 at 200, out of the 500 kept for consensus. The statements of the holders add about 4. At 192 bytes it would be 548: with post-quantum signatures, the vertices alone take 87 of them. Three assumptions stand behind this figure: 500 Mbit/s for each validator, full rounds at the fastest pace with each transaction in three vertices, and **each vertex received once, which is not true yet** and waits for direct sending. Without a price on bytes, a transaction of 256 KB could declare 100 gas, and someone could leave 1.7 GB waiting on every node for about 7 USD. With it, 40 MB.

A payment changes two coins, writes its result and weighs 440 bytes: 27 gas for everyone and 59 to run, out of its 100. Its price does not move.

| At 100 gas per payment, and 164 per object call beside the part of everyone | Rounds of 50 ms | Rounds of 75 ms |
|---|---|---|
| Payments per second, nothing else running | 1,000 | 667 |
| Payments per second, always possible | 500 | 333 |
| Object calls per second, 100 validators, objects of 300 bytes | 560 | 370 |
| The same, 1 KB | 520 | 350 |
| The same, 4 KB | 420 | 280 |
| Object calls per second, 200 validators, 1 KB | 650 | 430 |
| When every node runs every call, as after a third of the validators stop, 1 KB | 230 | 155 |
| Calls per second that only read one same object, 1 KB | 260 | 175 |
| Changes per second to one same object | 1 to 2 | 1 to 2 |

**The last line has nothing to do with gas.** A transaction names the version of the object it changes, so the next one has to wait for the result of the one before: 0.6 to 0.7 s on a worldwide network, simulated by the signatures study. An object that many people change is limited by this, whatever its price. An application spreads such a load over several objects.

The two halves exist because a busy object would otherwise block every payment: its holders would be full, and a payment needs all the validators.

A single counter, weighted by the share of nodes that execute, would be simpler and lets a third more calls through. It fails as soon as an object is popular. When half the calls go to one object, its holders receive three times their limit at 100 validators, and almost six times at 200. An attacker does the same on purpose, by calling objects held by the same victim.

- **What does not fit waits for the next round**, in the same order. A later transaction on the same object waits behind it.
- **The gas counted is the gas declared**, the only figure every node knows before running anything. A client that declares ten times too much takes ten times the room, and pays for it.

Payments stop at 1,000 per second because they run one after the other. Two payments on different coins could run side by side, which would multiply the figure by the number of cores used. That is a feature of its own.

### Objects

| Value | From | To | Calculation |
|---|---|---|---|
| Copies, minimum | 10, never checked | 19, in the network file | Below |

With the content hash in the state, as many validators as copies must all state the same hash for a change to take effect. Whoever holds them all writes what the object contains. The cheater does not rely on luck: they create objects until one falls into their hands. One billion attempts give:

| Copies | Seats to add to 100 honest validators | Money to lock | A gigabyte for a year |
|---|---|---|---|
| 10 | 20 | 2.0% of the supply | 23 USD |
| 13 | 32 | 3.2% | 25 USD |
| **19** | 60 | 6.0% | 30 USD |
| 30 | 116 | 11.6% | 38 USD |

**Eighteen copies are the fewest that survive a third of hostile seats** at 200 validators. Nineteen do it with a margin of ten. Thirty copies were needed before the hash, when a quorum of holders was enough to rewrite an object.

Four limits come with this figure:

- **A third of the seats is not a third of consensus.** The seat price is a minimum stake of 0.1% of the supply, so a third of the seats next to 100 honest validators costs 5%, and a third of consensus 15%. With those 15%, one object in 25,000 falls.
- **The table counts nobody disconnected.** An attacker who also cuts honest validators off does better. The content hash design has these figures, and the rule that contains them.
- **The minimum stake decides how many seats money buys.** At a third of the average honest stake, a tenth of the supply buys half of the seats: 100,000 tokens is that third with 100 validators. With 200 validators it is two thirds, and the same money buys a third of the seats. A network launched with 50 validators needs a minimum of 200,000 tokens, or the same money buys two thirds of the seats and nineteen copies no longer hold.
- **About 300 validators can exist** with this minimum. To let 1,000 in, it has to go down, and the minimum of copies then goes up to 27.

Silence no longer freezes an object: a silent holder is replaced. An object is lost only when all its copies are, and nobody else kept its content.

A small network cannot place nineteen copies, so its file sets a lower minimum. Below seven, the price of a copy has to rise as well: at six, an object would pay less than a coin, although it weighs more.

### Money and prices

One token becomes 1,000,000 units, and the initial supply 100 million tokens. Today the unit is the token, and a day of payments at the target load would move ten times the whole supply. The supply can still grow 180 times before reaching the largest amount the arithmetic allows.

| Value | From | To, in units | Calculation |
|---|---|---|---|
| Gas | 1 | 1 | 100 payments per second at 100 units pay the machines of 100 validators |
| Minimum per transaction | 100 | 100, or the part of everyone if that is more | Same calculation |
| Part of everyone, in gas | 0 | 8 per leaf changed, 1 per 160 bytes | The state tree and the link, above |
| Object referenced | 10 | Nothing beside its bytes | A 4 KB object costs 27 by its weight, a small one less |
| Deposit per copy | 1,000 divided by the number of validators | 65 | What 4 KB of disk costs, covered by the 5% a locked deposit loses to dilution each year |
| Deposit per entry | 25 | 1,200 | What every node keeps for an object without its content, on the same basis. The rule is below |
| Deposit of a coin | 1,000, plus the entry | 400, plus the entry | Its 110 bytes of content on 200 validators |
| Name | 100 per epoch | 13,700 per day, 5 tokens a year | A product choice, not a calculation |
| Minimum stake | 1,000,000 | 100,000 tokens, 0.1% of the supply | Same share as today. At most 0.15%, or 200 validators could not all meet it. At least a third of an average stake, or seats become too cheap |
| Return of a stake | Two epochs | 21 days | At least twice the seven days of trust. Cosmos uses the same two figures. The delay covers every way out: departure, partial withdrawal, delegation taken back |

**Issuance is off in the code, and counted by epoch.** No node turns it on, so a network started today would pay its validators with fees alone. Turned on as it is, it would depend on the pace: 5% a year at rest would become 33% under load, and 50% at full speed, because epochs follow each other faster. It has to be a yearly rate, counted in network time, and written in the network file.

| Value | Figure | Calculation |
|---|---|---|
| Rate at launch | 5% a year | The dilution that section 2 counts, which pays for the disk behind each deposit |
| Bounds | 1% and 20% a year | Already approved |
| Share of the money staked that it aims at | 25 to 35% | Already approved |
| Change of the rate | One point per 21 days at most | A stake takes 21 days to leave. A rate that moves faster than people can answer swings, below |

A network whose file sets no issuance is refused, unless the file says it is a test network.

The loop was simulated over 30 years, from 95% of the money staked and from 2%, with people who want more or less income and answer within a week, two months or a year:

| Speed of the rate | Share staked at the end | Time to settle |
|---|---|---|
| **One point per 21 days** | 26 to 35%, without swinging | 0 to 1.6 years |
| One point a year | 27 to 35%, without swinging | 0 to 3.9 years |
| One point an hour, close to the tests of the code | Swings between 22 and 43% when people answer within two months | Never, in most of these cases |

If half of the money is content with 3% a year, 45% stays staked at any speed, and the rate rests at its floor of 1%. That is the safe side: more security, and little dilution.

**What is destroyed, and what is not.** Money is destroyed in two cases only, where nobody may profit:

- **What a transaction pays above the normal price**, because the network is full. Paid to validators, it would reward the one that fills the network itself: with 95% of honest load, a validator who earns a fifth of the rewards would gain 11,000 tokens a day by holding the price at ten times the normal one.
- **What a validator set aside for its silence or a wrong statement does not earn.** Shared among the others, it would pay them to cut each other off.

Everything else goes to the rewards: the fees at the normal price, the 5% kept when an object is deleted, and a refund whose owner is gone. No validator can cause those of others, and cheating with its own costs it more than its share.

**The money keeps growing as long as the network is not full for too long.** With 5% of issuance, the limit is 22 days a year of demand at twice the capacity, where payments cost 27 times the normal price on average, and 3 days at four times, where they cost 172 times. Beyond that, the network needs more capacity, not another rule for its money. A reserve that would pay the rewards before anything is issued was studied: over ten years it leaves exactly as much money in people's hands as destroying does.

**The deposits follow a measure, not a figure.** A byte kept by 200 validators costs 3.19 units: the price of the disk, covered by the 5% a year of dilution. A deposit is the number of bytes measured times that price, rounded up to the next hundred.

| What every node keeps | Bytes | Where the figure comes from |
|---|---|---|
| Line of the ledger | 149 | Measured |
| Leaf of the state tree | 71 | Measured |
| Lines of the index, on disk | 148 | Measured on a prototype, for an object alone under its parent. The index lives in memory today |
| **Entry** | **368** | 1,173 units, so 1,200 |

The deposit covers the worst case. Someone who keeps twenty objects under the same key costs 43 bytes of index for each. Two conditions come with the 148 bytes, measured on a million objects after compaction. The tree that goes from a child to its parent disappears, since the state tree already proves the parent: with it, the entry would cost 1,500. And the margin is thin, eight bytes, so the final index is weighed again, before compaction too.

**Why storage stops dividing by the number of validators, and execution does not.** Execution is a flow: with more validators, each runs a smaller share, and the network really does more. Storage is a stock: ten copies stay ten copies, for years, whatever the size of the network.

**A coin and another singleton cannot share a price.** Every node keeps both, but a coin has 110 bytes of content and another singleton can have 4 KB. At the price of a coin, someone could fill every node. The deposit of a singleton has to follow its real size. The transactions work decides how.

### The price of a place in line

The transaction line design says how the price of gas moves: a transaction pays according to the work already ahead of it, and the sender signs the highest price they accept. One figure comes from here:

| Value | Figure | Calculation |
|---|---|---|
| Rise, per round of work ahead | 20% | The last of the 50 rounds a line holds then costs 7,600 times the normal price. Blocking payments for a day has to cost more than a third of consensus, 15 million tokens: at 19% it costs 14.5 million, at 20% 21.8 |
| Highest price a wallet signs by default | 100 times the normal price, one cent per payment | Choice |

The normal price is one unit, so the price is counted in thousandths of it. The rise goes in the network file, with the other prices. Simulated on the half of a round kept for payments:

| What an attacker wants, for an hour | What it costs | What an honest payment costs |
|---|---|---|
| Keep out those who refuse 0.1 cent | 1,300 to 1,900 USD | 0.1 cent |
| Keep out those who refuse 1 cent | 13,800 to 20,600 USD | 1 cent |
| Block all payments | 0.9 to 1.4 million USD | It does not pass |

The lower figure holds when rounds last 75 ms, the higher one at 50. With honest demand of two or four times what a round holds, all the room is used, and the average price stays at or under the one that would fill the round exactly.

**Object calls are the weak point.** Two calls that share a holder do not run in the same round, so about two calls of 1,300 gas per round are enough to occupy that half: 40 USD an hour at the normal price, and 400 to keep out those who refuse eleven times that. This is computed, not simulated. It is the first figure to simulate.

Ethereum moves by 12.5% per block of 12 seconds, [without a ceiling](https://eips.ethereum.org/EIPS/eip-1559): multiplying the price by 100 takes 8 minutes. On Solana the [price of a signature](https://github.com/anza-xyz/solana-sdk/blob/master/fee-structure/src/lib.rs) is fixed, and senders outbid each other. On Sui the validators set a [reference price](https://docs.sui.io/concepts/tokenomics/gas-pricing) at each epoch, and on a [busy object](https://docs.sui.io/guides/developer/objects/local-fee-markets) the highest bidder passes first.

### Kept as they are

The refund of 95%, no burn at the normal price, the commission of 10%, 40 objects per transaction, 4 KB per object, the lifetime of a transaction, the interval and number of cuts, and the network limits per address. No relation contradicts them. The first three have no calculation behind them: they are product choices.

## 5. What the values depend on

Five pieces of work change the code, not a value. Without them, the values above do not hold.

| Work | Why | Owner |
|---|---|---|
| A producer sends its vertex to every validator, and nobody relays it | Each vertex arrives ten times today, though every validator is connected to all the others | Network |
| A vertex names its parents by one bit each, plus one hash for the set | 88 bytes per parent today, 97% of an empty vertex | Consensus, with the vertex format |
| A transaction travels in a few vertices, three in the calculation | Every validator includes it today | Transactions |
| The index lives on disk | 2 KB of memory per object on every node | Disk |
| The hash of an object's content enters the state | A quorum of holders can rewrite an object today, and a third can freeze it | Signatures |

The second one changes a format, so it has to land before the format is frozen.

Dropping the relay relies on fetching what is missing. A direct link that fails between two validators costs a request to a third one. The simulations check that this is enough.

## 6. If signatures grow

Elliptic curves may have to be replaced. The candidates have much larger signatures. The content hash in the state is what makes them affordable: a transaction no longer carries one signature per holder.

| Signature | Empty vertex | Link used by empty vertices at full pace | Payment | One object modified | Objects of 4 KB a transaction can name |
|---|---|---|---|---|---|
| Today | 0.3 KB | 5 Mbit/s | 0.4 KB | 4.7 KB | 40 |
| ML-DSA-44, 2,420 bytes | 2.7 KB | 43 Mbit/s | 4.1 KB | 8.2 KB | 40 |
| ML-DSA-65, 3,309 bytes | 3.6 KB | 57 Mbit/s | 5.6 KB | 9.8 KB | 40 |
| SLH-DSA-128s, 7,856 bytes | 8.1 KB | 129 Mbit/s | 8.2 KB | 12.4 KB | 40 |

Vertices, payments and object transactions all survive any of them. The signature algorithms design plans ML-DSA-65 for people and ML-DSA-44 for nodes, which the price of a byte already counts. What it changes, at 100 validators and rounds of 50 ms:

| | Today | ML-DSA-65 for people | SLH-DSA-128s for people |
|---|---|---|---|
| Price of a payment | 100 | 125 | 141 |
| Payments per second, at most | 1,000 | 800 | 700 |
| Object calls per second, 1 KB | 520 | 390 | 320 |

The 125 are 60 for everyone and 65 to run, where 59 were measured.

## 7. Where a value lives, and how it changes

| Place | What goes there | Examples |
|---|---|---|
| Code | A rule that is the same on every network | Vertex and transaction sizes, quorum, common depth |
| Network file | A value every node of a network shares, and that a test network may set differently | Epoch length, minimum copies, prices, gas per round, length of the line, supply, issuance, minimum stake, interval of cuts |
| Node | A setting that agreement does not depend on | Timeouts, queues, limits per address, history kept above the minimum |

A value defined twice is defined once and read by its name: the largest message and the depth of an ancestry are each written three times today.

**On a running network, nothing says how a value changes.** The network file is sealed in the identity of the network, and a value changed in the code of a few nodes makes them diverge. The proposal:

1. The state holds the version of the rules in force. Version 1 is the code and the network file at launch.
2. A new release knows the next version, and its validators announce it in their vertices.
3. At an epoch boundary, if 80% of the stake announces it, the next epoch runs under it, on every node at once.
4. A node that does not know the version stops and says so. It never continues under the old rules.

Two thirds of the stake must keep deciding after the switch, and the validators that did not update have stopped. At 80%, thirteen points remain for ordinary failures.

This part is a feature of its own, and gets its own plan. Until it exists, changing a value means a new network.

**Two figures to watch on a running network**, because other values rest on them: the share of the votes of the largest validator, under 10%, or it can refuse a change alone; and the number of validators, 100 at least with this minimum stake.

## 8. Tests

- **One test per relation**, reading each value by its name. A comment says what breaks for a user when the relation does. A relation whose values sit in two packages is tested where both are visible.
- **A relation is tested when its values are in the code**, in the pull request that sets them. None is written for a value that does not exist yet.
- **Prices:** the same object costs the same deposit at 10 and 1,000 validators; a transaction pays for its bytes, whether they are arguments, objects or signatures; an object below the minimum copies is refused, by name.
- **Gas per round:** a round that receives more than its share runs the rest in the following ones, in the same order on every node, after a restart included. A busy object does not delay payments, and no validator goes past its limit when every call goes to the same holders.
- **Money:** the supply grows by issuance alone, and falls by the price of a full network and what validators set aside do not earn, and by nothing else. A deletion leaves it unchanged. A year at launch issues more than 20 full days at twice the capacity destroy.
- **Price of a place in line:** the last one costs between 5,500 and 20,000 times the normal price. Under it, blocking payments for a day costs less than a third of consensus. Above it, a payment costs more than 2 USD. The test breaks when someone lengthens the line or changes the rise.
- **Part of everyone:** a transaction that declares less than its own is refused by name. One that fails still pays it, and it still counts for every validator. A round full of the heaviest transactions stays within the link.

## 9. Whitepaper

One table lists the values with their reasons, and replaces the fee table marked as placeholders. The minimum of 10 copies (sections 2 and 4), the largest transaction (section 7), the storage deposit and its 5% (sections 7 and 9), and what the total supply counts (section 10) change with the code that applies them. The plan names the passages of each batch.

## 10. What stays with the supervisor

1. **Copies of an object:** 19 at least. Ten make storage a quarter cheaper, and forging an object three times cheaper.
2. **Entering as a validator:** 100,000 tokens. Less opens the door wider, and lowers the price of the attack by as much.
3. **The level of prices:** a payment costs a hundredth of a cent. Keeping a gigabyte for a year costs 30 USD with nineteen copies, 23 USD with ten. The Internet Computer asks 14 USD for thirteen copies, Amazon S3 0.28 USD.
4. **A name:** 5 tokens a year, like ENS. A `.com` costs about 10 USD.
5. **Who decides a change:** validators, with 80% of the stake.

## 11. What the calculation does not know

- **Nothing here was run on a large network.** Clusters of 4, 10 and 20 nodes receive each vertex 3, 9 and 10 times, as the simulation of the relay says. At 100 validators, the copies are simulated and the bandwidth is computed. The object calls per second come from a simulation as well.
- **The cost of the state tree** was measured on 40 million objects, not on the 100 million aimed at, with every file in memory. Read from the disk, a leaf costs 172 µs instead of 30, and the worst round 107 ms: the 7 GB of the tree have to stay in the memory of the machine. If the measure at 100 million leaves room, the 8 gas can go down to 6, and object calls go up by a tenth.
- **A cut of the state** is counted with a quarter of coins, which weigh twice as much as the entry of an object. Past 43 coins for 100 objects, a newcomer changes cut once on the way.
- **The price of storage counts a quarter of the server for its disk.** That is an estimate, and it is high next to the price of a bare drive. It moves the deposits and the 30 USD in proportion.
- **The real price of a token** is unknown. If it is worth ten times more, every price is ten times too high until the rules change.
- **How people react to a price** is guessed: the simulation spreads them evenly between those who accept the normal price and those who accept a thousand times that.
- **Silence, sanctions and the value held in one object** are not priced. A cheater who gets the stake back loses only the time it was locked.

The simulations and their order are kept apart from this document. They start once these rules are in `main`.
