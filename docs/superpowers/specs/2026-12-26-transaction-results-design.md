# Transaction results

**Goal:** Every node answers "succeeded" or "failed" for every transaction that was applied, all nodes give the same answer, and a client can prove it.

**Why now:** A transaction that modifies only replicated objects runs on the holders of those objects alone. Every other node records a success without knowing (`internal/consensus/commit.go`, the branch that skips execution) and says so to clients. A call that names the objects it modifies only by domain name runs nowhere, and is recorded as a success too. The provable state design gives each transaction a status, and leaves these ones at "entrusted": this design says how "entrusted" becomes "succeeded" or "failed".

**Shared with another design.** The content hash design (`2026-12-26-content-hash-in-state-design.md`) needs the same statements, to write the new hash of each object in the state. It holds the rule that settles a call: who speaks, how many must agree, what happens when they do not. This design holds the numbers, the statement and its reading, what a client sees, and the call by domain name. The two are built as one piece of work.

## 1. What is known today, and by whom

| Transaction | Who runs it | Who knows how it ended |
|---|---|---|
| Creates an object, modifies nothing, or modifies at least one singleton (every payment) | Every node | Every node |
| Declared operations (transfer, delete, domains) | Applied by every node, without a pod | Every node |
| Refused before execution | Nobody | Every node |
| Modifies replicated objects only | The holders of those objects | Those holders |
| Names the objects it modifies by domain name only, and creates nothing | Nobody | There is nothing to know |

The fourth row is the subject of sections 3 to 8, the fifth of section 9.

A holder always has what it needs to run such a transaction, and all holders run it on the same input: every replicated object the transaction names travels with it, and the check at commit refuses the transaction otherwise. Two honest holders therefore never disagree, as long as the engine stops a pod at the same point on every machine. The gas budget ensures it for the system pod, the only one a node loads. The depth of recursion will need a limit of its own before a node loads others.

## 2. Scope

In scope: the number of a transaction, how a holder states a result, when it is read, what a vertex may carry, what a client sees, and the call by name.

Out of scope:

- **How a call is settled, and what a result changes**: the hash and the date of each object, the validators set aside, the repair of a damaged copy. All of it is in the content hash design. No fee, version or deposit depends on a result.
- **Handing a pod an object named by domain** (section 9).

## 3. Approaches

| | **Holders state results in their vertices** | A certificate per transaction | Every node runs everything |
|---|---|---|---|
| How | One record per transaction, in the next vertex of each holder | Holders sign the result with BLS, someone collects a quorum and submits the certificate | No more execution by holders only |
| Extra messages | none | a request to each holder and a second submission | none |
| Extra bytes, one transaction on one object | 42 bytes in the vertex of each of its holders: 800 with 19 | about 110 bytes, plus its transport | none |
| Extra work on every node, one transaction | reading these records under a signature already checked, and one more write of its status, about 40 µs | about 1.3 ms of signature checking, and the same write | the whole execution |
| When the result is known | about six rounds after the commit | after two more round trips and a commit | at the commit |
| Who must act | the holders, which produce vertices anyway | a client or a node that takes the trouble | nobody |

The third column gives up the property the network is built on: work goes to the holders of an object and not to everyone.

The second is what the network does to attest an object. There a client needs the proof before it can submit, so it does the collecting. Nobody has that reason to collect a result, and a certificate costs far more to check than records that travel under a signature every node has already checked.

**Chosen: the holders state results in their vertices.** The vertex is signed and ordered, so every node counts the same statements in the same order and reaches the same result at the same point of the log.

The 40 µs is what the provable state design measured for a changed leaf, and the 1.3 ms what one aggregated proof costs a node today.

## 4. What a holder states

### Numbers

An entrusted transaction takes a **number** when it runs: the next one, in the order in which transactions run. For one that waited in the line of the transaction line design, that is its turn, not the round that ordered it. The next number to give is shared state, so a transaction has the same number everywhere.

### The statement

A vertex carries at most one statement, in its body: a list of records, in increasing order of number.

| Field of a record | Size | Content |
|---|---|---|
| Number | 8 bytes | the transaction it speaks of |
| Count | 1 byte | how many objects follow. Zero means that the call failed |
| For each object | 1 + 32 bytes | its place in the call, and the hash of its new content |

A record is read only if the producer of the vertex was asked to speak for that transaction and these objects. The others are ignored.

The body hash of the header covers the statement. The header does not change, and a client that only checks headers sees no difference.

### What a producer covers

These rules are local. Breaking one can only cost the producer its own voice. The form of section 8 is another matter: a producer checks its own vertex as its peers do, so a malformed statement stops it from producing.

- **It states what it ran**, as recorded with the round that ran the transaction (section 6), and never recomputes it.
- **It speaks only of numbers given by rounds below the round of its vertex.** A producer may decide rounds between the moment it chooses the round of its vertex and the moment it writes it. A vertex of round R is never applied before round R, and rounds are applied in order, so with this rule every node has given the numbers before it reads the statement.
- **It states a number again if its vertex is still not applied five rounds later**, unless the call is settled. The same record twice counts once.
- **It starts with the lowest number it owes**, and what does not fit waits for the next vertex.
- **It says nothing of a call it does not know the result of.** The list names its numbers, so it can leave one out.

### Pace

An idle network slows down to two rounds per second, and a result needs about six rounds. The rule that decides whether a node is busy therefore gains two cases, and a result takes about 0.5 s instead of 3 s:

- the node has a result it can state now. Not one it owes and does not know, or it would never rest;
- a call is open: applied, and not settled yet.

This stops by itself, since results call for no other results.

## 5. How a result is reached

**A call is settled once all the voices of each object it modifies say the same**, as the content hash design defines them: as many validators as the object has copies, a silent one replaced, and a run by every node when two of them differ or when the call has been open for too long. Every call therefore ends as succeeded or failed. None stays unknown.

**A result is worth what the objects are worth.** Forging one takes all the voices of every object modified. A payment never depends on any of this.

### When it is written

Statements are read when the vertex that carries them is applied, before its transactions. Every node has by then numbered what an honest statement speaks of (section 4). Vertices are applied by round, then by hash, so two vertices of one producer are read in the same order everywhere.

The status of the transaction then changes from entrusted to succeeded or failed, on every node in the same round. It never changes again.

## 6. The shared state

What is being counted decides future results, so it belongs to the state every node signs and to what a joining node receives. This design adds one entry to the record of the provable state, **the next number**. The open calls, with their voices and what each one stated, are an entry of the content hash design.

**Why not in the leaf of the transaction:** each statement would then rehash a branch of the tree, several times 40 µs for a value that lives less than a second.

Beside the shared state, a node keeps **the results it obtained itself**, hashes included. They are written in the same batch as the round that ran the transaction, and kept until the call is settled. They are local: they stay out of the record, the root and what a joining node receives.

## 7. When things go wrong

| Case | What happens |
|---|---|
| A node restarts | The results it obtained are on disk with the round, so it states the same thing as before. If it signed a statement and forgot having done so, it states it again, identical, and the second one is ignored |
| A node catches up | It applies the rounds it missed, runs the transactions entrusted to it, and reads the statements of the others along the way. By the time it reaches the last round, most are settled. It states what is still open |
| A node adopts a state | It receives the open calls with what was stated so far, proven by the state root, and their inputs. It runs those it is a voice of, and speaks like the others |
| The epoch changes | The voices of an open call do not change. The last vertices of a validator that left, applied after the boundary, are read like any other |

**Holders that disagree.** Two honest ones never do, so a disagreement means a lying holder, or one whose copy or software is damaged. The content hash design settles it and sets aside whoever was wrong. An event names them on every node running at that time (section 10), themselves included, which is how an operator learns that a copy is damaged.

## 8. A producer that lies or sends garbage

**What the bytes alone decide.** A vertex is refused at reception when its statement breaks one of these, and the answer is the same on every node at any time:

- numbers go up without repeating;
- within a record, places go up without repeating, and a transaction names at most 40 objects;
- a statement holds at most 4,096 hashes and 4,096 records, and exactly the bytes they take;
- a statement with nothing to say is absent, not empty.

**What depends on the state is never a reason to refuse.** Two nodes at different points of the log would judge the same vertex differently, and the chain would stop. Such content is ignored when it is applied: a number not given yet or settled, a transaction or an object the producer was not asked to speak for, a place that names no object the call modifies, a number it already stated.

| Attack | Effect |
|---|---|
| Garbage in the field | 172 KB per vertex at most, under half of what it may weigh, and as much less room for its transactions |
| A wrong result | A run by every node, and the liar set aside |
| Two vertices in one round with opposite statements | the first one applied counts, on every node alike |
| Silence | The voice is replaced, and set aside |
| A statement about the future | ignored, and it cannot be claimed back: the number must be stated again once given |
| Keeping the network busy with empty statements | the same as with worthless transactions, which the pace rule already accepts |

### What it weighs in a vertex

A call on one object costs 42 bytes in the vertex of each of its voices, 800 in all with 19 copies, whatever the number of validators. The limit on the gas of a round bounds the rest: with 100 validators, about 40 calls per round make 32 KB of statements in all, 0.3 KB per vertex.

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

**Clients.** The status of a transaction is one of: refused, succeeded, failed, or not known. "Not known" lasts about six rounds for a transaction entrusted to holders, and at most a little over a hundred when many of them are silent. During that time a node may ask the holders, as the node queries design does, and says that the answer comes from them. Once the result is final it comes from the node's own state, and the same request that proves a payment proves it.

**Events.**

- **Breaking:** `tx.committed` no longer carries `success` for a transaction entrusted to holders. Today it says `true` on the nodes that do not know, and `execution_error` is reported by the holders only. The `status` attribute that the provable state adds says "entrusted".
- New: `tx.settled`, with the transaction, the round, `success`, and how it was settled: by the voices, or by every node. On every node.
- New: `tx.result.contradicted`, with the transaction, the holder that was wrong and the vertex that carried its statement.

**Formats.** The vertex body gains the statement. The record gains the next number. No network runs, so nothing is migrated.

**Whitepaper.** The passages of section 9 above; section 5, what a vertex carries; section 7, the life of a transaction gains the result; section 8, who runs what and who knows; section 12, what a result is worth; section 14 on incorrect execution, which can now be seen. `test/TESTING.md`: the events, and the paragraph on `execution_error`.

## 11. What it needs from other work

| Work | What this design needs |
|---|---|
| Provable state | The status in the leaf of a transaction and the record. A transaction forgotten one epoch after its last. The family of a node's own results declared as local, and dropped when a state is adopted |
| Transaction lifetime (#40) | The key of a remembered transaction |
| Content hash in the state | The rule that settles a call, the voices, the open calls in the record. Built with this design, as one piece of work |
| Transaction line | The turn at which a transaction runs and takes its number |
| Three-round commit | The field in the body, with the one change of the vertex format it already plans; where a vertex is applied, one reading of its statement before its transactions; the pace rule of section 4 |
| Structural checks of outside bytes (#27) | The description of the new table, without which every node refuses the vertices that carry it |
| Node queries | The second field of its answer says "every node" once the result is final |

It is built after the record exists. Built before, it would need a snapshot format of its own, thrown away afterwards.

## 12. Tests

The rule that settles a call has its tests in the content hash design. Here:

- **The defect:** a pod fails on a replicated object. Every node says "failed", a node that holds nothing included. It fails on today's code.
- **Same everywhere:** the nodes of a network settle each transaction in the same round, with the same record and the same root, whatever order the vertices arrive in.
- **One voice:** the same statement twice, two opposite statements in two vertices, two vertices in one round, a statement by a validator that was not asked, a statement about a number not given yet, then given.
- **Late decision:** a producer that decides rounds while it builds its vertex speaks of none of their transactions, and states them in the next one.
- **Numbers:** transactions that wait in line take theirs at their turn, the same on every node, after a restart and after joining.
- **Pace:** on an idle network, a result is known at the busy pace, and the network rests afterwards.
- **Restart:** a node killed between the run of a transaction and its next vertex states the same result. A node killed after signing it states nothing different.
- **Catching up and joining:** a node that joins with calls open settles them in the same round as the others.
- **Events:** a holder that was wrong is named once per transaction, on every node, even if it repeats itself.
- **Garbage:** each rule of section 8 broken one at a time is refused at reception; random numbers, places and hashes in a well-formed statement change nothing. The time to read the worst statement is measured.
- **By name:** a call that creates nothing and names an object by domain, alone or beside others, to modify or to read, is refused at submission with its reason, and reaches no other node. Placed in a vertex by a faulty validator, it is discarded everywhere before its signatures are looked at, costs its sender nothing and leaves the object usable. Creating under a named object still works.
- **On a cluster:** a scenario with an object on three of five nodes, a pod that fails and one that succeeds, asked to every node; a holder stopped, then restarted, and the object used again.

## 13. What stays open

- **Why a transaction failed** stays with the holders. The network knows that it failed, not the error code.
