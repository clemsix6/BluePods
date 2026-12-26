# From the client to its turn

**Goal:** At any moment, someone keeps a transaction and knows until when. Before it is ordered, a few validators carry it instead of all of them. After it is ordered, it waits in one line that every node shares when the validators that must run it have no room left in the round.

**Why now:**

- **Every validator includes every transaction it hears of.** With 100 validators a transaction travels in 100 vertices. At 100 transactions per second of 2.8 KB, each node receives 28 MB per second of copies for 0.28 MB of content.
- **Nothing limits what a round asks a node to run.** A burst of valid, paid transactions makes every node run late, and the slowest fall behind the network.
- **A busy network costs no more than an idle one.** At the proposed prices, filling every round costs about 360 USD per hour and holds up everyone's payments.

They are one question, who keeps a transaction, until when and at what price, so they have one design.

## 1. The life of a transaction

| Stage | Who keeps it | How it ends | What it costs |
|---|---|---|---|
| **Carried** | The node that received it, and nine validators drawn for it | It is ordered, or its last epoch passes | Nothing |
| **In line** | Every node, in the shared state | Its turn comes | Its fee, taken when it enters |
| **Run** | – | Succeeded or failed | Nothing more |

Below the limit, the second stage does not exist: a transaction is ordered and run in the same round, as today.

## 2. Scope

In scope: who puts a transaction in a vertex and what happens when they stay silent, how much a round may ask a node to run, where the rest waits, when it pays, how the price follows the line, and what a client sees.

Out of scope:

- **Running two payments side by side**, which would raise the limit and not change the rule.
- **The figures.** The limits of a round, the gas per object, and how fast the price moves come from the protocol constants design, and simulations may change them.

## 3. Who carries a transaction

### Approaches

Simulated on 100 validators in eight cloud regions, on the three-round commit with its waits. Time runs from the arrival at a node to the commit seen by that node. "33 silent" validators produce vertices and leave the transaction out on purpose.

| | Everyone (today) | The node that received it, alone | That node and two at random | **Three by a shared draw, then the next three** |
|---|---|---|---|---|
| Vertices carrying it | 100 | 1 | 3 | **3** |
| Median time | 350 ms | 408 ms | 401 ms | **424 ms** |
| 99 % | 535 ms | 718 ms | 593 ms | **626 ms** |
| 99 %, 33 validators silent | 550 ms | 719 ms | 612 ms | **1,228 ms** |
| The client sends it to all nodes at once | 100 | 100 | 100 | **3** |

The last line decides. A client that sends one transaction to every node pays one fee. If each node includes what it receives, that fee buys 100 copies, and the limit this design wants is gone. With a draw that every node computes alike, the same nine validators carry it whatever door it came through.

The price is 75 ms at the median, because the transaction first travels to those who carry it.

**The draw without a next three** loses 3.4 % of transactions when a third of the validators is silent. **The node that received it asking the next three itself** does as well as the rule below, but then whoever asks is obeyed: one hostile validator asks all the others and gets 100 copies again.

### The rule

1. **The draw.** The hash of the coin that pays and of the epoch ranks the validators, weighted by the capped stake that votes use. Many small validators therefore weigh no more than their stake. All the transactions of one coin have the same carriers, who can put them in order and see what the coin has already promised. A transaction without a coin, the registration of a validator, is drawn by its sender.
2. **The node that received it checks it**, then sends it once to the first nine.
3. **Each one waits its turn, counted in rounds from the last moment the transaction became possible to order**, which is when it receives it if nothing stands in the way:

| Place in the draw | Turn |
|---|---|
| 1 to 3 | At once |
| 4 to 6 | After 8 rounds |
| 7 to 9 | After 16 rounds |
| Any other node that got it from a client | After 24 rounds |
| Any other node that got it from a validator | Never: it drops it |

4. **At its turn, a validator puts it in its next vertex**, unless it is already ordered, there is no room for it in the line, or the price is above what its sender accepts (section 4). When it becomes possible again, the turns start again. Otherwise every node would have reached its turn meanwhile, and all would include it at once.
5. **In the order of the versions.** A transaction that names a version its coin, or another object held by all, will have after another transaction waits for that one to be in the same vertex or an earlier one. If the other one is neither in line nor with the carrier after 24 rounds, it is dropped: it could otherwise fill the memory of every node at no cost. Two payments sent in a row by the same coin therefore never overtake each other. Without this rule and a draw by coin, the second one came first half of the time in a simulation, failed and paid.
6. **It keeps it until it is ordered, or cannot be any more**: its last epoch passed, its coin cannot pay, or an object it names has another version or content by now. If its own vertex was applied without ordering it, or can no longer be applied, it puts it in another one.
7. **At a new epoch, whoever keeps it announces its hash to the new nine**, who ask for it if they do not have it. A validator accepts a transaction if it is among the nine of its epoch, of the one before or of the next one, since two nodes do not change epoch at the same instant.

Nobody asks anybody. Each node reads its own place, so a hostile validator that sends a transaction to all the others obtains nothing.

**Eight rounds** is when 99 % of transactions are ordered if nothing is wrong (626 ms at 78 ms per round). With six, some transactions get up to five copies when a third of the validators is down. With ten, the slowest 1 % wait 14 % longer when a third is silent.

**This is never a rule of validity.** A vertex that carries a transaction out of turn is as good as any other. Two nodes that disagree on the draw, at an epoch boundary for instance, cost a few copies and nothing else.

### What a node checks before it keeps one

Form, signatures, the content it carries against the hashes it signs, last epoch, and that the coin can pay, by the node's own state. Today a node checks only the form of an attested transaction and lets the others find out the rest. With this, a client learns at submission what is wrong, and not from a verdict later.

- **A coin cannot promise more than it holds.** A node keeps the transactions of one coin only as long as the coin covers the sum of their fees, each at the highest price it accepts, or the coin would stop covering them when the price goes up. The first nine see them all. Otherwise a coin worth one fee fills the vertices with transactions that will not pay.
- **One transaction, one price.** Of two copies that differ only by the highest price accepted, a node keeps the higher one, and counts only that one in what the coin has promised.
- **What a node keeps is bounded** at 64 MB. Beyond, it drops first what accepts the lowest price. If the new one is the lowest, it answers a client that it is busy. At 1,000 payments per second, the limit, 100 validators keep about 20 KB each, and 0.3 MB with post-quantum signatures, which bring a payment from 440 to 5,700 bytes. With ten validators, 0.3 and 3 MB.
- **It is kept in memory.** A node that restarts forgets, and the other nine do not.

### When things go wrong

| Case | What happens |
|---|---|
| The first three are down or silent | The next three include it 8 rounds later, 0.6 s under load. On an idle network rounds last 0.5 s, so 4 s |
| All nine are silent | The node that received it includes it itself. With a third of the validators silent, one transaction in 20,000 |
| The node that received it stops after sending it | Nothing changes, nine others have it |
| It stops before, or lies | Nobody has it. The client sees no status, and sends the same bytes to another node, which is safe: a transaction runs once |
| It is late, or cut off from most of the network | Those it reaches carry it. Its own vertices do not matter |
| It is not a validator | The same, without a turn of its own. It announces it to the new nine at each epoch, like the others |
| Three validators or fewer | All of them include it |

## 4. The line

This section takes the content hash design (`2026-12-26-content-hash-in-state-design.md`) as given. There, a transaction carries the content of the replicated objects it names and signs their hashes. A call that modifies them is run by its **voices**, as many validators as the object has copies, and the new hash enters the state once they all state it: the change is **settled**. A silent voice is replaced by three others, and two voices that differ make every node run the call.

### Why a transaction waits

1. **No room.** Validators that must run it have used their gas for the round.
2. **Awaited content.** It names an object whose last change is not settled.

It is one line with one set of rules. A transaction runs once neither reason holds.

### Approaches

| Where a transaction waits | What happens |
|---|---|
| On each node, which runs late | What happens today. Nobody agrees on when anything runs, and slow nodes fall behind without end |
| With its carriers, as if it had not been in the vertex | No shared state. But the order is lost, and the waiting transactions travel in vertices again and again |
| **In a bounded line that every node shares, and with its carriers beyond** | The order of the log holds, and a transaction travels once. The state gains the line, empty in normal times |

### What a round may ask

Every validator has a **ration** of 5,000 gas for each decided round: 2,500 for what runs everywhere, 2,500 for calls on replicated objects. The gas counted is the gas declared, the only number every node knows before running anything.

| Work | Whose ration it uses | Which half |
|---|---|---|
| A payment, a declared operation, a call that creates an object, modifies one held by all or modifies none | Every validator's | Everywhere |
| A call that modifies replicated objects only | That of its voices, known when it runs | Objects |
| Such a call run by every node from the start, because its holders are not drawn yet or too few validators are left. It pays the price of a run by everyone | Every validator's | Everywhere |
| Such a call given later to a voice that replaces a silent one | That voice's | Objects, catching up |
| Such a call run by every node because two voices differ, or because it has been open for too long | Every validator's | Objects, catching up |
| Any of them, for the validators that do not run it, or if it fails before running: **the part of everyone**, 8 gas for each leaf of the state tree it changes and 1 gas for each 160 bytes it weighs, rounded up, objects and signatures included | Every validator's | That of the transaction |

- **The part of everyone is what a transaction costs every node whatever its verdict**: receiving it, keeping it while it waits, checking it, and updating the state tree. The protocol constants design counts the leaves: one for each coin or object held by all that it modifies or creates, the coin that pays included, two for each object kept by its holders, and one for its own result, or two when holders run it. That is 27 gas for a payment, and about 50 for a call that modifies one object of 1 KB. Without the bytes, 7 USD of calls that declare 100 gas and weigh 256 KB each would fill the line with 1.7 GB on every node. With them, a round carries at most 0.8 MB, three copies of which fit in the share of the link that consensus has, and the full line weighs at most 40 MB. It is part of the gas declared: a transaction that declares less is refused for its form, and its code may run what is left. It counts in the half of its own kind, so that one kind cannot close the round to the other.
- **A transaction declares at most 2,500 gas**, one half, instead of 10,000 today: about 2.4 million instructions once the part of everyone is taken. Shuffling a deck and finding the best hand of ten poker players takes 568, measured without any optimization. Everything therefore fits in one round. With larger ones, a call could wait for ever: it needs all its voices free in the same round, and two large calls that take turns never let that happen.
- **Catching up and the line take turns to go first in the objects' half**, one in even rounds, the other in odd ones, and each takes what the other leaves. Neither can hold back the other for more than one round.
- **A replacement is called in the round where it has room**, so its time to answer starts there, and nobody is set aside for having been busy.
- **What the calls leave at the end of the round goes to the payments**, which then use up to 5,000.

No validator therefore runs more than 5,000 in a round, outages and liars included. Every node knows the voices of every call, so every node keeps the count of all the validators and finds the same.

Why each kind has its own half first, instead of one order for all, when someone floods the network with payments at twice the limit:

| | Payments per round | Wait of a call on an object |
|---|---|---|
| One order for all | 45 | 27 rounds, about 2 s |
| **Each kind its half first** | 41 | **none** |

### What every node does at each decided round

In this order, from the shared state alone:

1. **New rations**, the draw of the holders due at this round, and the voices of every call in line. A validator set aside or called back during the round counts from the next one, so the work ahead is the same on every node at every point of the round.
2. **Catching up, oldest first.** In odd rounds, after step 3.
3. **The line, from its head.** Each transaction that waits for nothing runs, within its half.
4. **The new vertices, in the order of the log.** For each one, the statements it carries, which may settle changes, then its transactions: each is checked and paid (below), then runs within its half, or goes to the end of the line. Then the voices that are late are replaced, once every statement of the round is read. A skipped round counts in the time they had, but replaces nobody.
5. **The line again, from its head**: what step 4 settled, and the payments, which may now use what is left.

**A skipped round does the same without step 4.** It lasted as long as another, and with one validator in ten down, 11 % of rounds are skipped. It has no time of its own, so it takes the time of the last committed round.

**The round that ends an epoch does all of this, then the epoch changes.** The next round starts with the new validators.

A transaction further in the line may run before one that waits, if they do not modify the same object. Nothing is overtaken for ever: the oldest one that waits for nothing finds every ration whole, at the next round or the one after.

### Order on one object

- **Two transactions that modify the same object run in their order.** The later one waits behind the earlier one even if there is room for it.
- **What a transaction only reads never delays the owner.** A modification ordered later does not wait for the reader. If it runs first, the reader is refused at its turn and pays, as today when the object it read has changed. Letting it run on what it had read would accept two transactions that each read what the other modifies, a result that no order explains.
- **An object can only be held back by whoever controls it**, since that is checked on entry.

The order in which transactions run is the only one that counts, and it is the same on every node. Two transactions tied by something neither names, such as the parent of an object, may run in the other order: it is as if they had been sent the other way round, and each one is judged on the state of its own turn.

### When it pays

**When it is ordered, at the full price, whether it waits or not.** If waiting were free, a coin about to be empty would fill the line. In order:

| Check when it is ordered | If it fails |
|---|---|
| Form, content against the signed hashes, signatures, last epoch, not ordered before | Skipped, free, as today |
| The coin belongs to who pays, and holds the fee and the deposit | Not ordered, free. An honest validator never includes it. If it used a ration, a hostile one could fill every round with empty coins |
| The price against the highest its sender accepts | Not ordered, free, may come again |
| Room: in the line if it has to wait, in the round for what it costs everyone if it can no longer succeed | Not ordered, free, may come again |
| No object named at a version still to come, beyond what the line will give it | Not ordered, free, may come again: the transaction before it was not ordered either |
| **The fee and the deposit are taken, the hash is remembered** | |
| No version that has passed, control of the objects it modifies, a pod that exists | **Refused, and pays**, as today |

"Refused" is the word of the provable state for a transaction that is remembered and never ran. "Failed" is kept for a call that ran.

The version expected of an object that a transaction modifies is the one it will have after the modifications already in line, so a sender can send several payments in a row while the first one waits. For an object it only reads, either is accepted. With the version of now, it runs before the modification that waits, if there is room for it. With the one to come, it waits behind that modification.

**A transaction that waited is checked again at its turn, against the state of that moment**: every version, what it reads included, contents it awaited, and who controls each object it modifies, parents included. Control goes through parents that the transaction does not name, and one of them may have been given away while it waited.

- **Its last epoch and its price are not judged again.** A transaction ordered in its last epoch runs, even if its turn falls in the next one.
- **One that signed a content other than the settled one is refused in the round that settles it.**
- **A refusal or a failure costs the same wherever it comes.** The fee is not given back. It goes to the rewards of the epoch that ordered the transaction, and the deposit of one that did not succeed to those of the epoch of its turn.
- **A refund goes to the coin that paid if it still belongs to who paid.** Otherwise it goes to the rewards of the epoch, like all that has no owner: only the price above the normal one is destroyed here.
- **It cannot be withdrawn.** Its place is final, and so is its order among the transactions on its objects.
- **While it waits, nothing it does has happened.** A coin it gives away still belongs to its sender, who can still pay fees with it. The receiver counts on the coin once the transaction ran, not before.
- **It sees the time of the round that runs it.**

### The price of a busy network

**A transaction pays according to the work already ahead of it.** For a payment, everything in line in the half of what runs everywhere. For a call, everything in line at the busiest of its voices, over all the objects it modifies. **Each full round of it, 2,500 gas, adds 20 %.** A call modifies two objects of 19 copies each: 37 of its 38 voices have nothing in line, the last one has five rounds. It pays 2.5 times the normal price, because it cannot run before that one is free.

| Work ahead | Less than 1 round | 5 rounds | 13 rounds | 25 rounds | 49 rounds, the last place |
|---|---|---|---|---|---|
| Times the normal price | 1 | 2.5 | 11 | 95 | 7,600 |

- **All that is in line counts, whatever it waits for.** If what awaits a content did not, someone could modify an object, fill the line at the normal price with transactions that read it, and leave the others the rise once it is settled: 0.06 USD each time in a simulation. The second move of a game still pays the normal price.
- **Nothing is kept for it in the state.** Every node reads the price in the line, which they share. It is a table of whole numbers, computed once: thousandths of the normal price, each step 1.2 times the one before, rounded up. The last step applies beyond its end.
- **What a transaction pays for its gas**: first what it costs everyone, in full, plus the rest of its gas times the share of the validators that run it, rounded up. That is the normal price. Then this amount times the price of the moment, divided by 1,000, rounded up.
- **The sender signs the highest price they accept.** They pay the price of the moment, not that one. Above it, the transaction is not ordered, pays nothing, and stays with its carriers until the price comes down or its last epoch passes, as when the line is full.
- **Only the gas follows the price.** The deposit of an object is given back one day, so it stays constant, and so do the other fees.
- **What exceeds the normal price is destroyed.** Nobody earns from a busy network. If it went to the rewards, validators who receive a fifth of them would gain by filling a network that is almost full with their own payments: at ten times the normal price and 95 % of honest load, they would earn 0.9 times what a full round normally brings, every round. Destroyed, it costs them 1.0 times that.

Simulated for one hour, against a price for the whole round that goes up by 1.5 % while work waits and comes down by 6 % otherwise:

| | A price for the round | **The work ahead** |
|---|---|---|
| Someone fills the line at the normal price: they pay, others wait | 260 USD, 0.5 s | **320 USD, 0.03 s** |
| Keeps the price above 10 | 2,700 USD | **2,800 USD** |
| Takes every place at any price | 3.3 million USD | **2.5 million USD** |
| Honest demand of twice the limit: room used, average price for a fair price of 42 | 95 %, 88 | **100 %, 36** |
| Honest demand of four times the limit, for a fair price of 237 | 93 %, 417 | **100 %, 237** |
| How long the others then wait | 0.5 s | **0.8 s** |

The fair price is the one at which the demand that remains fills the round exactly. A price for the whole round lets someone buy fifty rounds at the normal price in a single one, then leaves the others with the rise. The other alternative, where senders outbid each other to pass first, gives up the order of the log, and whoever builds a vertex can sell places.

The step comes from the length of the line: 20 % brings the last place to nearly 10,000 times the normal price, where a payment costs about 1 USD and blocking payments alone for a day costs 22 million USD. A third of the stake, which is enough to stop the network, is worth about 15 million. At 19 % it would cost less.

### An object that a waiting transaction modifies

| The previous transaction on the object | What the next sender can do |
|---|---|
| Waits | Nothing useful: its content does not exist yet. **A node asked for the object says that it is busy, and for how many rounds**, beside what it contains now. One sent anyway names a version about to pass: it is refused at once, and pays |
| Ran, not settled | Get the new content from any voice, sign its hash and send. It waits in line for the end of the settling, about 0.1 s more than if it had nothing to wait for |
| Settled | Send, as usual |

Coins and other objects held by all are not concerned: their owner knows the next version, signs no hash, and can send several transactions in a row.

### How long the line may grow

**50 rounds of work for each validator, each half apart**: at most 125,000 gas of waiting payments, and for each validator 125,000 gas of waiting calls. A transaction that declares more than 1,250 gas counts for 2,500, here and in the price, because a round never has room for two of them. That is a wait of 2.5 to 4 seconds for lack of room. For calls, a line full of the largest ones takes about three times as long, because two calls that share a voice cannot run in the same round: 140 rounds in a simulation, 61 with calls of 164 gas. Its last places then cost 7,600 times the normal price, and filling it about 90 USD each time.

A transaction that finds no place is **not ordered**. It pays nothing, is not remembered, and stays with those who carry it, who include it again when there is a place. They read the line in their own state before they include anything, so a full line does not fill the vertices.

| Burst of one second | 20 rounds | **50 rounds** | 100 rounds |
|---|---|---|---|
| Payments at four times the limit: sent back to their carriers | 39 % | **24 %** | none |
| The slowest 1 % of those in line | 10 rounds | **27 rounds** | 51 rounds |
| Calls at four times the limit that all fall on the same voices: sent back | 24 % | **none** | none |

Being sent back is not a failure. A longer line only moves the wait from the carriers, who can still drop it, to a place where it can no longer be withdrawn.

**Counted in work and per validator, not in transactions.** With one number for all, whoever fills the line closes it to everyone, and 4,000 large calls would wait for minutes. Here a flood of payments does not close it to calls, nor the reverse. One object alone cannot fill it: a second change waits for the first to be settled.

### Where it lives

The line decides what every node runs, so it belongs to the state that every node signs and that a joining node receives:

| Entry | Content |
|---|---|
| Each waiting transaction, in order | the hash of its body, its key among the transactions, the epoch that ordered it, the deposit taken, the number of copies of each object it modifies, the objects whose content it still awaits |

The totals are computed from these entries. Full everywhere, with 19 copies per object and the smallest gas, the line has 5,000 entries, about 0.6 MB, plus 40 MB of bodies at most. In normal times it is empty.

**The bodies are kept beside, until they ran and settled**, with the inputs that the content hash design already keeps, and do not depend on how long vertices are kept. They belong to what a joining node downloads. The entries have their hashes, so one peer is enough and cannot lie. A node takes no part in a round before it has them all.

**A restart changes nothing**: the line and the bodies are written in the same batch as the round.

### Epoch boundary

The line crosses it as it is. The voices of a call are chosen at its turn, among the validators of that moment. They do not need the object beforehand, because its content travels with the transaction. Until then, what it adds to the work of each validator is counted with the voices it would have now, chosen again at the start of each round. If too few validators are left, the calls in line all move to the half of what runs everywhere, which closes to new payments until they have run, 6 to 8 seconds at most. The fee belongs to the epoch that ordered it.

### Pace

An idle network slows down to two rounds per second. The rule that decides whether a node is busy gains two cases: the line is not empty, or the node holds a transaction whose turn to be included has come. One that waits for a later turn does not count, or a transaction nobody can order would keep the network awake.

## 5. Attacks

| Attack | Effect |
|---|---|
| Send one transaction to every node | Three copies, like any other |
| Choose a coin whose draw falls on chosen validators: 160,000 tries, made offline, to aim at three given ones among 100 | Hostile ones: the sender delays its own transactions, until the next epoch at most. An honest one: it carries more, up to a full vertex, and each of the others' transactions has two more carriers |
| A validator that carries nothing | At most one turn of 8 rounds lost when three of them share a draw: 3.6 % of coins with a third of the stake, 0.8 % with a fifth, until the draw changes at the next epoch |
| Fill the line of calls | Calls wait or are sent back. Payments keep their half. The price of calls goes up with the line, for the attacker first |
| Fill the line of payments | The same, the other way round |
| Validators fill it themselves to raise the price | They lose money: what exceeds the normal price is destroyed |
| Send transactions that are refused on entry | They pay their fee, and use what they cost everyone: about 90 payments per round, and 50 calls. Beyond, they are not ordered |
| Declare ten times the gas needed | Takes ten times the room, and pays for it |
| Name someone else's object to hold it back | To modify it: refused when it is ordered, and pays. To read it: the owner does not wait |
| Fill the line with transactions that wait for a content | They count like the others, in the length and in the price |
| Send transactions whose previous one never comes | Dropped after 24 rounds |
| Fill the line, then empty the coin | Nothing: the fee is already taken |
| A validator fills its vertices with coins that cannot pay | Skipped without using any ration, like bad signatures. Its vertices are heavier |
| A validator that ignores the room and includes everything | Its vertices are heavier. What finds no place is skipped, free, and its carriers keep it |

## 6. Observable changes

**Clients.** One new status, **in line**: ordered, paid, will run, with the number of rounds of work ahead of it. A transaction that finds no place stays "pending", with the reason: the network is full, or the price is above what its sender accepts. A node gives the price of the moment, for a payment and for a given object. A submission can be refused with a new reason, the node is busy, and a wrong content or an empty coin is refused at submission.

To accept a higher price, a sender signs the same transaction again with another `max_price`. It keeps its hash, which leaves `max_price` out while the signatures cover it. The first of the two to be ordered counts, and the other one is a duplicate, free. If someone else pays, they have to sign again too. A new transaction instead could create the same object twice.

**A transaction declares at most 2,500 gas**, instead of 10,000. **A coin that cannot cover the fee is no longer emptied**: the transaction is not ordered. A call that signed a content which turns out to be wrong, or a version that has passed, reads "refused".

| What a wallet shows | Can the user still give up? |
|---|---|
| Sent, not ordered yet | Yes: it costs nothing, and it is void after its last epoch |
| The network is full, or too expensive for now | Yes, the same |
| In line, a few seconds | No: it is paid and will run |
| Succeeded or failed | – |

The answer about an object says that it is busy, with a number of rounds.

**Events.** New: `tx.queued` when a transaction enters the line without running, with its round; `tx.not_ordered` when an applied vertex carries one that is not ordered, with the reason: no room, price, coin. `tx.committed` keeps its meaning, the verdict, and comes at the turn. For a transaction that waited it names no vertex: a node that restarted could not tell which one, and `tx.queued` says it. Its round is then the round of the turn, not of the vertex.

**Network.** A node no longer passes on the transactions it receives from validators. Today each of them reaches a node about eleven times before any vertex does.

**Formats.** The transaction gains one signed field, **`max_price`**, the highest price its sender accepts, in thousandths of the normal price, beside `valid_until` and `nonce`. It is mandatory, and at least 1,000. It is added at the same time as the content hashes of the content hash design, so that the format changes once. The state gains the line. The vertex does not change. The field has to exist before the first public network, even if the price does not move at first.

**Whitepaper.** Section 5, what a vertex carries and how many; section 7, the life of a transaction; section 8, the limit; section 9, when the fee is taken; section 10, the choice of the validators that carry; section 11, the gossip of transactions. `test/TESTING.md`: the events, and what the line adds to the money supply check: the deposits that wait, and what the price destroys.

## 7. What it needs from other work

Neither half depends on the other. Carrying can be built first.

| Work | What this design needs | For |
|---|---|---|
| Transaction lifetime (#40) | The last epoch, which bounds how long a transaction is carried | Both |
| Three-round commit (#16) | The production loop, the pace rule, the capped stake in the draw of the leader, one call at each decided round, skipped ones included | Both |
| Protocol constants | The limits, the largest gas a transaction declares, the part of everyone, the step of the price, in the network file | Line |
| Provable state | The record that holds the line, and what a joining node receives. A coin that cannot pay is no longer among the refusals it remembers | Line |
| Validators' entry and exit | A registration pays nothing today, so it would enter the line for free. It has to pay, or to be limited | Line |
| Content hash in the state | The voices, the settling and the inputs it keeps. The size of the line, what happens when it is full and the order on one object are defined here, for both designs | Line |
| Transaction results | It numbers a transaction when it runs, which is its turn | Line |

The common depth design says that a transaction in a vertex nobody applies is not lost, because every validator includes it. This is no longer true with three carriers, and point 6 of the rule of section 3 replaces it.

## 8. What stays open

- **Keeping calls busy costs less than payments**, because a call pays for the share of the validators that run it. Two large calls that share a voice never run together, so one or two calls of 1,251 gas per round are enough to keep that half busy. The price makes blocking expensive, not annoying. Payments are not touched. Simulated, the cost of keeping out 95 % of the calls of others:

  | The others accept | 50 validators | 100 | 200 |
  |---|---|---|---|
  | The normal price | 36 USD per hour | 20 | 24 |
  | 11 times the normal price | 370 | 320 | 350 |
  | Any price | 6.2 million USD per day | 6.6 | 6.9 |

  What these figures assume:
  - **Prices:** those of the protocol constants, a payment at a hundredth of a cent. If the token is worth ten times more, so is every figure.
  - **Pace:** 20 rounds per second, the fastest. An attack on a slower network costs less per hour, in proportion.
  - **The others:** each call modifies one object of 19 copies, drawn at random. One that modifies several has more voices, so it is easier to block. Their own calls are not counted: they would fill part of the line for the attacker.
  - **The attacker:** 1,200 objects, no luck in their draw, each settled after 6 rounds. It adds at each moment the call that blocks most for its price. Nothing proves that no better way exists.
  - **The scale:** a third of the stake, which is enough to stop the network, is worth about 15 million USD. Blocking every payment for a day costs more than that, blocking every call less than half.
- **Nothing pays a validator to carry.** Its reward counts the rounds it produced, empty or not. Silence costs a delay to the user and nothing to the validator. It takes many of them to matter: the slowest 1 % go from 0.6 to 1.2 seconds with a third of the validators carrying nothing, 1.8 with half, and pass 2 seconds at 60 % (simulated, 100 validators of equal stake). A rule is worth writing only if a real network gets near that.

## 9. Tests

**Carrying**

- One transaction sent to one node, then to all nodes at once, is in three vertices.
- With the first three stopped, it is ordered after the second turn; with the nine stopped, by the node that received it.
- With 10 validators, a payment is in three vertices at most, and still passes when the first node that received it stops.
- A transaction sent by a validator to all the others is included by its nine only.
- A vertex that carries it is never applied: its carrier includes it again.
- Bad signature, content that is not the one signed, last epoch passed, coin that cannot pay, coin that promised more than it holds: refused at submission, and never in a vertex of an honest node.
- An idle network goes back to rest with a transaction that nobody can order.

**Line**

- No validator ever runs more than 5,000 in a round, or 2,500 for objects.
- Two calls of 2,500 without a common voice come back at each round, each sharing a voice with a third one: the third one runs at its turn all the same. So does a call of 2,500 whose voice went silent.
- All calls on one object: payments keep 2,500 per round. A flood of payments: calls keep 2,500.
- Two transactions that modify the same object keep their order, whatever fits. One that waits and only reads an object never delays its owner, and is refused if the owner went first. A transaction on two objects waits behind one of each. A second change of an object waits until the first one is settled, and is refused at once if it signed another content.
- A second modification of the same version is refused without running. A node says that the object is busy while the first one waits, and gives the new content once it ran.
- A third of the validators stop under full load, or a liar contradicts every call: new calls go first one round out of two, nobody counts more than 5,000, and no validator is set aside for having been busy.
- **`TestLine_ParentGivenAwayWhileWaiting`**: a sender transfers one object and takes a child out of its parent in a transaction that waits, and gives the parent away meanwhile. The waiting one is refused at its turn, and the new owner keeps the child.
- A flood of transactions refused on entry: each uses what it costs everyone, and the round stays within its limit. A hostile validator fills its vertices with empty coins: no ration is used, nobody else waits.
- **Price:** the same on every node for each transaction, after a restart and after joining. It follows all that is in line ahead of the transaction, in its own half and for its own voices. A validator is called back in the middle of a round, and the price of the following transactions does not move before the next round. Fifty transactions that wait for the same content pay the rise themselves. A transaction above its maximum has paid nothing, and passes when the price comes down. The deposit does not depend on it. The last place costs between 5,500 and 20,000 times the normal price: whoever changes the length of the line or the step breaks this test.
- **`TestLine_HigherPriceIsTheSameTransaction`**: a creation signed again with a higher price, both ordered: one object, one fee, one deposit. Its carriers keep the higher one. A relay that changes the price breaks the signatures, and is refused.
- **`TestLine_ReadersKeepAnOrder`**: two transactions wait, each reads what the other modifies. One succeeds, the other is refused.
- Two payments of one coin sent together through different nodes, a hundred times: all succeed, in line or not. A coin worth one fee, a hundred transactions through a hundred nodes: one reaches a vertex.
- A call and a payment of the same coin in one vertex, and the call is not ordered because of the price: neither is the payment, which pays nothing and passes later.
- A transaction that names a version whose previous one never comes leaves the memory of every node after 24 rounds.
- A transaction sent to every node waits for the price to come down, longer than the last turn: it is then in three vertices.
- **`TestLine_SupplyExactEveryRound`**: with transactions that wait, run, fail, are refused at their turn and pay above the normal price, coins, deposits, deposits in line and rewards add up to the supply of the start, less what the price destroyed, at each round and not only at the end.
- The heaviest transactions at the lowest gas they may declare: the bodies in line stay within 40 MB. The most expensive ones to run together, just above 1,250 gas: a full line of payments still empties in 50 rounds.
- Skipped rounds run what waits, with the time of the last committed round.
- Below the limit, rounds, verdicts and balances are those of a network without this design.
- Every node runs the same transactions in the same rounds, after a restart in the middle of the line, and after joining while it is not empty.
- A transaction ordered in the last round of an epoch runs in the next one, with voices taken from the new validators, and settles.
- A transaction that finds no room has paid nothing, and the same bytes pass later.
- **On a cluster:** a burst at four times the limit, one node killed and one that joins during it. Every node ends in the same state, every transaction has one verdict, and each object can still be used after.
