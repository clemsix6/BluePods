# Network file design

**Goal:** One file describes a network: its founding validators, its starting coins and the settings every node must share. Every node, client and wallet is given that file, and its fingerprint is the identity of the network.

**Why now:** Three problems share this one cause.

- Settings that decide consensus are local flags. Two honest nodes started with different epoch lengths freeze different committees and stop agreeing, and a listener never receives one of them at all.
- Nothing names the network. A payment signed on a test network is valid on any other where the same key holds the same coin, and a vertex is accepted from a network with other rules.
- The founding committee forms while the chain is already running. The committee of epoch 0 is refrozen at each registration, at a round that differs between nodes, and that has split a real cluster. The relaxed quorum of the bootstrap regime exists only to survive this phase.

**Guiding principle:** What the nodes of a network must agree on is written before the first of them starts. Nothing about it is learned from a peer.

---

## 1. The file

```json
{
  "name": "example",
  "born_at": 1798318800000,
  "system_pod": "<hex>",
  "epoch_length": 1000,
  "max_churn": 0,
  "founders": [
    {"key": "<hex>", "owner": "<hex>", "bls_key": "<hex>", "bls_proof": "<hex>", "address": "203.0.113.4:9000", "stake": 100000000}
  ],
  "coins": [
    {"owner": "<hex>", "amount": 900000000}
  ]
}
```

It holds what may differ from one network to another. What is the same for all of them (fee schedule, commission, voting cap, minimum stake) stays a constant of the protocol: two versions of the node that disagree on it are two protocols, not two networks. Section 6 keeps those apart with a version number.

**Its fingerprint is the BLAKE3 hash of its bytes.** Anyone can recompute it with a standard tool, and there is no canonical form to define. Reformatting the file makes another network, which fails loudly at the first connection. The fingerprint is that of the starting file: a setting changed later by the chain does not touch it.

**Loading is strict.** Refused: an unknown field or trailing data; no birth date; no founder; a founder without owner, or whose owner is its own node key; a key, BLS key or coin owner present twice; an invalid proof of possession; an address that does not parse or is too long; a stake below the protocol minimum; a founder whose owner has no starting coin, since that coin receives its rewards; an epoch length below the protocol minimum; a total supply large enough for a stake computation to overflow.

**The shortest epoch is 50 rounds.** A node knows the committees of three epochs only: the one its commit cursor is in, the one before and the one after. Production can therefore run at most one epoch ahead of the cursor, and if the last round of an epoch took longer than that to be decided, each would wait for the other for ever. Fifty rounds leave room for the longest wait of the decision rule and for a long run of absent designated producers after it. It is also the window during which an attestation of the previous epoch is still accepted, which must not outlast an epoch. A test in the consensus package fails if that window ever exceeds the minimum.

**Each founder names its owner,** the key its stake and its rewards belong to. The node key stays on a machine that is always on, so it must not be the one that holds the money. The owner is written now because this format cannot change once networks exist. From this work on, the rewards of a founder go to its owner's starting coin. Taking the stake out of reach of the node key comes with staked entry and exit.

**The birth date** is the planned launch, in milliseconds since the Unix epoch. It is the date of everything that exists before the first decided round, the founding committee included. Nothing in the node reads it yet: the network time and the web clients that check the founders will. It enters the file now for the same reason as the owner.

The total supply is the sum of the stakes and of the coins. No founder is privileged: the order of the list has no effect.

**Building it.** Each founder runs one command on its own machine, which prints its entry from its node key and the public key of its owner. It refuses the same key in both roles. Another command assembles the entries and the coins, takes the launch date or else the time of the machine, checks the result with the rules above, writes the file and prints the fingerprint. No private key leaves its machine.

## 2. Starting a node

`--network <file>` becomes mandatory. The node refuses to start when its system pod does not hash to the one in the file, or when its data directory belongs to another fingerprint.

| Data directory | Upstream given | Key | What happens |
|---|---|---|---|
| Holds the node's own state | any | any | Resumes from it, as today |
| Empty | yes | any | Syncs from the upstream, as today |
| Empty | no | founder | Starts from the file |
| Empty | no | not a founder | Refuses, and asks for an upstream |
| Left by a sync that was refused or interrupted | yes | any | Syncs again, as today |
| Left by a sync that was refused or interrupted | no | any | Refuses, and asks for an upstream |

**A founder that lost its disk must not start again from the file:** it would sign its first rounds twice. Before signing, accepting or writing anything, a founder with an empty directory asks each of the others one question: the last vertex it holds signed by this key, and the lowest round it holds. If one of them shows such a vertex, whatever its round, or is running without round 0, the node refuses to start and asks for an upstream. So it does when a founder is reached and gives no usable answer, since that is not an absence. The error names that peer, by key and address, and what it showed: a single lying founder can block a start, so the operator must know which one. When nobody can be reached, it starts: this is what the first founder up looks like. The consensus work covers what remains, a node receiving a vertex of its own that it does not hold.

**A founder that starts late** does not sync. It starts from the file and catches up like a node that was stopped at round 0.

**Genesis is one write.** Coins, counters, tracker entries, live validators, commit cursor, fingerprint and the mark that this state is the node's own reach the disk together, before any background loop runs. A sync does the same when it adopts its state. The mark alone then says that the directory is complete, and a node killed at any moment either redoes the whole step or resumes.

**One list of settings.** The four ways to build the consensus engine (start, resume, sync, listen) take their options from the same function, fed by the file alone. A listener follows the table above like any node, and stays a listener when it resumes.

**No snapshot before the first decided round.** A snapshot cannot say that no round was decided, so a node that joined on one would skip round 0. A joiner waits for the first real one.

**The faucet becomes an option, off by default.** Any caller can make a node sign a transfer out of its own starting coin, for the amount of their choice. Only the bootstrap node owned such a coin; now any node whose key is given one does. Without `--faucet`, a node answers that its faucet is disabled, and the command line shows that answer. The option is separate from `--test-hooks`, which also opens the control of network partitions: a public test network can offer the first without the second.

## 3. The founding committee

`consensus.New` receives the founders in place of a validator set. The committee of epoch 0 is theirs, frozen before any loop starts and never recomputed: not by a registration, not by a bond, not by a restart, not by what a snapshot claims. The live set is a different thing. It is restored from disk or from the snapshot, and starts as a copy of the founders. The file is read as a source of stake once, at genesis: a founder that has withdrawn everything and restarts stays at zero.

Every round follows the strict rule, from round 0. The chain therefore starts once founders holding two thirds of the voting weight are online, one founder being enough when it is alone.

A validator that registers during epoch 0 enters the committee at the first boundary, as in any other epoch. Until then it may produce vertices, without weight.

**Removed:** the relaxed regime as a whole, meaning the strict latch in memory, on disk, in the sync state and in the node status, the count of staked members that arms it, the grace and buffer windows and the minimum validator count. The rounds-are-relaxed test stays and answers no until the consensus work removes the old rule. Vertex-triggered production stays off, as it is today with several validators.

**One fix on the way:** a founder that starts first produces round 0 with nobody to send it to, and a node re-announces its last vertex only when that vertex is above round 0. Left as is, a network whose founders start one after the other would never leave round 0.

## 4. Joining

The file already names the committee of epoch 0, so it is a trust anchor. Without `--trust-checkpoint`, a joining node checks its state against that committee. This works while the network still holds epoch 0; later the join is refused and asks for a checkpoint, as today.

`--insecure-bootstrap` is deleted. It existed for founders that joined before any committee was stable, and nobody is in that position any more.

## 5. The identity in what is signed

Every signature covers `BLAKE3(label, network identity, message)`, computed by one shared function, with a distinct label per type of message:

| Message | Signed by |
|---|---|
| Transaction, sponsored or not | Sender, sponsor |
| Vertex header | Producer |
| Object attestation | Holder |

A signature is then worth nothing on another network, nor for another type of message. The transaction hash includes the identity as well, and so do the object IDs derived from it.

The proof of possession of a BLS key does not change. It already has its own domain tag, and it only counts inside a founder entry or a transaction, both tied to one network.

**Clients never ask a node which network it is on.** A malicious node would choose the network the user signs for. The client library, the command line and the daemon receive the file and take the identity and the system pod from it; today the command line takes the system pod from the node it connects to. A wallet file records the identity it was used with, and refuses another one.

## 6. Refusal at connection

The protocol name negotiated when a connection opens becomes `bluepods/<version>/<identity>`, in place of the fixed `bluepods/1` written in four places. The identity separates two networks. The version separates two releases of the node that hold the same file but not the same protocol constants, which would otherwise connect and then split without a word. It is one constant, raised by any release that changes a rule or a format nodes must share, and a test fails when one of the constants of section 1 changes without it. A node, a client or a daemon of another network is turned away during the handshake, before any message is read. The error shown says that the other side is on another network or another version.

This is a convenience, not the protection. Someone who copies the name gets a connection, and the signatures of section 5 refuse everything it sends.

## 7. Observable changes

- **Breaking, node flags:** `--network` appears. So does `--faucet`, without which a node no longer serves the faucet. `--bootstrap`, `--initial-mint`, `--min-validators`, `--epoch-length`, `--max-churn`, `--transition-grace`, `--transition-buffer` and `--insecure-bootstrap` disappear.
- **Breaking, formats:** sync state, persisted epoch state, node status (the strict latch leaves it), every signed message, transaction hashes. A chain started before this change cannot be continued.
- **Breaking, client library:** the client is built from a network file instead of a system pod ID.
- **Command line:** `--network`, and the two commands of section 1.
- **Event:** `genesis.seeded`, once, with the identity, the number of founders and the supply.

## 8. What this does not solve

- Two thirds of the founding stake must be online for the chain to start. The founders choose each other, so this is theirs to arrange.
- Changing a setting on a running network still needs an agreed procedure. The file only fixes the starting values.
- A founder that lost its disk while every other founder is unreachable signs round 0 a second time. It cannot go further alone, and stops once it receives its own vertex.

## 9. Tests

- **File:** each refusal of section 1, with the exact limit and one past it, the shortest epoch included; two files that differ by one byte have two identities.
- **Epoch 0:** the committee never changes after construction, across registrations, bonds, a restart and a sync; two nodes fed the same registrations at different rounds hold the same committee.
- **Genesis:** a node killed before the write redoes it whole; killed right after, it does not redo it and the founders are there; a directory of another network is refused.
- **Founders:** each row of the table in section 2; a founder whose vertex a peer already holds refuses to start, and the error names the peer; founders started one after the other leave round 0.
- **Settings:** the four constructions hold identical settings.
- **Supply:** a founder that withdrew its whole stake and restarts gets nothing back, and the supply identity holds. Today each restart gives it its genesis stake again.
- **Faucet:** without the option, the request is refused with its reason and the node's coin has not moved.
- **Connection:** two networks refuse each other, and so do two versions with the same file.
- **Signatures:** the three existing failing tests on network replay become the regression tests; for each type of message, a signature made for another network or under another label is refused, by the node and by the client.
- **Scenarios:** a founder started long after the others catches up; a node and a client carrying another file are refused, and a payment captured on one network changes nothing on the other. The harness writes the keys and the file before launching, so every node is a founder with an equal stake and the stake setup phase disappears. What only that phase exercised (sync, registration and bond while the cluster forms) moves to dedicated scenarios first. Nodes that join later take the verified path. The founder-heavy option goes, with the one scenario using it moved to equal founders. The one scenario whose epochs are shorter than the minimum is raised to it, with its waits.
- Whitepaper sections 5, 10 and 11, `README.md` and `test/TESTING.md` change in the same work.

## 10. Order

Two deliveries. The first is sections 1 to 4, which the consensus work waits for. The second is sections 5 and 6, after the change that makes an attestation cover the whole object.
