# Forgetting history and coming back

**Goal:** A node keeps a bounded history of rounds and erases the rest by itself. A validator that was away for longer than that comes back by itself too, on a state its last known committee signed, never on the word of one source.

**Why now:** Nothing is ever erased. With 100 validators and not a single transaction, a node writes about 160 GB a day, and reads the index of all of it back at each start. Erasing alone would not do: a restarted node only knows how to catch up from the rounds of its peers, so once they are gone, two hours of absence would leave it stuck for ever. The two go together.

**Guiding principle:** The state proves the state. Rounds serve to decide, then to help others catch up, and nothing else may need them once they are gone.

---

## 1. What happens to a node that was away

| Away for | What happens |
|---|---|
| Less than what its peers keep: 10,000 rounds, 1 h 23 at rest and 8 minutes at full load | It catches up from their rounds, as today |
| Longer, up to seven days | It returns alone, through a proven copy of the state |
| More than seven days | It says that it needs a recent committee, and its operator gives it one |
| Any time, the whole network having stopped too | It resumes from its own disk, as today |

## 2. Scope

In scope: what a node erases and when, how a node notices that it can no longer catch up, which committee it believes when it takes a state, and the file in which an operator gives a recent one.

Out of scope:

- **How a state is proven, served and adopted.** That is the provable state design (`2026-12-26-provable-state-design.md`). This one says when its section 7, the return over an existing directory, begins.
- **How far down a batch reaches.** That is the common depth, 50 rounds (`2026-12-26-common-dag-depth-design.md`).
- **A log system, or nodes that keep every round.** An application that wants a lasting record creates an object. A service that wants the whole history listens to the network and stores it as it goes.
- **Sanctions, and stakes locked for longer.**

It would be a failure, even if everything else worked, that:

- a validator came back on a state no quorum signed;
- a validator signed a round twice because it came back;
- a stopped network could never start again, because a validator it needs lacks rounds that everyone erased;
- an object could never be used again, because its holders were away when it was created;
- erasing made a node pause, or its disk use jump;
- an operator had to step in after an absence of a few hours.

## 3. Approaches

**How to erase**

| | What it trades off |
|---|---|
| **With each decided round** (chosen) | An even cost, in the write the round already does. A crash leaves nothing half erased |
| In one sweep per epoch | Up to a gigabyte erased at once with 100 validators, and a sweep of its own to resume after a crash |
| Everywhere except on some archive nodes | A role to pay for and to trust, while nothing needs those rounds any more |

**How a node away for too long comes back**

| | What it trades off |
|---|---|
| **Alone, on the word of its last committee, for seven days** (chosen) | No operator needed. It relies on people who may have left since (section 7) |
| Always with a file from its operator | Closes that risk. A night of outage then needs a human |
| Alone, without a limit | The older the committee, the less its members have to lose by lying |

**How an operator gives a recent committee**

| | What it trades off |
|---|---|
| **A file that lists it** (chosen) | About 20 KB with 200 validators. Usable as long as those validators are still there |
| Its epoch and its root, as today | Short to copy, but someone must still serve the list behind the root. Nodes keep it for the current epoch only, so it expires within minutes |
| A chain of proofs, epoch by epoch | 1,200 to 12,000 epochs a week, about 20 KB each |

## 4. What a node keeps

| Data | Kept |
|---|---|
| Vertices, their round index, their applied and quarantine marks | The last **10,000 rounds** below the commit cursor, and everything above it |
| The highest round this node signed, and the evidence of faults, which carries the signed header it needs | For good |
| Objects, and everything the state root covers | This is the state, not history |

**Each time its cursor moves, a node erases the lowest rounds it holds below the cursor minus the limit, two at most, in the same write as the round.** One is the steady pace. The second lets a node whose limit was just lowered melt its surplus without a pause.

The lowest round held whole is saved in that write, as a local value. It tells where to erase next without searching among erased keys, and the node status shows it. A node that has just joined starts it at its first round after the cut, since it lacks some bodies below.

**The limit is each node's own business.** Nothing a node decides ever reads below the common depth, so two nodes with different limits decide the same rounds. It is an option, `--history-rounds`, 10,000 by default. The node refuses to start on less than it needs to serve joining nodes: the rounds after the oldest cut it can serve, the one it keeps on disk included (section 5), plus the common depth. That is eleven cut intervals plus 50, so 5,550 with the default interval.

**In memory, and at start, a node only holds the rounds from the floor of the common depth up.** Today both cover the whole history. An older round is read from disk when a peer asks for it.

What it takes on disk, without a single transaction:

| Validators | One round | A day at rest, never erased | 10,000 rounds | Same, while cuts are served |
|---|---|---|---|---|
| 5 | 4 KB | 0.8 GB | 40 MB | 60 MB |
| 100 | 0.9 MB | 160 GB | 9 GB | 14 GB |
| 200 | 3.6 MB | 625 GB | 36 GB | 54 GB |

The last column is what a node really needs. A cut is a storage snapshot, and storage keeps what was erased after it for as long as it is open: 5,000 rounds more with ten cuts. Measured on the node's storage engine, the space of erased rounds comes back about two seconds after the snapshot closes, and not before.

10,000 is a first value. It is almost twice what serving requires, which leaves room for slow downloads and for nodes that come back late, and it will be adjusted by observation.

## 5. Before anything is erased

Some things rely on old rounds today without saying so. Three of them must change first, each in the work it belongs to:

| What relies on old rounds | What must be true first | Where |
|---|---|---|
| **An object created while some of its holders are away.** They replay the round and get their copy. Through a cut, they would need a quorum of holders to confirm it, and there may never be one: with 10 copies and 4 holders away, 6 have it and 7 are needed. With 100 validators, that is 11% of the objects created while 20 of them are away. Nobody could use those objects again | The signed state holds the hash of a replicated object from its creation to its first change. Every node runs a creation, so every node knows it, and one good copy is then enough | Provable state (#58), its section 4 |
| **A stopped network that waits for a validator.** That validator catches up from the rounds. Cuts disappear when a node restarts, so if the others have restarted, they have neither the rounds it lacks nor a cut to give, and nothing can be decided without it | A node that restarts can still serve a proven cut, with all that proves it, and still holds the rounds after it. Measured on the node's storage engine, copying a state of a million objects by hard links takes about 0.1 s | Provable state (#58), its section 5 |
| **A vertex of the node's own key.** A node that receives one it does not hold concludes that a second node uses its key, and stops producing. Once it erases its own, anyone could send an old one back and silence it, and do the same to all the others | A vertex below the floor is dropped before that rule looks at it | Three-round commit (#16), its section 3.7 |

The return itself (section 6) must work too: from the moment rounds are erased, a node that cannot return is lost.

## 6. When a node stops catching up

A node whose cursor is stuck already asks its peers for whole rounds, from its floor up (common depth design, rule 5). This adds one thing:

1. **After one minute without deciding a round,** it also asks its peers for the newest cut its judge (section 7) can prove, with the request that a joining node uses (`GetCut`). It asks again every minute for as long as it is stuck.
2. **A proven cut above both its cursor and the last round it signed: the network went on without it.** The node returns to that cut. It marks its directory as syncing, closes everything and starts again by itself, as section 7 of the provable state design describes.
3. **Anything else changes nothing.** It goes on asking for rounds, and says what it lacks.

One rule covers every way of falling behind: a start after a long absence, a network cut that outlasts the history while the node keeps running, a node that catches up more slowly than its peers erase, and any fault that leaves it waiting for a vertex nobody has. The proof comes first, so a liar cannot trigger a return, and nothing is written before the node knows where it goes.

**Why above the last round it signed.** A stopped network may be waiting for this very node. A cut below that round shows that nothing has moved since, so returning would only cost the rounds it holds.

**No answer from a peer ever stops a node.** A yes is proven by signatures. A no is not: the peer may lie, or may have just restarted. A node that cannot return stays up, goes on asking, and gives its reason in an event and in its status:

| Reason | What it means | What ends it |
|---|---|---|
| `no_cut` | Nobody offers a cut it could return to: the network has stopped, or its peers have just restarted | The rounds it lacks, or a cut |
| `committee_gone` | Its peers have cuts, and its judge proves none of them: more than a third of the stake it knew has left | A trust file (section 8) |
| `committee_expired` | A cut is proven, but its judge is more than seven days old | The rounds it lacks, or a trust file |
| `clock_behind` | Its clock is more than an hour behind the date of its judge | Its clock set right |

So a network stopped for ten days starts again without asking anyone. Every node's committee has expired, but each still finds the rounds it lacks at its peers.

**A node with nothing to run on is the exception:** a newcomer, or a directory marked as syncing. For the last two reasons, which it reads on its own clock and not in an answer, it refuses to start, writes nothing, and names the command that makes a trust file.

## 7. Which committee a node believes

A node that takes a state from others believes one committee, its **judge**: two thirds of its stake must have signed the root. The judge never comes from the source. There are three origins, each with its date:

| Origin | Its date |
|---|---|
| The last committee this node knew, if it has a state | The time of the last round it decided |
| The trust file its operator gave | The moment it was made |
| The founders, in the network file | The birth date of the network |

**The node takes the most recent of those it can believe.** A trust file can therefore stay on the command line: it stops mattering once the node knows better. The date decides, not the epoch: a committee that lies can number its epochs as high as it likes, and no later file would ever replace it.

**A committee is believed for seven days after its date, whatever its origin.** The age is read on the clock of the machine, when the judge is chosen. Past seven days, the node takes no state on its word, nor on that of a committee dated more than an hour ahead of that clock. When it can believe none, it gives the reason of the most recent one. In the days that follow a long stop of the whole network, the network time runs late (object dates design, section 4), so a committee can look older than it is. The error is on the safe side: at worst the operator is asked for a file.

**Why seven days.** A validator that leaves gets its stake back two epochs later, less than twenty minutes at rest. Two thirds of a committee that has left have nothing to lose by signing a false state together, and a node that returns alone would believe them. Only that node is fooled: the others no longer cite it. The limit bounds how long after they left it can happen. It becomes a real protection once stakes stay locked for longer than seven days after a departure. Cosmos trusts a committee for 7 days ([config](https://github.com/cometbft/cometbft/blob/main/config/config.go)) and keeps stakes locked for 21 ([parameters](https://github.com/cosmos/cosmos-sdk/blob/main/x/staking/types/params.go)).

It is a constant of the node, not an option. The operator in a hurry who would raise it is the one it protects.

**A newcomer** therefore needs only the network file during the first week of a network, and a trust file as well after that. By then the founders may have left, with keys sold or stolen, and two thirds of them could show it a network that does not exist. Lighthouse, a client of Ethereum, made the same choice: it requires a recent checkpoint, except on chains younger than about two weeks ([release notes](https://github.com/sigp/lighthouse/releases/tag/v4.6.0-rc.0)).

## 8. The trust file

```json
{
  "network": "<hex>",
  "epoch": 1234,
  "made_at": 1798318800000,
  "validators": [
    {"key": "<hex>", "weight": 100000000}
  ]
}
```

It names its network, the epoch it was read in, the moment it was made, and every validator of that epoch with its capped weight.

**Making it.** `bpctl trust-file` reads a node and writes the file. The file is worth what that node is worth, so the operator picks one they trust: another of their own, or one run by the people who published the network file. Those people can publish a fresh one beside it, for newcomers.

- **The command takes the public key of the node with its address,** and checks it when it connects. The certificate of a node already carries its key, and the client library ignores it today, because it checks answers against a quorum. Here there is no quorum yet: without the key, whoever sits on the path picks the committee.
- **It refuses a node that is not at the tip.** The last decided round must advance between two readings, and be close to the highest round the node knows. When the whole network has stopped nothing advances, and only a human can say so, with `--network-stopped`.
- **The date is the moment the file was made,** not that of the last decided round. A network stopped for nine days has no recent round to show, and its committee is still in place, since no epoch has passed.

**Using it.** `--trust-file <path>` replaces `--trust-checkpoint`. Loading is strict: an unknown field, trailing data, another network, a key present twice, a weight of zero, no validator or more than 1,000 are refused.

## 9. What stays open

- **Old committees**, as section 7 says, until stakes stay locked for longer. A trust file alone may not cure a node they fooled: its false state can sit at a round above every real cut, and a node never returns to a cut below its cursor. It starts again from an empty directory, with a trust file. A validator that signed vertices there also takes a new key, since two vertices of one producer at the same round are a fault, wherever they were signed.
- **An object that has changed, when fewer than a quorum of its holders still have it.** Only its holders know its new hash, so a holder that lost its copy needs a quorum of them to get it back. With 10 copies, that takes four losses. With 3 copies the quorum is 3, so a single lost disk makes the object unusable for good. This is true today, and erasing makes it a little more likely, since a holder can no longer replay the change. Making the holders' results known to all, which the provable state design leaves for later, would close it.
- **Resuming from its own disk has no age limit.** A node that restarts follows the rounds signed by the committee it knew, however long it was away, and two thirds of that committee could feed it a false continuation as easily as a false state. Nothing tells that case from a whole network that stopped for more than a week and starts again, which must work without asking anyone. Honest nodes no longer hold rounds that old, so what an operator normally meets is `committee_expired`.
- **A node whose every contact is controlled** can be shown an old state. This is already open in the provable state design.
- **Returning sooner.** With 100 validators, 5,000 rounds are 4.5 GB to download, against a few megabytes for a cut when little changed. A node far behind could return without waiting for the rounds to be gone. To be decided with measures.
- **Wallets and web pages** verify with a committee too, and today it serves them for two epochs, about twenty minutes at rest. The rule of section 7 and the file of section 8 would suit them. That is their own work.
- **A machine too slow for the network** falls behind while still deciding, so nothing triggers, and everything above its cursor stays on its disk. Returning would not cure it. The status shows the gap.

## 10. Decisions

Decided by the supervisor:

- Nodes forget old rounds by themselves, 10,000 rounds as a first value, to be adjusted later.
- There is no log system. Objects are enough.
- A validator comes back alone for up to seven days of absence, and through its operator beyond. The risk in section 7 was put to them.
- A newcomer needs a recent list of the validators once the network is more than a week old. The founders are not enough for ever, which changes what the provable state design says of joining.

Calls of this design:

- The seven days apply to every committee, that of the trust file included.
- One minute without progress, and a proven cut above the cursor and the last round signed, are the only trigger.
- No answer from a peer stops a node. It waits, and says what for.
- The node starts again by itself.
- A whole network stopped for more than seven days starts again without anyone vouching for it.
- The limit on history is an option of each node, with a minimum.
- A trust file replaces the epoch and root given by hand. It is dated when it is made, and read from a node whose key is checked.
- Nothing is erased before the three changes of section 5 are in.

Left to the builder: the layout of the new keys, how often and how many peers are asked, how the node starts again, and the text of the messages.

## 11. What it touches, and what it waits for

| Area | Change |
|---|---|
| `internal/consensus` (store, commit loop) | Erasing in the write of the round, the lowest round held, indexes in memory cut at the floor, old rounds served from disk |
| `internal/consensus`, `cmd/node` | One minute without progress, the request for a cut, the return, the reasons |
| `cmd/node` | `--history-rounds`, `--trust-file`, the choice of the judge and its age, for joining and returning alike. `--trust-checkpoint` and its checks go |
| `cmd/cli`, `pkg/client` | The command that writes a trust file, and the check of the node's key |
| `internal/network` | The lowest round held and the reason for waiting, in the node status. The committee list already has its request (`GetValidatorTree`) |
| `internal/events`, `test/` | Two events, the options of the harness, the scenarios |

| Work | Why this waits for it |
|---|---|
| Three-round commit and common depth (#16) | Below the common depth nothing is read to decide, which is what makes erasing safe. The floor comes before the rule on a node's own key (section 5) |
| Provable state (#58) | Cuts, joining, and the return of its section 7. The two changes of section 5. An answer to `GetCut` that tells "I have no cut" from "your committee does not reach two thirds" |
| Network file (#33) | The founders as judge, the identity of the network, the interval between cuts |
| Object dates (`2026-12-26-object-dates-design.md`) | The time of the last decided round, in storage and in the status, and the birth date |

**Order.** The trust file and the choice of the judge come first, since joining on the provable state uses them. Then the trigger. Erasing is switched on last, once everything in section 5 holds.

## 12. Tests

- **Erasing:** past the limit, nothing is left of the erased rounds, whatever the family of keys, and the signed round and the fault evidence are still there. A node killed at any moment restarts with a lowest round that matches its disk. A lowered limit melts two rounds at a time. Skipped rounds count like the others.
- **Limits:** a value under the minimum is refused, and the message gives the minimum. Two nodes with different limits decide the same rounds and have the same state root.
- **Memory:** a start over 10,000 rounds only loads those above the floor. An old round is still served to a peer.
- **Trigger:** no return before the minute; none when the best cut is at or below the cursor, or the last round signed; none when nobody answers; none on a cut signed by less than two thirds of the judge, or by people outside it.
- **Reasons:** each of the four, in the event and in the status, and the end of each. A peer that answers no, truthfully or not, stops nobody. When every peer has just restarted, the reason is `no_cut` and the node is still up.
- **Judge:** the most recent of the three is taken, in each order, and one that cannot be believed is passed over when another can. A file more recent than a committee of a far higher epoch replaces it. One second under seven days is accepted, one second over is not, for each origin. The same for a clock one hour behind. A node with a state goes on catching up from the rounds; a newcomer and a marked directory refuse to start, and the directory is left as it was.
- **Trust file:** each refusal of section 8. A node whose key is not the one given, a node that is catching up, and a stopped network without `--network-stopped` give no file. A file many epochs old lets a node join.
- **On a cluster:**
  - a validator stopped for longer than its peers keep comes back alone, with the same state root, produces again, and never signs a round twice;
  - the same after a network cut, without a restart;
  - an object created while too many of its holders are away for a quorum: they get their copy when they return through a cut, and the object can be used;
  - five validators, one away for longer than its peers keep, one lost for good, the three others restarted: the first comes back and the network starts again;
  - every node stopped at the same moment, then started again one by one, the last one several minutes after the others: the network goes on, and none returns through a cut. The same with clocks moved forward by ten days, without a trust file;
  - a network stopped for nine days that needs a validator whose rounds are gone: a trust file made with `--network-stopped` brings it back;
  - a node joins with a trust file after the founders have expired, and is refused without one;
  - a scenario that expects no return fails if one happens.

## 13. Observable changes

- **Breaking, operators:** `--trust-file` replaces `--trust-checkpoint`.
- **New, operators:** `--history-rounds`. A node may start again by itself.
- **New, command line:** `bpctl trust-file`.
- **Events:** `node.returning`, with the round the node was at and the cut it returns to. `node.waiting`, with the reason, when it changes. `node.stopping` gains the reasons `committee_expired` and `clock_behind`, for a node that refuses to start.
- **Status:** the lowest round held, and the reason for waiting.
- **Peers:** a request for an erased round gets the empty answer it gets today for a round nobody has.

**Documents of record.** They change in the same work as the code, once it is certain, and not before.

| Where | What |
|---|---|
| Whitepaper, section 5 "Verified reads" | Bootstrap trust: a dated committee, seven days, and the trust file |
| Whitepaper, section 5 "Commit rule and finality" | A round is final for good, and its vertices are not kept for good |
| Whitepaper, section 7 "Post-execution" | The sentence saying that the DAG holds the trace of the creation of an object |
| Whitepaper, section 11 "Snapshot and synchronization" | What a node keeps, the return through a cut, and "A restart is not a join", true only for a short absence |
| Whitepaper, section 12 | What a returning node trusts, and what a former committee could do |
| Whitepaper, section 13 "Storage costs" | The history, bounded, and its size by number of validators |
| Whitepaper, section 14 | The locked stake that section 7 waits for, and the changed object that too few holders still have, if they are still open |
| `README.md`, running a cluster | The trust file in place of the pinned root, and what a restart does |
| `test/TESTING.md` | The option, the events, the reasons, the scenarios, the joining and failure sections |
