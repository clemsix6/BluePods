# Signatures that survive the fall of an algorithm

**Goal:** The day a signature algorithm is broken, the network moves to another one, and nobody loses what they own.

**Why now:** Attacks on elliptic curves are getting closer, and every signature of the network rests on one. No public network runs yet, so the formats can still change for free. Afterwards, an account could only move by its own signature, which is the very thing that would have fallen.

**Scope:** transactions, vertices, registrations and connections between nodes. The grouped BLS signatures of holders disappear with the content hash design (`2026-12-26-content-hash-in-state-design.md`).

## 1. What changes

| | Today | After |
|---|---|---|
| What names an account or a node | Its Ed25519 public key | A 32-byte hash that never changes, whatever its key becomes |
| Changing key | Impossible: a key is the account | One transaction. Objects, names and stake do not move |
| Losing the phone that holds the key | Everything is lost | A recovery key, kept apart, puts another one in place |
| An algorithm is broken | Everything is lost | A new number, then each account changes key |
| Signature of a person | Ed25519, 64 bytes | ML-DSA-65, 3,309 bytes |
| Signature of a node | Ed25519, 64 bytes | ML-DSA-44, 2,420 bytes |

ML-DSA is the post-quantum standard of NIST (FIPS 204). It uses no curve. Nothing here is written by hand: every algorithm comes from a published standard and a maintained library.

## 2. The identity

```
key hash  = BLAKE3(label, algorithm number, public key)
identity  = BLAKE3(label, key hash of the first key, key hash of the recovery key or 32 zeros)
```

Each formula has its own label. **The identity takes the place of the public key wherever one names somebody**: sender, sponsor, owner of an object, producer of a vertex, member, owner of a validator, founder. It has the same 32 bytes, so none of these fields changes shape, and pods see no difference.

An account that has only received never showed its key. Someone who breaks its algorithm has nothing to work on.

The weak keys of Ed25519, which today need a list of their own, have no equivalent here.

## 3. One algorithm for each use

| Number | Algorithm | Used by | Signature | Public key | Check | Why |
|---|---|---|---|---|---|---|
| 1 | ML-DSA-65 | People: transactions, sponsors, owners of validators | 3,309 B | 1,952 B | 96 µs | Decided by the supervisor. The security chips of Apple and Android phones make it, and not the smaller one |
| 2 | ML-DSA-44 | Nodes: vertices, registrations, connections | 2,420 B | 1,312 B | 62 µs | The lightest standard a node can sign twenty times a second |
| 3 | ML-DSA-65 and ECDSA P-256, both required | People, from a web page | 3,373 B | 1,985 B | 141 µs | Firefox and Safari cannot keep an ML-DSA key out of reach of a script (below) |
| 4 | SLH-DSA-SHA2-128s | Recovery keys, to change a key and nothing else | 7,856 B | 32 B | 140 µs | Rests on a hash alone, a different family. If ML-DSA falls, it stands |

A number out of its use is refused. Ed25519 has no number: no network has accounts to bring over.

The numbers in force belong to the version of the rules (rule change design). Adding one is a new version.

### What nodes sign, and why

At 100 validators and 50 ms per round:

| | Signatures, received by each node | One core | Proof given to a web page | |
|---|---|---|---|---|
| Ed25519 | 1 Mbit/s | 7 % | 14 KB | The curve this design leaves |
| Ed25519 keys renewed each epoch, certified by a post-quantum one | 1 Mbit/s | 7 % | 14 KB, and 225 KB per epoch | A curve broken within the epoch gives consensus away. Two kinds of keys, certificates, and rules to tell when a key stops counting |
| **ML-DSA-44** (chosen) | 39 Mbit/s | 12 % | 172 KB | One key, one signature. At rest, 4 Mbit/s |
| ML-DSA-65 | 53 Mbit/s | 19 % | 232 KB | A third heavier, for a margin that a key easy to replace does not need |
| FN-DSA-512 | 11 Mbit/s | not measured | 55 KB | The best size. Its standard is not published yet. A number can be added for it later |

### Two signatures side by side, for web pages only

A browser can hold a key that the page uses and cannot read, so a malicious script cannot carry it away. Tried on 2026-12-26 with ML-DSA-65: Chrome 159 does it, Firefox 162 and Safari 27 refuse the algorithm. There, the page would have to sign with its own code, and a script could steal the key.

**Number 3 asks for both signatures.** The P-256 key stays inside the browser, out of reach. The ML-DSA-65 key is held by the page. Stealing the account then takes a malicious script and a broken curve, where today either one is enough. The day a browser can hold ML-DSA, the account moves to number 1 with one operation.

**Not for everybody.** The pair adds 97 bytes and 45 µs to each transaction. Elsewhere, it only helps if ML-DSA falls before the curves, and the curves are what is being attacked. The recovery key answers that case. The French agency does advise pairs for the years of transition, except for hash-based signatures ([ANSSI](https://cyber.gouv.fr/enjeux-technologiques/cryptographie-post-quantique/faq-pqc/)). A wallet that wants to follow it can use number 3.

## 4. The transaction

A transaction carries a list of **authenticators** beside its body, in a fixed order: the sender, the sponsor if there is one, the new key if the transaction sets one.

| Field | Size | |
|---|---|---|
| Algorithm | 1 B | |
| Key | That of the algorithm | Empty if the state holds the key of this identity |
| The other hash of the identity | 32 B | What the identity needs, beside this key, to be computed again. Empty in the same case |
| Signature | That of the algorithm | Over the hash of the transaction, which covers the network |

A node computes the identity again from the key, then checks the signature. If the state holds a key for this identity, that one alone counts, and one carried in the transaction is ignored.

- **The body names identities, never keys.** Its hash does not cover the authenticators, since these signatures differ each time one signs. The same transaction signed twice is one transaction.
- **Sizes are exact.** A key or a signature that does not have the size of its algorithm is refused before any computation.
- **The key that counts is the one in the state where the transaction is ordered.** A node that checked a signature earlier keeps the result with the hash of the key it used, and checks again only if that key has changed since.
- **A transaction accepted in the line keeps its signature valid**, even if the key changes before its turn.

## 5. Changing key

**One operation, `set_key`, alone in its transaction.** It gives the new key in full, and the hash of the recovery key to use from now on.

- **It is signed by the recovery key if the account has one, by the current key otherwise.** A thief who has the phone can therefore spend, but cannot lock the owner out.
- **The new key signs too.** An account cannot end up under a key that nobody holds.
- **It counts from the next transaction in the order of the log.** The old key is refused from there.
- **It writes one entry in the state**, held by every node: the identity, the current key, the hash of the recovery key. It costs the deposit of its size, about a hundredth of a dollar.

**The same operation makes payments lighter.** An account may set the key it already has. Its transactions no longer carry it, and a payment goes from 5.7 to 3.7 KB. It pays off from about 35 transactions a year.

### The recovery key

It is made with the account, from the words that people already write down. The everyday key can then stay inside the chip of the phone, which never gives it out. Phone lost: the words put a new key in place.

- **It is optional.** Without it, 32 zeros take its place, and the current key changes itself.
- **It costs 32 bytes per transaction**, or nothing once the key is in the state.
- **The wallet also keeps the identity and the hash of the first key.** Both are public, and the words alone do not give them back.
- **It never signs anything but `set_key`.** It stays out of reach of whoever attacks the everyday key.

## 6. Nodes

**A member is named by its identity, and its entry holds its current key in full.** Vertices, votes, rewards and the draw of the holders use the identity, 32 bytes as today. The header of a vertex keeps its form. Only its signature grows, and carries no number: the entry of the member has it.

**Changing the key of a node is an operation of its owner**, `set_node_key`, signed by the new key as well. It takes effect with the next committee to be frozen. Each frozen committee holds the keys of its epoch, and a vertex is always judged by those of its own epoch, evidence of double signing included. The seat, the stake and the objects kept do not move. Today, this takes a second validator, a second stake, and 21 days.

A node has no recovery key: its owner does that job, and the owner has one.

**Connections between nodes** use the same key, in the TLS certificate. A peer is found by the key of its certificate among the current members. The key exchange is already post-quantum, by default in Go. Tried with the versions of the project: a connection opens in 1.3 ms instead of 0.8, with a certificate of 3.9 KB instead of 0.2.

**One more curve remains, the one browsers impose** on the certificates of the entry they connect to. Whoever breaks it can stand between a page and a node. They cannot make the page believe a false state, since the page checks the signatures of the validators.

## 7. The day an algorithm falls

### With warning

| Step | What happens |
|---|---|
| A new version of the rules adds a number | From that epoch, old and new keys both sign. Nobody has to do anything yet |
| Accounts move | One `set_key` each, whenever they like. The same for nodes, with `set_node_key` |
| A later version withdraws the old number | A signature under it is refused. An account that has not moved keeps everything, and its recovery key still changes its key |

The two versions can be months apart. An account whose key was withdrawn, and that has no recovery key, is frozen: nothing is taken, nothing moves. A later version may give it a way out, by a proof that it knows the secret its key was made from.

### Without warning

**The key of people falls.** An urgent version withdraws the number, in about twenty minutes under load once 90 % of the stake follows, three to four hours at rest (rule change design). What was stolen in between is not given back, since nothing is ever undone. Safe during that time: accounts that never signed, and objects nobody noticed. Then each account takes a new key with its recovery key.

**The key of nodes falls.** Whoever breaks it signs in the name of validators, so consensus can no longer be trusted to change its own rules. The operators stop, agree on the last state, and start again under new keys. This procedure does not exist yet, as the rule change design says. This design gives it what it lacks today: owners whose recovery key still proves who they are.

**BLAKE3 is the one thing that cannot be changed this way.** Identities, objects and the state rest on it. Nothing published threatens it.

## 8. What it weighs

Measured on one core of an Apple M3 Max, or computed from the figures of the protocol constants design. 100 validators.

| | Today | After |
|---|---|---|
| A payment | 440 B | 5.7 KB, or 3.7 KB with its key in the state |
| Checking its signature | 34 µs | 96 µs |
| Receiving 100 payments per second, three copies each | 1 Mbit/s | 14 Mbit/s |
| Same, at the limit of 1,000 per second | 11 Mbit/s | 137 Mbit/s |
| Signatures of vertices, full pace, then at rest | 1, then 0.1 Mbit/s | 39, then 4 Mbit/s |
| 10,000 rounds on disk, signatures of vertices | 0.06 GB | 2.4 GB |
| What a page downloads to check one round, for everything it reads at that round | 14 KB | 172 KB, and 131 KB for the keys of the committee, once |
| Same, time to check 67 signatures in a browser | 77 ms | 6 ms |

The browser figures are those of the same JavaScript library for both, run in Node.js. A payment keeps its price: its bytes count for 23 of the 100 gas it already pays. A page that checks every cut, 25 seconds apart at full pace, receives 55 kbit/s.

## 9. Formats touched

| Format | Change |
|---|---|
| Transaction | Loses its two signatures, gains the list of authenticators. Sender and sponsor become identities, same size |
| Declared operations | `set_key`, `set_node_key` |
| Vertex | Its signature takes the size of its algorithm. The producer becomes an identity, same size |
| Entry of a node, founders in the network file | The key with its number, in place of 32 bytes |
| Member, frozen committee | Identity, number, key in full |
| State | One entry per account that set a key, covered by the state root |
| Key files of nodes and wallets | The 32-byte seed, with its number |
| TLS certificate between nodes | An ML-DSA-44 key |

## 10. Order

All of section 9 comes before the first public network. It goes after the network file, which already puts the network in every signature, after the staked entry and exit, which creates the owner of a validator, and after the content hash, so that no BLS key is ever derived from a key of the new kind.

The change of the transaction is made together with those of the content hash and of the transaction line, if the three are ready.

Can wait, by adding a number: FN-DSA for nodes, several keys for one account, passkeys, which sign a message of their own form.

## 11. Tests

- **Standards:** the published test vectors of each algorithm, and signatures made by a second library, accepted and refused alike.
- **Identity:** a right key with the wrong other hash, a wrong number, a number out of its use, a size off by one: refused before the signature is computed.
- **Same transaction, signed twice:** one hash, applied once.
- **Pair:** one good signature out of two is refused, whichever it is. A key of number 1 cannot be presented as half of a number 3, nor the reverse.
- **Key change:** signed by the current key while there is a recovery key: refused. Without the signature of the new key: refused. An old signature ordered just after the change is refused, one in the line is not. An account that never had an entry recovers with its first key lost.
- **State key:** a carried key that differs from the one in the state changes nothing. A transaction without a key for an identity unknown to the state is refused.
- **Node key:** the change takes effect at the same vertex on every node. A vertex of the epoch before is still judged by the old key, and so is evidence of double signing. Holders and seats do not move. Peers find the node again under its new certificate.
- **Side by side:** a test network goes from one number to another under load, then withdraws the first one. An account that did not move is refused, then recovers.
- **Joining:** a new node receives the entries of keys through a cut, and refuses a false one.
- **On a cluster:** a wallet changes key, pays with the new one, and the old one no longer pays. A validator changes key and goes on proposing.

## 12. Observable changes

- **Breaking, formats:** section 9. Every key, wallet and test network is made again.
- **Command line:** what a wallet prints is an identity. `key set`, `key recover`, `validator set-key`. Creating a wallet shows the recovery words once.
- **Clients:** a wallet asks whether the state holds its key before it leaves it out.
- **Events:** `key.set`, with the identity and the two numbers. `validator.key_set`, with the epoch where it takes effect.
- **New dependency:** a library for SLH-DSA, which the standard library of Go does not have yet. ML-DSA comes from the standard library.
- **Documents of record**, in the same work as the code. Whitepaper: section 1 on ownership, section 3 on the transaction, section 5 on the vertex and its signature, section 10 on registration, section 11 on joining, section 12 on what the network trusts. The roadmap loses its entry on post-quantum signatures, if it has one.

## 13. Choices for the supervisor

ML-DSA-65 for people is already decided.

1. **A recovery key, optional, that only changes the everyday one.** Recommended. It covers a lost phone, a stolen key and the fall of ML-DSA, for 32 bytes per transaction. Without it, the last two cases have no answer.
2. **ML-DSA-44 for nodes, with one signature and one key.** Recommended. It takes 39 Mbit/s at full pace with 100 validators, and 4 at rest.
3. **Two signatures for web pages, until every browser can hold an ML-DSA key.** Recommended. Without it, a malicious script on a page can steal an account in Firefox and Safari, which the browser access design promises to prevent.
