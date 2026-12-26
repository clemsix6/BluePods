# BluePods

BluePods is a decentralized cloud, written from scratch in Go. The idea behind it is that not every validator should have to process every transaction. State is split into independent objects, each one held by a small subset of validators, and a transaction runs only on the holders of the objects it touches. Add more validators and the work spreads out instead of piling up, so capacity grows with the network rather than standing still. Two guarantees are non-negotiable, because they are what make a cloud worth building on. Nothing finalized is ever rolled back. And any backend can call any other atomically, in one finalized step, no matter who holds what. The price for both at once is a single global order that every validator sees, which caps throughput at what one machine can take rather than the whole fleet combined. The bet is that per-node bandwidth keeps climbing fast enough to make that a good trade.

A few choices do most of the work. There is no global state tree, only discrete objects, each with an ID, a version, an owner, and a replication factor. Two transactions on different objects can never collide, and when they hit the same one, catching it is a version check, not a lock. Ordering runs on a leaderless DAG in the Mysticeti lineage: validators produce vertices in parallel, with no proposer to bottleneck on, and a vertex is final once enough stake has acknowledged it two rounds later. Execution goes to where the data already lives, on an object's holders rather than the whole network, and the proofs of an object's state are gathered off-chain by the client, so their cost follows how widely the object is replicated, not how large the network has grown. The backends are called pods. They are Rust compiled to WebAssembly, sandboxed behind four host functions and nothing else.

This page is the short version. The rest lives in two documents of record: [VISION.md](docs/VISION.md) for why BluePods exists and how it sits against the Internet Computer, Sui, Solana, and Ethereum, and the [whitepaper](docs/WHITEPAPER.md) for how it actually works, from the object model through consensus, attestation, fees, the economic layer, and the security analysis. [test/TESTING.md](test/TESTING.md) walks through the scenario harness that tests it.

## Build and run

You will need Go 1.26 or newer and Rust with the WebAssembly target (`rustup target add wasm32-unknown-unknown`). Building the pod with `make release` also compiles the `wasm-gas` instrumenter and stitches gas metering into the deployed `build/pod.wasm`.

```bash
cd pods/pod-system && make release && cd ../..
go build -o node ./cmd/node
go build -o bpctl ./cmd/cli
```

Bring up a local cluster across a few terminals, one bootstrap node and as many joiners as you want:

```bash
./node -bootstrap -quic 127.0.0.1:9000 -data ./data1
./node -bootstrap-addr 127.0.0.1:9000 -quic 127.0.0.1:9001 -data ./data2 -insecure-bootstrap
./node -bootstrap-addr 127.0.0.1:9000 -quic 127.0.0.1:9002 -data ./data3 -insecure-bootstrap
```

A node that syncs never goes live on state nobody attested, so it refuses to start without a trust anchor. The anchor is `-trust-checkpoint <epoch>:<validator-root hex>`, the pair every node publishes as `epoch.validators.frozen`, taken out of band from a node you already trust: the joiner rebuilds that epoch's validator set from the snapshot it was served, checks it hashes to the pinned root, and then requires a stake quorum of exactly that set to attest the index root it recomputed for itself. `-insecure-bootstrap` skips all of it, which is what the founders above use while the committee is still forming and there is no stable set to pin.

Only a node holding nothing syncs. Restart one of the commands above over a data directory it has already been running on and it resumes from the committed state it owns, catching up through ordinary gossip: it fetches no snapshot and proves nothing to anyone, because none of that state is foreign to it. Keep passing the same flags either way — the node decides which it is from its data directory, and the anchor is what it needs if that directory turns out to be empty. This is also what lets a cluster come back from being fully stopped, where the first node back has no live quorum to be attested by.

A data directory only opens with the version of the node that wrote it, or one that stores things the same way. Any other refuses to start and leaves the directory untouched. The way out is an empty directory, from which the node joins the network again. That holds for the node that founded it too: over an empty directory it needs `-bootstrap-addr` and an anchor, since `-bootstrap` would found another network.

Run on a terminal, a node draws a live dashboard: round, transactions per second, connected peers, committed transactions. Add `--log` if you would rather have plain logs, which is also what you get automatically when the output is not a terminal.

The network speaks QUIC, not HTTP, so you reach it through `bpctl`. With no command it opens an interactive console, a live header above a prompt, where you type `faucet`, `transfer`, `split`, the `object` commands, `coins`, `objects`, and `pubkey` as you go, and balances and transaction statuses update in place:

```bash
./bpctl --node 127.0.0.1:9000
```

Give it a command instead and it becomes a one-shot tool for scripts:

```bash
./bpctl --node 127.0.0.1:9000 status
./bpctl --node 127.0.0.1:9000 coin faucet <pubkey-hex> <amount>
./bpctl --node 127.0.0.1:9000 object holders <id-hex>
```

A node can also join an existing network as a validator, or sit in listener mode and watch without taking part in consensus. Run `./node -help` for the full set of flags.
