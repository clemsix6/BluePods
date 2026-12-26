# BluePods vision

## What this is

BluePods is a decentralized cloud. The goal is to host arbitrary backends, written as WASM modules called pods, on a subset of nodes rather than on every node in the network. The native token exists, but it is a means, not the point. The point is to be a place where someone can deploy a backend and its state, and have the network run it, store it, and keep it consistent, without that backend living on all machines.

An application is three things: a backend, a database, and storage. Here the backend is a set of pods, the database is the object model with the DAG that orders every write to it, and storage is the large-payload layer the whitepaper leaves as planned work. The front end belongs there too, served from storage under a registered name. The goal is that launching an application means deploying to one network, with nothing of one's own to run, patch, back up, or keep awake.

The closest existing system in ambition is the Internet Computer. BluePods shares the vision and makes the opposite architectural choice at the center, which is the subject of the positioning section below.

## The token

The native token follows from what BluePods is. A cloud wants a stable medium of payment, not a speculative asset, so the token is utility-first and stability-oriented: it exists to pay for compute and storage and to secure the network. The more stable its value, the better the product. This is a deliberate rejection of the hybrid utility-plus-value posture most chains adopt, where the token is sold partly as an investment.

That stance settles two questions that a value-seeking token would answer differently. There is no scarcity burn: a fee at its normal price is never destroyed. Burning fees manufactures scarcity and upward price pressure, which is exactly what a stable medium of payment should not have, so the token is left mildly inflationary instead. One payment is the exception, the surcharge of a network that is asked for more than it can serve. It goes to nobody, because whoever received it would gain by keeping the network full. And issuance exists at all: a small, perpetual inflation pays validators and keeps the network secured, on the view that a cloud is healthier resting at low inflation than chasing a fixed cap. The bias is always to err on the low side of issuance, because low inflation is benign and easily corrected while runaway inflation is not.

Real price stability, a peg, and the data that would anchor it are later work. The commitment here is the direction: stability over scarcity, utility over speculation. The mechanics, the fee split, the issuance control loop, the supply accounting, live in the whitepaper.

Two more consequences follow from a cloud being the product. The person using an application never holds the token: transactions are sponsored, the developer pays the fees the way they would pay cloud credits, and no wallet surfaces. Whoever does hold value keeps it in an app, on a phone or a computer, never in a web page, because whoever takes over a site takes over the keys its pages can use. That makes stability a commercial prerequisite rather than a monetary preference, because a developer budgets in a currency, not in a volatile unit. Payment inside an application is a separate matter. For a consumer product it stays on the usual fiat rails, bridged into the network where an entitlement has to be recorded; on-chain payment is for the cases where strangers have to trust each other, marketplaces, escrow, creators paid directly.

## The problem

Most Layer 1 blockchains force a choice between throughput, decentralization, and state management. Ethereum keeps strong decentralization but every validator stores and processes the whole state, which caps throughput. Solana reaches high throughput through a leader-based pipeline, but the leader is a bottleneck and the hardware bar limits who can participate. Sui introduces an object model that allows parallel execution, but still has every validator process every transaction.

The common thread is that scaling usually means either trusting fewer validators or pushing work to a Layer 2. BluePods refuses both. Instead of having every validator do everything, it splits the work across the validator set: each object has a defined set of holder validators that store it, attest to it, and execute the transactions that touch it. A write to one of an application's objects involves only the ten to fifty holders of that object, not the entire network. State and execution are sharded by holders; the consensus that orders everything is not.

## Cardinal properties

Two properties are non-negotiable, because they are what make a decentralized cloud usable rather than just possible.

Zero rollback. A finalized operation is never reverted. Finality is deterministic and absolute, not probabilistic. A backend can treat a finalized write as permanent and build on it without defensive logic.

Global atomic composability within a transaction. A single transaction touches every object it declares, up to the per-transaction reference cap, atomically and consistently in one finalized step, whichever holders those objects sit on. Sharding the state across the validator set does not fragment that step: it lands everywhere or nowhere, never half of it on one holder set. Across transactions the client orchestrates the sequence, and zero rollback is what makes that cheap: each finalized step is solid ground rather than a provisional result, so a chain of them needs no compensating logic.

No centralized cloud offers the second property (AWS services are eventually consistent across regions and services), and no fragmented blockchain offers both at once. That combination is the wedge.

## The tradeoff we accept

Holding both properties requires a single global DAG with one total order. Every operation, from every app, passes through that order and is seen by every validator, even though each validator only stores and executes a fraction of the state.

The price is explicit. There is no horizontal scaling of throughput: total capacity is bounded by what one node can ingest and validate, not by the sum of all nodes, so adding validators does not raise the ceiling. And under a network partition, the system is CP: it stops rather than risk a rollback, so a global partition can halt the cloud until it heals. These are accepted, not overlooked.

The bet that makes this viable is bandwidth. Per-node bandwidth grows over time (the same wager Solana makes), so the cost of a global DAG becomes affordable, and a future data-availability split that keeps only hashes on the consensus path makes the bet easier to win without giving up the total order. The choice is atomicity and simplicity now, at the cost of horizontal scaling.

## Confidentiality

A server keeps secrets by position: it is the only party that sees, and it chooses what to show. A network where every validator sees every operation has no such position, so everything it keeps secret, it keeps with keys. That changes what can be promised, and how.

The protocol as the whitepaper describes it is transparent end to end. The sender of a transaction, the owner of every object, the content of every replicated object a transaction touches, the function called and its arguments, every balance, and the objects each transaction references are visible to every validator, and the verifiable index enumerates with proof everything a key owns. Any object is readable by its identifier from any node: there is no read access control, only ownership of writes. On this axis BluePods is today less private than the Internet Computer, whose messages are seen by the nodes of one subnet rather than by every node.

Anonymity in the sense of Monero is not the answer, because three load-bearing choices rest on data in the clear. References are declared so that conflicts are detected without execution, fees are derived from the header so that every node reaches the same number without consulting state, and the index is authenticated so that a client can verify an answer. Hiding a sender among decoys, an amount behind a commitment, or the objects a transaction touches would remove one of the three. What is compatible, and what BluePods commits to, is unlinkability: nobody can tie an object, a transaction, or a fee payment to a person. It is additive to the protocol, not a replacement of it.

The direction is layered, and each layer is a policy on the same substrate rather than a second architecture.

| Layer | What it adds | What it hides from the network |
|---|---|---|
| Main, encrypted | Client-side encryption as the SDK's default, so a pod never reads clear text. A store-shaped application needs no pod of its own and is indistinguishable from any other data. | The content, and for a pod-less application its very existence. |
| Unlinkable ownership | A one-time key per object, an ephemeral key so the recipient can scan, fees paid by a sponsor, view keys for chosen disclosure. | Who owns and who receives. The developer decides what is shown by handing out view keys, not by sitting on a server. |
| Private networks | A named group of nodes that follows the single order and holds and executes its objects among themselves, with content and arguments kept off the consensus path, and an optional local interface between a pod and the programs on those nodes. | The data and the computation, from everyone outside the group. The group is trusted for that application's state, and for nothing else. |
| Committees | The holders of an application share a key at a two-thirds threshold; decryption follows a policy the pod states; additive aggregation runs on ciphertext. | Read access, delegation, timed release, and aggregate analytics, on the same honest-holders assumption as attestation, with no hardware and no operator. |

The first layer asks nothing of the protocol. The others are direction, in that order, and the whitepaper describes none of them until a specification is approved.

Some rules hold across every layer, and they are what keeps the layers from becoming a second protocol. There is one order, and a private network is never a consensus of its own. Main is the default: a private network is for an organization that already runs machines, and if it were ever cheaper or more comfortable than the network itself, BluePods would degrade into a shared log under private silos, which is the outcome to refuse. The code of a pod stays a public singleton; the advantage of a private network lies in its data and its local services, never in hidden code. The host interface a pod sees is a property of the network it runs on, so a pod on main has exactly the functions the whitepaper lists and nothing else.

Some things stay visible whatever the layer, and are said in advance rather than discovered. The number of operations, objects, and fees per pod is public, so the traffic and the user count of an application are bounded from above by anyone who cares to count. The timing of writes sits in the global order and correlates with a person or a place. Business logic on main is public. And confidentiality is paid for in fees: an object per message, a relayer, cover traffic.

## Who this is for

Unification alone pulls nobody; the Internet Computer has offered everything on one network for years, with a serious stack and modest traction. People move for something they cannot get elsewhere, or that costs them dearly elsewhere. BluePods has two such audiences, and they need two different messages.

The first is the builder who already needs a chain. Today that means a chain for the tokens, a backend on a cloud, a database, and an indexer, glued together by hand. BluePods collapses that stack into one network, and the argument is not that it replaces a server but that it replaces being taken on trust. In order of weight: no accounts and no passwords to keep, because the key is the account; no user data held, because the user holds it encrypted; escrow and transfers that settle atomically and never roll back; an application that outlives its operator, with nothing to back up and nothing to restore.

The second is the self-hoster. They arrive as operators first, running a validator on a machine they own, and become developers of the private layer next, where that same node is their backend. For an organization with ten machines, a private network gives sharded storage and execution across those machines, rebalancing on churn, optimistic concurrency by version, an ordered log, and identity, with no partitioning, replication, or failover to configure, and with the replication factor as a choice per object inside the group.

That second audience is why the platform matters. The node is pure Go and the pods are Rust, so Apple silicon is a native target at no cost and Linux stays supported by construction. The stance is Apple first, never Apple only: development, tests, and a recommended validator on the Mac one already owns, and no design decision that requires it, so that no single vendor ever conditions the validator set. A validator is bound by what its network interface ingests and how fast it verifies signatures, which is where that hardware's single-thread performance and efficiency count. A machine is where a node runs, not the reason an application is here.

Both audiences deserve the list of what BluePods is not for, said before anyone asks: real-time workloads, since every write passes through the global order; heavy computation on main; secret algorithms on main; consumer traffic beyond what one node ingests; and analytics over everyone's data, which is a server-side computation on private inputs. Deployment is a declarative manifest and one command, not a dashboard. The world of HTTP is reached through relays: an outbound intent written by a pod and delivered once, an inbound webhook turned into a transaction by a key delegated over a subtree. External truth, a price or a random draw, is an oracle, a separate problem that no ordinary application needs.

## Non-goals

No state or subnet sharding. Splitting the network into independent shards or subnets would make cross-shard finality conditional on every shard involved, which breaks zero rollback and the atomic composability above. This is the deliberate divergence from the Internet Computer. Note that this is distinct from execution sharding, which BluePods does do: work is routed to an object's holders. The two uses of the word are kept separate as "state/subnet sharding" (a non-goal) and "execution sharding" (a core mechanism).

No separate consensus-less fast path. A fast path for single-owner objects, in the style of Sui, would finalize some transactions outside the global order, so the atomic composability above would hold on some transactions and not on others. BluePods accepts a slightly higher latency on simple transfers in exchange for one uniform guarantee across every operation.

No private consensus. A private network is a holder group under the single order, never a subnet with an order of its own. The moment a group ordered its own transactions, finality across groups would become conditional, which is the subnet sharding rejected above under another name.

No trusted execution environments. Enclaves move the trust to a chip vendor and to the absence of the next side channel, and their record holds several, one of which extracted a privacy chain's master key. Confidentiality here comes from keys held by people and by committees, never from hardware.

No transaction anonymity. Hiding a sender among decoys or an amount behind a commitment is incompatible with declared references and header-derived fees, as the confidentiality section explains. Unlinkability is the commitment; anonymity is not.

## Positioning

Versus the Internet Computer. Same vision, opposite center. ICP hosts WASM backends on subnets of a few dozen nodes each, which scales by adding subnets but makes cross-subnet calls asynchronous and non-atomic, with application-level rollback left to the developer. BluePods keeps one global DAG, so a transaction settles all of its objects together whichever holders they sit on, and what it settled is never taken back, at the cost of the scaling that subnets buy. The claim is not synchronous calls between applications, which BluePods does not offer either. It is that the unit a developer composes over is final, so the failure ICP asks them to write compensating code for does not exist here. On confidentiality the comparison runs the other way today: an ICP message is seen by the nodes of one subnet, a BluePods operation by every validator, and the confidentiality section above is the answer to that gap.

Versus Sui. The closest cousin: the object model, version-based conflict detection, and the DAG consensus lineage all come from this family. Sui finalizes single-owner transactions on a distinct, faster path, so the guarantee profile depends on which path a transaction takes, while BluePods runs every transaction through the same order with one uniform guarantee. Sui also stores large payloads on a separate network with its own token; BluePods keeps that layer inside the same protocol and validator set, with no separate network or token.

Versus Solana. Solana makes the same bandwidth bet, but every validator executes every transaction in a single replicated state machine, driven by a leader-based pipeline. BluePods is leaderless and shards execution and storage across each object's holder set instead, while keeping every transaction inside the same global order.

Versus Ethereum. Ethereum's account model with a global state trie has every validator process every transaction, and capacity beyond that lives in an ecosystem of separate Layer 2 execution domains; composing across those domains is asynchronous and non-atomic, the same failure mode already noted above for ICP's subnets. BluePods decouples unrelated state into objects. The honest downside is that cross-object composability is bounded by the per-transaction reference cap, so the deep, many-contract compositions Ethereum's global state allows are harder here.
