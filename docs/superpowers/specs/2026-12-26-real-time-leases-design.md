# Leases and churn in real time

**Goal:** A name is rented in days and ends on a date. The number of validators that enter or leave is limited per day.

**Why now:** Both are counted in epochs, and an epoch lasts 8 minutes on an idle network and 50 seconds on a busy one (three-round commit, PR 16). The longest lease lasts 35 hours or 3 and a half, and the time left to renew it 67 minutes or less than 7. Anyone can keep the network busy with a few transactions a second, let someone else's name expire, and take it. The limit on validators protects ten times less in the same way.

**Decided by the supervisor (2026-12-26):** what lasts for people is counted in real time. Epochs stay in rounds and only serve consensus.

The figures below are approved as starting values. Simulations will test them with the other constants of the protocol, so each one is named and written in a single place, and no test copies its value.

Not built yet. Everything here waits for network time, whose design is not approved yet. The limit on validators also waits for staked entry and exit, which gives entries and exits their waiting line.

---

## 1. The clock

Everything here reads **network time** (object dates design, section 4): the median of the clocks validators sign, the same on every node. It moves forward by two seconds at most per decided round. An idle network decides a round every half second, so it keeps up with the real time, and it never jumps.

That limit is what protects a name. A lease of 30 days lasts at least:

| False clocks | Idle network | Full load, without a pause |
|---|---|---|
| Up to a third of the stake | 30 days | 30 days |
| Just above a third | 21 days | 2 days |
| Half | 7 days | 18 hours |

Figures from the simulation of the object dates work, with 99 equal validators. Everyone can see the network's date run ahead of the real one.

**After a stop,** the clock starts again where it was, and catches up four times faster than real time on an idle network, up to forty times at full load. No name ends all at once at the first boundary. What was left of a delay shrinks by the same factor: 30 days last at least 7 on an idle network, and one day lasts 6 hours.

## 2. Names

| | Today | Proposed |
|---|---|---|
| Unit of a lease | Epoch | Day |
| Shortest | 1 epoch | 30 days |
| Longest, renewals included | 256 epochs | 5 years (1,826 days) from now |
| Time to renew after the end | 8 epochs | 30 days |
| Rent | 100 per epoch | 100 per day, a placeholder like the other fees |
| End of a lease | An epoch number | A date, in milliseconds |

**Five years.** Long enough that nobody who prints a name on something has to think about it every month. Short enough that a name whose key is lost comes back one day, and that a change of rent reaches everyone. SuiNS has the same two figures, five years and thirty days ([documentation](https://docs.suins.io/user/renew)). Ordinary internet names stop at ten years.

**Rules**

- **The date** that counts is the network time of the round that commits the transaction, the same on every node.
- **The name stops resolving** at its end, in execution and in queries. For 30 days its owner alone can renew it. The first epoch boundary after that removes it.
- **A renewal always starts from the end of the lease,** never from today. Today a renewal made during the extra time starts from the present, so that time is free: paying one epoch out of nine is enough to keep a name out of everyone's reach.
- **Thirty days at least,** for a renewal too. It is never shorter than the time to renew, so a renewal always gives a live name.
- **Too long is refused, not shortened,** as today: the fee is known from the transaction alone.

## 3. Entry and exit of validators

`max_churn`, in the network file, becomes `daily_churn`: **at most this many validators enter within any 24 hours, and as many leave.** Zero still means no limit.

- At each boundary, the network looks at the dates of the last entries, in network time. It admits as many validators as there is room left over the past 24 hours, in the order of the line. Exits work the same way, with their own dates.
- These dates are saved with the state of the epoch, given to a joining node, and compared between nodes. There are never more of them than the limit.
- Founders hold their seats from the start, so they do not count.
- The field changes its name because its meaning changes. A file that still says `max_churn` is refused instead of being read ten times too loosely.

**A budget that refills little by little** was the other way. It lets twice the limit through in one day, after a quiet one.

**It has a price:** when many validators leave together, the last ones wait for days. Their stake keeps earning in the meantime, and the command says how many are ahead.

## 4. What will read the same clock

The delay to withdraw a stake and the length of a sanction, the day they exist. Whoever sets them must remember the worst case above: just over a third of the stake can make them 14 times shorter, and half of it 40 times.

## 5. Observable changes

- **Breaking, formats:** the declared operation (`term_days`), the leaf of a name and its proof (a date instead of an epoch), the snapshot, the epoch state, the network file.
- **Breaking, event:** `expiry` in `state.domain.renewed` becomes a date.
- **Client library:** the term is in days, and the parameter takes another name.
- **Command line:** `--term 90d` or `2y`. A bare number is refused, since it used to mean epochs. The end of the lease is printed as a date.
- **A reader that trusts no node** compares the end of a lease with its own clock, and no longer needs to know the epoch. After a stop of the network it may call a name ended a little too early, never too late. The browser access design has to follow, in its section on names.
- **Whitepaper:** section 3 on leases, the table of fees, and "Churn limiting" in section 10.

## 6. Tests

- **Lease:** 29, 30 and 1,826 days, and one day more; a renewal that reaches the maximum and one that passes it; the last millisecond of a lease and the next one; the first and the last day to renew; a name under an expired one.
- **Free time closed:** a name renewed on its last possible day has paid for every day since its registration.
- **Pace:** the same dates at 2 and at 20 rounds a second, and a network that stops for 60 days while leases end.
- **Limit:** reached, one more, a line that empties over several days, a boundary exactly 24 hours later, a network stopped for a week.
- **Agreement:** a node restarted and a node that joined, in the middle of a lease and of a 24-hour window, end with the same names, the same validators and the same fingerprint.
- **Scenarios:** the clocks of the test nodes are moved forward by days, through the test-only messages, on a network whose file allows larger steps. The durations are the real ones.

## 7. Out of scope

Prices, auctions, reminders before the end, a limit that follows the number of validators, and the other durations counted in epochs: the lifetime of a transaction and the checkpoint of a joining node.
