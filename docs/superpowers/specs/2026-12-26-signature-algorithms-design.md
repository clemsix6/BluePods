# Signatures that survive the fall of an algorithm

**Goal:** The day a signature algorithm is broken, the network moves to another one, and nobody loses what they own.

**Why now:** Attacks on elliptic curves are getting closer, and every signature of the network rests on one. No public network runs yet, so the formats can still change for free. Afterwards, an account could only move by its own signature, which is the very thing that would have fallen.

**Scope:** transactions, vertices, registrations and connections between nodes. The grouped BLS signatures of holders disappear with the content hash design (`2026-12-26-content-hash-in-state-design.md`). How the wallet app and a page find each other has a design of its own.

## 1. What changes

| | Today | After |
|---|---|---|
| What names an account or a node | Its Ed25519 public key | A 32-byte hash that never changes, whatever its key becomes |
| Changing key | Impossible: a key is the account | One transaction. Objects, names and stake do not move |
| Losing the phone that holds the key | Everything is lost | The words kept apart put another key in place |
| Two devices | Copy the key from one to the other | Each device has its own key, for one account |
| Signature of a person | Ed25519, 64 bytes | ML-DSA-65, 3,309 bytes |
| Signature from a web page | Ed25519, 64 bytes | The same, from a limited account |
| Signature of a node | Ed25519, 64 bytes | ML-DSA-44, 2,420 bytes |

ML-DSA is the post-quantum standard of NIST (FIPS 204). It uses no curve. Nothing here is written by hand: every algorithm comes from a published standard and a maintained library.

## 2. The identity

```
key hash  = BLAKE3(label, algorithm number, public key)
identity  = BLAKE3(label, key hash of the first key, identity of the guardian or 32 zeros)
```

Each formula has its own label. **The identity takes the place of the public key wherever one names somebody**: sender, sponsor, owner of an object, producer of a vertex, member, owner of a validator, founder. It has the same 32 bytes, so none of these fields changes shape, and pods see no difference.

**The guardian is another account, the one that may change the keys of this one, and nothing else.** Everybody uses the same mechanism:

| Account | Its guardian |
|---|---|
| A person | An account made from the words they write down |
| A web page | The account of the person's app |
| A node | Its owner |

An account that has only received never showed its key. Someone who breaks its algorithm has nothing to work on.

## 3. One algorithm for each use

| Number | Algorithm | Used by | Signature | Public key | Check | Why |
|---|---|---|---|---|---|---|
| 1 | ML-DSA-65 | People: transactions, sponsors, owners of validators | 3,309 B | 1,952 B | 96 µs | Decided by the supervisor. Made inside the security chip of iPhones and Macs since version 26, and announced for Android 17. The smaller one is not |
| 2 | ML-DSA-44 | Nodes: vertices, registrations, connections, and their own request to leave | 2,420 B | 1,312 B | 62 µs | The lightest standard a node can sign twenty times a second |
| 3 | Ed25519, limited | Web pages (section 6) | 64 B | 40 B, its last epoch included | 34 µs | Every browser can keep this key out of reach of a script. Firefox and Safari cannot with ML-DSA |
| 4 | SLH-DSA-SHA2-128s | Guardians made from words, to change a key and nothing else. Everybody, in an emergency (section 8) | 7,856 B | 32 B | 140 µs | Rests on a hash alone, another family. If ML-DSA falls, it stands |

A number out of its use is refused. The numbers in force belong to the version of the rules (rule change design). Adding one is a new version. The list of weak Ed25519 keys stays, for number 3.

**Every ML-DSA signature takes the plain form of the standard, with an empty context.** The labels are in the hashes it signs. Every library and chip documented so far makes that form. Apple offers a context as well ([CryptoKit](https://developer.apple.com/documentation/cryptokit/secureenclave/mldsa65/privatekey)). For Android, the announcement gives no detail ([Google](https://blog.google/security/security-for-the-quantum-era-implementing-post-quantum-cryptography-in-android/)), so a real phone has to confirm it before the format is fixed. Windows has ML-DSA in software. Nothing found says that its chip makes it.

### What nodes sign, and why

At 100 validators and 50 ms per round, each vertex received once:

| | Signatures, received by each node | One core | Proof given to a web page | |
|---|---|---|---|---|
| Ed25519 | 1 Mbit/s | 7 % | 14 KB | The curve this design leaves |
| Ed25519 keys renewed each epoch, certified by a post-quantum one | 1 Mbit/s | 7 % | 14 KB, and 225 KB per epoch | A curve broken within the epoch gives consensus away. Two kinds of keys, certificates, and rules to tell when a key stops counting |
| **ML-DSA-44** (chosen) | 39 Mbit/s | 12 % | 172 KB | One key, one signature. At rest, 4 Mbit/s |
| ML-DSA-65 | 53 Mbit/s | 19 % | 232 KB | A third heavier, for a margin that a key easy to replace does not need |
| FN-DSA-512 | 11 Mbit/s | not measured | 55 KB | The best size. Its standard was still a draft in 2026. A number can be added for it later |

**Each node must receive a vertex about once.** Today it receives each one about ten times, and these signatures would take 400 Mbit/s. Sending vertices straight to those who need them comes first.

### Why not two signatures side by side

A pair, ML-DSA and a curve, both required, helps if ML-DSA falls before the curves, and the curves are what is being attacked. The guardian answers that case, with an algorithm of another family. The French agency does advise pairs for the years of transition, except for hash-based signatures ([ANSSI](https://cyber.gouv.fr/enjeux-technologiques/cryptographie-post-quantique/faq-pqc/)). A number can be added for one.

## 4. The transaction

A transaction carries a list of **authenticators** beside its body, in a fixed order: the sender, the sponsor if there is one, the new key if the transaction sets one.

| Field | Size | |
|---|---|---|
| Algorithm | 1 B | |
| Key | That of the algorithm | Always there |
| Guardian | 32 B | Zeros if there is none |
| Signature | That of the algorithm | Over the hash of the transaction, which covers the network, followed by its maximum price (8 bytes) |

**A node finds out whether the key is the right one:**

- **The state has no entry for this identity**, the ordinary case: the key and the guardian must give the identity.
- **It has one** (section 5): the hash of the key must be in it, and the guardian must be the one it names.

Then it checks the signature. Around this:

- **The body names identities and hashes of keys, never keys.** Its hash does not cover the authenticators, since these signatures differ each time one signs. The same transaction signed twice is one transaction. It does not cover the maximum price either, so that the same transaction can be sent again with another price (transaction line design). The signatures do.
- **Sizes are exact.** A key or a signature that does not have the size of its algorithm is refused before any computation.
- **A node that keeps the result of a check keeps it under the hash of all the bytes, authenticators included.** Under the hash of the transaction alone, a hostile producer could carry an honest transaction with a broken signature: the nodes that had seen the good one would apply it, and the others would not.
- **The key that counts is the one in the state where the transaction is ordered.** One already accepted in the line stays valid, even if the key changes before its turn.

## 5. Changing key

| Operation | What it does | Who sends it |
|---|---|---|
| `set_key` | Replaces every key of an account by one, and names its guardian from now on | Its guardian. If it has none, the account itself |
| `add_key` | Adds the key of one more device, eight keys at most | The account itself, with a key it already has |
| `drop_key` | Removes the key that signs it, never the last one | The account itself, with that key |

Each one is alone in its transaction. It names the account, the hash of the new key, and the number of the change it follows. **With `set_key`, the new key signs too**: an account cannot end up under a key that nobody holds. With `add_key`, its hash is enough. The other keys stay, and one that nobody holds opens nothing.

- **A thief who has the phone can spend, but cannot lock the owner out.** The guardian replaces every key at once, those the thief added included.
- **It counts as soon as it is ordered**, without waiting in the line. From the next transaction on, a key that was replaced is refused. It takes its share of the work of the round like a refused transaction, and pays the price of the moment: a wallet signs it with a high maximum price, since it matters most when time is short. It debits its coin without changing its version, so it never gets in the way of a payment that waits.
- **An old change can never come back.** One that was never ordered names a number that has passed.
- **It writes one entry in the state**, under the identity: the hashes of the keys, the guardian, the number of changes. About a hundred bytes, held by every node and covered by the state root, like a stake position. It is paid once, for less than a tenth of a cent, and **never erased**: the first key would otherwise come back.
- **No device can remove another one**, as long as there is a guardian: a stolen phone would chase the computer away. No delay holds back a new key either. A thief who can add one can already spend.
- **The fee** comes from the coin of the sender, of the account that changes key, or of a sponsor. An account emptied by a thief can therefore still be taken back.

The entry holds hashes, not keys. With the keys, a payment would be 2 KB lighter, and every node would keep 20 GB for ten million accounts that changed key, instead of 2.

### The words

**The words that people write down give two keys: the guardian, and the first key of the account.** The words alone are thus enough to find the account again and to take it back, on a phone that knows nothing.

The app erases the words and keeps the first key in its storage. As soon as the account has something to pay with, it makes a key inside the chip of the phone, which never gives it out, adds it with `add_key`, and erases the first one. It never asks for the words again.

- **The guardian is optional.** Without it, 32 zeros take its place, and any key of the account can change them all.
- **Its key, number 4, signs nothing but `set_key`.** It stays out of reach of whoever attacks the everyday key.
- **Words lost:** the account goes on with the keys it has, and can add others, but can no longer replace them. **Words stolen:** the thief takes the account.
- **Every wallet must read the same words the same way**: 24 words of the common list (BIP-39), then one seed per key, by BLAKE3 with a label of its own. 32 bytes for ML-DSA, 48 for SLH-DSA.

### Several devices

A key inside a chip cannot be copied. There are three ways to use one account from a phone and a computer:

| | Cost | What a stolen device gives |
|---|---|---|
| **One key per device** (recommended) | 32 bytes in the state per device, and the `add_key` operation | What the thief spends before the words replace the keys. No key ever leaves a chip |
| The computer prepares, the phone reads a QR code and signs | None. The phone is needed each time | The same for the phone, nothing for the computer |
| One key, made again from the words on each device | None | The same. But the key goes through the memory of the device at each signature, where a malicious program can copy it, and the words are typed on every device |

Adding a device takes one gesture and no words: the computer shows the hash of its key as a QR code, the phone reads it and signs. A node tells which accounts hold a key, and the entry in the state proves it. Somebody else could have added that same key to an account of their own, so the computer shows the account, and its owner confirms. The QR code remains possible for whoever prefers it, since it asks nothing of the network.

## 6. Web pages

Somebody opens a game in a browser and plays, with nothing to install. The page makes its own account, under an Ed25519 key that the browser keeps and that no script can read.

**What is at stake there must stay small**, for two reasons: the curve may fall, and a malicious script can use the key while the page is open. So a transaction signed under number 3 obeys rules of its own, the same on every node:

| | |
|---|---|
| May do | Call the functions of pods, create objects, give them to somebody, delete them |
| May pay | Its own fees and deposits, from a coin it holds. A sponsor can pay instead, and the page then holds no coin at all |
| May not | Modify a coin or a stake position, touch a name or a validator, add a key |
| Until when | The last epoch written in its key, or no end. Afterwards, only its guardian can act |

**With an app.** The page gives its key to the app, never its identity. **The app computes the identity itself, with its own account as the guardian.** Given a ready-made identity, it could send money to an account whose guardian is a thief. It then sends what the game needs: some objects, and a little money for fees if nobody sponsors. It takes everything back whenever it wants with `set_key`, coins included, before or after the end of the key, even if the browser has erased it.

**Without an app.** The account has no guardian, and its key has no end. The day its owner installs the app, the page signs one `set_key`, and the account becomes that of the app: same identity, same objects. Before that day, two things can lose it, and the page has to say so: a browser that erases its data, as Safari does after seven days of use without a visit, and a malicious script, which can sign that same `set_key` for a thief.

**Money given to a page can leave.** The page cannot send it, but it can spend it on deposits that somebody else gets back. A page whose site pays has nothing to lose there.

**The network does not know which identities are those of pages**, since a hash hides the number. Somebody can therefore send money to one. It is not lost: it waits for the app.

**The page knows its rights by itself**: they are the same for all, and the end is in its own key. It learns that the app took the account back from the entry in the state, which it can read with a proof. Each transaction shows the guardian, so an app that wants to hide the link names a fresh account.

## 7. Nodes

**A member is named by its identity, and its entry holds its current key in full.** Vertices, votes, rewards and the draw of the holders use the identity, 32 bytes as today. The header of a vertex keeps its form. Only its signature grows, and carries no number: the entry of the member has it.

**Changing the key of a node is registering it again.** The node prints an entry with a new key, which signs it, and the owner sends it, with no stake to add (staked entry and exit design). The address, the key and the secret of the draw change together. The identity, the seat, the stake and the objects kept do not move. Today, this takes a second validator, a second stake, and 21 days.

- **Nobody but the owner can register this identity**, even after the node has left, since the identity names its owner. A stolen old key gives nothing.
- **A key serves one member only.** An entry whose key is already that of another one is refused.
- **It takes effect with the next committee to be frozen.** Each frozen committee holds the keys of its epoch. A vertex is judged by those of the epoch of its round, never of the epoch it declares.
- **The evidence of double signing holds the key**, since committees are forgotten.
- **A node signs one kind of transaction, its own request to leave**, with a coin of its own for the fee. Its owner can take back what it holds, as its guardian.

**Connections between nodes** use the same key, in the TLS certificate. A peer is found by the key of its certificate among the members. Around a change of epoch, both the old and the new key of a member are recognised, and the node keeps the two for one more epoch. The key exchange is already post-quantum, by default in Go. Tried with the versions of the project: opening a connection takes one more round trip, 204 ms instead of 102 between two continents. Connections between nodes last.

**One more curve remains, the one browsers impose** on the certificates of the entry they connect to. Whoever breaks it can stand between a page and a node. They cannot make the page believe a false state, since the page checks the signatures of the validators.

## 8. The day an algorithm falls

### With warning

| Step | What happens |
|---|---|
| A new version of the rules adds a number | From that epoch, old and new keys both sign. Nobody has to do anything yet |
| Accounts move | One `set_key` each, whenever they like |
| Nodes move | Each owner registers its node again, over several weeks. A node that was away for up to seven days, or a page, still has to recognise two thirds of the stake. Past that, it needs a trust file, as after too many departures (forgetting history design) |
| A later version withdraws the old number | A signature under it is refused. An account that has not moved keeps everything, and its guardian still changes its key |

An account whose number was withdrawn, and that has no guardian, is frozen: nothing is taken, nothing moves.

### Without warning

**ML-DSA falls.** People and nodes lose it together, since 44 and 65 are one construction. Whoever breaks it signs in the name of validators, so consensus can no longer be trusted to change its own rules, not even in an emergency.

1. The operators stop, and agree on the last state they trust.
2. They start again with a network file where **number 4 is allowed for everybody**. The code for it is in every node from the first day.
3. Each owner gives its node a new key, and each person a new key to their account, with their guardian, whose algorithm still stands.
4. The network runs at its resting pace, two rounds per second, since a signature then takes 140 ms. Vertices take 13 Mbit/s, and a payment 8 KB. It goes on until a new algorithm gets a number.

What was stolen in between is not given back, since nothing is ever undone. Accounts that never signed are safe during that time. The procedure of the first two steps does not exist yet, as the rule change design says.

**The curve of web pages falls.** An urgent version withdraws its number, in about twenty minutes under load once 90 % of the stake follows, three to four hours at rest. What can be stolen in between is what pages hold: objects of games, and fees. Apps take the rest back.

**BLAKE3 is the one thing that cannot be changed this way.** Identities, objects and the state rest on it. Nothing published threatens it.

## 9. What it weighs

Measured on one core of an Apple M3 Max, or computed from the figures of the protocol constants design. 100 validators, each vertex received once.

| | Today | After |
|---|---|---|
| A payment | 440 B | 5.7 KB |
| Checking its signature | 34 µs | 96 µs |
| Receiving 100 payments per second, three copies each | 1 Mbit/s | 14 Mbit/s |
| Same, at the limit of 1,000 per second | 11 Mbit/s | 137 Mbit/s |
| Signatures of vertices, full pace, then at rest | 1, then 0.1 Mbit/s | 39, then 4 Mbit/s |
| 10,000 rounds on disk, signatures of vertices | 0.06 GB | 2.4 GB |
| Same, transactions at the limit of 1,000 per second | 0.7 GB | 8.6 GB |
| What a page downloads to check one round, for everything it reads at that round | 14 KB | 172 KB, and 131 KB for the keys of the committee, once |
| Same, time to check 67 signatures with the library of the pages | 15 ms | 15 ms |

A payment keeps its price: its bytes count for 30 of the 100 gas it already pays. A page that checks every cut, 25 seconds apart at full pace, receives 55 kbit/s.

## 10. Formats touched

| Format | Change |
|---|---|
| Transaction | Loses its two signatures, gains the list of authenticators. Sender and sponsor become identities, same size |
| Declared operations | `set_key`, `add_key`, `drop_key` |
| Vertex | Its signature takes the size of its algorithm. The producer becomes an identity, same size |
| Signed headers given to pages and to returning nodes | The same signature, in place of 64 bytes |
| Entry of a node, founders in the network file | The hash of its first key, its current key with its number, in place of 32 bytes |
| Member, frozen committee, validator leaf of the index, list of validators given to clients | Identity, number, key in full |
| Trust file, and the committee a returning node presents | Identity and key of each member |
| Evidence of double signing | The key that signed |
| State | One entry per account that changed key, covered by the state root |
| Key files of nodes and test wallets | A seed with its number, 32 bytes, or 48 for SLH-DSA |
| TLS certificate between nodes | An ML-DSA-44 key |

## 11. Order

All of section 10 comes before the first public network. It goes after the network file, which already puts the network in every signature, after the staked entry and exit, which creates the owner of a validator, after the content hash, so that no BLS key is ever derived from a key of the new kind, and after the direct sending of vertices.

The change of the transaction is made together with those of the content hash and of the transaction line, if the three are ready.

Can wait, without touching an account that exists:

- **FN-DSA for nodes**, by adding a number.
- **Passkeys**, by adding a number. They sign a message of their own form, in P-256, where each signature has two valid forms: the network must accept a single one.
- **An app that lets a page use its own objects** without handing them over, within a list of functions and an amount. It needs rules in the state, and applications will tell which ones.

## 12. Tests

- **Standards:** the published test vectors of each algorithm, and signatures made by a second library, accepted and refused alike.
- **Identity:** a right key with the wrong guardian, a wrong number, a number out of its use, a size off by one: refused before the signature is computed.
- **Same transaction, signed twice:** one hash, applied once.
- **Broken copy:** a vertex carries an honest transaction with a broken signature, on nodes that had checked the good one and on others: all refuse it, and the good one is applied later. The same with a maximum price changed on the way.
- **Full network:** a change of key ordered while the line is full applies in its round, and the next payment signed with the old key is skipped. One that finds no room left in the round is ordered in the next one.
- **Key change:** sent by the account while it has a guardian: refused. Without the signature of the new key: refused. An old signature ordered just after the change is refused, one in the line is not. A first change never ordered, then a second one: the first is refused for good, even if the second put the same key back.
- **Words alone:** a new phone, given nothing else, finds the account and takes it back, with an entry in the state and without. The account is empty, and a sponsor pays.
- **Devices:** a second key spends like the first. A ninth is refused. A device removes itself and no other, and the last key never goes. The first key, taken from the words, is still good after the one of the chip was added, and no longer after `set_key`. After `set_key`, none of the former ones signs.
- **Guardian:** it can do nothing but `set_key`, for an account that names it and no other. Two accounts that guard each other. A guardian that changed its own key.
- **Pages:** each line of the table of section 6, accepted and refused, by a call, by an operation and through a sponsor. A coin named by its domain. The last epoch itself is accepted, the next one is not. The app takes an account back before and after its end, with its coins. An account without a guardian becomes that of the app, with the same identity.
- **Node key:** the change takes effect at the same vertex on every node. A vertex that declares the epoch before is judged by its round. Evidence of double signing is still checked when its committee is forgotten. Holders and seats do not move. Peers find the node again under its new certificate. After a departure, the old key registers nothing. A node leaves by itself.
- **Side by side:** a test network goes from one number to another under load, then withdraws the first one. An account that did not move is refused, then recovers.
- **Emergency:** a test network starts again from its last state with number 4 for everybody, and settles payments at its resting pace.
- **Joining:** a new node receives the entries of accounts through a cut, and refuses a false one.
- **On a cluster:** a wallet changes key, pays with the new one, and the old one no longer pays. A validator changes key and goes on proposing.

## 13. Observable changes

- **Breaking, formats:** section 10. Every key, wallet and test network is made again.
- **Command line:** what a wallet prints is an identity. `key set`, `key add`, `key drop`, `key recover`. Creating a wallet shows its words once.
- **Clients:** a node answers which accounts hold a given key. This list is its own, outside the state.
- **Events:** `key.set`, `key.added` and `key.dropped`, with the identity and the hash of the key. A registration that changes the key of a node says so, with the epoch where it takes effect.
- **New dependency:** a library for SLH-DSA, which the standard library of Go does not have yet. ML-DSA comes from the standard library, since Go 1.27.
- **Documents of record**, in the same work as the code. Whitepaper: section 1 on ownership, section 3 on the transaction, section 5 on the vertex and its signature, section 10 on registration, section 11 on joining, section 12 on what the network trusts. The roadmap loses its entry on post-quantum signatures, if it has one.

## 14. Choices for the supervisor

Decided: ML-DSA-65 for people, a wallet that is an app, and a limited Ed25519 key for web pages.

1. **A guardian made from words, that only changes the keys.** Recommended. It covers a lost phone, a stolen key and the fall of ML-DSA, for 32 bytes per transaction. Without it, the last two cases have no answer. Whoever finds the words takes the account, as today.
2. **One key per device, eight at most.** Recommended. No key ever leaves a chip, and adding a computer takes one gesture on the phone. Otherwise, the phone signs everything, by QR code.
3. **ML-DSA-44 for nodes, with one signature and one key.** Recommended. It takes 39 Mbit/s at full pace with 100 validators, and 4 at rest, once each vertex is received a single time.
