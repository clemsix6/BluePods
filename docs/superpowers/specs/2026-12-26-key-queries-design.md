# The page of a key, and the wallet

**Goal:** From a public key alone, a client finds what the key owns: its balance and coins, its objects, its names and when they end, its stake, its recent activity, and a payment the moment it arrives. It also finds the key behind a name before sending anything to it.

**Why now:** The wallet and the explorer are designed, and a wallet restored from its key can list its objects but cannot tell which ones are coins without opening them one by one. Listing is also limited: past about 524,000 objects the answer no longer fits in a message and the request fails.

**Guiding principle:** The page shows what the chain already makes public, and nothing more. Every line says what it is worth.

This is the second part of the node queries. The first one (`2026-12-26-node-queries-design.md`) covers rounds, transactions and the live feed, and is not changed by this one.

---

## 1. Today

- **Objects:** `ListChildren` gives the identifiers of everything a key owns, with a proof that none is missing. It gives them all at once, and nothing about them.
- **Coins:** an object now carries its kind (#19), so a coin can be recognized. A client still has to fetch each object to see it.
- **Names:** `DomainResolve` gives the object, the owner and the end of the lease of one name, with a proof. Nothing lists the names of a key.
- **Stake:** a delegation is an object of the key, but the list of its children leaves it out. Its identifier is computed from the key and the validator.
- **Activity:** nothing. The first part gives the recent transactions of the network, not those of a key.

## 2. Scope

In scope:

| Line of the page | Where it comes from |
|---|---|
| Balance, coins | The objects of the key whose kind is coin |
| Objects | The list of its children, with a summary of each |
| Names and their end | A new request |
| Stake | A new request |
| Recent activity | The window of the first part |
| Payment arriving live | A new long stream |
| Key behind a name | `DomainResolve`, which exists, and a rule for whoever pays |

Out of scope:

- **What is older than the window.** Balance day by day, gains of the week, everything a key ever did: this is history, the next part.
- **What a key put in and what it earned.** Rewards are added to the delegation itself, so the chain knows its amount and not the two shares. A wallet knows what it put in, because it sent it.
- **Readable names of objects** ("Profile", "Seat 4"). This is a convention between applications, not something a node knows.
- **The look of a payment code** (`bluepods:` and a key). The node never sees it.

It would be a failure, even if everything else worked, that:

- a reader, slow or hostile, could delay a commit;
- a page showed a balance as complete when part of it was missing;
- a wallet sent coins to the key behind a name without having checked the proof;
- a node kept something for each key, or for each object, so that this page could exist.

## 3. Approaches

**The list and the balance**

| Approach | What it trades off |
|---|---|
| **Pages of the tree, each with its proof and a summary of its objects** (chosen) | Nothing new is stored. The client adds up the coins, so the balance of a key with very many objects appears progressively |
| A balance kept for each key | Instant, but one more write at each payment and one more record per key, and still nothing proves it |
| The whole list at once, as today | One request, and a limit at 524,000 objects |

**The activity**

| Approach | What it trades off |
|---|---|
| **Going through the window of recent transactions** (chosen) | Nothing new is stored. It only knows what the window holds |
| An index of transactions by key | Instant, but grows with the number of keys |
| History only | Complete, but an ordinary node would answer nothing |

**The names of a key**

| Approach | What it trades off |
|---|---|
| **One small record on disk beside each name** (chosen) | About 80 bytes per name, on every node. The name pays rent and the record leaves with it |
| Going through all names at each request | Nothing stored, but the cost of a question grows with the number of names, and anyone can ask it |
| Not answering | A wallet would only know the names it registered itself, on this device |

This record is the only thing a validator keeps on disk in addition.

## 4. The objects of a key

`ListChildren(parent, from position)` replaces today's request, for a key as for an object.

**A page is a whole subtree.** The children of a parent form a tree where each one sits at the hash of its identifier. The node takes the largest subtree that holds the position asked for and at most 128 children. It returns:

- the identifiers of those children;
- the hashes along the path from this subtree to the root of the parent's children;
- the proof of that root in the index, with its round, as today;
- how many children the parent has, on the word of the node;
- if asked for, the summary of each child (section 5).

The client rebuilds the subtree from the identifiers, climbs to the root, and checks it. An identifier left out or added changes the root. No child can be hidden inside a page, and since the client computes from the path where the next page starts, none can be hidden between two.

**A proof the client can check while the network moves.** Signatures always cover a round slightly in the past, and an answer at the latest round folds to a root that nobody has signed yet. So a request may name the round whose signatures the client has just checked. The node keeps the last 32 versions of its index for this: 11 MB more with a million objects when 100 of them change per round, 88 MB when 1,000 do, measured. The names of section 6 and the key of section 10 are asked for in the same way.

**A list read while the network moves.** Each page is exact at its own round. The place of an object never changes, so an object that stays is seen once and only once. One that arrives or leaves during the reading may be missed or shown although it has just left. When all pages carry the same root for this parent, the list is exact at one round. The library says which of the two cases it is.

**Cost, measured** with pages of at most 256 children on a parent of 500,000: 0.15 ms to serve, 360 bytes of path, 0.15 ms to check in Go. On these runs a page held about three quarters of its maximum.

The limit at 524,000 objects goes away, and so do the turns that long lists take since #78.

## 5. The summary of an object

`GetObjects(identifiers)` gives the same summary for up to 128 objects, for a wallet that already knows its coins.

| Field | Who knows it |
|---|---|
| Version, number of holders, deposit, parent, number of children | Every node |
| Kind; balance of a coin; validator and amount of a delegation; dates, once objects carry them | The nodes that hold the object |

Every node holds coins and delegations, so any node answers for a balance. For a replicated object it does not hold, a node leaves the second line empty. It never guesses, and it does not go and ask.

The summary is read from the last complete round on disk, without any lock of the commit. It may be one round ahead of the list. An object of the list that has just been deleted is said to be gone.

**Cost:** 256 summaries take 18 ms in a state of a million objects, measured, so a page takes about 9.

**The balance** is the sum of the coins, computed by the client. A key with a few hundred objects takes a few requests. For a key with very many, the page shows the sum of what is read so far and says that it goes on. Anyone can send dust to a key, at the price of a deposit for each coin. A wallet therefore starts with the coins it knows and completes the list afterwards.

## 6. The names of a key

`ListNames(owner, after name)` gives up to 50 names in alphabetical order. Each comes with its object, the end of its lease, and its proof in the index, which contains the owner. So a node cannot give a key a name that is not its own. It can leave one out: nothing proves that the list is complete.

A name whose lease is over stays in the list until the network removes it, with its end, so that a wallet can say that it is time to renew. The end is an epoch today and becomes a date with the real-time leases (#74). The request carries what the registry holds.

**The record.** Beside each name, the node writes its owner followed by the name, in the same write as the name itself. It is rebuilt when a node joins from a snapshot, is not part of the shared state, and joins the list of local keys that the provable state requires.

**Showing a name in place of a key.** Anyone can hand a name to any key, without its agreement. So a screen shows the name beside the key, never instead of it. This holds for "fee paid by poker" as well.

## 7. The stake of a key

`ListStake(key, after validator)` goes through the registered validators in the order of their keys, 128 at a time, and gives for each one the delegation of this key, if there is one: validator, amount, and identifier of the object. If the key is itself a validator, its own stake comes along.

No index is needed: the identifier of a delegation is computed from the two keys, and a validator cannot leave while someone delegates to it. Looking for 1,000 delegations takes 50 ms, measured, so a page takes about 6. The client can compute the same identifiers. It therefore knows what it should find, and once the state is provable it can prove that nothing is missing.

The amount includes the rewards already received. A wallet shows what was earned by subtracting what it sent itself. An explorer shows the amount alone.

## 8. The recent activity of a key

`ListActivity(key, before position)` gives the transactions of the window that concern this key, latest first. A transaction concerns a key when the key:

- signed it;
- paid for it;
- received something through it: an object created for it or moved to it, or a name handed to it.

Each entry is the one of `ListTransactions`, with which of the three applies. Every node knows the third, since every node executes a transaction that creates an object and applies the declared moves. The entry of the window gains the keys that received something, 32 bytes each, counted in its 64 MB. This shortens its reach by about a tenth.

**Bounds.** One request goes through at most 20,000 transactions and gives at most 100. It always says where it stopped, even when it found nothing, and at which round the window starts. Going through 20,000 takes 2.2 ms, measured. The lock of the window is only taken to pick up each round. The search happens outside it.

**What it is not.** The window goes back from 3 minutes to 1 hour 20, depending on the load. The answer carries that limit, so that a screen never writes "no activity" for a key that simply did nothing lately. A wallet keeps what it sent. Rewards are not transactions: they show in the stake after each epoch.

## 9. A payment arriving live

A wallet does not need the whole feed, which weighs 35 KB/s. `WatchKey(key, from position)` opens a long stream that only speaks when something concerns this key.

- **At opening**, the node sends what concerned the key since the given position. The position of a transaction is the same on every node, so a wallet can resume on another one. If the position is older than the window, the node says so, and the wallet reads its lists again.
- **Then**, a message for each decided round that concerns the key, with the entries of section 8, at most 100, and how many it leaves out.
- **At each new epoch**, a message, because rewards change the stake without any transaction.
- **At least every ten seconds**, the last decided round, so that a silence is not taken for calm.

A payment is announced once it is final and written to disk, with its outcome. A payment always has one: every node executes it.

**Without a queue.** The task that feeds the window finds, for each transaction, whether someone watches one of its keys, and wakes that reader up. The reader then reads the window from its own position. A slow reader holds nothing in memory and delays nobody. The acknowledgements and the ways of closing are those of the feed.

**Limits:** 16 watches per IP and 1,024 per node by default. An operator can change the second or set it to zero.

## 10. The key behind a name

`DomainResolve` already gives what is needed. What is missing is a rule, since a wrong answer sends coins to someone else.

**A payment to a name goes to the key that owns the name.** The object the name points to plays no part in it.

The library offers one function for it. It returns the key only when the proof is checked down to the signatures of the validators, and the lease is not over at the round that was proven. In every other case it returns an error, never a key with a warning. The wallet shows the name and the key before signing, and the transaction carries the key: a name that changes hands in between changes nothing.

## 11. What each line is worth

The words are those of the browser entry: *proved* down to the signatures of the validators, or the *word* of one node. As in the first part, the library decides, never the node.

| Line | Today | With the provable state | What stays the word of the node |
|---|---|---|---|
| Objects of the key, none missing | Proved | Proved | The count given before the end of the list |
| Key, object and end of lease behind a name | Proved | Proved | How recent it is: a node can show a state that was true and no longer is |
| Names of a key | Each one proved | Each one proved | That none is missing, and how recent it is |
| Kind and balance of a coin | Word | Proved, at the last cut | A change since that cut |
| Balance of the key | Word | Proved coin by coin, over a list with none missing | The coins changed since the cut |
| Delegations | Word | Proved, and none missing | A change since the cut |
| Share of a delegation that is reward | Never | Never | The wallet computes it from what it sent |
| A transaction of the activity: that its sender signed it | Proved by its signature | Same | |
| Its outcome | Word | Proved if every node executed it, as for a payment | The others, until every node learns every outcome (#73) |
| That no activity is missing | Never | Never | Everything |
| A payment arriving live | Word | Word at first, then proved at the next cut | |

**How recent a proof is.** Signed headers carry no date. A client that has checked a round never accepts an older one afterwards, so a node cannot take it back in time. What remains is its very first contact, with a node that shows it an old state. Once rounds carry the time of the network and signatures cover it, the client compares that time with its own clock, and this closes too.

A cut comes every 25 seconds at full pace and every 4 minutes at rest. **A wallet that receives a payment that matters waits for the proof.** The proofs of objects and outcomes are requested as the browser entry describes. They are asked for by identifier, which these answers give.

## 12. Confidentiality

- **Only what is public.** Everything here can already be read by whoever runs a node. No answer crosses two keys, guesses that they belong to the same person, or gathers anything beyond the key asked for.
- **A key is not a person.** The direction of the project is that an owner uses a new key for each object, which nobody can link to the others. The day this exists, the page of such a key shows a single object, and this spec does not change: it promises what a key owns, never what someone owns. No screen should write "everything they have".
- **Nothing is counted on.** An object whose content is unreadable shows without its kind or balance, and the page still works.
- **Asking also says something.** The node that answers learns which address is interested in which key. Requests about balance and activity therefore take one key at a time, so that a wallet with several keys can spread them over several nodes. Finding one's own objects without naming them needs a change of the protocol, which belongs to the confidentiality work.

## 13. Requests

The format, the round on each answer and the limits are those of the first part.

| Request | Maximum per answer | Largest answer (calculated) |
|---|---|---|
| `ListChildren(parent, from position, with summaries)` | 128 | 40 KB |
| `GetObjects(identifiers)` | 128 | 20 KB |
| `ListNames(owner, after name)` | 50 | 70 KB |
| `ListStake(key, after validator)` | 128 validators examined | 15 KB |
| `ListActivity(key, before position)` | 100 found, 20,000 examined | 60 KB |
| `WatchKey(key, from position)` | a stream | 60 KB per message |

No answer exceeds 100 KB. A node that gives more is refused by the library.

## 14. Where it goes

- `internal/index`: the page of a tree, its path and its verification. `ListChildren` in one piece goes away.
- `internal/state`: the record of names by owner.
- `internal/recent`: the keys that received something, the search for a key, the watches.
- `internal/network`: the messages, the limit on watches.
- `cmd/node`: the handlers, over the last complete round.
- `pkg/client`: one method per request; the balance; the key to pay for a name. A wallet restored from its key finds its coins by itself, without the file that lists them.
- `bpctl`: `key` shows the page of a key, and `watch` accepts one.

## 15. Tests

**Unit**

- Pages: an empty parent, one child, exactly the maximum and one more; identifiers that share a long start; a parent of 600,000 children read to the end; the pages put together give what the whole list gave, for random sets.
- A lying node: a child left out, added, or given twice; a page for another position; a path one level too short; pages without end; a root from another parent. All refused.
- A list read while children come and go: an object that stays is seen once and only once.
- Summaries: a coin, a delegation, a replicated object held and not held, an object deleted since the list.
- Names: registered, renewed, handed over, deleted, expired then removed; a node that joins from a snapshot has the same records as the others; two owners whose names start alike.
- Stake: none, one, a validator that delegates to itself and to others, a validator on its way out.
- Activity: each of the three reasons, alone and together; a move and a name handed over; a search that stops at its maximum without finding anything and resumes; a round dropped from the window during a search.
- Watches: resuming at a position, on another node, and before the window; a reader that never reads; a thousand watches of one key.
- Name to pay: absent, expired, proof of another name, node that changes the owner. Never a key.

**Speed.** With 64 readers that list, search and watch without a pause, one of them stuck, a commit takes at most 5% longer than with none, and no write of the commit waits for a reader. Both thresholds are fixed here, before any run.

**On a cluster,** a new scenario, `TestScenarioKeyPage`: a wallet restored from its key alone finds its balance, its objects, its names and its stake; it receives a payment live, then another after a cut, on another node; it pays a name; an epoch passes and its stake grows; what it shows matches the state of the nodes.

## 16. Documents of record

- `docs/WHITEPAPER.md`: "QUIC client surface" for the requests, and the section on the index for lists by pages.
- `test/TESTING.md`: the new scenario.

## 17. What it depends on

| Work | Why |
|---|---|
| #78, reading the index without the lock | The pages read the versions it publishes. This comes after it |
| First part of the queries (#69) | The window, the long streams and their limits. Sections 8 and 9 come after it. Sections 4 to 7 and 10 do not need it |
| #55, limits for strangers | Same reason as the first part |
| Provable state (#58), browser entry (#72) | The second column of section 11. The page works without them, and says less |
| #54, rewards | Decides when a validator can leave. Either order |
| Object dates, real-time leases (#74) | Give the dates of an object and the end of a lease as a date. Either order |

Delegations are not in the index of children, which holds the objects created by a pod and the first coin of the network. This stays as it is: section 7 does not need them there.
