# Node queries and live feed

**Goal:** A node answers every question a public explorer asks about the recent life of the network, and announces what happens as it happens. The same questions and the same feed serve a web page, `bpctl` and the Go client.

**Why now:** The three interfaces (explorer, node dashboard, wallet) are designed, and a node already holds almost everything the explorer shows. What is missing is a way to ask for it. Today a client can neither list the last rounds, nor open a transaction, nor hear about anything it did not ask for.

**Guiding principle:** Reading never slows consensus, and an answer never claims more than the node knows.

---

## 1. Today

- **No list and no feed.** A client asks one question per stream. Nothing lists recent rounds or transactions, and the node never speaks first.
- **A transaction cannot be found.** Its body sits in a vertex, and nothing maps its hash to that vertex. A node only remembers a state and a reason, for 2,000 rounds.
- **A failed transaction is reported as a success.** When a transaction modifies only replicated objects, only their holders run the pod. Every other node records a success without running it (`internal/consensus/commit.go:837`), and tells clients so.
- **`Status` waits for the commit loop.** It takes the commit lock twice, and it reports the next round to decide as the last one decided.
- **Forgetting old statuses rereads all of them** at each transaction (`cmd/node/txstatus.go:86`): 0.54 ms with 100,000 statuses, measured. At the pace of `main` this fills one core near 450 transactions per second, by calculation, and the commit loop then waits for it.
- **Reading rounds from disk is expensive.** One round of 100 validators is 0.9 to 1.6 MB, measured. The forty rounds of a home page would cost 36 to 65 MB per visitor.

## 2. Scope

In scope:

| Page | What it can show |
|---|---|
| Home | Round, epoch, transactions per second, live objects, validators and their stake, the last forty rounds, the last transactions, a curve of the last fifteen minutes |
| A round | Who signed it and with what share of the stake, what each validator carried, its transactions, the round that made it final, the time observed until then |
| A transaction | Function or operations, sender, payer, fee, objects and versions, the holders that attested them, its round, its outcome and the reason of a refusal |
| An object | What `GetObject`, `ListChildren` and the holder computation already give |
| A validator | Own and delegated stake, address, presence over the recent rounds |
| A name | What `DomainResolve` already gives: object, owner and expiry, with a proof |
| Search | What a 32-byte identifier is |

Out of scope, in the order they should follow:

1. **History.** Curves over 24 hours, "since yesterday", past versions of an object, the story of a name, rewards per epoch, balances before and after a transaction. It is a separate database an operator turns on, with its own format on disk, so it gets its own spec. It copies each round as it is decided, and says which rounds it does not have.
2. **A key and the wallet.** Coins, objects, names and stake of a key wait for object kinds (#19), the provable state and the confidentiality direction. No request here answers "everything this key did".
3. **The owner's measurements.** Disk, memory, alerts, restart, leave. They go through a separate local door, never through the public one.

It would be a failure, even if everything else worked, that:

- a reader, slow or hostile, could delay a commit;
- a node announced a success it neither saw nor obtained from enough holders;
- a validator kept a record on disk that grows for the explorer.

**What users will notice:** a link to a transaction shows its details for a limited time: about 1 hour 20 on a quiet network, 8 minutes at full pace, and 3 minutes at 1,000 transactions per second. Section 6 says what remains afterwards.

## 3. Approaches

| Approach | What it trades off |
|---|---|
| **A bounded window in memory, on every node** (chosen) | Any node can answer, no record is added to the disk, and the cost of a page does not depend on the size of a round. The window starts empty after a restart |
| Reading rounds from disk at each request | No new structure, but tens of megabytes per visitor, and a verdict is not in the vertex |
| A separate indexing service | Nothing in the node, but one more server between the page and the network, which the project rules out |

## 4. When a round is final

The screens need one exact definition.

A committed anchor applies its causal history, which holds rounds below its own. It does not contain the other vertices of its own round. So:

- **A transaction** is final when the batch that applies it is committed. It is then final **with** the round of that anchor, which is above or equal to the round of its vertex.
- **A round** is final when the first anchor above it commits. This holds whether the round's own anchor was committed or skipped.

Holding two thirds of the stake does not make a round final. A late vertex can still join a final round, so the number of its signers can grow.

## 5. The window

### What it holds

- **Rounds:** for each round, its producers, how many transactions each vertex carries and when it arrived, the share of stake that signed, the decision, the round it became final with, its time, and how many of its transactions were executed or refused. "Executed" claims no success: it is the only count that is the same on every node.
- **Transactions:** for each one, its vertex and position, its round and the round it became final with, sender, payer, whether it calls the system pod, function or operation kinds, first modified object, fee, number of objects created, outcome and reason, and 64 bytes that let a list describe it in words: the start of its arguments, or the detail of its first declared operation.
- **Submissions:** the hash of each transaction this node received and has not seen decided.
- **A curve:** thirty points of thirty seconds, each with rounds, transactions executed, transactions refused and median time to final. It has its own fixed storage, so it covers fifteen minutes whatever the pace.

The number of transactions of a round is known once it is final, and may still rise a little: a vertex that arrives late joins its round, and the feed announces the round again. **A decided transaction never changes.** Several vertices carry copies of the same transaction, so adding up what they carry would count it many times.

### Bounds

- **10,000 rounds, and 64 MB.** The byte limit comes first. Dropping always starts with the oldest round and takes everything filed under it, so it costs what it drops and never a pass over the rest.
- **Never older than the vertices.** The body of a transaction is read from its vertex, so the window starts at the oldest round the node still has if that is more recent. An operator may keep fewer rounds, and a node that just joined has only those since its starting point.

| Case, 100 validators | Memory | Reach |
|---|---|---|
| 100 transactions per second, 20 rounds per second | about 25 MB | 8 minutes |
| Idle, 2 rounds per second | about 7 MB | 1 hour 20 |
| 1,000 transactions per second | 64 MB, the limit | about 3 minutes |

These figures are calculated, with about 330 bytes per transaction and 700 per round: a smaller transaction entry measured 190 bytes, and the object, the payer and the arguments are added here.

### How it is fed

- **Vertices** are recorded when they are stored, by the goroutine that stores them.
- **Decisions** come from the stream the commit loop already feeds. It carries one message per decided round instead of one per transaction, sent after the round is written. A crash can lose the last rounds, and the node then decides them again, the same way.
- **One reader** consumes that stream. It does no disk access and waits for no client.
- **One lock** protects the window. It is held for a fixed amount of work: one insertion, one lookup, or the copy of one page of references to records that no longer change. Answers are encoded outside it.

The window replaces the status index and the counters of `cmd/node/stats.go`. The terminal dashboard reads it too, so a figure has one source.

After a restart the window is empty. Every answer gives the round it starts at.

## 6. What a node says about a transaction

| State | Meaning |
|---|---|
| Unknown | This node has never seen it, or no longer remembers it |
| Pending | Received here and not decided. If a copy of it was refused, the reason of that refusal comes along |
| Decided | This network will never apply this hash again. The outcome follows |

A decided transaction always comes with an outcome, in a list, in the feed and on its own page:

| Outcome | Meaning |
|---|---|
| Refused | Before execution: version conflict, fee, owner, declared operation, registration, stake |
| Succeeded | Applied |
| Failed | The pod failed: its changes are discarded and the fee is kept. The objects it named still move to their next version |
| Not known | With one reason: the holders are being asked, too few answered, they disagree, or it is no longer remembered. A screen shows the reason |

A second field says where the outcome comes from: **every node**, or **holders**, with the keys of those that agree. The first field keeps its meaning whatever the second one says. Separate work will make every node learn every outcome; on that day only the second field changes, and no screen does.

**Who knows the outcome follows a rule every node applies alike.** Every node executes a transaction that creates an object, modifies none, or modifies at least one object everyone holds, and every node applies declared operations. A payment is always in that case. Any other transaction is entrusted to the holders of the objects it modifies, and a node that did not execute it asks them. It never says success by default.

**A refused copy is not a refused transaction.** A malformed shape, a bad proof or a bad signature is found before the network remembers the hash, and anyone can wrap a transaction badly or put a known hash on a forged one. An expired copy is treated the same way, because it proves nothing about an earlier one: anyone can send an old, successful transaction again after its last epoch. Such copies never appear in a list or in the feed. A success is never replaced by a later copy.

### Asking the holders

- **Whom.** The holders of the modified object that has the most of them.
- **How many.** The node retains an outcome once `n - quorum + 1` of the `n` holders give the same one, where `quorum` is the attestation threshold of the object: 4 of 10, or 17 of 50. It never settles for one when the object has two holders or more, which the formula alone would allow with three. As long as fewer than that many holders lie, at least one of those that agree is honest, and all honest holders have the same outcome. It asks that many at first, and the others if some do not answer within two seconds or disagree.
- **When.** Only for a transaction the node is about to show: on its page, in a list, or described in a feed someone reads. A node nobody reads asks nothing.
- **At what price.** One message carries up to 100 hashes, and a node sends each holder at most two of them per second. A holder answers from its own window, by one lookup per hash, and never asks further. The window keeps what was learned, so a page opened a hundred times costs one question. An outcome that stayed unknown is asked for again when someone looks, at most every ten seconds.
- **What the reader sees.** The page of a transaction waits for the answer. A list and the feed do not: the outcome starts as not known, being asked, and the feed announces it when it arrives, usually within a second.

**What this answer is worth.** The node believed several holders, so one lying holder cannot change the outcome, except for an object that has only one. The client believes the node: it holds no proof that the holders said so. The library says it in those words. The question the node puts to a holder is open to anyone, so a client that wants to can put it to the holders itself. The library does not do it in this version, since a payment is never in that case.

**What a client can check by itself:** that the transaction is the one its sender signed, and which holders attested the objects it names. Once the provable state records an outcome per transaction, it can also prove the outcome of every transaction that every node executed or refused, a payment included. The request that gives this proof is specified with the browser entry, beside the proof of an object.

### After the window

The node still has the set of executed transactions, which remembers each one until its last epoch, and one epoch more with the provable state, and which will record its outcome (accepted for the provable state). It then answers with the outcome, without details. Two limits remain:

- until that record exists, it only says that the transaction was decided;
- for a transaction entrusted to holders, the record says no more than that. Its outcome is lost once the window has passed, until every node learns every outcome.

History brings the details back.

## 7. Requests

The format stays the one of `internal/network`: one stream per request, a length, a tag, fixed fields. Each answer carries the last decided round it was read at. Every list has a maximum and a continuation.

| Request | Answer | Maximum |
|---|---|---|
| `Status` | Section 8 | one record |
| `ListNodes(after key)` | Each registered validator: key, address, own stake, delegated stake, voting weight, jailed or not, in the committee or not, last round signed, rounds signed and rounds decided over the window | 256 |
| `ListRounds(before round)` | The rounds of the window, latest first | 64 |
| `GetRound(round)` | The same record, with the hash of each vertex | one round |
| `ListTransactions(before position)`, `ListTransactions(of round)` | The transactions of the window, latest first | 100 |
| `GetOutcomes(hashes)` | For each transaction, the outcome if this node executed it. Never forwarded | 100 |
| `GetTransaction(hash)` | Section 6, with the signed transaction as its sender signed it, and for each replicated object the epoch and the holders of its attestation | one transaction |
| `Identify(32 bytes)` | Which of these it is: object, transaction, vertex, validator, key that owns objects | five flags |
| `Subscribe` | Section 9 | a stream |

- `GetTransaction` replaces `GetTxStatus`, which is removed. No network runs, so no compatibility is needed.
- The signed transaction lets a client check the hash and the signature itself, and derive the objects created and the versions reached.
- `Identify` makes four direct lookups, and one search among the transactions decided before the window, which are filed by epoch. One such search runs at a time per node. It takes a whole identifier, not a prefix.
- The objects of a validator are not counted here: with a million objects and 100 validators that is about 40 seconds of computation.
- Who delegates to a validator is not answered here: without an index it reads every coin, 1.6 seconds for a million, measured.

**What an answer is worth is decided by the client library**, never by the node: a lying node would pick the best label. The library knows which answers it verified, and presents the others as the word of one node. Times of arrival, times to final and holder answers are always observations.

## 8. Status

`Status` reads a record the commit loop publishes at the end of each decided round, and takes no lock of that loop. It gives:

- the round being signed, the last round decided (no longer the next one), the oldest round the node still has, and the round its window starts at;
- the time of the last decided round, the epoch and its length;
- rounds and transactions per second over the last ten seconds **of network time**, so that a node catching up does not show a burst;
- the median time to final over the last hundred rounds, absent while the node is catching up;
- the number of live objects, the total supply, the validators registered and in the committee;
- the curve of section 5;
- what it already gives: system pod, peers, start of the strict regime.

The number of live objects is one counter written with each round. A node that does not have it yet computes it once from the object tracker.

**The time of a round** is the network time of the object dates design, the same on every node. Until it lands, the clock signed by the anchor stands in for it, which is also the same everywhere but chosen by one validator.

## 9. The live feed

### Opening

A client opens one long stream and gives the series and the last number it handled, or nothing. The node answers with a snapshot or with what follows.

- **The series** is drawn at random when the node starts. Numbers only mean something within a series.
- **The snapshot** holds `Status`, the validators, the last forty rounds, the last twenty transactions, and the number it was taken at.
- **Resuming:** if the series is the node's own and the number is still in its buffer, the client gets what it missed. Otherwise it gets a snapshot.

### Announcements

Every 100 ms, if anything happened, the node closes one announcement and numbers it. It holds:

- **the vertices received**, grouped by round: producer, transactions carried, time of arrival, and the share of the stake that has signed so far;
- **the rounds decided**, with their time, whether their own anchor was committed or skipped, and the rounds that became final with them;
- **the transactions decided**, in the form `ListTransactions` gives. At most twenty are described, and the announcement says how many it leaves out. A client that wants them all lists them by round;
- **the outcomes learned from holders**, for transactions announced before;
- **a validator seen for the first time**, with the short number that stands for it in this series.

An announcement is encoded once and kept in a buffer of 8 MB shared by all readers. A reader is a position in that buffer: it has no queue, and one more reader costs one more copy to the network.

With 100 validators, the feed is about 35 KB/s at 100 transactions per second, and at most about 60 KB/s at any load (calculated). Sending whole vertices would take 2 to 30 MB/s.

The signed headers of the vertices are left out. They would let a page check by itself who signed a round, but at full pace they add about 430 KB/s per reader with 100 validators, eight times the rest. They can be added as an option when a screen needs them.

### A reader that does not keep up

A browser may accept everything without reading it: Safari took 64 MB without ever blocking the sender, measured by the browser entry work. So the client reports on the same stream the last number it has handled. The library does it when it handles an announcement, never on a timer, since a browser slows the timers of a hidden tab.

- Past 1 MB not yet acknowledged, the node stops sending to that reader.
- At the next acknowledgement it resumes, or sends a snapshot if the reader's position has left the buffer.
- After five minutes with something sent and nothing acknowledged, it closes the stream with a code that says why.
- A write that blocks for ten seconds closes it too.

### Limits

- One IP may hold 8 feeds. A node serves 64 by default, about 4 MB/s at most, and an operator can change that number or set it to zero. A refused reader gets a reason and can still ask questions.
- A connection that carries a feed is not idle. The rule that closes a connection after a time without a new stream no longer applies to it.
- Feeds have their own limit, so they never take the place of a request.

## 10. Events

- `tx.committed` gains one attribute, `scope`: `all` when every node executes, `holders` when only the holders do. No event and no attribute is renamed or removed.
- Nothing here changes the shared state, so there is no new event.
- The feed is not built from the log. It is fed at the same places in the code as the events, without the copies of a transaction already applied.

## 11. Where it goes

- `internal/recent` (new): the window, the curve, the announcements and their buffer. It knows neither the network nor the disk.
- `internal/consensus`: one message per decided round in the commit stream, sent after the write; the common rule for the outcome; the published status record; the counter of objects.
- `internal/network`: the new messages, the long stream, the limits on feeds.
- `cmd/node`: the handlers. `txstatus.go` and `stats.go` go away.
- `pkg/client`: one method per request, and `Subscribe`, which resumes by itself after a cut.
- `bpctl`: `rounds`, `tx`, `nodes`, `watch`.

The browser entry carries these messages unchanged, over its own transport. The proofs of an object and of an outcome are specified there.

## 12. Tests

**Unit**

- Window: each bound alone and both together; the cost of dropping does not depend on what stays; a round dropped takes its transactions with it; a late vertex on a final round; two vertices of one producer in one round, whose stake counts once; a node whose vertices start later than the window.
- Finality: the anchor of a round does not make the other vertices of that round final; a skipped round becomes final with the next committed anchor.
- Outcome: each case of the rule, computed alike by a holder and by another node; holders that lie, one fewer than the threshold and as many as it, with one, two, three and ten holders; holders that disagree, do not answer, or did not execute; a success followed by a damaged copy, or by an expired one; a damaged copy followed by the genuine one; a forged transaction that carries the hash of a pending one.
- Requests: each limit, each continuation, an empty window, a truncated or oversized message.
- Feed: resuming at the first and at the last number of the buffer, and just before it; another series; no acknowledgement; an acknowledgement for a number never sent; a reader that never reads.
- Status: it answers while a commit is held up, and gives the last decided round.

**Speed.** With 64 readers, one of them stuck, a commit takes at most 5% longer than with none. The benchmark ships with the code, and this threshold is fixed here, before any run.

**On a cluster,** a new scenario, `TestScenarioLiveFeed`:

- a client follows the feed through payments, object writes and a refused transaction, and what it saw matches the events of the node, with no gap and nothing twice;
- the connection is cut, then resumed without loss;
- the node restarts: new series, snapshot, and the window says where it starts;
- a pod fails on a replicated object: a node that does not hold it shows the failure on the page, in the list and in the feed. With every holder stopped, it says that the outcome is not known and why.

`TestScenarioCLI` covers the new commands. Fuzz targets (#26) cover the new messages.

## 13. Documents of record

- `docs/WHITEPAPER.md`: "QUIC client surface" describes the requests, the feed and what an answer is worth; "Consensus and commit" gives the definition of section 4.
- `test/TESTING.md`: the `scope` attribute, the new scenario.

## 14. What it depends on

| Work | Why |
|---|---|
| #16, three-round commit | Touches the same commit loop, and sets the pace of up to 20 rounds per second the window is sized for. This comes after it |
| #40, transaction lifetime | Gives the last epoch of a transaction and the rule that a success is never replaced. This comes after it |
| #55, limits for strangers | Rewrites the connection limits that feeds extend. This comes after it |
| #33, network file | Touches `cmd/node/node.go` and the client messages. Either order, with a conflict to settle |
| Forgetting old rounds | Gives the oldest round of a node, which `Status` reports and the window respects. Either order |
| Object dates | Gives the network time. Either order: the field does not change, only what fills it |
| Provable state | Its outcome per transaction (accepted) extends section 6 beyond the window. Its list of declared local keys must include the counter of objects |
| Every node learns every outcome | Separate work, being specified. It ends the questions to holders of section 6, without changing an answer's first field |
| Browser entry | Carries these messages. Its spec refers to this one |

## 15. Reported, not fixed

- `ListChildren` has no continuation. Past about 524,000 children its answer exceeds the 16 MB of a message, and the request fails. A continuation needs another proof than today's, which covers the whole list, so it belongs with the pages of a key.
- A call that names its modifiable objects only by domain name is executed by nobody (known, with the transaction work). Its outcome appears here as not known. The work on outcomes settles it.
