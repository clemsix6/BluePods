# Browser access design

**Goal:** A web page talks to a node directly, with no server in between, and checks the answers itself. A public explorer, a wallet and any site built on BluePods use the same library.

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
| Attestation of 67 holders checked | 35 ms | 34 ms | 34 ms | 48 ms |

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

In scope: the entry in the node, how a page finds and recognises a node, where its trust starts, what it verifies, how it gets attestations and proofs, the key kept in the page, and the library with its types.

Out of scope:

- **What a node answers about recent rounds and transactions, and the content of the live feed.** That is `2026-12-26-node-queries-design.md`. The entry carries those messages unchanged.
- **History.** A node with a database will answer through the same entry, with more messages.
- **The screens.**
- **One wallet for several sites.** A key belongs to the site that created it. The library lets an outside wallet sign (section 10), and does not build one.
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

**Who gathers the attestations of a replicated object**

| | What it trades off |
|---|---|
| **The node the page is connected to, and the page checks them** (chosen) | One open node is enough. It spends messages for a visitor, so they are counted |
| The page asks each holder | What the trial did. Every validator would have to open an entry |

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
| The requests and the feed of the node queries design | Attestation requests between nodes |
| `GetAttested` (section 8), then `GetProofs` and the short form of `GetCut` (section 9) | Everything the mesh uses, the full `GetCut` included |
| The faucet, which a node only serves with its own option | |

Any site may connect. The entry holds no session, no cookie and no privilege, so a hostile page can do nothing a program could not.

### What a visitor can cost

An address has one allowance, shared between this entry and the ordinary client port, and the numbers are those of the client tier. What changes is what counts against it, since some requests cost far more than one:

| What a visitor takes | What bounds it |
|---|---|
| Connections | 16 per address |
| Requests | 64 at once per address, 32 per second, bursts of 64 |
| Memory | 8 MB per address, 512 MB for all clients. On this entry an answer counts too, until it is sent; larger than the allowance, it is refused with that reason |
| Questions to holders | each holder asked counts as one request, whether to attest an object or to find one the node does not have |
| Lists and proofs | counted for what they make the node read, as in the provable state design |
| Feeds | 8 per address, 64 per node (node queries design) |
| Silence | closed after 20 seconds without a request, unless it carries a feed |

- **A question already being asked is not asked twice.** Visitors who want the same object share one round of questions, and the result is kept until the object or the epoch changes.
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

An explorer can live with that. **A wallet should ship a trust file refreshed at least once a week**, which a scheduled job on its host can do.

Whoever serves the page can already change its code. Starting from what the site ships therefore gives that person no power they did not have.

## 7. What the page checks

Each answer carries one of three words:

| Word | Meaning |
|---|---|
| `proved` | Checked down to the signatures of two thirds of the stake |
| `signed` | Signed by a quorum of the holders of this object, whose number is proven. It is genuine, and a later version may exist |
| `told` | The word of one node |

| Read | First delivery | Second delivery |
|---|---|---|
| Committee and stakes, a name, the objects of a key, the parent of an object | `proved` | `proved` |
| Content of a replicated object | `told` | `proved` if its version is the one of the last cut, `signed` if it changed since |
| A coin, a balance, any object everyone holds | `told` | `proved` if its version is the one of the last cut, `told` with the last proven value otherwise |
| Outcome of a transaction | `told` | `proved` once a cut has passed |
| Rounds, recent transactions, live feed | `told` | `told` |

**The first delivery proves names, lists and the committee, and no content.** The holders of a replicated object do sign it, but how many there must be is written in the object itself. A node that lies with the help of a single validator could present an object with one holder, that validator, and a signature that checks. Validators are safe from this because each of them records the number for every object. The page only learns it from the provable state.

- **The library gives the word, never the node.** A lying node would choose the best one.
- **The interface must show the difference.** The word is part of the type of every answer, so a developer meets it before the user does.
- **An answer is never stronger than its start.** With `start` at `agreed`, the word stays and `start` says what it rests on. Without a start, everything is `told`.
- **`round` is as strong as the word.** For `proved` it is the round the signatures cover. Otherwise it is the round the node gives.
- **A name has an end.** Its entry outlives its expiry by a few epochs, so the page compares the expiry with the epoch the quorum names before it calls a name `proved`.
- **Never backwards.** The page keeps the highest round it has verified, and refuses an anchor below it, on later visits too, as long as its start is a signed one.

**What stays open: a true but old state.** Signed headers carry no date. A node that shows last week's rounds at their normal pace fools a page that has seen nothing more recent. A page that opens for the first time compares the round of two nodes when its list has two. The second delivery closes most of it, once rounds are dated (`2026-12-26-object-dates-design.md`): the network time of the signed round comes with its signatures, so a page whose clock is right sees how old its state is. After a stop of the whole network its time runs late for a while, and a recent state then looks old. So the library gives the gap and rejects nothing for it: two nodes at the same network time are a network that is catching up.

## 8. Replicated objects

`GetAttested(object)` is served by the entry only. The node takes its copy or fetches one, asks the holders to attest it over the mesh, checks and aggregates their signatures, and answers with the object, the epoch, who signed, and the aggregated signature. For an object everyone holds, it answers with the object alone.

The page checks it. It computes the hash of the object, finds its holders from **the committee it has verified**, never from a list the node gives, and checks the quorum and the signature. A jailed validator still counts as a holder, since the network counts it as one.

The answer serves two purposes:

- **Changing** an object: the page signs its transaction, joins the attestations, and submits the whole. The check spares the user a fee for a transaction the validators would refuse. They check everything again, with the number of holders they know.
- **Reading** one: with the number of holders proven (section 9), the content is `signed`, or `proved`. Until then it is `told`.

**One request of the caller, one signature.**

- An attestation dies shortly after the end of its epoch, and the refusal only comes when the transaction is decided. The library then gathers new ones and submits the same signed transaction again.
- If the object itself changed, the transaction no longer applies: it names a version. The call fails with `changed`, and the caller decides. The library never signs again by itself, on content the user has not seen.
- An attestation from an epoch whose committee the page has not verified is asked for again.

Native clients go on asking holders themselves, so a validator never gathers attestations for strangers.

## 9. Proofs

This is the second delivery. It waits for the provable state (`2026-12-26-provable-state-design.md`).

Every 500 rounds, each node keeps a cut of the state, 25 seconds apart at full pace and 4 minutes at rest. Its root is covered by the signatures of any later round.

- **`GetCut(judge)`** exists in that design. The page asks for a short form of it: the signed headers, stopping at two thirds of the stake, the section roots, and the list of record entries at the signed round, which is what ties those signatures to the cut. The page computes the root of the cut from its sections, and finds it in that list. The form adds one value, the network time of the signed round. The lists of the cut itself are left out. About 18 KB with 100 validators, once per cut.
- **`GetProofs(cut, keys)`** is added. A key is an object or a transaction. For each, the node returns the leaf and its path, or the path that shows there is none. An object costs about 0.5 KB in a state of 10,000 objects and 0.7 KB in one of a million, plus its body. For the node, it is one small read: the upper levels of a cut are in memory, and the leaves are stored in groups.

**An object or a balance.** The page shows the live version, and asks for its proof in the last cut. Same version: `proved`. If it changed since, the live value stays `told`, or `signed`, until the next cut, and the answer also gives the last proven value with its round.

For a replicated object, the leaf proves the version, the number of holders, the parent and the deposit, and not the content, which only its holders know. The content comes from their attestation (section 8), now checked against a proven number. Together they give `proved`: this content, at this version, and no later one at the cut. The number every node records is set when the object is created and never changes, so it also serves for a version later than the cut, which is then `signed`. An object created since the cut is `told` until the next.

**A transaction.** Its status is one byte in the state: refused, succeeded, failed, or entrusted to the holders of its objects. A payment always ends in one of the first three. The page learns the outcome within a second or two from the node, and proves it at the next cut.

- **`entrusted` is only true for the round that was proven**, since the outcome may be written over it later. The library asks again at each cut, until an outcome appears or the transaction is about to be forgotten, one epoch after its last.
- **The leaf is filed under the last epoch of the transaction.** A page knows it for its own. For one it found by its hash alone, the node tries each epoch it remembers, 258 at most, and each one counts as a read of the visitor. The answer adds the list of the epochs, 40 bytes each, which ties the tree of one epoch to the state.
- **An absence is not "does not exist".** It is proven for one epoch only. It can also mean a transaction refused without a trace, for its signature, its form or its dates, or one already forgotten. The library gives it as `no_trace`, with the epoch.

**A cut does not last.** A node keeps ten, 4 minutes at full pace and 40 at rest, and one that has just restarted has none until the next. The library then says that the proof is not available yet, and asks again.

**What this asks from the tree:** the path of a key and the path that proves an absence, beside the tree itself, in the form of proof that the index already has; and the short form of `GetCut`, as an option of it. This work writes both.

## 10. The key

- **The library creates it in the page and keeps it in the browser's storage for this site, in a form the page itself cannot read back.** It can only ask for signatures. A malicious script on the page could use the key while the page is open, and could not carry it away.
- **`create` gives the secret once, for a backup.** The caller has to show it. This is not a formality: Safari erases everything a site stored after seven days of use without a visit to it ([WebKit](https://webkit.org/blog/10218/full-third-party-cookie-blocking-and-more/)), except for a site added to the home screen. The library also asks the browser to keep the storage, which it may decline.
- **`import` takes the secret back**, on this device or another.
- **Another signer can take its place:** an object with a public key and a `sign` function that receives the transaction and the message to sign. A browser extension or a device can then hold the key, and show what it signs. A passkey cannot: it signs a message of its own form, which the network does not accept.
- **The key signs payments and calls.** Registering a validator needs a BLS key derived from the same secret, and the page's BLS library derives a different one. That operation is left out of the page.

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
type Trust = "proved" | "signed" | "told";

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

**Errors** carry a code, since browsers give nothing usable: `unreachable`, with what was tried on each node; `entry_expired`, when the fingerprints of a node have run out, which the library sees by their date; `other_network`; `other_version`; `busy`; `too_large`; `changed`; `refused`, with the reason of the node; `no_quorum`, when too few holders attest. The library puts its own deadline on every wait, because a browser may never end one.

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
| `internal/attest` | A second BLS implementation for the browser build, since the present one needs C |
| `cmd/node` | `--web`, `--web-address`, gathering attestations for a visitor |
| `pkg/client`, `pkg/daemon` | A transport that can be replaced, a signer that can be replaced, a committee believed by its age, attestations through one node, the general `call` |
| `cmd/cli` | `bpctl web-entry` |
| `cmd/web`, `web/` (new) | The WebAssembly program, the module, its types and its worker |
| `Justfile`, CI | Building and testing in browsers |
| `go.mod` | `webtransport-go` 0.10, which works with the present `quic-go`, and `circl` |

| Work | Why this waits for it |
|---|---|
| Limits for strangers (#55) | The allowances of section 4 |
| Listener mode (#48) | Where the entry is meant to run |
| Network file (#33) | The identity, the founders, the birth date of the network, which dates them, and the signatures that cover the network |
| Attestation of the whole object (#19, #35) | What an attestation covers, the kind of an object, and how long former holders keep attesting |
| Forgetting history | The trust file and its format. If it is not there, this work brings the file and the seven-day rule for clients |
| Node queries | The recent rounds, the transactions and the feed. The entry can ship before, without them |
| Provable state (#58) | The second delivery only |
| Object dates | The second delivery only: the network time in the proven state, which tells an old state from a recent one. The rest of that delivery works without it |

**Two deliveries.** The first is everything but section 9. The second is section 9, and the words it changes in sections 6 and 7. An explorer can open with the first. A wallet that holds real value should wait for the second, since a balance is only the word of a node until then.

## 14. What stays open

- **Many users behind one address.** A mobile operator or an office shares one IPv4 address between many people. Past 16 connections or 8 feeds, the next visitor is turned away and the library tries another node. The numbers come from the client tier and were not set for web visitors. To be adjusted by observation.
- **No limit on client connections in total.** The client tier bounds each address, not the sum. An open entry makes that easier to reach. Reported to the work on limits.
- **What any client can already cost a node**, here or on the ordinary port, and which this work reports without fixing: an attested transaction is passed on to every peer before its signatures are checked, and a long list of children is read under a lock that a commit needs.
- **A true but old state**, as section 7 says.
- **A public page reaching a node on a local network.** Chrome is about to ask the user first. This only concerns development and private networks.
- **Content policies and fingerprints.** Browser makers discuss a keyword that a site's content policy would need before using fingerprints. Nothing to do today, to be followed.
- **An old committee can lie for seven days**, as the forgetting design explains. Same limit here.

## 15. Tests

- **Settings:** the entry sends each limit explicitly, read from the other end of the connection.
- **Records:** the warning before the end, and `entry_expired` after it.
- **Certificates:** one pinned fingerprint; the same list from two processes; the last second of a period and the first of the next; every certificate under the two-week limit.
- **Closed list:** every known tag, one by one, and an unknown one. Nothing passes before `Hello`. Another network and another version get their reason.
- **Limits:** a page and a native client on one address share one allowance. More requests on one session than it has streams, one after the other. A gathering counts its holders, and so does the search for an unknown object. An answer above the allowance is refused with its reason, and a visitor that does not read its answers holds no more than its share. Two visitors asking for one object cause one round of questions. The holders never see more than the limit.
- **Off by default:** a node without `--web` opens no second port.
- **Trust:** each origin, the most recent first; one second under seven days and one over; a machine clock behind the date; nodes that agree, that disagree, and a single one. A node that replays old rounds does not make a committee younger. An agreed start is forgotten at the end of the visit. A newer trust file replaces a kept committee and a kept round. A committee many epochs old judges a recent round, and one that lost a third of its stake does not.
- **A lying node**, scripted, against the library: a changed object, an object that claims a single holder, holders from an invented committee, one signature short, an aggregate from other signers, an older version, a name past its end, an anchor below the last one seen, a false proof, a proof for another key, a false absence, a proof under the wrong epoch. None may come out as `proved` or `signed`. A genuine older version may come out as `signed` at most.
- **Two BLS libraries:** each accepts what the other signs, and both refuse the same malformed points and signatures.
- **Writing:** attestations that expire on the way are gathered again under the same signature, and an object that changed gives `changed` without a second one.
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

Calls of this design:

- Go for the library, at 1.1 MB compressed.
- Two years of fingerprints, all given at once, and nothing stored, neither by the node nor by the page.
- Seven days of trust from a file or from the founders, as for a returning node, then the agreement of at least two nodes, shown as weaker.
- No content is presented as verified before the provable state, not even an object its holders signed.
- Three words, `proved`, `signed` and `told`, in the type of every answer.
- One key per site, a backup handed over at creation, and an outside signer allowed.
- The checks run in a worker.

Left to the builder: the layout of the new messages, the names inside the worker, how attestations are kept, and how the test page reports.

## 17. Observable changes

- **New, operators:** `--web`, `--web-address`, `bpctl web-entry`. One more UDP port to open for whoever wants visitors.
- **New, messages:** `Hello` and `GetAttested`, then `GetProofs`, all on the entry.
- **Breaking, clients:** the index anchor request takes the committee of the caller. A wallet file keeps a dated committee in place of an epoch and a root.
- **Events:** `web.opened`, with the address. Nothing here changes the shared state.

**Documents of record.** They change in the same work as the code, once it is certain, and not before.

| Where | What |
|---|---|
| Whitepaper, section 5 "Verified reads" | Bootstrap trust by age, and the three words |
| Whitepaper, section 11 | The entry, its certificates, what goes through and what bounds it |
| Whitepaper, section 12 | What a page trusts: its site, then a committee |
| Roadmap | The TypeScript SDK leaves the list. A front end no longer needs a relay to reach a node, only something to serve its files |
| `README.md` | Opening an entry, and a page in ten lines |
| `test/TESTING.md` | The scenario, the event, the tests in browsers |
