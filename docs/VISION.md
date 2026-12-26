# BluePods vision

## What this is

BluePods is a decentralized cloud. The goal is to host arbitrary backends, written as WASM modules called pods, on a subset of nodes rather than on every node in the network. The native token exists, but it is a means, not the point. The point is to be a place where someone can deploy a backend and its state, and have the network run it, store it, and keep it consistent, without that backend living on all machines.

The closest existing system in ambition is the Internet Computer. BluePods shares the vision and makes the opposite architectural choice at the center, which is the subject of the positioning section below.

## The token

The native token follows from what BluePods is. A cloud wants a stable medium of payment, not a speculative asset, so the token is utility-first and stability-oriented: it exists to pay for compute and storage and to secure the network. The more stable its value, the better the product. This is a deliberate rejection of the hybrid utility-plus-value posture most chains adopt, where the token is sold partly as an investment.

That stance settles two questions that a value-seeking token would answer differently. There is no scarcity burn. Burning fees manufactures scarcity and upward price pressure, which is exactly what a stable medium of payment should not have, so the token is left mildly inflationary instead. And issuance exists at all: a small, perpetual inflation pays validators and keeps the network secured, on the view that a cloud is healthier resting at low inflation than chasing a fixed cap. The bias is always to err on the low side of issuance, because low inflation is benign and easily corrected while runaway inflation is not.

Real price stability, a peg, and the data that would anchor it are later work. The commitment here is the direction: stability over scarcity, utility over speculation. The mechanics, the fee split, the issuance control loop, the supply accounting, live in the whitepaper.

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

## Non-goals

No state or subnet sharding. Splitting the network into independent shards or subnets would make cross-shard finality conditional on every shard involved, which breaks zero rollback and the atomic composability above. This is the deliberate divergence from the Internet Computer. Note that this is distinct from execution sharding, which BluePods does do: work is routed to an object's holders. The two uses of the word are kept separate as "state/subnet sharding" (a non-goal) and "execution sharding" (a core mechanism).

No separate consensus-less fast path. A fast path for single-owner objects, in the style of Sui, would finalize some transactions outside the global order, so the atomic composability above would hold on some transactions and not on others. BluePods accepts a slightly higher latency on simple transfers in exchange for one uniform guarantee across every operation.

## Positioning

Versus the Internet Computer. Same vision, opposite center. ICP hosts WASM backends on subnets of a few dozen nodes each, which scales by adding subnets but makes cross-subnet calls asynchronous and non-atomic, with application-level rollback left to the developer. BluePods keeps one global DAG, so a transaction settles all of its objects together whichever holders they sit on, and what it settled is never taken back, at the cost of the scaling that subnets buy. The claim is not synchronous calls between applications, which BluePods does not offer either. It is that the unit a developer composes over is final, so the failure ICP asks them to write compensating code for does not exist here.

Versus Sui. The closest cousin: the object model, version-based conflict detection, and the DAG consensus lineage all come from this family. Sui finalizes single-owner transactions on a distinct, faster path, so the guarantee profile depends on which path a transaction takes, while BluePods runs every transaction through the same order with one uniform guarantee. Sui also stores large payloads on a separate network with its own token; BluePods keeps that layer inside the same protocol and validator set, with no separate network or token.

Versus Solana. Solana makes the same bandwidth bet, but every validator executes every transaction in a single replicated state machine, driven by a leader-based pipeline. BluePods is leaderless and shards execution and storage across each object's holder set instead, while keeping every transaction inside the same global order.

Versus Ethereum. Ethereum's account model with a global state trie has every validator process every transaction, and capacity beyond that lives in an ecosystem of separate Layer 2 execution domains; composing across those domains is asynchronous and non-atomic, the same failure mode already noted above for ICP's subnets. BluePods decouples unrelated state into objects. The honest downside is that cross-object composability is bounded by the per-transaction reference cap, so the deep, many-contract compositions Ethereum's global state allows are harder here.

