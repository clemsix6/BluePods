# Transaction results

**Goal:** Every node answers "succeeded" or "failed" for every transaction that was applied, all nodes give the same answer, and a client can prove it.

**Why now:** A transaction that modifies only replicated objects runs on the holders of those objects alone. Every other node records a success without knowing (`internal/consensus/commit.go`, the branch that skips execution) and says so to clients. A call that names the objects it modifies only by domain name runs nowhere, and is recorded as a success too. The provable state design gives each transaction a status, and leaves these ones at "entrusted": this design says how "entrusted" becomes "succeeded" or "failed".

## 1. What is known today, and by whom

| Transaction | Who runs it | Who knows how it ended |
|---|---|---|
| Creates an object, modifies nothing, or modifies at least one singleton (every payment) | Every node | Every node |
| Declared operations (transfer, delete, domains) | Applied by every node, without a pod | Every node |
| Refused before execution | Nobody | Every node |
| Modifies replicated objects only | The holders of those objects | Those holders |
| Names the objects it modifies by domain name only, and creates nothing | Nobody | There is nothing to know |

The fourth row is the subject of sections 3 to 8, the fifth of section 9.

A holder always has what it needs to run such a transaction, and all holders run it on the same input: every replicated object the transaction names travels with it, proven, and the check at commit refuses the transaction otherwise. Two honest holders therefore never disagree, as long as the engine stops a pod at the same point on every machine. The gas budget ensures it for the system pod, the only one a node loads. The depth of recursion will need a limit of its own before a node loads others.

## 2. Scope

In scope: how holders state results, how they are counted, where the count lives, what a vertex may carry, what a client sees, and the call by name.

Out of scope:

- **Consequences of a result.** It informs. No fee, version, deposit or reward depends on it, so a late result changes nothing that was already applied.
- **Penalties** for a holder that states a wrong result, or none. The event of section 7 gives the evidence a later design needs.
- **Repairing the copy** of a holder that finds itself in the minority.
- **Handing a pod an object named by domain** (section 9).

## 3. Approaches

| | **Holders state results in their vertices** | A certificate per transaction | Every node runs everything |
|---|---|---|---|
| How | One bit per transaction, in the next vertex of each holder | Holders sign the result with BLS, someone collects a quorum and submits the certificate | No more execution by holders only |
| Extra messages | none | a request to each holder and a second submission | none |
| Extra bytes, one transaction | one bit in the vertex of each validator: 13 bytes with 100 validators, and about 40 bytes per statement that all the transactions of a round share | about 110 bytes, plus its transport | none |
| Extra work on every node, one transaction | 0.5 µs of counting, and one more write of its status, about 40 µs | about 1.3 ms of signature checking, and the same write | the whole execution |
| When the result is known | about four rounds after the commit | after two more round trips and a commit | at the commit |
| Who must act | the holders, which produce vertices anyway | a client or a node that takes the trouble | nobody |

The third column gives up the property the network is built on: work goes to the holders of an object and not to everyone.

The second is what the network does to attest an object. There a client needs the proof before it can submit, so it does the collecting. Nobody has that reason to collect a result, and a certificate costs a thousand times more to check than bits that travel under a signature every node has already checked.

**Chosen: the holders state results in their vertices.** The vertex is signed and ordered, so every node counts the same statements in the same order and reaches the same result at the same point of the log.

Counting figures were measured on one core (Apple M3 Max) with a throwaway program: 8,192 transactions stated by all 100 validators take 2.0 ms with 10 holders per object and 3.8 ms with 50. The 40 µs is what the provable state design measured for a changed leaf, and the 1.3 ms what one aggregated proof costs a node today.

## 4. What a holder states

### Numbers

An entrusted transaction takes a **number** when it is applied: the next one, in the order of application. The next number to give is shared state, so a transaction has the same number everywhere.

### The statement

A vertex carries at most one statement, in its body:

| Field | Content |
|---|---|
| `first` | the first number covered |
| `count` | how many consecutive numbers are covered |
| `succeeded` | one bit per number: 1 succeeded, 0 failed |

A bit is read only if the transaction was entrusted to the producer of the vertex. The others are ignored, so a statement needs no list of what it is about. The producer sets them to 0.

**For a number entrusted to the producer, the bit is always its true result**, even if the transaction is closed or was stated before. A range often crosses such numbers, a peer may compare them, and an earlier vertex that was never applied can make this bit the one that counts.

The body hash of the header covers the statement. The header does not change, and a client that only checks headers sees no difference.

### What a producer covers

These rules are local. Breaking one can only cost the producer its own voice. The form of section 8 is another matter: a producer checks its own vertex as its peers do, so a malformed statement stops it from producing.

- **It states what it ran**, as recorded with the round that applied the transaction (section 6), and never recomputes it.
- **It covers only numbers given by rounds below the round of its vertex.** A producer may decide rounds between the moment it chooses the round of its vertex and the moment it writes it. A vertex of round R is never applied before round R, and rounds are applied in order, so with this rule every node has given the numbers before it reads the statement.
- **It states a number once.** It states it again only if the vertex that carried it can no longer be applied: under the common depth, once the round 50 above it is decided, committed or skipped.
- **It starts with the lowest number it owes**, and what does not fit waits for the next vertex.
- **It never covers a number entrusted to it whose result it does not know.** The range stops before it. This happens to a node that adopted a state: it did not run what came before.

### Pace

An idle network slows down to two rounds per second, and a result needs about four rounds. The rule that decides whether a node is busy therefore gains two cases, and a result takes 0.2 s instead of 2 s:

- the node has a result it can state now. Not one it owes and does not know, or it would never rest;
- a vertex that carries a statement waits to be applied, like one that carries a transaction.

This stops by itself, since results call for no other results.

## 5. How a result is reached

### Who counts

**The holders that had to run the transaction, as they were when it was applied**, in the committee of that epoch. Each one counts once: its first statement applied is the one that counts.

### The threshold

**A result is final once, for each object the transaction modifies, a quorum of the holders of that object states it.** The quorum is the one that attests an object (`attest.QuorumSize`, 67 % rounded up). A holder of several of the objects counts for each.

| Transaction modifies | Quorum over all holders together | **Quorum of each object** |
|---|---|---|
| One object | same | same |
| A on 10 holders and B on 100 | the holders of B decide alone, even if all those of A state the opposite | both groups must agree |
| Who can force a wrong result | whoever controls enough of the largest group | whoever controls a quorum of every object |
| Who can prevent a result | a third of the union | a third of the holders of one object |

The last line adds no weakness: a third of the holders of an object can already prevent it from being attested, and then nobody can use it.

Two opposite results can never both be final. Two quorums of the same object share a holder, and it counts once.

**A result is worth what the objects are worth.** A quorum of the holders of an object can already attest any content for it. The same quorum, for every object modified, is what a wrong result takes. An object on one holder rests on that holder's word, for its result as for its content. A payment never depends on any of this.

### When it is written

Statements are read when the vertex that carries them is applied, before its transactions. Every node has by then numbered what an honest statement covers (section 4). Vertices are applied by round, then by hash, so two vertices of one producer are read in the same order everywhere.

The status of the transaction then changes from entrusted to succeeded or failed, on every node in the same round. It never changes again.

## 6. The shared state

The count in progress decides future results, so it belongs to the state every node signs and to what a joining node receives. Two entries join the record of the provable state:

| Entry | Content |
|---|---|
| The next number | one integer |
| The open transactions applied during one fiftieth of an epoch, one entry per slice that has any | for each: its number, its key among the transactions, the holders of each object it modifies, those that stated a success, those that stated a failure |

Holders are written as positions in the committee of the epoch, one bit each, in the order of the record, which sorts it by key: the order in memory can differ from one node to another. An open transaction on one object takes about 90 bytes with 100 validators, one on 40 objects, the most a transaction may name, about 600. It leaves the record as soon as its result is final. A round rehashes only the entries it touched. With 1,000 entrusted transactions per second, about 250 are open at 20 rounds per second, 23 KB in all.

**Why slices and not rounds:** the list of entries travels whole with every cut that is served, down to a web page. A transaction nobody settles stays open for two epochs at most, so one per round would leave 2,000 entries at the default epoch length, and 100 KB of names and hashes, for the price of 20 transactions per second. Slices of a fiftieth of an epoch, 20 rounds by default, keep it to 100 entries whatever the length of an epoch. In normal times nothing changes, since a slice loses its entry with its last open transaction. Under 1,000 transactions per second that nobody settles, an entry weighs about 90 KB and is hashed again at every round of its slice, about 0.1 ms.

**Why the holders are written down** and not computed again: an object can be deleted by the next transaction, and its number of holders goes with it.

**Why not in the leaf of the transaction:** each statement would then rehash a branch of the tree. Three rounds of statements would cost three times the 40 µs, for a value that lives less than a second.

Beside the shared state, a node keeps **the results it obtained itself**, one bit each. They are written in the same batch as the round that applied the transaction, and kept until the transactions of that epoch close, even for those that already have their result: a later statement may cross them (section 4). A hundred thousand of them take 13 KB. They are local: they stay out of the record, the root and what a joining node receives.

## 7. When things go wrong

### A node that restarts

The results it obtained are on disk with the round, so it states the same thing as before. If it signed a statement and forgot having done so, it states it again, identical, and the second one is ignored.

### A node that catches up

It applies the rounds it missed, runs the transactions entrusted to it, and reads the statements of the others along the way. By the time it reaches the last round, most are closed. It states what is still open.

### A node that adopts a state

It receives the open transactions with the counts so far, proven by the state root, and continues them like everyone else. It did not run them, so it says nothing about them, and speaks again from the first transaction it runs. The results it had kept in its old directory are dropped with the rest.

### An epoch boundary

- **The holders do not change.** A transaction of epoch E is decided by the holders it had in epoch E, whoever holds the object afterwards.
- **A validator that left at the boundary** still counts in what it had to run. Its last vertices, applied after the boundary, are read like any other. What the network decided after its last vertex, about the last four rounds of the epoch, it never states.
- **This matters only for objects on very few holders.** The quorum of 1, 2 or 3 holders is all of them. If one validator of 100 leaves, 3 % of the objects on three holders lose their quorum, for the transactions of those four rounds. With 4 holders or more, one departure prevents nothing; with 10, it takes four.

### No quorum

**A transaction stays open until the end of the epoch after the one it was applied in.** Then it closes, and its status stays "entrusted" for good: the network knows that it was applied and does not know how it ended.

- **Why this limit.** A node keeps the committee of the previous epoch until then and no longer. It needs no new constant, and it gives a holder that restarts at least a whole epoch to come back and complete a quorum. At the default length of 1,000 rounds, that is 8 minutes on an idle network and only 50 seconds under load.
- **A result can never arrive too late to be written.** A transaction is remembered until one epoch after its last epoch, which is at the earliest the epoch it was applied in. Its status therefore exists at least until it closes. When both fall on the same boundary, closing comes first.
- **It stays rare.** A transaction on a replicated object needs a fresh attestation by a quorum of its holders before it can even be submitted. Holders that are absent for long therefore stop new transactions on the object, and only those in flight when they vanished stay open.
- **It is bounded, and paid for.** Someone who controls a third of the holders of their own objects can leave all their transactions open, two epochs at most. At 1,000 per second under load, that makes 100,000 open at once: 9 MB in the record, against about 1 MB for the rest of it, and 50,000 closed at one boundary. Each has paid its fee, and the 33 bytes that every remembered transaction takes last as long.

**What a wallet sees, and what its user can do.** The transaction is shown as applied, with an unknown outcome. While it is open, the reason comes along: holders are silent, with how many of them, or they disagree, with how many on each side. Once it is closed, only the fact remains: the holders never established its result. It is neither pending nor lost:

- **It will not run again.** The fee is paid, the version of each object has moved, and the same bytes sent again are a duplicate. Signing something else is safe.
- **The object tells the outcome.** Its content after the transaction either carries the change or not. Any holder that answers gives it, with the word of that holder alone until a quorum attests it.
- **If enough holders come back**, the result arrives with them, or the object is attested again: the user reads what it contains, and signs the transaction again if its effect is missing.
- **If they never do, the object is lost, whatever the result was.** Nobody can attest it, and at the next boundary its new holders accept a copy only from a quorum of the previous ones. This is not caused by the missing result, and knowing the result would not bring the object back. It is what an object on one to three holders risks each time one of them vanishes for good, since its quorum is all of them.

A payment never gets there.

### Holders that disagree

Two honest holders never do, so a disagreement means a lying holder, or one whose copy or software is damaged. A minority changes nothing to the result, and is named in an event (section 10) on every node running at that time. This includes the holders that speak after the result is final, a third of them in the normal case: each node keeps closed results in memory, with who stated them, for the common depth of 50 rounds and for this comparison only. A holder is compared once per transaction, on its first statement, so nobody can flood the events by repeating itself. A node that finds itself in the minority names itself, which is how an operator learns that its copy is damaged.

If the disagreement leaves neither side with a quorum, the transaction closes like one without a quorum, with both counts in the event.

## 8. A producer that lies or sends garbage

**What the bytes alone decide.** A vertex is refused at reception when its statement breaks one of these, and the answer is the same on every node at any time:

- `count` is between 1 and 8,192, and `first + count` does not overflow;
- `succeeded` has exactly the bytes `count` needs, and its unused bits are 0;
- a statement with nothing to say is absent, not empty.

**What depends on the state is never a reason to refuse.** Two nodes at different points of the log would judge the same vertex differently, and the chain would stop. Such content is ignored when it is applied: a number not given yet or closed, a transaction not entrusted to this producer, a number it already stated.

| Attack | Effect |
|---|---|
| Garbage in the field | 1 KB per vertex at most, and between 11 and 40 µs to read it |
| A wrong result | one voice in each quorum it belongs to, and its name in an event |
| Two vertices in one round with opposite statements | the first one applied counts, on every node alike |
| Silence | as for an absent holder: the others decide without it up to a third |
| A statement about the future | ignored, and it cannot be claimed back: the number must be stated again once given |
| Keeping the network busy with empty statements | the same as with worthless transactions, which the pace rule already accepts |

### What it weighs in a vertex

The number of holders does not count: a validator states one bit per transaction, whether it shares the object with two others or with all of them. Only the number of transactions does.

| Entrusted transactions per round | Statement of one validator | A round, 100 validators | A round, 200 validators | Share of the 8 MiB a vertex may weigh |
|---|---|---|---|---|
| 50 (1,000 per second at 20 rounds per second) | about 50 B | 5 KB | 10 KB | 0.0006 % |
| 1,000 | about 170 B | 17 KB | 34 KB | 0.002 % |
| 8,192, the limit | about 1.1 KB | 110 KB | 220 KB | 0.013 % |

The last line is also the worst a validator can do on purpose. At 20 rounds per second and 200 validators, it costs 4.4 MB per second to receive, against 160 MB for a single round of full vertices from 20 of them.

The limit is never in the way of an honest network. A statement covers what one round applied, and 8,192 entrusted transactions take a node about ten seconds of one core to check, at 1.3 ms for each attested object. If a round ever holds more, the rest is stated in the next vertex.

## 9. The call by domain name

A name does one thing in a call today: it lets a transaction create an object under the object named. Everywhere else it has no effect. A pod never receives an object named by domain, whether the call also names others by ID or not, and nobody is told. When a call names the objects it modifies by name only, nobody even runs it.

**A name is therefore accepted only where it has an effect: among the objects a call modifies, when the call creates objects.** Anywhere else the transaction is refused for its form, with its reason and at no charge. The rule reads the transaction alone, and joins the other rules of form (`ValidateShape`, `internal/validation`):

- **At submission**, by the node that receives it, before it is passed on to anyone. It costs work to that node and to no other. The client reads this reason: today a raw transaction refused for its form is read again as an attested one, and the client gets the error of that second reading.
- **When another node passes it on**, by the same function, so an honest validator never puts one in a vertex.
- **At commit**, on every node, because a faulty validator may include one anyway. It is then discarded by reading its references, before any proof or signature is checked. It is not remembered and has no status.

The alternative is to resolve the name at commit and hand the object to the pod. Every node has the registry, so it is possible, but it is a feature and not a repair. It means deciding which version the sender agreed to, who carries a replicated object nobody named by ID, and what a pod must check once anyone can hand it someone else's object. Nothing uses this form today: no client function builds one, no scenario sends one, no pod expects one. Two unit tests state that it is valid, and change with the rule.

**Texts that say it works, corrected with the code:**

| Where | What it says |
|---|---|
| Whitepaper, section 2, the paragraph on references | names "are resolved at execution time" and enable "shared-access patterns" |
| Whitepaper, section 3, the paragraph on declared operations | without the control rule, anyone could alias a victim's object and "reach it mutably" |
| Whitepaper, section 7, the ownership check | names are exempt from it, "enabling shared-access patterns through the naming system" |
| Whitepaper, section 9, `replication_ratio` | such a call "commits as a success" |
| Whitepaper, section 12, the paragraph on control | the exemption, and the reason for the control rule |
| `internal/consensus/staged_domain.go`, `validateDomainUpdate` | the control rule, explained by the same exemption |
| `types/transaction.fbs`, `ObjectRef` | "references an object either by direct ID or by domain name", without the limit |
| `pkg/client/domain.go`, `DomainUpdate` | the control rule, explained by the same exemption |

The control rule itself stays, for the reason that remains true: a name lets others create objects under what it points at. The pod SDK says nothing about names, and the client library has no function that refers to an object by name in a call.

## 10. Observable changes

**Clients.** The status of a transaction is one of: refused, succeeded, failed, or not known. "Not known" lasts about four rounds after the commit for a transaction entrusted to holders. During that time a node may ask the holders, as the node queries design does, and says that the answer comes from them. Once the result is final it comes from the node's own state, and the same request that proves a payment proves it.

**Events.**

- **Breaking:** `tx.committed` no longer carries `success` for a transaction entrusted to holders. Today it says `true` on the nodes that do not know, and `execution_error` is reported by the holders only. The `status` attribute that the provable state adds says "entrusted".
- New: `tx.settled`, with the transaction, the round and `success`, on every node.
- New: `tx.unsettled`, when a transaction closes without a result, with the number of holders that stated each result and of those that stated none.
- New: `tx.result.contradicted`, with the transaction, the holder in the minority and the vertex that carried its statement.

**Formats.** The vertex body gains the statement. The record gains two entries. No network runs, so nothing is migrated.

**Whitepaper.** The passages of section 9 above; section 5, what a vertex carries; section 7, the life of a transaction gains the result; section 8, who runs what and who knows; section 12, what a result is worth; section 14 on incorrect execution, which can now be seen. `test/TESTING.md`: the events, and the paragraph on `execution_error`.

## 11. What it needs from other work

| Work | What this design needs |
|---|---|
| Provable state | The status in the leaf of a transaction and the record. A transaction forgotten one epoch after its last. The family of a node's own results declared as local, and dropped when a state is adopted |
| Transaction lifetime (#40) | The key of a remembered transaction |
| Three-round commit | The field in the body, with the one change of the vertex format it already plans; where a vertex is applied, one reading of its statement before its transactions; at the very start of the epoch transition, one call that closes the transactions of the previous epoch, while its committee is still there; the pace rule of section 4 |
| Common depth | The round from which a vertex can no longer be applied |
| Founding committee (#33) | A committee that does not change during epoch 0, since holders are written as positions in it |
| Structural checks of outside bytes (#27) | The description of the new table, without which every node refuses the vertices that carry it |
| Node queries | The second field of its answer says "every node" once the result is final |

It is built after the record exists. Built before, it would need a snapshot format of its own, thrown away afterwards.

## 12. Tests

- **The defect:** a pod fails on a replicated object. Every node says "failed", a node that holds nothing included. It fails on today's code.
- **Same everywhere:** the nodes of a network settle each transaction in the same round, with the same record and the same root, whatever order the vertices arrive in.
- **Threshold:** for 1, 2, 3, 4, 10 and 50 holders, one statement below the quorum decides nothing and the next one decides. With two objects, one quorum is not enough, and a holder of both counts for both.
- **One voice:** the same statement twice, two opposite statements in two vertices, two vertices in one round, a statement by a validator that is not a holder, a statement about a number not given yet, then given.
- **Late decision:** a producer that decides rounds while it builds its vertex covers none of their transactions, and states them in the next one.
- **Pace:** on an idle network, a result is known at the busy pace, and the network rests afterwards. A node that owes a result it does not know rests too.
- **Crossing:** a holder owes two numbers with a closed one between them, entrusted to it too. One statement covers the three, and no event names it. The same with a number it stated in a vertex that was never applied.
- **Restart:** a node killed between the application of a transaction and its next vertex states the same result. A node killed after signing it states nothing different.
- **Catching up and joining:** a node that joins with transactions open settles them in the same round as the others, and states nothing about them.
- **Boundary:** a transaction applied in the last round of an epoch, with a holder that leaves; one whose quorum arrives in the last round before it closes; one that closes and is forgotten at the same boundary; one whose object is deleted while it is open.
- **Liars:** a minority of holders states the opposite, before and after the result: the result holds, and every node names them. A third of the holders of one object silent: the transaction closes without a result, and the event counts them.
- **Events:** a liar that repeats a wrong statement in every vertex is named once per transaction.
- **Garbage:** each rule of section 8 broken one at a time is refused at reception; random numbers and random bits in a well-formed statement change nothing. The time to read the worst statement is measured.
- **By name:** a call that creates nothing and names an object by domain, alone or beside others, to modify or to read, is refused at submission with its reason, raw or attested, and reaches no other node. Placed in a vertex by a faulty validator, it is discarded everywhere before its proofs are looked at, costs its sender nothing and leaves the object usable. Creating under a named object still works.
- **On a cluster:** a scenario with an object on three of five nodes, a pod that fails and one that succeeds, asked to every node; a holder stopped, then restarted, that completes the quorum.

## 13. What stays open

- **Nothing pushes a holder to speak.** Its silence costs it nothing, as for attestations. Counting silences is easy from here, and belongs with rewards.
- **Why a transaction failed** stays with the holders. The network knows that it failed, not the error code.
- **Objects on one to three holders** need all of them, for a result as for an attestation. One that vanishes for good takes the object with it. This exists today and is worth a decision of its own: a higher minimum, or a warning when such an object is created.
