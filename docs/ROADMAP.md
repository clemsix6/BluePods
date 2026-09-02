# BluePods roadmap

This document lists what is not built yet, in the order it will be built. When a chantier lands, its entry leaves this document and the whitepaper describes the result; the reasons behind the order live in VISION. Every chantier goes through the development workflow the project instructions describe: a spec sealed by the supervisor, a plan, implementation by batches, a final review.

## In order

| Order | Chantier | What it delivers | What it must leave open |
|---|---|---|---|
| 1 | Storage layer | Large payloads held by holders under erasure coding, with an availability certificate on the consensus path and the bytes off it; a static front end stored as a blob under a registered name | Holders of a blob computed by rendezvous over a group's members, main being group zero; a certificate that admits bytes living only with a group |
| 2 | Unlinkable ownership | Client-side encryption as the SDK default; one-time owner keys; an ephemeral key on creation and on reparent, carried where every node can index it for scanning; sponsorship as the default fee path; view keys | The ephemeral key must cover blobs as well as objects |
| 3 | Private networks | A registry of node groups frozen per epoch; a network field on objects; holders by rendezvous inside the group; a follower node role; content and arguments off the consensus path; the optional local interface | Nothing further: this is the substrate the committees reuse |
| 4 | Committees | A key per application shared among its holders at a two-thirds threshold; decryption gated by a policy the pod states; additive aggregation on ciphertext | |

### Storage layer

- The bytes never travel on the consensus path. The order carries the certificate and the metadata, and holders serve the bytes.
- Serving bandwidth is not rewarded until storage challenges exist (whitepaper, validator management), so durability rests on replication alone at first.
- A front end is a blob plus a name. Nodes speak QUIC only, so serving it to a browser is the job of the relay role described below.

### Unlinkable ownership

- A one-time key is a client-side derivation over a recipient's view and spend keys. The protocol adds the ephemeral key field and the index that lets a recipient scan created objects without fetching their bodies.
- Sponsored transactions exist. What changes is the default in the client, and the developer's relayer gating what it agrees to pay for.
- The owner of an unlinkable object scans instead of enumerating. The verifiable index keeps serving control proofs; it stops serving ownership by identity, which is the point.

### Private networks

- A prerequisite that also benefits main: the parent and the exact count of created objects declared in the header, so that creation executes on holders only instead of on every validator (whitepaper, open problems).
- The rules are fixed in VISION: one order, mutable references of one call within one network, declared operations as the seam toward main, public pod code, fees limited to the index entry, transit, and the minimum gas, follower nodes unpaid and outside consensus.
- The local interface has two calls: a synchronous query whose answer enters execution, and an effect delivered by the node after the result is stored, keyed by the transaction hash. Services are declared in the pod manifest and mapped in node configuration; a node refuses a pod it cannot serve. Private execution runs off the commit path.
- Open questions to settle in the spec: migrating an object to another group, and an encrypted replica on main so an application's data survives its group.

### Committees

- One key per application, never per object; the key is reshared at epoch boundaries as holders change.
- Decryption is a service path on holders, never a consensus path.

## Independent of the order

- Relays for HTTP. A commit-stream subscription message over QUIC; outbound intents written by a pod and delivered once by a relay; an inbound gateway that turns a verified webhook into a transaction under a key delegated over a subtree; the relay as a node role with a market. The same role serves a front end over HTTP.
- Developer experience. A declarative manifest and one deploy command; a local network in one command, which the test harness already provides; a client SDK in TypeScript; a guide from tables to objects.
- The site. It quotes the documents of record and gains a confidentiality section the next time it is touched, now that VISION carries one.

## Protocol debts

The open problems the whitepaper lists remain, in this order of urgency: inactivity detection and slashing, a mainnet prerequisite; storage challenges, needed as soon as the storage layer exists; fraud proofs for execution; contended-object patterns; cross-shard composability. Real price stability and the data that would anchor it sit with the mainnet prerequisites as well.

## Milestones

- A poker pod as the validation application: hidden hands by commit-reveal, the table as a shared object, identities on the unlinkable layer.
- A distributed testnet with measured finality and throughput, so the whitepaper's scaling section stops being an estimate.
- Mainnet prerequisites: slashing, fee constants set from observation, stability data.

## Not on the roadmap

VISION's non-goals: state or subnet sharding, a consensus-less fast path, private consensus, trusted execution environments, transaction anonymity. A rich runtime for pods on main belongs to the same list; the host interface a pod sees is a property of the network it runs on.
