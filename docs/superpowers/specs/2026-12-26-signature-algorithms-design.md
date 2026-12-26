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

An account that was never used has not shown its key. Someone who breaks its algorithm has nothing to work on.

## 3. One algorithm for each use

| Number | Algorithm | Used by | Signature | Public key | Check | Why |
|---|---|---|---|---|---|---|
| 1 | ML-DSA-65 | People: transactions, sponsors, owners of validators | 3,309 B | 1,952 B | 96 µs | Decided by the supervisor. Made inside the security chip of iPhones and Macs since version 26, and announced for Android 17. The smaller one is not |
| 2 | ML-DSA-44 | Nodes: vertices, registrations, connections, and their own request to leave | 2,420 B | 1,312 B | 62 µs | The lightest standard a node can sign twenty times a second |
| 3 | Ed25519, limited | Web pages (section 6) | 64 B | 32 B | 34 µs | Every browser can keep this key out of reach of a script. Firefox and Safari cannot with ML-DSA |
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

**Each node must receive a vertex about once.** Today it receives about ten copies of each, 10.1 measured on a cluster of 20 nodes (#89). If that holds at 100, which nobody has measured, these signatures would take 400 Mbit/s. Sending vertices straight to those who need them comes first.

### Why not two signatures side by side

A pair, ML-DSA and a curve, both required, helps if ML-DSA falls before the curves, and the curves are what is being attacked. The guardian answers that case, with an algorithm of another family. The French agency does advise pairs for the years of transition, except for hash-based signatures ([ANSSI](https://cyber.gouv.fr/enjeux-technologiques/cryptographie-post-quantique/faq-pqc/)). A number can be added for one.

## 4. The transaction

A transaction carries a list of **authenticators** beside its body, in a fixed order: the sender, the sponsor if there is one, the new key if the transaction sets one.

| Field | Size | |
|---|---|---|
| Algorithm | 1 B | |
| Key | That of the algorithm | Always there |
| Guardian of the signer | 32 B | Zeros if there is none, and for a new key |
| Signature | That of the algorithm | Over the hash of the transaction, which covers the network, followed by its maximum price (8 bytes) |

**A node finds out whether the key is the right one:**

- **The state has no entry for this identity**: the key and the guardian must give the identity.
- **It has one** (section 5): the hash of the key must be in it, and the guardian must be the one it names.

Then it checks the signature. A node that signs its request to leave is the one exception: it is judged on the current key of its member (section 7). Around this:

- **The body names identities and hashes of keys, never keys.** Its hash does not cover the authenticators, since these signatures differ each time one signs. The same transaction signed twice is one transaction. It does not cover the maximum price either, so that the same transaction can be sent again with another price (transaction line design). The signatures do.
- **Sizes are exact.** A key or a signature that does not have the size of its algorithm is refused before any computation.
- **A node may keep the result of a signature check, under the hash of all the bytes, authenticators included.** It never keeps that the key was the right one, which depends on the state. Under the hash of the transaction alone, a hostile producer could carry an honest transaction with a broken signature: the nodes that had seen the good one would apply it, and the others would not.
- **The key that counts is the one in the state where the transaction is ordered.** One already accepted in the line stays valid, even if the key changes before its turn.

## 5. Changing key

| Operation | What it does | Who sends it |
|---|---|---|
| `set_key` | Replaces every key of an account by one, and names its guardian from now on | Its guardian. If it has none, the account itself |
| `add_key` | Adds the key of one more device, eight keys at most | The account itself, with a key it already has |
| `drop_key` | Removes the key that signs it, never the last one | The account itself, with that key |

Each one is alone in its transaction. It names the account, the hash of the new key with the number of its algorithm, and the number of the last `set_key` of this account. **`set_key` also carries the hash of the first key.** When the state has no entry, it is what proves that its sender is the guardian. When it has one, nodes ignore it: a thief who creates the entry just before does not get the guardian refused.

**With `set_key`, the new key signs too**, unless a guardian names a key that the account already has: an account cannot end up under a key that nobody holds, and a guardian can always start again. With `add_key`, its hash is enough. The other keys stay, and one that nobody holds opens nothing.

**The entry keeps the number of each key, and a key signs only under that number.** A false one makes the key useless. `add_key` takes only a number that people may use at that time: neither 3, whose script could then take the whole account, nor 4 before an emergency. Otherwise, somebody who breaks ML-DSA in secret would add keys of number 4 to rich accounts, and wait for the restart of section 8 to use them.

- **A thief who has the phone can spend, but cannot lock the owner out.** The guardian replaces every key at once, those the thief added included. **Only `set_key` moves the number forward**: a thief who adds and drops keys without end does not get in its way.
- **An old change never comes back** after a later `set_key`, since it names a number that has passed.
- **It counts as soon as it is ordered**, without waiting in the line. From the next transaction on, a key that was replaced is refused. It takes its share of the work of the round like a refused transaction, and pays the price of the moment: a wallet signs it with a high maximum price, since it matters most when time is short. It debits its coin without changing its version, so it never gets in the way of a payment that waits.
- **It writes one entry in the state**, under the identity: the hashes of the keys with their numbers, the guardian, the number of `set_key`. About a hundred bytes, held by every node and covered by the state root, like a stake position. Each key is paid for when it enters, and the entry is **never erased**: the first key would otherwise come back.
- **No device can remove another one**, as long as there is a guardian: a stolen phone would chase the computer away. No delay holds back a new key either. A thief who can add one can already spend.
- **The fee** comes from a coin of the sender, of the account that changes key, or of a sponsor. An empty account therefore needs a sponsor to add a device. Whoever is not the guardian is refused before any coin is touched, and free. An account emptied by a thief can still be taken back: somebody sends a few cents **to the guardian**, where the thief cannot reach them. Sent to the account, they would be stolen too.

The entry holds hashes, not keys. Ten million accounts that have an entry take 5 GB on every node, two thirds of it in the index, and creating one costs about a sixth of a cent. With the keys themselves, a payment would be 2 KB lighter, and these accounts would take 25 GB.

### The words

**The words that people write down give two keys: the guardian, and the first key of the account.** The words alone are thus enough to find the account again and to take it back, on a phone that knows nothing.

The app erases the words and keeps the first key in its storage. As soon as the account has something to pay with, it makes a key inside the chip of the phone, which never gives it out, and adds it with `add_key`. Once a transaction signed by the chip has succeeded, and not before, the first key signs its own `drop_key`: an old backup of the phone then opens nothing. The app never asks for the words again.

- **The guardian is optional.** Without it, 32 zeros take its place, and any key of the account can change them all.
- **Its key, number 4, signs nothing but `set_key`.** It stays out of reach of whoever attacks the everyday key.
- **Words lost:** the account goes on with the keys it has, and can add others, but can no longer replace them. **Words stolen:** the thief takes the account.
- **New words** are possible: `set_key` names another guardian. They no longer give the identity, so a node also lists the accounts that name a given guardian. **The index lists each account under its guardian and under each of its keys**, in the tree that already lists the objects of an owner, under a parent computed from a label and the guardian or the key. Both lists are thus proved whole, and a node cannot hide an account. Anybody can name you as a guardian: the app shows first the account that the words give, then those that hold something.
- **Every wallet must read the same words the same way**: 24 words of the common list (BIP-39), their 32 bytes of entropy, then one seed per key, by BLAKE3 with a label of its own. 32 bytes for ML-DSA, 48 for SLH-DSA. The guardian made from them has no guardian itself. A published example fixes all of it.

### Several devices

A key inside a chip cannot be copied. There are three ways to use one account from a phone and a computer:

| | Cost | What a stolen device gives |
|---|---|---|
| **One key per device** (recommended) | 32 bytes in the state per device, and the `add_key` operation | What the thief spends before the words replace the keys. The key never leaves the chip, on devices whose chip can make it |
| The computer prepares, the phone reads a QR code and signs | None. The phone is needed each time | The same for the phone, nothing for the computer |
| One key, made again from the words on each device | None | The same. But the key goes through the memory of the device at each signature, where a malicious program can copy it, and the words are typed on every device |

Adding a device takes one gesture and no words: the computer shows the hash of its key as a QR code, the phone reads it and signs.

**How the computer learns its account, without being fooled.** Somebody who saw the key could have added it to an account of their own, for the computer to work for them. So:

1. The phone adds the key, waits for **the proof that its own account holds it**, and says that it is done. The word of a node is not enough: it could keep the transaction, add the key to an account of its own, and answer that all went well.
2. The owner confirms it on the computer. Only then does the computer ask for the list of the accounts that hold its key, with its proof. It compares the network time of that state, which the validators signed, with the time of the confirmation: an older state could show the account of a thief alone.
3. **One answer: it is the right one**, since the account of the phone is in the list. Two answers: the computer throws its key away and starts again with another. Once it has accepted an answer, it ignores those that come later.

**The key must be new, made for this request.** One that has already signed is public, and anybody could write false answers for it in advance.

A thief can get in the way, and take nothing. Comparing a short code on both screens would not do: a thief tries guardians until the code is the same. One million tries for six digits.

The QR code remains possible for whoever prefers it, since it asks nothing of the network.

## 6. Web pages

Somebody opens a game in a browser and plays, with nothing to install. The page makes its own account, under an Ed25519 key that the browser keeps and that no script can read.

**What is at stake there must stay small**, for two reasons: the curve may fall, and a malicious script can use the key while the page is open. So a transaction signed under number 3 obeys rules of its own, the same on every node:

| | |
|---|---|
| May do | Call the functions of pods, create objects, give them to somebody, delete them. Without a guardian, name one with `set_key` |
| May pay | With the coins of its account: fees, deposits, and payments to others. A sponsor can pay the fees instead |
| May not | Touch a stake position, a name or a validator, add a key |

**With an app.** The page gives its key to the app, never its identity. **The app computes the identity itself, with its own account as the guardian.** Given a ready-made identity, it could send money to an account whose guardian is a thief. It writes the entry of the account, and the page finds it by the three steps of section 5. The app then sends what the game needs: some objects, and a little money if nobody sponsors.

- **The app takes everything back whenever it wants** with `set_key`, coins included, even if the browser has erased the key. That is why the key needs no end date. The app offers to take back what has slept for a month.
- **The entry is written as soon as the app receives the key**, by a `set_key` that keeps the same one. What the person wins there is then safe, even if the app never gave anything. A new phone, with the words alone, finds the accounts of the pages again: they name the account of the app as their guardian.

**Without an app.** The account has no guardian. The day its owner installs the app, the page makes a new key for the request, finds in the answer who the guardian is, and names it with one `set_key` on the account it already has, which keeps its key. The game goes on with the same account, now like any other page with an app. Before that day, three things can lose it, and the page has to say so:

- a browser that erases its data, as Safari does after seven days of use without a visit;
- a malicious script, which can sign that same `set_key` for a thief;
- the fall of the curve, whose number is then withdrawn.

**What a page holds can leave**, since a malicious script can pay with it, with or without an app. The app gives little, and offers to take the rest back beyond an amount that the person sets, since a game can also make them win a lot. **Whoever steals the phone is also the guardian of its pages**, and can give them away for good.

**Anybody can send money to a page**: an identity does not say that it is one. That money is exposed like the rest until the app takes it back.

**The page knows its rights by itself**: they are the same for all. It learns that the app took the account back from the entry in the state, which it can read with a proof. Each transaction shows the guardian, so the link between a page and its app is public.

## 7. Nodes

**A member is named by its identity, and its entry holds its current key in full.** Vertices, votes, rewards and the draw of the holders use the identity, 32 bytes as today. The header of a vertex keeps its form. Only its signature grows, and carries no number: the entry of the member has it.

**A vertex whose producer is not known yet cannot be checked**, since an identity is not a key. This happens to a node that is behind by an epoch. It puts the vertex aside under the hash of all its bytes, within a limit for each peer that sends some, and **does not count it as seen**. Once it knows the member, it checks the signature, throws a bad copy away and asks for the vertex again. Otherwise a peer could send a broken copy first, and the honest one would be ignored.

**Changing the key of a node is registering it again.** The node prints an entry with a new key, which signs it, and the owner sends it, with no stake to add (staked entry and exit design). The address, the key and the chain of the draw change together. The identity, the seat, the stake and the objects kept do not move. Today, this takes a second validator, a second stake, and 21 days.

- **Nobody but the owner can register this identity**, even after the node has left, since the identity names its owner. A stolen old key gives nothing.
- **The former key gives nothing either.** A request to leave signed by the node is judged on the current key of its member.
- **The state keeps the former keys of nodes for 21 days**, as long as a stake stays within reach of a sanction: identity, hash of the key, epochs where it counted. The list is apart from the members, so a node that leaves does not take its past with it: its last key enters the list. Only keys that were in a frozen committee do, one per epoch at most. An entry whose key is that of another member, or was in that time, is refused.
- **The owner of a node has a guardian of number 4**, since the emergency restart of section 8 rests on it. A registration shows the public key of that guardian, 32 bytes, and nodes compute its identity again: a hash alone would say neither its number nor that it exists. Without it, the registration is refused. The same is asked of founders, and of an owner that changes guardian while its node is there.
- **It takes effect with the next committee to be frozen.** Each frozen committee holds the keys of its epoch. A vertex is judged by those of the epoch of its round, never of the epoch it declares.
- **The evidence of double signing holds the key**, since committees are forgotten, and counts only if the identity had it at that epoch, by the list above or by the current key. Otherwise anybody could make up a key and accuse a node, or a cheater change key and be cleared.
- **A node signs one kind of transaction, its own request to leave**, with a coin of its own for the fee. Its owner can take back what it holds, as its guardian.

**Connections between nodes** use the same key, in the TLS certificate. A peer is found by the key of its certificate among the members. Around a change of epoch, both the old and the new key of a member are recognised, and the node keeps the two for one more epoch. The key exchange is already post-quantum, by default in Go. Tried with the versions of the project: opening a connection takes one more round trip, 204 ms instead of 102 between two continents. Connections between nodes last.

**The certificates that browsers see come from a secret of their own**, not from the key of the node. Changing that key therefore does not cut off the sites that list the node.

**One more curve remains, the one browsers impose** on those certificates. Whoever breaks it can stand between a page and a node. They cannot make the page believe a false state, since the page checks the signatures of the validators.

## 8. The day an algorithm falls

### With warning

| Step | What happens |
|---|---|
| A new version of the rules adds a number | From that epoch, old and new keys both sign. Nobody has to do anything yet |
| Accounts move | One `add_key` each, with a key of the new number, whenever they like. No words needed |
| Nodes move | Each owner registers its node again, over several weeks. A node that was away for up to seven days, or a page, still has to recognise two thirds of the stake. Past that, it needs a trust file, as after too many departures (forgetting history design) |
| A later version withdraws the old number | A signature under it is refused, and its keys no longer count among the eight. An account that has not moved keeps everything, and its guardian still changes its key |

An account whose number was withdrawn, and that has no guardian, is frozen: nothing is taken, nothing moves.

### Without warning

**ML-DSA falls.** People and nodes lose it together, since 44 and 65 are one construction. Whoever breaks it signs in the name of validators, so consensus can no longer be trusted to change its own rules, not even in an emergency.

1. The operators stop, and agree on the last state they trust.
2. They write a restart file. It holds:
   - the round and the hash of that state, the settings of the network and the version of its rules, since it takes the place of the network file;
   - the keys of number 4 of the validators, each authorised by the guardian of its owner, whose algorithm still stands;
   - for each one, the hash of a connection certificate of another algorithm, since TLS does not know number 4;
   - the numbers allowed from now on: **4 for people and nodes, neither 1 nor 2**. Number 3 stays for pages if its curve still stands.
3. The network starts again on that file, **whose hash becomes its new identity**. No older signature counts any more, and each node counts the rounds it has signed from zero again. Otherwise every node would keep silent, since it never signs twice at a round. Apps and sites need that file too: without it, somebody could show them the former network.
4. Each person puts a new key of number 4 on their account, with their words.
5. The network runs at its resting pace, two rounds per second, since a signature then takes 140 ms. Vertices take 13 Mbit/s, and a payment 8 KB. It goes on until a new algorithm gets a number.

**This is the only case where the network goes back.** What was decided after that last state may have been forged, and nothing can tell. Everything else in this design undoes nothing. Accounts that were never used are safe during that time.

**It goes back only as far as the copies that were kept.** A node keeps ten, 4 minutes at full pace and 40 at rest. A forgery noticed the day after needs an older one, so some nodes will have to keep a copy a day.

The procedure of the first three steps does not exist yet, as the rule change design says. This design fixes what it must contain, and the formats it needs from the first day: number 4, the guardian of each owner, and in the entry of a node the hash of its connection certificate, empty as long as the certificate carries the key of the node.

**The curve of web pages falls.** An urgent version withdraws its number, in about twenty minutes under load once 90 % of the stake follows, three to four hours at rest. What can be stolen in between is what pages hold: objects of games, and small sums. Apps take the rest back. An account without a guardian is frozen.

**BLAKE3 is the one thing that cannot be changed this way.** Identities, objects and the state rest on it. Nothing published threatens it.

## 9. What it weighs

Measured on one core of an Apple M3 Max, or computed from the figures of the protocol constants design. 100 validators, each vertex received once.

| | Today | After |
|---|---|---|
| A payment | 440 B | 5.7 KB |
| Its price | 100 gas | 125 |
| Payments per second, at most | 1,000 | 800 |
| Object calls per second, 1 KB, at most | 520 | 390 |
| Checking its signature | 34 µs | 96 µs |
| Receiving 100 payments per second, three copies each | 1 Mbit/s | 14 Mbit/s |
| Same, at the limit | 11 Mbit/s | 110 Mbit/s |
| Signatures of vertices, full pace, then at rest | 1, then 0.1 Mbit/s | 39, then 4 Mbit/s |
| 10,000 rounds on disk, signatures of vertices | 0.06 GB | 2.4 GB |
| Same, transactions at the limit | 0.7 GB | 6.8 GB |
| What a page downloads to check one round, for everything it reads at that round | 14 KB | 172 KB, and 131 KB for the keys of the committee, once |
| Same, time to check 67 signatures with the library of the pages | 15 ms | 15 ms |

A payment pays 24 gas for the leaves it changes, 36 for its bytes, and 65 to run, 59 of them measured. Full rounds take 423 Mbit/s with 100 validators and 468 with 200, of the 500 kept for consensus (protocol constants design, section 6), once each vertex is received a single time. A page that checks every cut, 25 seconds apart at full pace, receives 55 kbit/s.

## 10. Formats touched

| Format | Change |
|---|---|
| Transaction | Loses its two signatures, gains the list of authenticators. Sender and sponsor become identities, same size |
| Declared operations | `set_key`, `add_key`, `drop_key` |
| Vertex | Its signature takes the size of its algorithm, and the vertex carries its length (written by #16). The producer becomes an identity, same size |
| Signed headers given to pages and to returning nodes | The same signature, in place of 64 bytes |
| Entry of a node, founders in the network file | The hash of its first key, its current key with its number, in place of 32 bytes. The hash of its connection certificate, empty in ordinary times. The public key of its owner's guardian |
| Member, frozen committee, validator leaf of the index, list of validators given to clients | Identity, number, key in full |
| Trust file, and the committee a returning node presents | Identity and key of each member |
| Evidence of double signing | The key that signed |
| State | One entry per account that set or added a key, among the objects of the state root. Read with a proof like an object. The former keys of nodes, for 21 days |
| Index, tree of children | Each account under its guardian and under each of its keys. The parent is computed, so the form of the tree does not change |
| Key files of nodes and test wallets | A seed with its number, 32 bytes, or 48 for SLH-DSA |
| TLS certificate between nodes | An ML-DSA-44 key |

## 11. Order

All of section 10 comes before the first public network. It goes after the network file, which already puts the network in every signature, after the staked entry and exit, which creates the owner of a validator, after the content hash, so that no BLS key is ever derived from a key of the new kind, and after the direct sending of vertices. Finding an account from a key also needs the verifiable state and the network time. The index has to be on disk before accounts are many: it takes 1 KB of memory for each, 10 GB for ten million.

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
- **Key change:** sent by the account while it has a guardian: refused. Without the signature of the new key: refused, except from a guardian that names a key of the account. An account without a guardian that names a key added by mistake: refused. An old signature ordered just after the change is refused, one in the line is not. A first change never ordered, then a second one: the first is refused for good, even if the second put the same key back.
- **Words alone:** a new phone, given nothing else, finds the account and takes it back, with an entry in the state and without, with new words, and finds the accounts of its pages. A node that leaves one out of the list is caught. The account is empty: a coin of the guardian pays, then a sponsor.
- **Thief in the way:** a stolen phone adds and drops keys in every round: the first `set_key` of the guardian applies, even if the thief created the entry just before.
- **False guardian:** a `set_key` sent by somebody else, on an account with an entry and on one without: refused, free, and no coin of the account moves.
- **Devices:** a second key spends like the first. A ninth is refused. A device removes itself and no other, and the last key never goes. The first key, taken from the words, is refused once it has dropped itself. After `set_key`, none of the former ones signs. A key added with a false number signs nothing. `add_key` refuses number 3, and number 4 outside an emergency.
- **False account:** somebody adds the key of a computer, or of a page, to an account of their own, before the phone and after it: the computer sees two answers and changes its key, or has already accepted the right one. The page of somebody who has played for a month links with its app, whatever was written about its old key. A node that hides one of them, or answers with a state from before the confirmation, is caught. A node that keeps the transaction of the phone and says that it succeeded: the phone never says that it is done.
- **Guardian:** it can do nothing but `set_key`, for an account that names it and no other. Two accounts that guard each other. A guardian that changed its own key.
- **Pages:** each line of the table of section 6, accepted and refused, by a call, by an operation and through a sponsor. A coin named by its domain. The app takes an account back with its coins, while the browser still has the key and after it lost it. An account without a guardian names the app, and goes on under the same key.
- **Node key:** the change takes effect at the same vertex on every node. A vertex that declares the epoch before is judged by its round. Evidence of double signing is still checked when its committee is forgotten. Holders and seats do not move. Peers find the node again under its new certificate. After a departure, the old key registers nothing. A node leaves by itself with its current key, and its former key cannot make it leave. Evidence with a key the member never had is refused, and evidence with a former one counts, for a node that has left as well, until 21 days have passed. An owner whose guardian is missing, or of another number, registers nothing.
- **Unknown producer:** a node behind by an epoch receives a copy with a broken signature, then the honest one, in this order and in the other: it accepts the honest one. A peer that sends thousands of broken copies fills its own limit, and nobody else's.
- **Side by side:** a test network goes from one number to another under load, then withdraws the first one. An account that did not move is refused, then recovers.
- **Emergency**, with the procedure: a test network starts again from a restart file, at a round lower than the last one signed, and settles payments at its resting pace. A signature made for the former network is refused. A node that arrives afterwards connects. Signatures of numbers 1 and 2 are refused, on transactions, vertices and connections.
- **Joining:** a new node receives the entries of accounts through a cut, and refuses a false one.
- **On a cluster:** a wallet changes key, pays with the new one, and the old one no longer pays. A validator changes key and goes on proposing.

## 13. Observable changes

- **Breaking, formats:** section 10. Every key, wallet and test network is made again.
- **Command line:** what a wallet prints is an identity. `key set`, `key add`, `key drop`, `key recover`. Creating a wallet shows its words once.
- **Clients:** a node lists the accounts that name a given guardian, and those that hold a given key, each with a proof that the list is whole.
- **Trust file and its command:** each member with its identity and its key.
- **Events:** `key.set`, `key.added` and `key.dropped`, with the identity and the hash of the key. A registration that changes the key of a node says so, with the epoch where it takes effect.
- **New dependency:** a library for SLH-DSA, which the standard library of Go does not have yet. ML-DSA comes from the standard library, since Go 1.27.
- **Documents of record**, in the same work as the code. Whitepaper: section 1 on ownership, section 3 on the transaction, section 5 on the vertex and its signature, section 10 on registration, section 11 on joining, section 12 on what the network trusts. The roadmap loses its entry on post-quantum signatures, if it has one.

## 14. Choices for the supervisor

Decided: ML-DSA-65 for people, a wallet that is an app, and a limited Ed25519 key for web pages.

1. **A guardian made from words, that only changes the keys.** Recommended. It covers a lost phone, a stolen key and the fall of ML-DSA, for 32 bytes per transaction. Without it, the last two cases have no answer. Whoever finds the words takes the account, as today. The owner of a node must have some.
2. **One key per device, eight at most.** Recommended. The key stays in the chip of recent iPhones and Macs, Android has announced it, and adding a computer takes one gesture on the phone. Otherwise, the phone signs everything, by QR code.
3. **ML-DSA-44 for nodes, with one signature and one key.** Recommended. It takes 39 Mbit/s at full pace with 100 validators, and 4 at rest, once each vertex is received a single time.
4. **No end date for the keys of web pages.** Recommended, although a limited key with an end was asked for. The app takes the account of a page back whenever it wants, even once the browser has erased everything. With an end, the app would have to extend it for each game, and a page without an app would lose everything on that day. In return, a forgotten key stays good, for the small sums left on it. The app offers to take back what has slept for a month.
5. **An exception to zero rollback, for the fall of ML-DSA without warning.** Recommended. VISION makes that rule non-negotiable, so accepting the exception means writing it there. After such a fall, signatures prove nothing any more: a network that goes on follows whoever broke them. One that stops can only start again from a state decided before.
