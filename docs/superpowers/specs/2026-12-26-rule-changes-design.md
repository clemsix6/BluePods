# Changing a rule on a running network

**Goal:** A network can change a price, a limit or a behaviour without stopping and without splitting. Every node switches at the same round, or stops.

**Why now:** The network file is sealed in the identity of a network, and a value changed in the code of a few nodes makes them diverge. Nothing lets a running network move from one set of rules to the next. The field that carries the announcement has to be in the vertex before a network that lasts is launched: adding it later would itself be a rule change.

## 1. What is approved

The supervisor approved this with the protocol constants (section 7 of that spec):

- validators announce the rules they know, and 80% of the stake decides;
- everyone switches together, at an epoch boundary;
- a node that stayed on the old rules stops and says so.

Two figures come on top, with their reasons in section 10: the owners of late nodes get three days, and nobody waits once 90% of the stake is ready.

## 2. Scope

**In:** the version of the rules, its announcement, the count, the switch, the stop of a node left behind, joining a network that has already switched, and what a client sees.

**Out:**

- **Choosing the values by vote.** A version is code, written and reviewed like the rest. Validators accept it by installing it, or do not.
- **The length of an epoch.** A round is turned into an epoch by one division from round 0. The first version that changes it must store where each length starts.
- **A stopped network.** It decides nothing, so it cannot switch either (section 7).
- **Going back.** A version that turns out wrong is corrected by the next one.

## 3. Approaches

| Approach | Why not |
|---|---|
| A date written in the release, at which everyone switches, as on Ethereum | Nobody checks that the others have it. If a third of the stake has not installed it, the network stops |
| A governance object that holds the values, changed by a vote | It changes numbers, never behaviour, so a second mechanism is still needed. It also needs a vote, a delay and a quorum of its own |
| **Validators announce what they know, and the count is part of the committed history** | Chosen. Installing a release is the only gesture |

## 4. The version

**The version of the rules is a number.** Version 1 is the code and the network file at launch. A release applies to each epoch the version in force there, and announces the one it is ready for next.

**A published version never changes.** A correction takes a new number, and says which version it follows. Version 3 can follow version 1 directly if version 2 was abandoned before being in force. Two releases that gave the same number to different rules would split the network.

One function gives the rules of a version, starting from the network file:

```go
// RulesOf returns what every node applies under a version of the rules, and
// false for a version this release does not know.
func RulesOf(version uint64, network *Network) (Rules, bool)
```

`Rules` holds the prices, the minimum stake and the minimum of copies. A constant of the code joins it the day a version changes it, not before. A change of behaviour reads the version: `if rules.Version >= 2`.

**A transaction follows the rules of the epoch that commits it**, not those of the day it was signed. A vertex follows the rules of the epoch of its round. What a boundary does, such as paying rewards or ending leases, follows the rules of the epoch that closes.

## 5. From the announcement to the switch

**Each vertex carries the version its producer is ready for**, in its signed body. The node fills it in. The operator has nothing to do but install the release.

**The count is made at each epoch boundary, over the last epoch whose vertices are final on every node.** That is the epoch before the one that closes, as for rewards. A validator counts for the lowest version it announced during that epoch, and for none if it signed nothing. It counts for that version alone: a release that knows versions 2 and 3 announces 2 until 2 is in force.

**A version is accepted when validators holding 80% of the voting weight announce it**, in the committee the boundary has just frozen. The weight is that of the consensus quorum, capped the same way.

**Then a delay of three days starts**, in network time, from the boundary where the version is first accepted. It gives the owners of late nodes time to act. The delay is in the network file, so that a test network can shorten it.

**The version is decided at the first boundary where the delay has passed and it is still accepted.** If the count has fallen in the meantime, because the release turned out to be bad and operators went back, nothing is decided. There is nothing to cancel. The date is kept, and the version is decided if the count comes back: the owners have had their warning.

**At 90% of the weight, the delay is skipped** (section 7).

**A decided version is in force one epoch later.** A node may already be signing vertices of the epoch that opens, so its rules cannot change any more. No vertex of the following epoch exists yet: a node signs at most one epoch ahead of the one it has committed. From there on the switch is certain: if it could still be cancelled, a node that saw the cancellation and one that did not would split.

| When | What happens |
|---|---|
| Friday, 18:00 | Version 2 is accepted. Every node that does not know it shows the date at which it may stop |
| Monday, 18:00 | First boundary after the delay. Version 2 is decided |
| One epoch later, an hour at rest and six to nine minutes under load | Version 2 is in force, from the first round of the epoch |

The count itself lags by two to three epochs behind the installations: it needs a whole epoch signed under the new release, and reads it one epoch later.

**What the delay is worth.** Network time can be pushed forward by false clocks on more than a third of the stake. Three days then last at least five hours under full load without a break, by the figures of the network time design.

## 6. The switch

**On a node that knows the version**, nothing restarts. At the boundary, the rules of the new epoch come from the new version. A version that must change the state does it in the same write as the boundary round, the last one of the epoch before.

**On a node that does not know it:**

1. As soon as one validator of the committee announces it, the node says that a release exists, with the share reached.
2. When the version is accepted, it warns: the date from which it may stop, and the version to install. The warning is an event, an entry of the status, and a banner on the page of the node.
3. When the version is decided, it gives the exact epoch.
4. It signs no vertex of that epoch.
5. It stops as soon as it holds a quorum of the last round of the epoch before, with an error that names the version to install. In any case, it never commits that round.
6. Started again without the right release, it stops at once, before contacting anyone. Its directory holds the decision and that quorum. So does a node whose directory is already under a version its release does not know, because its operator went back to an older one.

**Why it stops before the boundary round, not after.** That round carries the change of state of the new version, which the old release does not know. Once committed without it, the round is never run again, and the node would differ from the others for good. And the last rounds of an epoch are settled by vertices of the next one: if the new version changes their form, a node waiting to commit would wait forever, without a word. So the last two or three rounds of the epoch are left to the new release.

With the right release, it resumes from its directory and catches up, as after any stop. If it was away longer than the rounds others keep, it returns by the path of the forgetting work.

**A vertex or a transaction in a form only the new version allows** is accepted from the network by any release that knows that version, then checked against the rules of its epoch once that epoch is known. Refusing it on arrival would lose it for a node that lags behind the switch.

## 7. Emergencies

| The fix | What to do | How fast |
|---|---|---|
| Changes no result: a crash, a leak, a network attack | An ordinary release, without a new version. Each operator installs it, in any order | At once, node by node |
| Changes a rule | A new version. At 90% of the weight, no delay | 18 to 36 minutes under load once they are reached, 3 to 4 hours at rest |
| Changes a rule, and fewer than 90% follow | The same, with the delay | Three days |

**Why 90%.** The delay protects the late, so it is worth little when they are few. At 90%, a validator that weighs less than a tenth of the votes cannot hold back an urgent fix alone, whether it is hostile, broken or asleep. At 95%, one that weighs a twentieth can.

**This assumes that no validator weighs more than a tenth of the votes.** The voting cap does not ensure it: it limits each stake to a tenth of the total, then divides by the sum of what remains. With three validators at 30% of the stake and ten at 1%, each of the three weighs 25%. Alone, it can impose the three days, and even refuse the change. It weighs as much in every decision of consensus, so the thresholds do not try to correct it. The share of the largest validator is a figure to watch.

**What this does not solve.** If money is being stolen right now, even twenty minutes is long. The operators can stop: past a third of the stake, nothing is committed any more. But a stopped network decides nothing, so it cannot switch, and starting it again under new rules has to be agreed by hand. That procedure does not exist. It has to be designed before a network holds real money.

## 8. What is stored, and who else reads it

| Entry | Content |
|---|---|
| Version in force | One number |
| Version accepted | The number, and the network time of the boundary where it first was, or nothing |
| Version decided | The number and its epoch, or nothing |
| Announcements | For each epoch in flight, the lowest version of each validator |

They are written with the commit cursor, like the reward counters, and travel in the snapshot. With provable state, they belong to the signed record: a newcomer must not take the version from whoever serves it. An entry that is missing or cut short is an error, never an empty count.

- **A newcomer** reads the version before anything else. If it does not know it, it refuses to join and names the version. It also refuses when such a version is already decided, since it would stop within the epoch.
- **A client** finds in the status the version in force, the one accepted with its date, the one decided with its epoch, and the prices of today. The network file only gives those of the launch. The client library refuses to sign for a version it does not know. It reads the status again before a signature when the epoch it knew may have ended.
- **A light client** that does not know a new format fails to verify, and never accepts by mistake. The version in the status only explains the failure to a person.

## 9. What each new version must bring

- Its number, the version it follows, and its values or its behaviour.
- What it does to a transaction signed before and committed after.
- The previous form of anything holders sign, accepted during the grace window of the previous epoch.
- A change of state that fits in one round. A longer one is spread over the following rounds, or done when an entry is next touched.
- A test that crosses the switch.

Old rules stay in the code as long as a node may still replay a round decided under them.

## 10. Why these figures

### Three days of delay

| Network | Share that accepts | Warning before the switch | A node left behind |
|---|---|---|---|
| [Sui](https://docs.sui.io/concepts/sui-architecture/protocol-upgrades) | Two thirds of the stake, plus a margin: 83.4% [in October 2025](https://groups.google.com/a/groups.sui.io/g/node-operators/c/ITmF5V3kEnE) | Until the next epoch, a day at most | Stops, and says to upgrade |
| Solana | 95% of the stake, according to [a third party](https://www.helius.dev/blog/solana-governance--a-comprehensive-analysis) | [One or two epochs](https://github.com/anza-xyz/agave/wiki/Feature-Gate-Activation-Process), [generally not on a weekend](https://github.com/anza-xyz/agave/wiki/Feature-Gate-Activation-Guidelines) | Forks |
| Ethereum | None, a date set in advance | 14 days for [Pectra](https://blog.ethereum.org/2025/04/23/pectra-mainnet), 15 for [Dencun](https://blog.ethereum.org/2024/02/27/dencun-mainnet-announcement), 27 for [Fusaka](https://blog.ethereum.org/2025/11/06/fusaka-mainnet-announcement) | Forks |
| **Here** | 80% of the stake | Three days once accepted, on top of the time taken to reach 80% | Stops, and says to upgrade |

Whoever is warned on Friday evening still has Monday, in every time zone. With two days, a node can stop on a Sunday evening after a warning nobody read. A week would protect a little better, and slow every change by as much.

### No delay at 90%

Without it, a dangerous flaw in a rule stays open for three days although almost everyone has the fix. With it, up to a tenth of the stake can see its nodes stop with one epoch of certain warning: six to nine minutes under load, an hour at rest. They only had, before that, the notice that a release exists.

Emergencies elsewhere went about as fast. In August 2024, [two thirds of Solana](https://www.anza.xyz/blog/agave-network-patch-root-cause-analysis) had a patch within six hours. In October 2025, Sui asked its validators to install a release the same day, to apply it the next day.

### Nothing on the number of validators

Consensus counts the stake, but the holders of an object are drawn one validator, one seat. Ten large validators can hold 80% of the stake while two hundred small ones have not updated.

| Validators that stop at the switch | Objects that wait, if two thirds of 30 holders were needed | Objects that wait, with the content hash and 19 copies |
|---|---|---|
| 20% | 3 to 5% | None |
| 33% | 56% | None |
| 50% | 99% | One in a million |
| 80% | All | 1% |
| 200 out of 210 | All | 38% |

**This rests on the content hash in the state**, which is approved: an object works as long as one of its holders is alive, and other validators replace the silent ones. Up to half of the validators can then stop without blocking anything that matters. Past a third, every node runs every call, so calls get slower until the late ones are back. Without the hash, a second condition would be needed: 80% of the validators, beside 80% of the stake.

One case stays: when almost all the validators are small and late, some objects wait for the return of one of their holders. Nothing is lost, since those nodes stop with their disks whole, and the three days are there to make them few.

## 11. Tests

- **Count:** just under and just over each threshold; a validator that announces two versions in one epoch, in either order; one that signs nothing; one that signs two vertices for the same round; one that announces an absurd version; one that leaves or enters between the count and the switch.
- **Delay:** a version accepted, then no longer, then again; two versions one after the other; 90% reached before, during and after the delay; a network stopped during the delay, which starts again after the date; a version in force, over several boundaries, is not accepted again.
- **Same decision everywhere:** nodes that commit the rounds around a boundary in different batches decide the same version for the same epoch. So does a node restarted between the count and the switch, and one that joined there. A vertex as late as the common depth allows counts the same everywhere.
- **Switch:** a transaction signed before and committed after pays the new price. The last round before and the first after follow their own rules, on a node that is ahead, one that lags and one that replays.
- **Node left behind:** it warns at each step, signs nothing past its last epoch, never commits its last round, and stops again when restarted. So does a node that crossed the switch and is started again with the old release. It stops as well when the new version changes the form of vertices. With the new release it reaches the same state as the others, with a version that changes the state at its entry.
- **Joining:** refused by name when the version is unknown, whatever the peer claims.
- **On a cluster**, `TestScenarioRuleChange`: five nodes with a delay of a few seconds, updated one by one while transactions flow. A second node binary, built with a tag only the test uses, knows a version 2 that changes one price and writes one mark in the state at its entry. The price changes at the same round on the nodes that have it, the fifth one warns, stops with its message, then returns with the new binary. Money is conserved throughout.

New events: `rules.accepted` (version, date), `rules.decided` (version, epoch), `rules.activated` (version, epoch), and `rules.unknown` (version, step) on a node that does not know the version, once per step: announced, accepted, decided, stopped.

## 12. What it needs, and what it touches

- **After** the prices are in the network file (batch 4 of the protocol constants), since `Rules` starts from them, and after network time, which measures the delay.
- **After the common depth of causal batches.** Without it, a node that joined applies fewer vertices than the others, and could count another version.
- **After the signed record of provable state**, which every entry of the state must join. Without it, whoever serves the state chooses the version, and nothing catches the lie.
- **In force only with the content hash** in the state (section 10). The code can land before it.
- **The field in the vertex** changes its canonical body, which the consensus work and the check of outside bytes describe. It can go first, alone: every node announces version 1 and nothing reads it.
- **The network file** gains the delay.
- **The signed record** of provable state gains four entries.
- **The page of the node** gains the warning.
- **Whitepaper:** a section on changing the rules, in place of the few lines that mention governance without saying how.
