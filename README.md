# BluePods

BluePods is a decentralized cloud, written from scratch in Go. The idea behind it is that not every validator should have to process every transaction. State is split into independent objects, each one held by a small subset of validators, and a transaction runs only on the holders of the objects it touches. Add more validators and the work spreads out instead of piling up, so capacity grows with the network rather than standing still. Two guarantees are non-negotiable, because they are what make a cloud worth building on. Nothing finalized is ever rolled back. And any backend can call any other atomically, in one finalized step, no matter who holds what. The price for both at once is a single global order that every validator sees, which caps throughput at what one machine can take rather than the whole fleet combined. The bet is that per-node bandwidth keeps climbing fast enough to make that a good trade.

A few choices do most of the work. There is no global state tree, only discrete objects, each with an ID, a version, an owner, and a replication factor. Two transactions on different objects can never collide, and when they hit the same one, catching it is a version check, not a lock. Ordering runs on a leaderless DAG in the Mysticeti lineage: validators produce vertices in parallel, with no proposer to bottleneck on, and a vertex is final once enough stake has acknowledged it two rounds later. Execution goes to where the data already lives, on an object's holders rather than the whole network, and the proofs of an object's state are gathered off-chain by the client, so their cost follows how widely the object is replicated, not how large the network has grown. The backends are called pods. They are Rust compiled to WebAssembly, sandboxed behind four host functions and nothing else.

This page is the short version. The rest lives in two documents of record: [VISION.md](docs/VISION.md) for why BluePods exists and how it sits against the Internet Computer, Sui, Solana, and Ethereum, and the [whitepaper](docs/WHITEPAPER.md) for how it actually works, from the object model through consensus, attestation, fees, the economic layer, and the security analysis. [test/TESTING.md](test/TESTING.md) walks through the scenario harness that tests it.

## Build and run

You will need Go 1.27 or newer and Rust with the WebAssembly target (`rustup target add wasm32-unknown-unknown`). Building the pod with `make release` also compiles the `wasm-gas` instrumenter and stitches gas metering into the deployed `build/pod.wasm`.

```bash
cd pods/pod-system && make release && cd ../..
go build -o node ./cmd/node
go build -o bpctl ./cmd/cli
```

A network is described by one file that every node is given. It names the founding validators with their stakes, the starting coins, and the settings all nodes must share. The simplest one has three founders on your own machine. Each founder has a node key, which stays on the machine that runs the node, and an owner key, which its rewards go to:

```bash
owner=$(./bpctl --key owner.key pubkey)

for i in 1 2 3; do
  ./bpctl network founder --key node$i.key --owner $owner --quic 127.0.0.1:900$i --stake 100000000 > founder$i.json
done

./bpctl network new --name local --system-pod pods/pod-system/build/pod.wasm \
  --founder founder1.json --founder founder2.json --founder founder3.json \
  --coin $owner=500000000 --coin $(./bpctl --key node1.key pubkey)=200000000 > network.json
```

Missing keys are generated. The last command also prints the fingerprint of the file, which is the identity of the network. Changing one byte makes another network. Then start the founders, each in its own terminal and in any order. The chain starts once two of the three are up:

```bash
./node --network network.json --key node1.key --quic 127.0.0.1:9001 --data ./data1 --faucet
./node --network network.json --key node2.key --quic 127.0.0.1:9002 --data ./data2
./node --network network.json --key node3.key --quic 127.0.0.1:9003 --data ./data3
```

`--faucet` lets anyone draw tokens from the starting coin of the first node, so it is for test networks only.

Any other node joins through one that is already running, with the same file:

```bash
./node --network network.json --key node4.key --quic 127.0.0.1:9004 --data ./data4 --bootstrap-addr 127.0.0.1:9001
```

A node that joins never goes live on state nobody attested. It checks the state it was served against a committee its source did not choose, and requires a stake quorum of that committee to attest the index root it recomputed for itself. In the first epoch that committee is the founders of the file, so there is nothing to pass. Later, pin a more recent one with `--trust-checkpoint <epoch>:<validator-root hex>`, the pair every node publishes as `epoch.validators.frozen`, taken from a node you already trust.

Only a node holding nothing syncs. Restart one over the data directory it has been running on and it resumes from the committed state it owns, then catches up through ordinary gossip. The same command works either way, since the node decides which it is from its data directory. The exception is a founder that lost its disk: starting it from the file again would make it sign its first rounds twice, so it asks the other founders first, refuses to start, and tells you to pass `--bootstrap-addr`.

Run on a terminal, a node draws a live dashboard: round, transactions per second, connected peers, committed transactions. Add `--log` if you would rather have plain logs, which is also what you get automatically when the output is not a terminal.

The network speaks QUIC, not HTTP, so you reach it through `bpctl`. With no command it opens an interactive console, a live header above a prompt, where you type `faucet`, `transfer`, `split`, the `object` commands, `coins`, `objects`, and `pubkey` as you go, and balances and transaction statuses update in place:

```bash
./bpctl --node 127.0.0.1:9001
```

Give it a command instead and it becomes a one-shot tool for scripts:

```bash
./bpctl --node 127.0.0.1:9001 status
./bpctl --node 127.0.0.1:9001 coin faucet <pubkey-hex> <amount>
./bpctl --node 127.0.0.1:9001 object holders <id-hex>
```

A node can also join an existing network as a validator, or sit in listener mode and watch without taking part in consensus. Run `./node -help` for the full set of flags.
