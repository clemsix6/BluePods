# The archive of a node

**Goal:** A node whose operator turns it on keeps what the network did, long after every other node has forgotten it. The same pages then go back days instead of minutes: an old transaction, a curve over 24 hours, the past versions of an object, the story of a name, what a validator earned at each epoch, the balance of a key day by day.

**Why now:** The window of the node queries reaches from 3 minutes to 1 hour 20, and nodes are about to forget their old rounds. Three designed screens show days: the explorer, the dashboard and the wallet. What is not recorded as it happens cannot be found later.

**Guiding principle:** Nobody depends on an archive. The network decides, proves and catches up without it, and a node that has none loses nothing but these pages.

This is the third part of the node queries, after `2026-12-26-node-queries-design.md` (rounds, transactions, live feed) and `2026-12-26-key-queries-design.md` (the page of a key). It changes neither.

---

## 1. Today

- **A transaction leaves the window** and only its round can still be read, as long as the vertices are kept: 10,000 rounds once nodes forget (`2026-12-26-forgetting-history-design.md`).
- **The outcome is not in the vertex.** Reading old rounds again gives the signed transactions, never whether they succeeded.
- **Only the last version of an object exists.** Nothing says what a coin held before.
- **Rewards are applied at each epoch and not recorded.**
- **The dashboard keeps its own measurements** of one node for fourteen days. They belong to its owner and stay out of this.

## 2. Scope

In scope:

| Page | What it gains |
|---|---|
| Home | Curves by the hour: transactions, refusals with their reason, time to final, live objects, units created and burned, kinds of operations. "Since yesterday" |
| Transaction | Any one the archive covers, with its outcome, and the balance of each coin before and after |
| Round, lists | The same requests, further back |
| Object | Its versions: when, by which transaction, and the balance of a coin or the amount of a delegation at each |
| Name | Registered, renewed, pointed elsewhere, handed over, removed, and when |
| Validator | Stake, rounds signed and missed, and reward, for each epoch and each day |
| Key | Its activity, with what each entry added to or took from its balance. So its balance day by day |

Out of scope:

- **The past contents of objects other than coins and delegations.** Only holders have them, and they can be large. An application that needs its old versions keeps them.
- **Filling an archive from another node.** It starts the day it is turned on. Its closed parts are plain folders that never change, so this stays possible.
- **Searching contents, ranking keys, or anything that crosses two keys.**
- **Proving the past.** Section 9 says what an answer is worth.
- **A log for applications.** Objects are for that.

It would be a failure, even if everything else worked, that:

- the archive delayed a commit, or stopped the node when its disk is full;
- a hole was filled in silence, or shown as calm;
- an outcome was recorded that this node did not see;
- a node without an archive wrote a single byte more.

## 3. Approaches

**Where it is kept**

| Approach | What it trades off |
|---|---|
| **A database of its own, beside the node's** (chosen) | Turned on and thrown away without touching the state. Its size is limited by itself |
| The node's own database | One less thing to open, but the size of the state then depends on an option, and a full disk hits both |
| A separate program that listens to the feed | Nothing in the node, but one more server to run, and a cut in the feed is a hole |

**How a crash leaves no hole**

| Approach | What it trades off |
|---|---|
| **A note written with the round, erased once archived** (chosen) | Only on a node with an archive. The archive can be late, never wrong |
| Writing the archive inside the commit | Simple, and every commit pays for a second database |
| Reading the vertices again after a crash | Nothing to add, but outcomes and balances are not in them |

**How the oldest leaves**

| Approach | What it trades off |
|---|---|
| **Sixteen parts, the oldest thrown away whole** (chosen) | An exact limit, and the space comes back at once. A search looks into sixteen parts: 72 µs instead of 8, measured |
| One database, erased entry by entry | Faster to search, but about eight erasures per transaction once full, and the space comes back later |

## 4. Turning it on

`--archive 50GB` gives its size, and nothing else is needed. Without the option there is no archive, on a validator as on a listener. The least is 5 GB, of which 0.7 are the fixed cost of the sixteen parts.

**A size, not a duration.** A disk has a size, and the pace of the network changes. The node says how far back it reaches, and how many days its size holds at the pace of the last day.

| Transactions per second | A day | 50 GB hold |
|---|---|---|
| 1 | about 0.1 GB | more than a year |
| 10 | 0.7 GB | 2 months |
| 100 | 7 GB | a week |
| 1,000 | 70 GB | 17 hours |

This comes from about 800 bytes per transaction, with its content, two objects and three keys. A first measure gave 779, and a draft closer to the real entries 896. The real figure comes with the code. A larger content adds its own size. Rounds come on top: about 40 MB a day at rest and 0.4 GB at full pace, by calculation.

**Hours and days outlast the rest.** The counts of each hour, and what each validator did and earned each day, live in a small database apart and stay when transactions leave. By calculation, they weigh 3 MB a year with ten validators and 25 MB with a thousand.

**Turning it off** keeps the folder and writes nothing more. Turning it on again resumes after a hole. Lowering the size throws away the oldest parts at the next start.

## 5. What it records

| What | Filed by | Holds |
|---|---|---|
| Round | number | date, decision, counts, share of the stake that signed, and one bit per validator for who did. The arrival times leave with the window |
| Transaction | place in the order, and hash | the signed transaction, outcome, reason, fee. The balance of each coin it touched is under the coin, at the same place |
| Object change | object, then place in the order | transaction, version, date, kind, and the amount of a coin or a delegation before and after. A reward changes a coin without a new version, and is there too |
| Name | name, then place | what happened to it, object, owner, end of lease |
| Key | key, then place | whether it signed, paid or received, and what this did to its balance |
| Hour | hour | the counts of the curves |
| Epoch, and day | epoch or day, then validator | stake, rounds signed and missed, reward. For the network: created and burned |

- **What the network does by itself is recorded too:** a reward paid into a coin, a name removed at the end of its lease. These entries carry their epoch instead of a transaction.
- **The balance of a key** is that of the coins directly under it, as on its page. Going back from the balance of today through its entries gives the one of any day the archive covers. The client does the sum.
- **What a delegator earned** is not recorded by delegation. It is the amount of today less what was put in, and the entries of the key hold every deposit and withdrawal.
- **Dates** are those of the network, never the clock of the node. Only the time to final is an observation of this node.

## 6. Following the network

1. **The commit writes a note with each decided round,** in the same write, on a node that has an archive. It holds what the vertices do not: the outcomes this node knows, reasons, fees, objects and versions, amounts after each transaction. Between 15 and 70 KB for 100 transactions, by calculation.
2. **One task reads the notes in order.** It takes the contents from the vertices, and writes the round into the archive with its number, in one write.
3. **It erases the note** once the archive is safely on disk.

**After a crash** the task resumes after the last round the archive holds. A round is written whole or not at all, and writing it again gives the same entries.

**An outcome this node does not know** is archived as "not known", and an archive never changes what it wrote. This concerns the calls that only the holders of their objects run, never a payment. The hash of every object's content in the state (`2026-12-26-content-hash-in-state-design.md`) teaches every outcome to every node: a round is then archived once none of its calls is open, and "not known" goes away.

**When the archive cannot follow,** notes pile up in the node's database, up to the number of rounds the node keeps. Past that, or when the vertices are gone, the oldest are given up and the archive has a hole.

**When its disk fails or fills up,** the archive stops, says so in the status and in an event, and the node goes on. It stops by itself while 5% of the disk is still free, before the node is in danger.

**What this costs a commit:** on a simulated round of 100 transactions, a note of 70 KB made no difference larger than the noise of the measure, about half a millisecond on three. On real commits of 100 payments, with the archive working beside, it added 0.7%, when two series without any note differ by 0.8%. **At most 5% longer, measured again with the real note, or it is thought again.**

## 7. Holes

An archive is a list of ranges, each without a gap. A hole appears when the node was turned on without its archive, came back through a copy of the state after a long absence, or could not follow.

- **`Status` gives the ranges,** with the first and last round and date of each. The sixteen latest are enough for a page to know whom to ask.
- **An answer never crosses a hole without saying so.** A list stops at its edge and says where the next range starts.
- **An hour that is not whole says so,** and a curve shows a gap, never a zero.

## 8. Requests

**The requests of the first two parts reach further, unchanged.** `GetTransaction`, `ListRounds`, `GetRound`, `ListTransactions` and `ListActivity` go on into the archive when the window ends. A page written today gains days without a new line. Each answer says whether it comes from the window or from the archive.

| New request | Maximum per answer | Largest answer (calculated) |
|---|---|---|
| `ListVersions(object, before position)` | 100 | 10 KB |
| `ListNameEvents(name, before position)` | 100 | 25 KB |
| `ListHours(from, to)` | 200 | 60 KB |
| `ListEpochs(validator or network, by epoch or by day, before)` | 200 | 20 KB |

A node without an archive answers "no archive here", which is not "nothing happened". The library then asks another node, if it knows one that has the rounds in question.

**Reading the archive never disturbs the node.** At most four requests read it at once, and the others wait half a second, then are refused. Reading 100 versions of an object changed a million times takes 9 to 17 µs, and the last hundred entries of a key 112 µs, measured on a warm cache. On a cold disk each part costs a few reads more.

The limits per IP are those of every request.

## 9. What an answer is worth

| Answer | Worth |
|---|---|
| The content of a transaction, and who signed it | Proved by its signature |
| Its place, its date, its outcome, balances before and after | The word of one node |
| Versions, names, hours, epochs | The word of one node |
| That nothing is missing | The word of one node |

The library says so, as in the other parts. A page that needs more can ask two nodes and compare: two honest archives agree on everything in this table except the time to final, and, until every node learns every outcome, those one of them does not know. Proving the past would need the roots of past states to be kept and signed again, and nothing here prevents it.

## 10. Confidentiality

- **The archive makes nothing public that was not.** Everything in it was sent to every node. But it makes the past of a key easy to ask for, and it lasts.
- **One request, one key.** No list of keys, no order by balance, no link between two of them.
- **The entries by key stand apart.** No other request reads them, so they can go away without touching the rest.
- **The direction of the project is one new key per object.** The page of such a key shows one object, and nobody can go from it to the next. The archive then holds many keys with little under each, and still tells the truth: what a key did, never what someone did.

## 11. Where it goes

- `internal/archive`: the parts, the entries, the task that follows, the ranges. It opens its own files and its errors never stop the node.
- `internal/consensus`: the note, written only when an archive is on.
- `internal/network`, `cmd/node`: the four requests, the ranges in the status, the lists that go on past the window, the option.
- `pkg/client`, `bpctl`: one method per request. `bpctl object history`, `bpctl name history`, and further pages in the lists that exist.
- `internal/events`: `archive.stopped` with its reason, and `archive.hole`.

## 12. Tests

**Unit**

- Entries: each kind written, read back, and listed by pages with no gap and nothing twice, across two parts and across sixteen.
- Balance: going back through the entries of a key gives its balance at each round, over random sequences of payments, splits, merges, fees, refusals, failures and rewards.
- Size: past the limit the oldest part leaves whole, hours and days stay, and every list and search still answers. Lowering the size.
- Crash: a node killed between any two writes resumes with no hole and nothing twice.
- Holes: each of the three causes; a list that meets one; an hour cut in two.
- A full or failing disk stops the archive, and the node goes on deciding.
- Outcomes: known, not known, and never changed afterwards.
- A node without the option writes no note and creates no folder.

**Speed.** A commit takes at most 5% longer with the archive on, and at most 5% longer again with 64 readers of it. The archive follows 2,000 transactions per second on the test machine. These thresholds are fixed here, before any run.

**On a cluster,** a new scenario, `TestScenarioArchive`: one node out of five keeps an archive, through payments, object writes, names and two epochs. After the window has gone past them, it still gives each transaction, the versions of an object, the story of a name and the balances of a key, and all of it equals the events of the run. It is killed under load and resumes without a hole. It is stopped for longer than the others keep their rounds, and says which rounds it does not have.

## 13. Documents of record

- `docs/WHITEPAPER.md`: "Storage costs" for what an archive is and what it takes, "QUIC client surface" for the requests.
- `test/TESTING.md`: the option, the two events, the scenario.
- `README.md`: how to turn it on.

## 14. What it depends on

| Work | Why |
|---|---|
| First part (#69) | The record of a decided round, the requests that go on into the archive |
| Hash of contents (#95) | Every outcome known to every node. Either order |
| Page of a key (#84) | `ListActivity`, and which keys received something |
| Rewards (#54) | What each validator earned at an epoch |
| Forgetting old rounds | How long vertices stay, which bounds how late the archive may be. Either order |
| Network time and object dates | The date of a round. Until then, the clock of its anchor, as in the first part |

## 15. Decisions for the supervisor

1. **Off by default, turned on by giving a size.** Nobody keeps an archive without having chosen it.
2. **It starts the day it is turned on.** It does not fetch the past from another node.
3. **The activity of a key is in it,** one key at a time. The wallet needs it for the balance day by day, and it is the entry that confidentiality will one day make less telling.
