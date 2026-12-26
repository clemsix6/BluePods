# Public explorer

**Goal:** Anyone opens a page and sees the network live: what it decides, who signs, what people do with it. Every round, transaction, object, node and name has an address of its own, that can be shared.

**Why now:** The screens are designed and validated as a mock-up. What a node will answer is specified (`2026-12-26-node-queries-design.md`), and so is the library that brings those answers into a page (`2026-12-26-browser-access-design.md`). Neither is built. The explorer can be, against a sample network that answers exactly as the library will.

**Guiding principle:** A page never shows what a node could not have told it, and never claims more than it checked.

---

## 1. Scope

In scope: the twelve pages below, live; the sample network behind them; the situations the mock-up did not show; the checks that run on every change.

Out of scope:

- **Reading a real network.** The library replaces the sample in its own work, once it exists.
- **The node dashboard and the wallet.** They will embed these pages (section 8).
- **Putting it online.**
- **History.** Curves over a day, past versions of an object, the story of a name, rewards per epoch, balances before and after a transaction. They come back with the history database.

It would be a failure, even if everything else worked, that:

- a page showed a figure no node will be able to give;
- replacing the sample by the library meant rewriting pages;
- the live part made the page hard to read, or the computer hot.

## 2. Approaches

| Approach | What it trades off |
|---|---|
| **Svelte 5 and SvelteKit 3, exported as static files, on a sample network with the interface of the library** (chosen) | The pages have to be written again from the mock-up. They then have real addresses, weigh little, and only the source of the data changes later |
| Convert the mock-up as it is | Nothing to rewrite, but one address for everything, and drawing code that knows its data is invented |
| Wait for the nodes to answer | No sample to write, and nothing to look at for weeks. What the screens need would be found last |

Charts and components are ours: the mock-up already draws them, and a chart library alone would weigh more than the whole page.

## 3. What each page shows

The mock-up settles how it looks. The pages marked **redrawn** are drawn again first, because the mock-up showed things a node cannot say. **None of them is coded before the supervisor has validated its new drawing.**

| Address | Page | What it shows | |
|---|---|---|---|
| `/` | Overview | Last final round, transactions per second and time to final over the last fifteen minutes, nodes, the live strip of rounds, latest transactions, what people do, largest nodes | redrawn |
| `/rounds` | Rounds | The strip, who signed each of the last rounds, the list of rounds, older ones on request | redrawn |
| `/rounds/[round]` | A round | Who signed it, with what share of the stake, its transactions once it is final, what each node put in it | redrawn |
| `/transactions` | Transactions | Succeeded and rejected over fifteen minutes, what people do, the latest ones filtered by kind, older ones on request | redrawn |
| `/transactions/[hash]` | A transaction | What it did in plain words, its outcome or why it is not known, time to final, objects and versions it changed, the nodes that checked it, fee | redrawn |
| `/objects` | Objects | How many are alive, the ones that just changed | redrawn |
| `/objects/[id]` | An object | Version, nodes that keep it, owner or parent, dates, size, deposit, what is inside | redrawn |
| `/nodes` | Nodes | All of them by stake, active or silent, share of the rounds signed | redrawn |
| `/nodes/[key]` | A node | Presence over the recent rounds, own and delegated stake, address | redrawn |
| `/names` | Names | Is a name free, and what it costs | redrawn |
| `/names/[name]` | A name | What it points to, its owner, the time left | redrawn |
| `/keys/[key]` | A key | Its coins, objects, names and stake, and what it did as far back as the node remembers | redrawn |

**Words.** The interface is in English, in words anyone knows. A round goes through "Signing", "Confirming", then "Final": it is final once the rounds after it confirm it, not when two thirds of the stake have signed. The number of its transactions appears once it is final, and never before, since several vertices carry copies of the same one. A late vertex can still add a few. A transaction is "Succeeded", "Failed" or "Rejected", and arrives in a list already decided. When its outcome is not known, its page says why, with the reason the node gives.

**What was checked.** The details of a page carry one line with the word of the library: "Proved by the network", "Signed by the nodes that keep it", or "Told by one node". There is no badge, and nothing in the lists.

**A name stands beside a key, never in its place.** A name can be handed to any key without its agreement, so it proves nothing about who someone is. It is shown where the network gives it: on its own page, on the page of the key that owns it, and in the transactions that register or renew it. An object is shown by its identifier, since nothing tells a node which names point to it.

**Search** takes a whole identifier, a round number or a name. It does not take the beginning of an identifier, because a node only looks up whole ones.

**Amounts.** One coin is 1,000,000 units on screen. Nothing in the protocol fixes it yet, so it is written in one place.

**Names are rented in days** and end on a date, as `2026-12-26-real-time-leases-design.md` proposes.

## 4. The interface of the network

The pages only know this interface. The sample implements it now, the library later.

```ts
type Trust = 'proved' | 'signed' | 'told';
interface Answer<T> { value: T; trust: Trust; round: bigint; proved?: { value: T; round: bigint } }
interface Page<T> { items: T[]; next: Position | bigint | null }   // `next` is given back as `before`

interface Chain {
  status(): Promise<Answer<Status>>;
  validators(): Promise<Answer<Validator[]>>;
  rounds(before?: bigint): Promise<Answer<Page<Round>>>;
  round(number: bigint): Promise<Answer<Round | null>>;
  transactions(of: { round?: bigint; before?: Position }): Promise<Answer<Page<Tx>>>;
  transaction(hash: string): Promise<Answer<TxDetail | null>>;
  outcomes(hashes: string[]): Promise<Answer<(Outcome | null)[]>>;
  object(id: string): Promise<Answer<ObjectView | null>>;
  children(id: string): Promise<Answer<string[]>>;
  resolve(name: string): Promise<Answer<NameView | null>>;      // null when anyone can take it
  identify(id: string): Promise<Answer<Kinds>>;
  live(): AsyncIterable<News>;
}
```

- Identifiers are hexadecimal strings, amounts and rounds are `bigint`.
- `live()` gives a snapshot, which replaces everything shown and can come back at any time, or an update, which adds to it. An update describes at most twenty transactions and says how many it leaves out, so a counter adds both.
- A name whose end has passed is still given while its owner alone can renew it, with that end. Otherwise it would read as free.
- An error carries the code of the library: `unreachable`, `entry_expired`, `other_network`, `other_version`, `busy`, `too_large`, `changed`, `refused`, `no_quorum`, `not_found`, `internal`.

The method names, the paging and the news are agreed with the library. The fields of each record follow the node queries design, and their final names come with its code. **They are therefore read in one folder, and a page never renames one.**

## 5. The sample network

It implements the interface, in the page, from a seed. The same seed and the same clock always give the same network, so a test can state what it expects.

- **It behaves like the real one.** Fifty-four nodes, two of them silent. Two rounds per second when nobody uses it, and up to twenty as soon as it has work, depending on how far apart its nodes are. A round becomes final with the first anchor above it, so the number of rounds to wait varies. The number of transactions of a round appears when it is final. A late vertex can join a round that is already final.
- **It says what a node says, no more.** A failed transaction, a rejected one with each reason, an outcome that is being asked then arrives, one that never comes, a transaction too old to be described, updates that leave transactions out.
- **It breaks on request.** The address takes `?sample=` followed by `unreachable`, `cut`, `empty`, `idle`, `busy`, `late` or `new`, so every situation of section 7 can be opened and tested. The parameter goes away with the sample.
- **It is honest.** While the sample answers, the foot of every page says "Sample network".
- It carries no name of a person, no real address of a machine (documentation ranges only), and no figure taken from another product.

## 6. Live

The feed speaks up to ten times per second. A screen that moved with it would never rest, and nobody could read it.

- **The screen has its own pace.** What arrives is recorded at once and shown at the next step of the screen. The validated mock-up moves one step every 1.2 seconds and rests half of the time. The strip groups rounds as the validated drawing says.
- **It stops under the pointer,** and shows the latest state as soon as the pointer leaves. It stops as well where the keyboard is. A touch screen has no such pointer, so it never stops there.
- **A hidden tab does no work,** and shows the latest state when it comes back.
- **It never pretends.** When the feed is cut, the page says so and the figures stay, dated. When the time of the last decided round is far behind the clock of the node that answers while rounds go on, the network is catching up after a stop: one line says that dates are late and that nothing is lost.
- **With reduced motion,** everything stays up to date and nothing moves.

A figure and the curve next to it never contradict each other: both come from the same record.

## 7. Situations

Each is drawn in the style of the mock-up, and says what happens and what to do.

| Situation | What the page does |
|---|---|
| First load | Shows its frame at once, then its content. No spinner in the middle of an empty page |
| Address that leads to nothing | Says which identifier was not found, and offers the search |
| Transaction the node has forgotten | Says that it was decided and how it ended when the node still knows, without details |
| Transaction on its way | Follows it until it is decided |
| Node that cannot be reached | Says so, tries again by itself, and offers to try now |
| Feed cut, then resumed | Keeps what is shown, marks it as stopped, then goes on from a new snapshot |
| Nothing to list | Says so in one sentence |
| Window too short for a curve | Draws what exists and says when it starts |

## 8. The same pages elsewhere

The node dashboard and the wallet will show these pages inside their own frame. So everything but the routes lives in one folder that never imports from `$app`. It receives four things from the site around it: the network, the live state, how to write a link, and how to go to one. The routes are thin: they read the address and hand it over.

This is the only provision made for them. Nothing else is written before they need it.

## 9. Look

- **The charter of the mock-up, unchanged:** dark only, its colours, Figtree, its spacing, its motion. Blue is what is measured, dim blue the rest or what is not there yet, green fine, amber to watch, red wrong. Colour never speaks alone: a word or a sign goes with it.
- **Colours and sizes are named once.** Each component carries its own style.
- **It works without a mouse:** every link and control is reachable and visible with the keyboard, charts have a sentence that says what they show, and tables are real tables.
- **From 360 pixels to a large screen,** nothing overflows and nothing is cut.

## 10. Build and weight

- Folder `explorer/`. Static files only: the six fixed addresses are written ahead, and the others open through one fallback page. Whoever serves it has to send unknown addresses to that page.
- **A first visit weighs less than 100 KB compressed,** font included. The trial, with the overview and one more page, weighed 84.
- Svelte, SvelteKit, its static adapter, Vite, TypeScript 6 and Figtree for the site. Vitest, jsdom and Playwright for the tests. TypeScript 7 waits until the Svelte checker supports it fully.
- Versions are exact and locked.

## 11. Tests

- **Unit:** formatting of amounts, dates and identifiers at their limits; every kind of transaction in words, decoded from the bytes a node gives; charts with no point, one point and equal points; grouping by second at two and at twenty rounds per second.
- **Sample network:** same seed, same network; a round never loses a signer and never stops being final; the number of transactions only appears at the end; an update after a snapshot leaves neither hole nor double; paging reaches the start of the window and stops.
- **Live state:** the pace, the pause under the pointer and the catching up, the hidden tab, a snapshot in the middle of the stream, a cut. Each test is seen to fail when the behaviour is removed.
- **In Chrome, Firefox and the engine of Safari:** the journey of the mock-up from end to end; each address opened directly, at 360, 768, 1024, 1440 and 1920 pixels, without an error in the console or an overflow; back returns to the same place; every situation of section 7; reduced motion; the keyboard alone.
- **Weight:** the first visit is measured and fails above the limit.

A real phone is not part of the automatic checks. The pull request says so until someone has opened the pages on one.

## 12. Continuous integration and documents

- A workflow of its own, which only runs when `explorer/` changes: types, unit tests and build once, then the three browsers side by side.
- `CLAUDE.md` gains one line for `explorer/` in the layout.
- No document of record changes: the explorer adds nothing to the protocol, and is not on the roadmap.

## 13. Decisions

Decided by the supervisor:

- Three interfaces, and the public explorer is part of the two others.
- Svelte 5 and SvelteKit 3, static files, starting with the explorer.
- The charter, its motion, and a dark theme only.
- Only what a node will be able to say, with the list of what leaves and what comes back with history.
- One line in the details for what was checked, nothing in the lists.
- One coin shown for 1,000,000 units.
- The foundations are coded now. Each redrawn page is coded once its drawing is validated.

Calls of this design:

- The interface of section 4, field by field.
- The screen has its own pace, apart from the feed.
- `?sample=` to open every situation.
- One folder that ignores the site around it, and nothing more for the two other interfaces.
- The limit of 100 KB, checked on every change.

Left to the builder: the layout of the files, the names inside the sample, and how a test drives the clock.

## 14. What it depends on

| Work | What it brings |
|---|---|
| Node queries (#69) | The exact fields of each record. Until its code lands, the names in section 4 are ours |
| Browser access (#72) | The library that replaces the sample |
| Key queries, designed and not yet approved | What `/keys/[key]` shows. Its methods join the interface with that page |
| Real-time leases (#74), object dates (#79) | Names in days, the dates of an object, the time of a round. The sample already speaks this way |

Nothing here waits for them, except the page of a key.
