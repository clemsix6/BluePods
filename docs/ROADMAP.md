# BluePods roadmap

This document lists what is not built yet, in the order it will be built. When a chantier lands, its entry leaves this document and the whitepaper describes the result; the reasons behind the order live in VISION. Every chantier goes through the development workflow the project instructions describe: a spec sealed by the supervisor, a plan, implementation by batches, a final review.

## In order

Three parts, each standing on the one before: a base on which honest nodes never disagree, the pages and the app through which people reach it, and the cloud itself.

### The base

Each of these changes what every node writes, signs or decides. Such a change is free as long as no public network runs, and asks every node to switch together afterwards, so they come first. Those that touch the format of a transaction land together, so that it changes once.

| Order | Chantier | What it delivers | Needs |
|---|---|---|---|
| 1 | Network file | One file describes a network: its founding validators, its starting coins, the settings every node shares. A network starts with all its founders, under the rules it keeps afterwards | |
| 2 | Three-round commit | Honest nodes decide alike whatever part of the DAG each one holds, and rounds advance on evidence rather than on a timer | 1 |
| 3 | Provable state | A joining node checks every byte it receives against what a stake quorum signed. A node keeps a bounded history and erases the rest, and a validator comes back by itself after a long absence | 2 |
| 4 | Network time and object dates | The network agrees on the time of each round. Every object carries the date it was created and the date it last changed, and a pod can rely on both | 2, 3 |
| 5 | Content hash in the state | Every node knows the hash of what every object contains, held or not. A copy is checked by hashing it, whoever gives it, and the grouped signatures of holders disappear. Every node gives the same answer for every transaction, succeeded or failed, and a client can prove it | 3, 4 |
| 6 | From the client to its turn | Three validators carry a transaction instead of all of them. A round has a limit of work; beyond it, a transaction waits in one line that every node shares, at a price that follows the length of that line. What is paid above the normal price is destroyed, so nobody gains by filling the network | 2, 5 |
| 7 | Keys that outlive their algorithm | A key names its signature algorithm, so the network can move to another one and nobody loses what they own. The keys of people are ML-DSA-65; those of nodes follow | 5 |
| 8 | Constants and leases | Every value of the protocol has a written reason, and the relations between them are tests. Names are rented in days, and the validators that enter or leave are limited per day | 1, 4 |
| 9 | Changing a rule on a running network | A price, a limit or a behaviour changes without stopping the network and without splitting it: every node switches at the same round, or stops before it | 2, 3, 4 |
| 10 | What a pod may contain | The node meters a pod itself, and refuses what depends on the processor or runs unpaid | |

Two subjects are not specified yet: what a pod may contain, and how the holders of an object are drawn, which belongs with the content hash. No pod but the system one is accepted on a public network before the first is built, because nothing else keeps two honest nodes from computing two results.

### The pages and the app

They read the base rather than change it, so they are built beside it.

- **Queries and live feed.** A node answers what an explorer asks about the recent life of the network, about an object or about a key, and announces what happens as it happens.
- **Direct access from a browser.** A page talks to a node with no server in between and checks the answers itself. It reads, pays and creates first; it calls pods once the content hash is in the state.
- **Public explorer.** Every round, transaction, object, node and name has a page and an address that can be shared.
- **Node dashboard.** The owner of a node sees how it is doing and acts on it, from a page on their own machine. Whatever moves money stays in the wallet.
- **Wallet.** An app, on phones and on computers, never a web page. A site that needs a key gets one of its own, limited in what it may sign and own. How an account survives a lost device, and lives on two, is not specified yet.
- **Archive.** A node whose operator turns it on keeps what the network did long after the others have forgotten it.

### The cloud

| Order | Chantier | What it delivers | What it must leave open |
|---|---|---|---|
| 11 | Storage layer | Large payloads held by holders under erasure coding, with an availability certificate on the consensus path and the bytes off it; a static front end stored as a blob under a registered name | Holders of a blob computed by rendezvous over a group's members, main being group zero; a certificate that admits bytes living only with a group |
| 12 | Unlinkable ownership | Client-side encryption as the SDK default; one-time owner keys; an ephemeral key on creation and on reparent, carried where every node can index it for scanning; sponsorship as the default fee path; view keys | The ephemeral key must cover blobs as well as objects |
| 13 | Private networks | A registry of node groups frozen per epoch; a network field on objects; holders by rendezvous inside the group; a follower node role; content and arguments off the consensus path; the optional local interface | Nothing further: this is the substrate the committees reuse |
| 14 | Committees | A key per application shared among its holders at a two-thirds threshold; decryption gated by a policy the pod states; additive aggregation on ciphertext | |

#### Storage layer

- The bytes never travel on the consensus path. The order carries the certificate and the metadata, and holders serve the bytes.
- Serving bandwidth is not rewarded until storage challenges exist (whitepaper, validator management), so durability rests on replication alone at first.
- A front end is a blob plus a name. Once open, a page talks to nodes directly, but a browser first loads it over HTTPS from a site whose certificate it knows, so serving it is the job of the relay role described below.

#### Unlinkable ownership

- A one-time key is a client-side derivation over a recipient's view and spend keys. The protocol adds the ephemeral key field and the index that lets a recipient scan created objects without fetching their bodies.
- Sponsored transactions exist. What changes is the default in the client, and the developer's relayer gating what it agrees to pay for.
- The owner of an unlinkable object scans instead of enumerating. The verifiable index keeps serving control proofs; it stops serving ownership by identity, which is the point.

#### Private networks

- A prerequisite that also benefits main: the parent and the exact count of created objects declared in the header, so that creation executes on holders only instead of on every validator (whitepaper, open problems).
- The rules are fixed in VISION: one order, mutable references of one call within one network, declared operations as the seam toward main, public pod code, fees limited to the index entry, transit, and the minimum gas, follower nodes unpaid and outside consensus.
- The local interface has two calls: a synchronous query whose answer enters execution, and an effect delivered by the node after the result is stored, keyed by the transaction hash. Services are declared in the pod manifest and mapped in node configuration; a node refuses a pod it cannot serve. Private execution runs off the commit path.
- Open questions to settle in the spec: migrating an object to another group, and an encrypted replica on main so an application's data survives its group.

#### Committees

- One key per application, never per object; the key is reshared at epoch boundaries as holders change.
- Decryption is a service path on holders, never a consensus path.

## Independent of the order

- Relays for HTTP. A commit-stream subscription message over QUIC; outbound intents written by a pod and delivered once by a relay; an inbound gateway that turns a verified webhook into a transaction under a key delegated over a subtree; the relay as a node role with a market. The same role serves a front end over HTTP.
- Developer experience. A declarative manifest and one deploy command; a local network in one command, which the test harness already provides; the browser library as the client SDK for TypeScript; a guide from tables to objects.
- The site. It quotes the documents of record and gains a confidentiality section the next time it is touched, now that VISION carries one.

## Protocol debts

The base settles two of the open problems the whitepaper lists: incorrect execution, since two holders that disagree make every node run the call, and proving the whole snapshot. The others remain, in this order of urgency: inactivity detection and slashing, a mainnet prerequisite; storage challenges, needed as soon as the storage layer exists; contended-object patterns; cross-shard composability. Real price stability and the data that would anchor it sit with the mainnet prerequisites as well.

## Milestones

- A poker pod as the validation application: hidden hands by commit-reveal, the table as a shared object, identities on the unlinkable layer.
- A distributed testnet with measured finality and throughput, so the whitepaper's scaling section stops being an estimate.
- Simulations of the constants under load, attacks included, before the values are frozen.
- Mainnet prerequisites: slashing, fee constants set from observation, stability data, and enough validators at the start. Below a hundred, or with a few of them holding most of the stake, a seat is cheap enough for one owner to weigh on an object or to block a change of rule, unless the minimum stake is higher.

## Not on the roadmap

VISION's non-goals: state or subnet sharding, a consensus-less fast path, private consensus, trusted execution environments, transaction anonymity. A rich runtime for pods on main belongs to the same list; the host interface a pod sees is a property of the network it runs on.
