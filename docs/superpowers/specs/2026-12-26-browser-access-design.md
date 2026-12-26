# Browser access design

**Goal:** A web page talks to a node directly, with no server in between, and checks the answers itself. A public explorer, a game and any site built on BluePods use the same library. The wallet itself is an app, never a web page.

**Why now:** Nodes speak QUIC with their own messages, which no browser can open. The planned answer was a relay speaking HTTP, which would put a server to trust and to pay for between every user and the network. Browsers now offer WebTransport, which runs over QUIC and accepts a certificate the page only knows by its fingerprint. A throwaway trial showed that this is enough (section 1).

**Guiding principle:** The page believes signatures, not the node it talks to. What it could not check, it says.

---

## 1. What the trial showed

A page in each browser, five nodes on one machine, no network delay. The page read the state, checked it, signed a payment, then created and rewrote a replicated object.

| | Chrome 159 | Safari 27.3 | iPhone simulator, iOS 27.0 | Firefox 162 |
|---|---|---|---|---|
| Opens with a fingerprint alone | yes | yes | yes | yes |
| Full path: read, check, pay, write an object | yes | yes | yes | yes |
| Same from a worker, key kept unreadable | yes | yes | yes | yes |
| Quorum of 67 signatures out of 100 checked | 15 ms | 12 ms | 12 ms | 18 ms |

The simulator runs on the processor of the computer, so its times say nothing about a phone.

What it taught, and this design relies on:

- **A certificate lasts at most two weeks and uses P-256.** Fifteen days are refused everywhere, and so is the Ed25519 key of the node. The entry therefore needs certificates of its own.
- **The page can hand the browser a long list of fingerprints.** 310 at once, the right one last, open as fast as one.
- **A failure says nothing.** Safari gives an empty message, the others one fixed sentence. A session closed right after opening carries its reason in Safari only.
- **Chrome slows down after failures**, up to a minute between attempts. A page cannot search by trial.
- **The defaults of the WebTransport library are not safe.** One version is refused by Safari, a later one opens on iOS 27.0 and then no stream ever answers. With explicit settings, both work everywhere they were tried.
- **A stream must be released on both sides.** Otherwise the page freezes, without an error, once it has used its allowance of streams.

Not tried: a physical phone, a real network, a page served over HTTPS from another machine, Safari older than 27.0.

## 2. Scope

In scope: the entry in the node, how a page finds and recognises a node, where its trust starts, what it verifies, how it gets proofs, the key kept in the page, and the library with its types.

Out of scope:

- **What a node answers about recent rounds and transactions, and the content of the live feed.** That is `2026-12-26-node-queries-design.md`. The entry carries those messages unchanged.
- **History.** A node with a database will answer through the same entry, with more messages.
- **The screens.**
- **The wallet.** It is an app, on phones and computers. A page holds a key of its own for small things, and asks the app to sign the rest (section 10). How the two meet, by a link or a QR code, has a design of its own.
- **HTTP.** Webhooks and calls to outside services remain the job of the relays on the roadmap.
- **Publishing the library to a package registry.**

It would be a failure, even if everything else worked, that:

- a page showed as verified something a lying node made up;
- the key left the page;
- the entry let a visitor reach the mesh, or slowed a validator that had not opened it;
- a site stopped working because nobody touched it for a few weeks.

## 3. Approaches

**How a page recognises a node**

| | What it trades off |
|---|---|
| **Fingerprints for two years, given to the browser all at once. The node recomputes its certificates from its own key** (chosen) | Nothing to renew, nothing on disk, nothing to choose. 61 fingerprints, 2 KB per node |
| A year of certificates made in advance and stored, the page picks one by date | The same list, plus private files to keep and back up, and a choice to get wrong |
| Asking the network for the current fingerprint | Circular: the page needs a node to reach a node |
| A domain name and an ordinary certificate | Works with every browser, and makes each operator depend on a registrar and an authority |

**What the library is written in**

| | What it trades off |
|---|---|
| **Go, compiled to WebAssembly** (chosen) | The verification code is the one the Go client and `bpctl` run. 5.3 MB, 1.1 MB compressed |
| Rust | The verification primitives alone take 43 KB compressed. The whole client is to be rewritten, then kept identical to the node's rules for ever |
| TypeScript | Same rewrite. Not measured |

The weight is paid once per version, then comes from the browser's cache. If it proves too heavy on a phone, the interface of section 11 does not depend on the language behind it.

## 4. The entry

`--web <address:port>` opens it, on a UDP port of its own. It is off by default, and a node that did not open it runs none of this code. The recommended place is a node in listener mode: it follows the network, does not vote, and passes on what is submitted to it. A validator may open it, and logs a warning. `--web-address` gives the public address when it differs.

**Certificates.** Time is cut into periods of 12 days, counted from the Unix epoch. For each one, the node derives a P-256 key from its own secret and the number of the period, and signs a certificate valid for 13 days, half a day more on each side. Key, serial number, dates and signature are all deterministic, so the same node gives the same fingerprints after a restart, on another machine, or once its disk is lost, as long as it has its key. A test pins one fingerprint, so that a toolchain which encodes certificates differently fails the build and not the network.

**If a key leaks.** The published list reveals nothing: a fingerprint is a hash, and each P-256 key comes out of a one-way derivation. The key of one period gives neither the others nor the node's own. Someone who steals the node's own secret can compute them all, and pose as the node to pages whose traffic they intercept. They gain what a lying node has: answers marked `told`, and silence. The remedy is the one the theft calls for anyway, a new key for the node, then a new record in the files of the sites that list it. Until a site does so, its pages still accept the old fingerprints, and no longer reach the honest node, whose own have changed.

**One session per connection.** The limits on streams and memory are then those of QUIC, which the node already sets for its clients. The entry announces them explicitly, even where a default would do: with the defaults of a recent version of the library, a page on iOS 27.0 opens a session on which no stream ever answers. A comment says so where they are set, and a test reads the settings the entry sends, so that nobody removes them as useless.

**The first request.** A page opens with `Hello`: the protocol version, and the fingerprint of the network file. The node accepts, or refuses with a reason: another network, another version. Nothing else is served before. The refusal is an answer and not a closed session, since most browsers hide why a session was closed.

**What goes through.** A closed list of client messages. Anything else is refused, so a message added later stays out until someone lets it in.

| Goes through | Stays out |
|---|---|
| Status, health, validators, committee, index anchor, names, children, ancestors, objects, submission | Vertices, ranges of rounds, state downloads, state comparison, test control |
| The requests and the feed of the node queries design | Questions between nodes |
| `GetProofs` and the short form of `GetCut` (section 9) | Everything else the mesh uses, the full `GetCut` included |
| The faucet, which a node only serves with its own option | |

Any site may connect. The entry holds no session, no cookie and no privilege, so a hostile page can do nothing a program could not.

### What a visitor can cost

An address has one allowance, shared between this entry and the ordinary client port, and the numbers are those of the client tier. What changes is what counts against it, since some requests cost far more than one:

| What a visitor takes | What bounds it |
|---|---|
| Connections | 16 per address |
| Requests | 64 at once per address, 32 per second, bursts of 64 |
| Memory | 8 MB per address, 512 MB for all clients. On this entry an answer counts too, until it is sent; larger than the allowance, it is refused with that reason |
| Questions to holders | each holder asked for an object the node does not have counts as one request |
| Lists and proofs | counted for what they make the node read, as in the provable state design |
| Feeds | 8 per address, 64 per node (node queries design) |
| Silence | closed after 20 seconds without a request, unless it carries a feed |

- **A question already being asked is not asked twice.** Visitors who want the same object share one search, and the copy is kept until the object changes.
- **The node puts at most 128 questions per second to holders for all its visitors.** A validator accepts 256 requests per second from the guests of one address, and a listener is one. The other half is left for the node's own catching up, which visitors must not starve.
- **A request is no larger than the largest transaction the protocol accepts.**

The library stays below these limits by itself: it queues requests, and reads a stream closed without an answer as a busy node. A session closed for silence is reopened at the next request, unseen by the caller.

## 5. Finding a node

A node is described by an **entry record**: its address, the number of the first period, and the fingerprints of 61 periods, two years. `bpctl web-entry` prints it, on the machine of the node, from its key.

A site lists the records of a few nodes in a file, `nodes.json`, served with the page. It arrives by the same way as the code of the page, which is trusted already, so it needs no signature.

- **The library gives the browser the whole list of a node.** The browser finds the right one. A device whose clock is wrong by more than half a day can be refused near a change of period.
- **The site renews the file at least every two years,** and whenever a node changes its key. The library exposes the date at which the last record runs out, and warns in the console three months before. It does not learn new fingerprints from the nodes themselves: whoever posed as a node once could then plant its own, and keep the page.
- **Order.** The last node that worked, then the others at random, one at a time, five seconds each. The library also moves to another node when the one it uses stops advancing for ten seconds.

Beyond that list a page discovers nothing by itself. A directory of open nodes kept on the chain is possible later: the record would then be signed by its node, since others would carry it.

## 6. Where trust starts

To check a signature, a page must know who the validators are. The rule is the one of returning nodes (`2026-12-26-forgetting-history-design.md`, section 7): **a committee is believed for seven days after its date, and the most recent of those still believed is used.** One dated more than an hour ahead of the clock of the page is not believed.

| Origin | Its date |
|---|---|
| `trust.json`, the trust file of the same design, if the site serves one | The time written in it |
| The founders, in the network file | The birth date of the network |

**An old committee must be able to judge a recent round.** The request for the index anchor takes the committee of the caller, as `GetCut` does, and the node returns the highest round on which that committee reaches two thirds. The present rule, which follows epochs one by one and gives up after two, goes away, for the Go client as well.

**The page keeps the latest committee it verified, under the date of its origin.** This follows validators that come and go, and it does not buy time: a verification proves nothing about the date, since signed headers carry none. Dating it by the clock of the page would let a node replay old rounds and have their committee believed for seven more days, again and again. Once rounds are dated and that date is proven (section 9), the kept committee takes the network time of the round that proved it, and a page opened once a week then never needs anything else. The page moves to the committee of a later epoch only when a quorum of the headers names that epoch, as today.

**A more recent origin replaces everything kept**, the highest round seen included. A site can therefore free its pages from a bad start by serving a new trust file.

**When none is young enough**, which is the ordinary case for a site that ships no trust file, the library asks every node of the list for its committee, and takes it if at least two answer and all agree. This is weaker than a signature, and the library says so: `start` is then `agreed`. Nothing of it is kept, so the next visit asks again. With a single node, or with nodes that disagree, the page still reads, and nothing is presented as verified.

An explorer can live with that. **A site where people sign for something of value should ship a trust file refreshed at least once a week**, which a scheduled job on its host can do.

Whoever serves the page can already change its code. Starting from what the site ships therefore gives that person no power they did not have.

## 7. What the page checks

Each answer carries one of two words:

| Word | Meaning |
|---|---|
| `proved` | Checked down to the signatures of two thirds of the stake |
| `told` | The word of one node |

| Read | First delivery | Second delivery |
|---|---|---|
| Committee and stakes, a name, the objects of a key, the parent of an object | `proved` | `proved` |
| An object and its content, a coin, a balance | `told` | `proved` if its version is the one of the last cut, `told` with the last proven value otherwise |
| Outcome of a transaction | `told` | `proved` once a cut has passed |
| Rounds, recent transactions, live feed | `told` | `told` |

**The first delivery proves names, lists and the committee, and no content.** The state holds the hash of what every object contains, but a page only learns that hash from a proof of the state, which comes with the second.

- **The library gives the word, never the node.** A lying node would choose the best one.
- **The interface must show the difference.** The word is part of the type of every answer, so a developer meets it before the user does.
- **An answer is never stronger than its start.** With `start` at `agreed`, the word stays and `start` says what it rests on. Without a start, everything is `told`.
- **`round` is as strong as the word.** For `proved` it is the round the signatures cover. Otherwise it is the round the node gives.
- **A name has an end.** Its entry outlives its expiry by a few epochs, so the page compares the expiry with the epoch the quorum names before it calls a name `proved`.
- **Never backwards.** The page keeps the highest round it has verified, and refuses an anchor below it, on later visits too, as long as its start is a signed one.

**What stays open: a true but old state.** Signed headers carry no date. A node that shows last week's rounds at their normal pace fools a page that has seen nothing more recent. A page that opens for the first time compares the round of two nodes when its list has two. The second delivery closes most of it, once rounds are dated (`2026-12-26-object-dates-design.md`): the network time of the signed round comes with its signatures, so a page whose clock is right sees how old its state is. After a stop of the whole network its time runs late for a while, and a recent state then looks old. So the library gives the gap and rejects nothing for it: two nodes at the same network time are a network that is catching up.

## 8. Replicated objects

Most objects are kept by a few validators only. The state holds the hash of what each one contains (`2026-12-26-content-hash-in-state-design.md`), so a copy is worth the same whoever gives it. The page takes it from the node it is connected to, which finds one at a holder when it has none. No holder signs anything.

**Reading.** The page hashes the kind and the content it received, and compares them with the leaf of the object (section 9). Equal, the content is `proved`. While a change is being settled, under a second in normal times, the hash in the state is zero. A cut taken at that moment proves the version and not the content, which stays `told` until the next one.

**Writing.** The transaction carries the kind and the content of each replicated object it names, and the signature covers their hashes. What the user saw is what they sign. A node that showed a false content can make the transaction fail, at the cost of its fee, and can never make it apply to something else. When the last cut has this version, the library checks the copy before it asks for the signature, which spares that fee.

**One request of the caller, one signature.** If the object changed in the meantime, the transaction no longer applies: it names a version and a hash. The call fails with `changed`, and the caller decides. The library never signs again by itself, on content the user has not seen.

## 9. Proofs

This is the second delivery. It waits for the provable state (`2026-12-26-provable-state-design.md`).

Every 500 rounds, each node keeps a cut of the state, 25 seconds apart at full pace and 4 minutes at rest. Its root is covered by the signatures of any later round.

- **`GetCut(judge)`** exists in that design. The page asks for a short form of it: the signed headers, stopping at two thirds of the stake, the section roots, and the list of record entries at the signed round, which is what ties those signatures to the cut. The page computes the root of the cut from its sections, and finds it in that list. The form adds one value, the network time of the signed round. The lists of the cut itself are left out. About 18 KB with 100 validators, once per cut.
- **`GetProofs(cut, keys)`** is added. A key is an object or a transaction. For each, the node returns the leaf and its path, or the path that shows there is none. An object costs about 0.5 KB in a state of 10,000 objects and 0.7 KB in one of a million, plus its body. For the node, it is one small read: the upper levels of a cut are in memory, and the leaves are stored in groups.

**An object or a balance.** The page shows the live version, and asks for its proof in the last cut. Same version: `proved`. If it changed since, the live value stays `told` until the next cut, and the answer also gives the last proven value with its round.

For a replicated object, the leaf holds the hash of the content, its dates, its version, its number of holders, its parent and its deposit. The page hashes its copy and compares (section 8). An object created since the cut is `told` until the next.

**A transaction.** Its status is one byte in the state: refused, succeeded, failed, or entrusted to the holders of its objects. A payment always ends in one of the first three. The page learns the outcome within a second or two from the node, and proves it at the next cut.

- **`entrusted` is only true for the round that was proven.** Every call has its outcome long before the next cut, so the library asks again there.
- **The leaf is filed under the last epoch of the transaction.** A page knows it for its own. For one it found by its hash alone, the node tries each epoch it remembers, 258 at most, and each one counts as a read of the visitor. The answer adds the list of the epochs, 40 bytes each, which ties the tree of one epoch to the state.
- **An absence is not "does not exist".** It is proven for one epoch only. It can also mean a transaction refused without a trace, for its signature, its form or its dates, or one already forgotten. The library gives it as `no_trace`, with the epoch.

**A cut does not last.** A node keeps ten, 4 minutes at full pace and 40 at rest, and one that has just restarted has none until the next. The library then says that the proof is not available yet, and asks again.

**What this asks from the tree:** the path of a key and the path that proves an absence, beside the tree itself, in the form of proof that the index already has; and the short form of `GetCut`, as an option of it. This work writes both.

## 10. The key

- **It is for small things.** A site creates it so that its users can act without leaving the page: a seat at a table, a few chips. It is an Ed25519 key, the kind that Chrome, Firefox and Safari all keep unreadable. A post-quantum key of the kind the network plans for its accounts is held by Chrome alone (tried: ML-DSA-65 in Chrome 159, Firefox 162 and Safari 27.0). What such a key may sign and own, and until when, is a rule of the network, written in the design of the signature algorithms.
- **What has value is signed by the wallet.** Any object with a public key and a `sign` function that receives the transaction and the message can take the place of the key of the page. The page asks, the app shows what it signs and signs. A passkey cannot do it: it signs a message of its own form, which the network does not accept.
- **The library creates the key in the page and keeps it in the browser's storage for this site, in a form the page itself cannot read back.** It can only ask for signatures. A malicious script on the page could use the key while the page is open, and could not carry it away. It could still empty what the key owns, which is why that stays small. **Browsers keep one storage per domain:** two games served under the same one share it, and each could use the keys of the other. The documentation of the library says so.
- **`create` gives the secret once, for a backup.** The caller has to show it. This is not a formality: Safari erases everything a site stored after seven days of use without a visit to it ([WebKit](https://webkit.org/blog/10218/full-third-party-cookie-blocking-and-more/)), except for a site added to the home screen. The library also asks the browser to keep the storage, which it may decline.
- **`import` takes the secret back**, on this device or another.
- **The key signs payments and calls.** It does not register a validator, which is the business of the owner's wallet.

Every signature covers the identity of the network, which the page takes from its network file and never from a node.

## 11. The library

A folder, `web/`, that a site copies next to its pages: a small JavaScript module, its TypeScript types, a worker, and the WebAssembly file. No dependency and no build step for the site. `just web` produces it.

**The work happens in a worker**, so checking signatures never freezes the page.

```ts
import { connect, keys } from "/bluepods/bluepods.js";

const chain = await connect({ network: "/network.json", nodes: "/nodes.json" });

const name  = await chain.resolve("river.poker");
const table = await chain.object(name.value.object);        // { value, trust, round }
const key   = await keys.open("player") ?? (await keys.create("player")).key;

const bet  = await chain.call(key, { pod, function: "bet", args, objects: [table.value.id], gas });
const done = await bet.final();                             // { value: "succeeded", trust: "told", round }
for await (const news of chain.live()) render(news);
```

```ts
type Trust = "proved" | "told";

interface Answer<T> {
  value: T;
  trust: Trust;
  round: bigint;
  proved?: { value: T; round: bigint };   // last proven value, when the live one is not proven yet
}

interface Start {
  kind: "file" | "founders" | "agreed" | "none";
  date: Date | null;
}
```

- **`connect`** takes the addresses of the files, not their parsed content: the identity of the network is the hash of the bytes. `trust` is optional.
- **Reads:** `status`, `validators`, `resolve`, `object`, `children`, `parent`, `coins`, and those of the node queries design.
- **Writes:** `transfer`, `split`, `create`, `write`, `give`, `attach`, `remove`, `call`. Each returns the hash at once, with `final()` for the outcome and `proved()` for its proof. The Go client gains the general `call`, which it lacks.
- **`live()`** is the feed. It resumes by itself after a cut or a change of node, and acknowledges what the caller has handled.
- **Identifiers are hexadecimal strings, amounts are `bigint`.**

**Errors** carry a code, since browsers give nothing usable: `unreachable`, with what was tried on each node; `entry_expired`, when the fingerprints of a node have run out, which the library sees by their date; `other_network`; `other_version`; `busy`; `too_large`; `unsupported`, for what the browser or this delivery cannot do; `changed`; `refused`, with the reason of the node. The library puts its own deadline on every wait, because a browser may never end one.

**Serving it.** Compressed with Brotli, the WebAssembly file goes from 5.3 to 1.1 MB. A site with a strict content policy must allow WebAssembly.

## 12. The live feed

The page opens one long stream, as the node queries design describes it. What browsers impose on it, measured:

- A stream silent for 38 seconds stays open in all four, with or without keep-alive messages.
- A reader that stops reading blocks the sender after 6 MB in Chrome and 13 MB in Firefox, and never before 64 MB in Safari. The node cannot rely on it, hence the acknowledgements.
- The library acknowledges when it has handled something, never on a timer, which a hidden tab slows down.

The page shows who signed a round on the word of the node, `told`, since signed headers are not in the feed.

## 13. What it touches, and what it waits for

| Area | Change |
|---|---|
| `internal/web` (new) | The entry: certificates, `Hello`, the list of messages, the session |
| `internal/network` | The limits shared between two doors, the new messages, transport left out of the browser build |
| `internal/index`, `cmd/node` | Second delivery: the path of a key in a cut, the short form of `GetCut` |
| `cmd/node` | `--web`, `--web-address`, one search for the visitors who want the same object |
| `pkg/client`, `pkg/daemon` | A transport that can be replaced, a signer that can be replaced, a committee believed by its age, the general `call` |
| `cmd/cli` | `bpctl web-entry` |
| `cmd/web`, `web/` (new) | The WebAssembly program, the module, its types and its worker |
| `Justfile`, CI | Building and testing in browsers |
| `go.mod` | `webtransport-go` 0.10, which works with the present `quic-go`, for the entry |

| Work | Why this waits for it |
|---|---|
| Limits for strangers (#55) | The allowances of section 4 |
| Listener mode (#48) | Where the entry is meant to run |
| Network file (#33) | The identity, the founders, the birth date of the network, which dates them, and the signatures that cover the network |
| The hash of each content in the state (#95) | The second delivery only: writing an object that some validators keep, and proving its content |
| Forgetting history | The trust file and its format. If it is not there, this work brings the file and the seven-day rule for clients |
| Node queries | The recent rounds, the transactions and the feed. The entry can ship before, without them |
| Provable state (#58) | The second delivery only |
| Object dates | The second delivery only: the network time in the proven state, which tells an old state from a recent one. The rest of that delivery works without it |

**Two deliveries.** The first reads, pays, creates objects and follows the network, and serves an explorer. The second adds the proofs, the words they change in sections 6 and 7, the general `call`, and every write that names an object only some validators keep, since the form of these transactions changes with the hash. Until then the library refuses them before any signature, with the code `unsupported`. A site where people hold something of value should wait for the second: a balance is only the word of a node until then.

## 14. What stays open

- **Many users behind one address.** A mobile operator or an office shares one IPv4 address between many people. Past 16 connections or 8 feeds, the next visitor is turned away and the library tries another node. The numbers come from the client tier and were not set for web visitors. To be adjusted by observation.
- **No limit on client connections in total.** The client tier bounds each address, not the sum. An open entry makes that easier to reach. Reported to the work on limits.
- **What any client can already cost a node**, here or on the ordinary port, and which this work reports without fixing: a long list of children is read under a lock that a commit needs.
- **A true but old state**, as section 7 says.
- **The weight of a verified round.** About 18 KB with the present signatures of validators. Post-quantum ones, under study, would make it some 200 KB. The page checks one round per cut at most, and the first of a visit is the only one it needs in order to show something proved.
- **A public page reaching a node on a local network.** Chrome is about to ask the user first. This only concerns development and private networks.
- **Content policies and fingerprints.** Browser makers discuss a keyword that a site's content policy would need before using fingerprints. Nothing to do today, to be followed.
- **An old committee can lie for seven days**, as the forgetting design explains. Same limit here.

## 15. Tests

- **Settings:** the entry sends each limit explicitly, read from the other end of the connection.
- **Records:** the warning before the end, and `entry_expired` after it.
- **Certificates:** one pinned fingerprint; the same list from two processes; the last second of a period and the first of the next; every certificate under the two-week limit.
- **Closed list:** every known tag, one by one, and an unknown one. Nothing passes before `Hello`. Another network and another version get their reason.
- **Limits:** a page and a native client on one address share one allowance. More requests on one session than it has streams, one after the other. The search for an object the node does not have counts each holder asked. An answer above the allowance is refused with its reason, and a visitor that does not read its answers holds no more than its share. Two visitors asking for one object cause one search. The holders never see more than the limit.
- **Off by default:** a node without `--web` opens no second port.
- **Trust:** each origin, the most recent first; one second under seven days and one over; a machine clock behind the date; nodes that agree, that disagree, and a single one. A node that replays old rounds does not make a committee younger. An agreed start is forgotten at the end of the visit. A newer trust file replaces a kept committee and a kept round. A committee many epochs old judges a recent round, and one that lost a third of its stake does not.
- **A lying node**, scripted, against the library: a changed content, a true content under another kind, headers one signature short, headers from an invented committee, an older version, a name past its end, an anchor below the last one seen, a false proof, a proof for another key, a false absence, a proof under the wrong epoch. None may come out as `proved`.
- **Writing:** an object that changed gives `changed` without a second signature. A false content makes the transaction fail and changes nothing, and one the last cut contradicts is never signed. An object being settled is `told`, then `proved` at the next cut.
- **Key:** it cannot be exported, survives a reload, comes back from its secret, and signs what the Go client signs, byte for byte.
- **In browsers, on every pull request that touches what the page is made of:** Chrome and Firefox run a page against a real cluster: connect, read, check, pay, write a replicated object, follow the feed, lose the node and move to another. Safari runs it where the test machine has a recent enough version, and by hand before a release otherwise. So does an iPhone.
- **Scenario:** `TestScenarioWebEntry` does the same from Go, on a listener, and checks that a validator which did not open the entry saw nothing but the questions put to holders.
- **Before the first delivery is called done:** a physical phone, over a real network, with a page served over HTTPS. Weight, time to first answer and time to verify are written in the pull request. The page runs alone. What the supervisor does by hand:
  1. Give a machine reachable from the internet, with one UDP port open, to run a node on.
  2. Turn off Wi-Fi on an iPhone, open the address they are sent, and wait for the word "done".
  3. Do it again on an Android phone, if there is one at hand.

## 16. Decisions

Decided by the supervisor:

- No server between the page and the node: a library in the page, an entry in the node.
- The entry is off by default, and meant for listeners.
- The page does not believe the node. What it cannot check is shown as such.
- The key never leaves the page.
- History is separate work.
- The wallet is an app, on phones and computers, never a web page. The key of a page stays in Ed25519, and is limited (2026-12-26, after the first approval).
- Every object has the hash of its content in the state, so no page gathers signatures of holders (2026-12-26, with the design of that hash).
- Two deliveries: first reading, paying, creating objects and following the network, then calling pods from a page, once a transaction carries that hash (2026-12-27).

Calls of this design:

- Go for the library, at 1.1 MB compressed.
- Two years of fingerprints, all given at once, and nothing stored, neither by the node nor by the page.
- Seven days of trust from a file or from the founders, as for a returning node, then the agreement of at least two nodes, shown as weaker.
- No content is presented as verified before the provable state.
- Two words, `proved` and `told`, in the type of every answer.
- One key per site, a backup handed over at creation, and an outside signer allowed.
- The checks run in a worker.

Left to the builder: the layout of the new messages, the names inside the worker, and how the test page reports.

## 17. Observable changes

- **New, operators:** `--web`, `--web-address`, `bpctl web-entry`. One more UDP port to open for whoever wants visitors.
- **New, messages:** `Hello`, then `GetProofs`, both on the entry.
- **Breaking, clients:** the index anchor request takes the committee of the caller. A wallet file keeps a dated committee in place of an epoch and a root.
- **Events:** `web.opened`, with the address. Nothing here changes the shared state.

**Documents of record.** They change in the same work as the code, once it is certain, and not before.

| Where | What |
|---|---|
| Whitepaper, section 5 "Verified reads" | Bootstrap trust by age, and the two words |
| Whitepaper, section 11 | The entry, its certificates, what goes through and what bounds it |
| Whitepaper, section 12 | What a page trusts: its site, then a committee |
| Roadmap | The TypeScript SDK leaves the list. A front end no longer needs a relay to reach a node, only something to serve its files |
| `README.md` | Opening an entry, and a page in ten lines |
| `test/TESTING.md` | The scenario, the event, the tests in browsers |
