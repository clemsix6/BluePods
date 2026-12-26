# Protocol Constants Implementation Plan

> **For agentic workers:** each batch belongs to the work that owns the code it touches. It is executed there, on its own branch, one task at a time, **each task ending in exactly one commit**. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement the values and the relations of the spec. Each value is defined once, and each relation is a test.

**Architecture:** The sizes move first, each in the package that already holds it. The prices then move out of the engine into the network file, defined once in `internal/genesis`, which `internal/state`, `internal/validation` and `internal/consensus` already import. New amounts come last, in one batch, because they change every test that names one.

**Spec:** `docs/superpowers/specs/2026-12-26-protocol-constants-design.md`. Section numbers below (§) refer to it.

## Global constraints

- **A value is defined once, with a name, and a test reads it by that name.** No comment states a figure the code holds.
- **A relation test says what breaks for a user**, in its failure message, and computes both sides from the named values. It sits in the package that sees them all.
- **A test that names an amount reads it from the prices**, or derives it from them. Batch 5 removes the literals that are left.
- Tests run in the foreground, one package at a time, bounded. Scenarios are run by the session, on GitHub, never by an implementer.
- Each batch edits the whitepaper lines its values make wrong, in the same pull request.
- The repository is public: no personal name, path or secret. Commits: title with no prefix, body lines `[+] [-] [&] [!]`, no footer.

## Batches

| Batch | Subject | Spec § | Owner | Starts after | Marks |
|---|---|---|---|---|---|
| 1 | Largest transaction | 3, 4 | Network | #27 | |
| 2 | Largest vertex, largest committee | 3, 4 | Consensus | #71, batch 1 | |
| 3 | Values written several times | 7 | Network | #27, #35 | |
| 4 | Prices and shared settings in the network file | 7 | Validators | #33 whole | `review`, complex |
| 5 | New unit and new prices | 4 | Transactions | batch 4, in a quiet window | `review`, complex |
| 6 | Minimum copies | 4 | Transactions | batch 5, the content hash in the state | |
| 7 | Gas per validator and per round | 4 | Transactions, with Consensus | #16, batch 5 for `leaf_gas`, `gas_bytes` and `max_gas` | own spec first |
| 8 | Return of a stake after 21 days | 3, 4 | Validators | network time, staked entry | complex |
| 9 | Issuance, in network time | 4 | Validators | Batch 4, network time | complex |

Batches 1 to 3 do not wait for the others. Batch 4 fixes a file format, and batch 5 the amounts everything later is written with: in both, a wrong version still compiles and passes its own tests.

**Not here:** direct sending, compact parent links, a transaction in a few vertices, and the index on disk. Each has its owner and its own plan. The last section says what each has to satisfy.

---

# Batch 1: the largest transaction

### Task 1.1: 256 KB (integration)

**Files:** `internal/validation/shapes.go`, its tests, `docs/WHITEPAPER.md` (section 7).

- [ ] `maxTransactionContent` goes from 1 MB to 256 KB.
- [ ] Relation test in `internal/validation`: a transaction that names `maxObjectRefs` objects of `types.MaxObjectContent` bytes, each with its proof for the largest committee, is accepted. It is built with the real types, not computed, so that a field added to an object shows.
- [ ] Limit tests: the largest accepted size, one byte more, and the refusal by name at submission and in a vertex.

# Batch 2: the largest vertex

### Task 2.1: The largest committee

**Files:** `internal/validators`, which every user already imports.

- [ ] The largest committee a judge accepts, 1,000, is named once: `validators.MaxCommittee`. The cut, the trust file and the index anchor read it as each lands.

### Task 2.2: 384 KB (integration)

**Files:** `internal/consensus/vertex_limits.go`, `internal/validation` (the transaction limit becomes readable from outside), their tests, `docs/WHITEPAPER.md`.

- [ ] `maxVertexBytes` goes from 8 MB to 384 KB.
- [ ] Relation test: a vertex that names a committee of `MaxCommittee` and carries one transaction of the largest size is accepted. At 88 bytes per parent, the two weigh 342 KB.
- [ ] `maxVertexParents` becomes that same committee. Today it allows 8,192 parents, whose links alone weigh almost twice the new limit.
- [ ] `TestProduction_FillsVerticesWithinTheLimit` stays green at the new size: what does not fit leaves in the next rounds, in order, with nothing lost.

# Batch 3: values written several times

### Task 3.1: One definition each (integration)

- [ ] The largest message lives in `internal/network`: `pkg/client` and `pkg/daemon` read it there. A test in `internal/consensus` holds `maxPendingShareBytes` at no less than it, where a comment says so today. The two are equal.
- [ ] The depth of an ancestry, 256, lives in `internal/index`: `internal/consensus/walk.go` and `pkg/client/recovery.go` read it there.
- [ ] The number of peers a relay picks, written twice in `cmd/node/handlers.go`. Skip it if direct sending has removed the relay by then.

# Batch 4: prices and shared settings in the network file

### Task 4.1: One definition of the prices (complex)

**Files:** create `internal/genesis/prices.go`; modify `internal/consensus/fees.go`, `internal/consensus/commit.go`, `internal/state/state.go`.

- [ ] `FeeParams` becomes `genesis.Prices`, with JSON names. `StorageDeposit` moves with it.
- [ ] `state.computeStorageDeposit`, `safeMul` and `safeAdd` go: they mirror the engine's own because the two packages could not share them. Both now call `genesis`.
- [ ] No amount changes in this task. Every existing test passes unmodified, except for the name of the type.

### Task 4.2: The file carries them (complex)

**Files:** `internal/genesis/network.go`, `cmd/cli/network.go`, `cmd/node/config.go`, `test/harness/`.

- [ ] New fields: `prices` and `min_stake`. Both are required: a file without one is refused by name. The minimum of copies comes with batch 6, which is the first to read it.
- [ ] Refused as well: a zero gas price, zero instructions per gas, a minimum of gas above the largest budget, a zero lease or grace, a refund above 100%, a minimum stake above the supply. **A burn share above 100% too**: `SplitFee` subtracts it, so the pool would wrap around and create money.
- [ ] `MinValidatorStake` stops being a constant, and founders are checked against the file. Bonds and registrations stay as they are: enforcing the minimum there belongs to the staked entry work, and `WithMinStake` stays unset until then.
- [ ] The defaults live in `internal/genesis`, which `bpctl network new` and the relation tests both read. In this batch the amounts are those of today. Only the epoch length changes, from 1,000 to 7,200 rounds.
- [ ] Test: two files that differ by one price have two identities, and their nodes refuse each other.

### Task 4.3: Relations of the file, and the documents (integration)

- [ ] In `internal/genesis`, on the default values, for 100 and 200 validators:
  - the minimum stakes of all validators fit in 30% of the default supply;
  - the minimum stake is at least a third of what each of them stakes on average, when 30% of the supply is staked;
  - the supply times the largest per-mille factor fits in 64 bits;
  - the longest lifetime of a transaction covers a day, at 75 ms per round.
- [ ] In `internal/consensus`, beside `epoch_length_test.go`, since `genesis` cannot import the engine: the default epoch is no shorter than the grace given to the proofs of the previous one. The same relation for the common depth is written by #16, which brings that depth.
- [ ] Whitepaper section 9: one table of the values with their reasons replaces the table marked as placeholders.
- [ ] Scenario `Fees` passes with the prices read from the file.

# Batch 5: new unit and new prices

**When:** every test that names an amount changes, about forty files. The batch waits for a moment when no other pull request touches `internal/consensus/*_test.go`, `internal/state` or `test/scenarios`. The leader sets it.

### Task 5.1: Tests stop naming amounts

- [ ] Every literal amount becomes a price, a multiple of one, or a named budget of the test. No price changes yet: the suite stays green before and after.

### Task 5.2: The unit and the amounts (complex)

- [ ] One token is 1,000,000 units: `genesis.Token`, used by `bpctl` to read and print amounts. The default supply is 100 million tokens, and the default minimum stake is a thousandth of it.
- [ ] **Before anything else, the entry is weighed**: a directory of a million objects, with the ledger, the state tree and the index on disk, after compaction. The deposit is the bytes per object that a node without the content keeps, times 3.19 units, rounded up to the next hundred. The 1,200 below come from 368 bytes, 148 of them measured on a prototype of the index. If the index is on disk by then, the real one is weighed, before and after compaction, with one child per parent, the worst case. Otherwise the figure of the prototype stands, and the work that brings the index weighs it.
- [ ] Prices, in units: gas 1, minimum 100, entry 1,200. The other flat prices stay at 100: reparent, delete, and the three changes of a name. Handing over a whole coin is a reparent, so it costs 200, where a payment costs 100.
- [ ] **The price of a name is not here.** 13,700 a day needs leases counted in days, and comes with them (#74). Charged by epoch, a name would cost 120 tokens a year at rest and 800 under load, instead of 5. Until then the rate per epoch stays.
- [ ] A payment declares 100 gas in the client, where it declares 1,000 today. Without this, it costs ten times the approved price. The constant is shared, so each call gets its own budget:

| Call | Gas measured | Budget |
|---|---|---|
| Split, which is a payment | 59 | 100 |
| Merge | 65 for 2 coins, 100 for 4, 118 for 5, 625 for 40 | 100, plus 20 per coin past the second |
| Everything else, object creation included | More than 100 for 4 KB | As today |

- [ ] These budgets are for what runs. From task 5.3 on, the client adds the part of everyone, except for a payment: 100 covers both, 59 to run and 27 for everyone.
- [ ] A payment declares the minimum, or its part of everyone plus 65 if that is more, as with larger signatures.
- [ ] Test: each call succeeds within its budget with at least a tenth to spare, at 2, 5 and 40 coins for a merge. A budget too short loses its fee.

### Task 5.3: What the formula charges (complex)

**Files:** `internal/genesis/prices.go`, `internal/genesis/network.go`, `internal/consensus/fees.go`, `internal/state/state.go`.

- [ ] The format of the file changes. `storage_fee` goes, because its meaning does, and the price of a referenced object goes, because its bytes pay. Five fields come: `copy_deposit` 65, `coin_deposit` 400, `singleton_copies` 200, `leaf_gas` 8, `gas_bytes` 160. A file in the old form is refused by name.
- [ ] The deposit of an object is `copies × copy_deposit + entry`, without the number of validators.
- [ ] The deposit of a singleton, which every node keeps, depends on the function the header names. `split` of the system pod creates coins and nothing else: `coin_deposit + entry`. Any other singleton can weigh 4 KB: `singleton_copies × copy_deposit + entry`. **The pod alone is not enough**, since `create_object` of the system pod makes plain objects without copies, which would fill every node at the price of a coin.
- [ ] One function computes the deposit from the header, and both the engine and the state call it. If the state priced by the kind it sees while the engine prices by the header, a refund would create money.
- [ ] **What the protocol writes itself has no header.** A delegation position pays no deposit today and still pays none here: the staked entry work gives it that of a coin, and settles it when the position is topped up, rewarded and taken back. That work also creates coins at a boundary, so the deposit of a coin is readable without a transaction.
- [ ] **The part of everyone** is `leaf_gas` per leaf of the state tree, plus 1 per `gas_bytes` bytes of the whole attested transaction, rounded up. The leaves: 1 per coin or object every node keeps, created or changed, the gas coin included; 2 per object kept by its holders; 1 for the result of the transaction, or 2 when holders run it. One function computes it, and the client calls the same.
- [ ] What the code may run is the gas declared **less** the part of everyone: the same gas never pays for both. The file also moves `max_gas` from 10,000 to 2,500.
- [ ] A transaction declares at least its part of everyone, and at least the minimum. Below, it is refused by name at submission, on gossip and at commit, never the vertex. **The upper bound stays at commit too**: `deductFees` is the only place that checks `max_gas` there today, so whoever changes that function keeps it. Test: a vertex that carries a transaction above `max_gas` is applied, and the transaction is refused.
- [ ] The fee is the part of everyone, whole, plus the rest of the gas declared times the share of the validators that run the call. The deposits and the flat fees come on top. How the share is computed belongs to the draw of the holders.
- [ ] **A deletion destroys nothing any more.** The 5% it keeps, and a deposit with nobody to refund, join the fees of the epoch, in the three places of `internal/consensus/commit.go` that call `SubSupply` with the reason `deletion`. The supply no longer moves there, and the harness check follows. `supply.burned` keeps its name, for the price of a full network and for lost income: its reason `deletion` disappears, which is a breaking change to state in the commit.
- [ ] The client adds the part of everyone to its budgets by itself. A payment stays at the minimum, which covers both.
- [ ] Tests: the same object costs the same deposit at 10 and 1,000 validators; a 4 KB singleton pays the high price whoever creates it; the refund returns 95% of what was locked, whatever the number of validators has become; a payment still costs 100, one that changes 40 coins at least 336 plus its bytes, one that changes 40 objects of 4 KB at least 1,739, and one of 256 KB at least 1,639; a call that uses more than the gas declared less its part of everyone fails; a zero `gas_bytes` in the file is refused; supply is conserved over create, delete, delegate and undelegate, failure after debit, and a coin that cannot cover its fee.

### Task 5.4: Relations of the prices, and the documents (integration)

- [ ] In `internal/genesis`, on the default values:
  - one day of payments at 100 per second, deposits included, moves less than 1% of the supply;
  - a payment costs the minimum: its part of everyone and what it runs fit in it;
  - the largest useful transaction, 40 objects of 4 KB, pays its part of everyone and can still run an ordinary call within `max_gas`.
- [ ] Whitepaper: section 9 on the deposit, where "5% is burned" and "the only burn in the protocol" become a share for the rewards; section 7, the two sentences on the burn of a deletion; section 10, the total supply that a deletion no longer lowers. `test/TESTING.md`, and the amounts the explorer and `bpctl` print.
- [ ] Every scenario that moves money, on GitHub.

# Batch 6: the minimum of copies

**The minimum is 19, and it goes with the content hash in the state** (#95). Without the hash, a quorum of holders is enough to rewrite an object, and nineteen copies do not hold.

### Task 6.1: An object below the minimum is refused (integration)

- [ ] The network file gains `min_replication`, required. A file whose minimum exceeds the number of its founders is refused, and says so. `bpctl network new` gains `--min-replication`, since a small network has to lower it. The harness sets it.
- [ ] A transaction that declares a created object with fewer copies than the minimum, other than zero, is refused by name: at submission, on gossip and at commit. **Never the vertex that carries it**: one transaction would otherwise get the vertices of honest nodes dropped.
- [ ] When validators leave until fewer remain than the minimum, an object is held by all of them, and creation still works.
- [ ] Relation tests, at 100 and 200 validators:
  - with a third of hostile seats, the chance that all the holders of an object are hostile stays under one in a billion;
  - a coin costs no more than an object at the minimum of copies. At 6 copies it would cost more, 400 against 390.
- [ ] The scenarios that use 3 or 5 copies state it in their file.

# Batch 7: gas per validator and per round

**This one has its own technical spec**, written by its owner: the transaction line design. It says where a transaction waits, when it pays, how long the line may grow, and what a client sees. It takes the limits, the part of everyone and the price of a place in line from the constants design.

What it must satisfy, as tests:

- [ ] No validator runs more than 5,000 gas in a round, nor more than 2,500 for objects. Relation test: `max_gas` is no more than half a round.
- [ ] The part of everyone counts for every validator, holder or not. Relation test: full rounds fit in 500 Mbit/s with 200 validators and the signatures of the code. It reads by name the gas of a round, the bytes per gas, the shortest round, the number of vertices that carry a transaction, and how many times a node receives each vertex. It fails when any of them moves too far. **Until direct sending lands, a vertex arrives about ten times and this test cannot pass**: the later of the two works writes it.
- [ ] Relation test: the worst round changes 625 leaves at most, `gas per round / leaf_gas`. The time of one leaf is measured by the provable state work, which keeps the worst round under 20 ms on four cores.
- [ ] Three fields join the prices in the network file: `round_gas` 5,000, `line_rounds` 50, and `price_step` 200, the rise in thousandths per round of work ahead. Each half is `round_gas / 2`, and a file whose `max_gas` exceeds it is refused by name.
- [ ] Relation test on the default values: the last place costs between 5,500 and 20,000 times the normal price. Under it, blocking payments for a day costs less than a third of consensus.
- [ ] What a transaction pays above the normal price leaves the supply, with the event `supply.burned` and the reason `congestion`. Whitepaper section 9: the paragraph that says there is no burn, and the one on validators who create traffic for themselves, say what is destroyed when the network is full and why.
- [ ] When every call goes to the holders of one object, payments still run at 2,500 gas per round.
- [ ] Two transactions on the same object keep their order.
- [ ] Every node runs the same transactions in the same rounds, after a restart and after a sync.

# Batch 8: the return of a stake

### Task 8.1: 21 days (integration)

It is part of the staked entry work, whose section 11 left the delay open.

- [ ] The delay is 21 days of network time, for every way out: departure, partial withdrawal, delegation taken back.
- [ ] Relation test: the delay is at least twice the trust a newcomer gives to an old committee. The two values sit in different works, so the second to land writes the test.
- [ ] A stake on its way out is still counted as reachable by a sanction.

---

# Batch 9: issuance

### Task 9.1: A yearly rate, in the network file (integration, complex)

**Files:** `internal/consensus/thermostat.go`, `internal/consensus/epoch_rewards.go`, `internal/genesis/network.go`, `cmd/cli/network.go`, `cmd/node/settings.go`, `test/harness/`.

- [ ] The network file gains `issuance`, required: the rate at launch, 50, its bounds, 10 and 200, in thousandths a year, the band of the share staked, 250 and 350, and the largest change of the rate, 10 per 21 days. It also gains `test`, false by default.
- [ ] A file without issuance, or with a rate that can only be zero, is refused by name unless `test` is true. `bpctl network new --test` writes such a file, for the harness and local networks.
- [ ] An epoch mints `rate × supply × time of the epoch ÷ one year`, where its time is the network time between its two boundaries. The product goes through a wide integer. Nothing reads the clock of the machine.
- [ ] The rate moves with the same time, so that it changes as fast on an idle network as on a busy one.
- [ ] The settings of a node no longer carry any of this: two nodes set differently would diverge.
- [ ] Relation tests: a year of idle rounds and a year of rounds at full speed mint the same amount, to one part in a thousand; the rate moves by one point at most while a stake leaves; the rate at launch is within its bounds; a year at launch issues more than 20 full days at 27 times the normal price destroy.
- [ ] Tests: a public network without issuance is refused, a test network is not; an epoch whose time does not move mints nothing; the supply stays exact at every round.
- [ ] Test, on the loop alone: started from 95% then from 2% of the money staked, with people who answer within two months, the share settles between 25 and 35% within two years and leaves the band no more.
- [ ] Whitepaper section 10: the rate is counted in network time, in place of the paragraph that ties it to epochs.

---

# What the other works have to satisfy

| Work | Owner | The test to write with it |
|---|---|---|
| Direct sending | Network | `TestScenarioVertexTraffic20` with its bound lowered from 12 copies to 2 |
| Compact parent links | Consensus | An empty vertex of 200 parents weighs under 1 KB |
| A transaction in a few vertices | Transactions | At 10 nodes, a payment sits in 3 vertices at most, and still commits when the first node that took it stops |
| The hash of the content in the state (#95) | Signatures | What a validator set aside does not earn leaves the supply, with the event `supply.burned` and the reason `set_aside`; nobody else earns more. Whitepaper section 10, on the total supply |
| Index on disk | Disk | Memory does not grow with the number of objects, past the size of its cache. An object alone under its parent takes no more than the bytes its deposit pays for, 148 for the index, which needs the tree from child to parent to disappear |

Without the first two, the relation on the link stays broken. Without the fourth, 100 million objects do not fit in memory.

These relations of §3 hold between values that are not in the code yet. The work that brings the last value of each writes its test.

| Relation | Written by |
|---|---|
| A third of the validators filling their vertices does not cost the leader its turn | Consensus, with the wait for the leader (#16) |
| The wait for the leader covers a quorum, then the farthest validator | Same |
| The wait for the leader stays under the pace at rest | Same |
| The common depth stays within the shortest epoch | Same |
| A transaction can be signed a day ahead, even under load | Batch 4, which sets the epoch |
| A full vertex leaves for every peer before a send is cut | Network, with direct sending |
| History covers the cuts being served, plus the common depth | The forgetting work |
| A cut can be downloaded before it is dropped | Provable state (#58) |
| A newcomer receives its share slower than it copies it, with the 21 days between two draws | The draw of the holders |
| The shortest epoch leaves room for the draw, 100 rounds instead of 50 | Same |
| Execution takes at most half a core | Batch 7 |
| Updating the state tree takes under 20 ms of a round, on four cores, at worst | Batch 7, or provable state (#58) if it lands after |
| The state changes slower than a newcomer downloads it, at worst | Same |

## Changing a rule on a running network

Approved, and a feature of its own, with its own spec and plan. Until it exists, a network keeps the values it was born with.

## Deployment notes

- Batches 1, 2, 4, 5, 6 and 9 change what a node accepts or the network file: every node of a network moves together, and test networks start again.
- Breaking for clients: the prices, the unit and the smaller transaction. Breaking for operators: the network file changes in batches 4, 5, 6 and 9, and an older file is refused by name.
