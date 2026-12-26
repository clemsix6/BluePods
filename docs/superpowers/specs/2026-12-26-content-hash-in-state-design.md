# The content hash in the state

**Goal:** Every node knows the hash of what every object contains, even the objects it does not hold. A copy is checked by hashing it, whoever gives it, and the grouped signatures of holders disappear.

**Why now:** A transaction that touches a replicated object carries a proof: a BLS signature shared by 67 % of its holders. That proof rests on an elliptic curve, no post-quantum signature merges the same way, and it is the most expensive thing a node checks. It also makes 67 % of the holders the masters of the object, and lets a third of them freeze it. No public network runs, so the formats can still change.

## 1. What changes

| | Today | With this design |
|---|---|---|
| To use an object | Collect the signatures of 67 % of its holders | Get one copy, from anyone |
| To check it, per object, on every node | 0.8 to 1.1 ms | 6 µs for 4 KB |
| To forge it | 67 % of its holders | Every validator that vouches for the change, as many as it has copies |
| To freeze it | A third of its holders | Not possible for good. A silent validator delays a change by one to four seconds |
| Result of a call | Known to the holders | Known to every node, always (section 7) |
| Curve needed | BLS12-381 | None |

What it costs: a change is final about 0.7 s after it is applied, on a worldwide network, and nodes that do not hold an object sometimes run a call on it.

This design builds on three others: the provable state (`2026-12-26-provable-state-design.md`), whose leaf already has room for the hash, and the transaction results (`2026-12-26-transaction-results-design.md`), whose statements it extends, and the transaction line (`2026-12-26-transaction-line-design.md`), where a transaction waits. It changes the second, as section 7 lists.

## 2. Approaches

| | What it trades off |
|---|---|
| **As many validators as copies all state the new hash. A silent one is replaced by two others, a contradiction makes every node run the call** (chosen) | Validators that miss their turn must be remembered for a while |
| Same, but silence also makes every node run the call | One rule less. A crash then makes everyone run hundreds of calls, and hostile validators can keep that queue full |
| 67 % of the holders state it, then a delay for objections | Safe only if honest holders cannot be cut off for the length of the delay, about a second |
| 67 % of the holders state it | The simplest. Keeps both weaknesses of today |
| Post-quantum signatures of the holders in each transaction | 21 signatures of 2,420 bytes per object at thirty copies |
| The client states the result it expects, the holders confirm | A pod can read the time of the round, which the client cannot know. Every wallet would have to run pods |
| Silence means that the call failed | Four holders of ten would choose which calls succeed |

The chosen rule works because **anyone can run the call**. A call entrusted to holders receives the transaction, the objects it carries, the time of the round, and nothing else. Two nodes that run it get the same result, whether they hold the objects or not, today or a hundred rounds later.

## 3. The hash of an object

The leaf of a replicated object holds the hash of its kind and its content, as the provable state design defines it. That design sets it to zero for good once a pod has modified the object. Here it goes to zero while a change is being settled, and is filled again.

| What happens | The hash |
|---|---|
| A pod creates the object, or modifies it in a call that every node runs | Known at once, no statement needed |
| A call entrusted to holders modifies it | Zero until the call is settled, then the new hash |
| That call fails | The previous hash comes back |
| Transfer, change of parent, deposit | Unchanged. The leaf covers these fields apart |
| Deletion | The leaf goes. Only a declared operation or a call that every node runs can delete |

**A transaction carries the kind and the content of each replicated object it names, and nothing else about it.** Every other field comes from the state of the node: version, owner, parent, deposit, dates.

**The two dates of a replicated object move from its body to its tracking entry and its leaf**, 16 bytes, where every node can write them and the state root proves them. After a call that succeeds, every object it may modify takes the time of the round that applied it, whether the pod returned it or not. The object dates design only dates those that are returned, which a node that did not run the call cannot know. Objects held by all and stake positions keep their dates in the body, which the hash of their leaf covers.

**The sender signs the hash.** The reference to a replicated object gains it, beside the version. This does two things:

- Any node can check the bodies a transaction carries by reading the transaction alone. It does so before passing it on or putting it in a vertex. If a faulty producer includes a wrong body anyway, that transaction alone is skipped at commit, at no charge, and the good one can still come. The vertex is never refused for it: producers would otherwise be at the mercy of what clients send them.
- A transaction can be sent on top of a change that is not settled yet, and applies only if that change ended as its sender expected (section 5).

A hash that is not the one in the state is treated like a wrong version.

## 4. How a change is settled

### The voices

When an entrusted call is applied, each object it modifies gets its **voices**: the first validators in the order of that object, as many as it has copies. The design of the draw gives this order, over all the validators. In normal times these are its holders. Each one runs the call and states the outcome in its next vertex: failed, or succeeded with the new hash of each object it speaks for, named by its place in the call. A validator that becomes a voice for one more object of the same call speaks again for that one.

**A validator that is set aside (below) is skipped, and one more voice is asked for each one skipped.** With 19 copies and two of them set aside, 21 voices are needed, taken from the first 23 validators. Without that extra voice, an attacker would disconnect the few honest validators placed before their own, object by object.

### The rule

- **All the voices say the same: settled**, in the round where the last one is applied.
- **A voice is still missing after twenty rounds: it is set aside.** In every open call it has not answered yet, two others replace it at once. What it already stated elsewhere still counts.
- **Two voices differ: every node runs the call**, and its own result settles it. Those that were wrong are set aside, and replaced in the other open calls, where what they stated no longer counts. The voices that had not spoken yet are not judged.

Missing voices are judged at the end of the round, once every statement it brings has been read, so the order of the vertices does not matter.

No result ever rests on a delay. Cutting an honest voice off the network costs the attacker one more hostile voice.

**Where the twenty rounds start.** A voice is called in the round where it has room to run the call. The twenty rounds start at the first one where the applied vertices show, by the frontier in their headers, that validators with two thirds of the stake have applied the round that called it. Rounds can be decided in bursts after a hard moment, and twenty of them can then pass at once, before anybody could speak. In simulation, with up to a third of hostile validators delaying their turns as leaders, the last honest voice came at most six rounds after that start, over 123,000 changes. The rest is room for a node that pauses. Too short a wait would only cost useless work, never a wrong result.

**A statement is sent again** if its vertex is still not applied five rounds later.

**One run by everyone per round**, the oldest first. A liar can cause one: its other statements then fall by themselves. Replacements and runs by everyone use the room that the transaction line design keeps for catching up, inside the limit of the round. Payments never wait for them.

**Every node runs the call from the start**, and its hash is known at once, in two cases: the holders of the object are not drawn yet, or too few validators are left to give all the voices. The second takes about four validators in ten set aside, or a network hardly larger than the number of copies.

### Validators set aside

A validator that missed a statement, or made a wrong one, is set aside for **10,000 rounds**: about ten minutes under load, an hour and a half at rest. It comes back after that, once a vertex it made in the meantime is applied. An old one that arrives late does not count.

It keeps its objects, its place in consensus and its right to propose. **It earns nothing while it is set aside**, and its stake is untouched.

- **A crash is noticed once**, by the calls of about twenty-four rounds. After that, nobody waits for the dead machine.
- **What it does not earn goes to the others**, by the usual sharing: the rounds it spends set aside do not count in its liveness. They still count in the choice of leaders.
- **A restart or a faulty memory** costs its owner those minutes of income. Restarting four validators in ten within ten minutes makes every node run every call until they are back, so updates are better spread out. A node that often pauses for more than half a second is of no use as a voice, and ends up set aside most of the time.
- **Going silent on purpose** loses nearly all the income, for a poor result. If a fifth of the validators do it for ever, each as soon as it is called again, 1.6 % of the calls take twenty rounds instead of six. If a third do, 3.8 %. With 1,000 rounds instead of 10,000, it would be 13 % and 33 %.

### A call that cannot be run

- **A pod the network does not know is refused at commit**, before any voice is called. The record of the state holds the list of known pods, today the system pod alone. Without it, a call to a pod nobody has would silence every voice, then stop every node.
- **What the pod does wrong is a failed call**: a trap, no gas left, no memory left, an output that breaks the rules. Every node sees the same.
- **What the node does wrong is never a failed call**: a known pod it could not load, a module that does not start, a full disk. The node says nothing. If every node has to run the call, it stops, as it would for a payment it cannot apply. Today both come out as a failed call.

**Pods must behave the same on every processor.** Holders that disagree because of their engine used to freeze one object. From now on, the smaller group of nodes stops, and the network with them if they weigh more than a third of the stake. This is already true today of every call that creates an object. The system pod, the only one a node loads, uses no floating point and no recursion, except one level in its allocator (checked on the compiled pod). **No other pod may be loaded before checks at deployment** refuse floating point, count the depth of recursion in the instrumented code, and bound variables and tables.

### Who pays

The sender pays once, at the usual price, whoever ends up running the call. The rest falls on the network: two more runs per missing voice, one run by everyone per liar.

### What an outage does

Simulated with 100 validators, 100 calls per second and 19 copies. A call is settled in six rounds in normal times.

| Validators that stop at once | Slowest call | Same, worldwide | Afterwards, validators that run each call |
|---|---|---|---|
| 1 | 30 rounds | 3.4 s | 19.2 |
| 5 | 30 rounds | 3.4 s | 20.0 |
| 20 | 32 rounds | 3.6 s | 25.2 |
| 33 | 32 rounds | 3.6 s | 36.0 |

If every validator already works at its limit, replacements wait for room, and the slowest call takes about twice as long with 20 stopped, two and a half times with 33 (calculated). At 50 ms per round, half of these times. Only the calls sent in the second or two around the outage are slowed. On a quiet network, dead validators are found out one after the other, and the slowest call took 54 rounds. Thirty-three is the most that consensus itself survives.

### How solid it is

How many objects an attacker could rewrite, among 100 million. The attacker sees the order of the voices of each object, and may disconnect any honest validator, as many as they like.

| Validators | Hostile | 13 copies | 19 copies |
|---|---|---|---|
| 100 | a fifth | 0.003 | none |
| 100 | a third | 182 | 0.02 |
| 200 | a third | 1,470 | 2 |
| 1,000 | a fifth | 0.9 | none |
| 1,000 | a quarter | 41 | 0.03 |
| 1,000 | a third | 8,250 | 83 |

With 19 copies, objects hold up to a quarter of hostile validators whatever the size of the network, and nearly up to a third, where consensus itself gives way. The minimum is in the network file, so a very large network can raise it: with 1,000 validators, 27 copies bring the last line to 0.1.

This holds only if nobody can choose which validators an object falls on. That is the work of the design of the draw.

## 5. Two changes in a row

A game needs the next move before the previous one is settled. The next player gets the new content from any holder as soon as the first change is applied, signs its hash, and sends.

**A transaction that names an object being settled waits for it**, in the line of the transaction line design. That design holds the rules of the line: paid on entry, bounded in work for each validator, kept in order behind whatever modifies the same object, and every check on the state made again when its turn comes. This design adds one reason to wait, and its rules:

- **It enters only if it names the version the object has now**, the one the change being settled gave it. If that change is itself still in line, the version does not exist yet: a node asked for the object says that it is busy.
- **It runs once nothing it names is being settled, and there is room for it.** Hashes are checked then. If one is not what its sender signed, the transaction is refused and the fee is kept, since its sender chose to bet on it.
- **An object it only reads is checked and frozen in the round that settles it**, even if the transaction still waits for something else. A later transaction that modifies this object neither waits for it nor makes it fail.
- **It sees the time of the round that runs it.** An application that sets a deadline must leave a few seconds of margin, since a silent voice can hold the previous change that long.

The gas of a call is counted for its voices, a replacement included.

| Between two changes of the same object, worldwide | Average | 99 % under |
|---|---|---|
| Today | 0.58 s | 0.80 s |
| **The second one waits in line** (chosen) | 0.66 s | 0.90 s |
| The node keeps it until the first one is settled | 1.12 s | 1.40 s |

If the holder lied about the new content, or if the first call failed, the second one is refused, and its sender starts again from the true content.

## 6. What must be kept, and special cases

**To run a call later, a node keeps its input** until the call is settled, written with the round that applied it: the transaction, the objects as they were with all their fields, and the time of the round. It does not depend on the vertices, nor on how long they are kept. The pod is named by the hash of its code, so its version cannot change in between; a node does not unload a pod while a call to it is open.

**The record of the provable state** holds, for each open call: its number and key, its round, the hash of its input, and for each object the previous hash, its voices, when each was called, and what it stated. It also holds the validators set aside and the known pods. One entry per round that has open calls is enough.

| Case | What happens |
|---|---|
| A node joins through a cut taken while calls are open | Their inputs belong to what a cut keeps, so any peer that serves the cut has them. The record has their hashes, so one answer is enough. The node can then run them and speak like the others |
| A node restarts | Its own results were written with the round. It states the same thing as before |
| The holders change at an epoch boundary | The voices do not. New holders get the body from any single node that has it, once it is settled |
| A voice leaves the network | It is missing, and replaced |
| A voice does not hold the object | It keeps the new content until the end of the next epoch, for the holders that come back and for the new ones. Otherwise an object whose holders are all down would lose its last change |
| A holder finds that its copy does not match the state | It asks for a good one, and says so. Any copy that matches will do, even the one its owner kept |
| All the holders lose an object | Anyone who still has its content can put it in a transaction. Today it is lost as soon as a third of them do |
| An idle network | It keeps its busy pace while a call is open, so that nothing waits for half-second rounds |

**Private networks** (roadmap). They gain the most from the hash: any node can check a copy without being allowed to read it. They lose part of the rest, since only their members can run their calls: voices and their replacements come from the members alone, "everyone" becomes "every member", and the nodes outside have to take the word of two thirds of them. The hash of a content that can be guessed gives it away, so it must cover the encrypted content, or a secret added to it.

## 7. What it changes in the transaction results design

That design is approved. These points change, and its approval has to be given again:

| Section | Approved | Here |
|---|---|---|
| 4, the statement | A range of numbers and one bit each. Sent again after 50 rounds | A list: number, then the new hash of each object it speaks for, or nothing if the call failed. 42 bytes for one object. Sent again after 5 rounds |
| 5, the threshold | 67 % of the holders of each object | All the voices of each object |
| 6, the shared state | Slices of a fiftieth of an epoch, for calls left open for up to two epochs | One entry per round, for some tens of rounds at most |
| 6 and 7, closed results | Kept in memory, or on disk until the epoch closes, because a later statement may cross them | Not needed, since the list names its numbers |
| 7, no quorum | After two epochs, the result stays unknown for good | Never happens. Every applied transaction ends as succeeded or failed |
| 7, a node that adopts a state | Says nothing about open calls | Can run them |
| 2, consequences | A result only informs | It fills the hash of the object and its date, and may set a validator aside |
| 10, events | `tx.unsettled` | Gone. `tx.settled` says how: by the voices, or by everyone |

What stays: the numbers, the statement in the vertex and its reading before the transactions of that vertex, the pace rule, and all of section 9 on calls by domain name.

## 8. Formats touched

| Format | Change |
|---|---|
| Reference to an object, in a transaction | Gains the content hash, for a replicated object. Signed by the sender |
| Transaction as carried in a vertex | Loses the proofs and the attestation epoch. Each body is reduced to its kind and its content |
| Vertex body | The statement: one record per call, in increasing order of number. Number (8 bytes), count (1 byte), then for each object its place in the call (1 byte) and its new hash. A count of zero means that the call failed. At most 4,096 hashes per vertex, a third of its size |
| Leaf of a replicated object | Gains the two dates. The hash is filled again after each change |
| Tracking entry | Keeps the hash for the whole life of the object, and gains the two dates |
| Body of a replicated object | Loses the two dates. Those held by all and stake positions keep them |
| Record of the state | Open calls, validators set aside, known pods |
| Validator member and registration | Lose the BLS key and its proof of possession |
| Messages | The requests for object signatures go. One request for the inputs of open calls |

The vertex header does not change.

What goes with BLS: `internal/aggregation`, the signing half of `internal/attest`, the collection of signatures in `pkg/daemon`, the proof of possession at registration and at genesis, and the `blst` dependency.

## 9. What it weighs

Measured on one core of an Apple M3 Max under load, best of 25 runs, or computed from the figures of the protocol constants design.

| For one 4 KB object modified | With proofs, 30 copies | With the hash, 19 copies |
|---|---|---|
| Work on a node that holds nothing | 1.3 ms | 0.13 ms |
| Bytes for proofs and statements, three copies of the transaction | 540 | 890 |
| Same for an object that is only read | 540 | 96 |
| Keeping a gigabyte for a year | 33 USD | 26 USD |

Thirty is what the protocol constants design needs with proofs, where a hostile 67 % of the holders is enough. Every node keeps 32 bytes more per object, included in the last line.

## 10. Order

All the formats of section 8 come before the first public network. The provable state and its record come first, then this design and the transaction results as one piece of work. Building the results as approved, then this, would build the counting twice. The checks on pods at deployment (section 4) come before any pod other than the system pod.

Can wait, without touching a format that exists: private spot checks, where a node runs a few calls picked at random in secret and may contradict their voices. They would catch voices that are all hostile. They need one more list in the vertex.

## 11. Tests

- **Rule:** for 1, 3, 13 and 19 copies, one voice missing settles nothing, and the last one settles. A result by voices and a result by everyone give the same state root.
- **Forgery:** all the voices but one state the same false hash: the true one is written, they are set aside, and their other statements are dropped. Honest voices disconnected before a hostile one: one more voice is asked for each.
- **Clock:** thirty rounds decided in one go set nobody aside, with as many objects to state as the gas allows.
- **Outage:** a third of the validators stop at once: every call ends within the simulated time, then none waits. They are called again after their return. Half of them set aside: every node runs everything, and it ends when they return.
- **Liar:** false statements on every call of a round cause one run by everyone. Payments are not delayed.
- **Income:** a validator set aside earns nothing for those rounds, and the supply stays exact.
- **Cannot run:** a call to an unknown pod is refused everywhere, and no voice is set aside. A trap is a failed call on every node. A node whose engine does not start states nothing.
- **Replaced for another object:** a voice of one object called later for another one of the same call: both statements count, and nobody is named a liar.
- **Set aside:** several in one round, whatever the order of their vertices. An old vertex of a dead machine applied late does not call it back.
- **System pod:** its compiled code has no floating point instruction, and no call cycle other than that of its allocator.
- **In line:** a second change sent on an unsettled one applies when the first ends as expected, and is refused, and charged, when it fails or gives another content. One that waits for two objects. One that reads an object being settled, modified by another right after. A parent given away while the transaction waits.
- **Bodies:** a swapped body is not passed on. In a vertex, it is skipped alone and the vertex counts. A signed hash that is not the one in the state ends like a wrong version.
- **Dates:** a call that succeeds and returns nothing dates the object on every node alike.
- **Input:** the owner of an object that is only read changes it while the call is open: a late run still uses the old content.
- **Joining and returning:** through a cut with open calls and transactions in line, with a peer that gives a wrong input. A node killed between running and stating.
- **Boundary:** a call applied in the last round of an epoch, with a voice that leaves, and holders that change.
- **On a cluster of ten, with three copies:** one holder left alive, and the object still changes. All three down: the object changes, and they get its content when they return. A holder with a damaged copy repairs it.

## 12. Observable changes

- **Clients:** no more collecting of signatures. A wallet asks one node for an object, checks it against the state, signs. Every transaction ends as succeeded or failed.
- **Breaking, formats and messages:** section 8.
- **Events:** `validator.set_aside`, with the reason and the call that proves it. `tx.settled` gains how it was settled. `tx.result.contradicted` stays. `tx.unsettled` is never added.
- **Documents of record**, in the same work as the code. Whitepaper: section 1 on dual security, section 2 on singletons and proofs, section 5 on what a vertex carries, section 6 as a whole, section 7 on submission, checks at commit and holder changes, section 8 on who runs what, section 10 on registration and rewards, section 11 on joining, section 12 on object security, section 14 on collection and latency. `test/TESTING.md`: events and scenarios.

## 13. Decisions

Decided:

- **19 copies at least.** 5 USD a year more per gigabyte than with 13, for a network that will hold millions of objects (section 4). An application that wants more asks for more, for its own objects.
- **A validator set aside loses its income, never its stake.** A restart or a faulty memory is forgiven, and a lie never succeeds unless all the voices lie.
- **A second change is sent at once and waits in line**, 0.7 s after the first instead of 1.1 s.
- **One line for transactions that wait**, held by the transaction line design.

Waiting for the supervisor: the principle, and the changes of section 7 to a design already approved.
