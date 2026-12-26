# Node dashboard design

**Goal:** The owner of a node opens a page on their own machine, sees how the node is doing, and acts on it: restart, ask to leave, free up space, change a setting. Everything that moves money stays in their wallet.

**Why now:** A node says almost nothing about itself today. The terminal view shows a round, a count of peers and the last transactions. Whether the node signs, what it earns, and when its disk will be full can only be found by reading its log.

**Guiding principle:** The page that commands a node is reachable from that node's machine only, by someone who can already read its files. Nothing the public can reach leads to it.

---

## 1. Scope

In scope: the local door, who may use it, what the node measures and keeps, what the page shows, the four actions and which key signs them, alerts, and the page itself.

Already described elsewhere, and only used here:

| What | Where |
|---|---|
| Rounds, transactions, nodes, the live feed | `2026-12-26-node-queries-design.md` |
| The client library, and what it verifies | `2026-12-26-browser-access-design.md` |
| How much history a node keeps | `2026-12-26-forgetting-history-design.md` |
| Joining, leaving, and the two keys of a validator | the staked entry and clean exit design |

Out of scope: registering a node as a validator, which its owner does from their wallet; several nodes on one page; updating the node by itself; a page about any key, which is not reserved to an owner.

It would be a failure, even if everything else worked, that:

- a website the owner visits could read anything from the node, or make it do something;
- the page could move money, or ever asked for the key that can;
- what is kept for the curves grew with time, or delayed a commit;
- a curve showed a guess as if it had been measured.

## 2. Approaches

**The door**

| Approach | What it trades off |
|---|---|
| **HTTP on the machine's own address, with a secret kept beside the node's key** (chosen) | Works in any browser and through an SSH tunnel. Any page of the browser can knock on it, so section 3 is mostly about refusing |
| The public browser entry, with a password | One door less. A flaw in the public entry would then command nodes. Ruled out from the start |
| The browser entry, listening on the machine only | Same code as the public one, but over UDP, which an SSH tunnel does not carry |
| A desktop application | Nothing for a website to attack, and an application to build, sign and update on three systems |

**What the explorer inside the page talks to**

| Approach | What it trades off |
|---|---|
| **The same client messages, each in one HTTP request on the same door** (chosen) | The library changes its transport and nothing else. One address, one key, one tunnel |
| A second set of questions in JSON | Easier to read by hand, and every question then exists twice |

**Where the measures live**

| Approach | What it trades off |
|---|---|
| **A file of fixed size, apart from the database** (chosen) | Nothing in common with the write of a round. A crash loses a few minutes of curve |
| The node's database | One place, but the measures would share its writes and its snapshots, and a round is written there as a whole |
| An outside tool that collects metrics | The usual choice for a company. It asks a person with one node to install two more programs |

## 3. The door

`--dashboard <port>` opens it. It is off by default, and a node that did not open it measures and keeps nothing for it. Only the port is a choice: the node listens on the two addresses that never leave the machine, `127.0.0.1` and `::1`. It refuses to open the door without a key file, since such a node changes identity at each start. If another program holds the port on either address, the node starts without the door, and says so in its log and in an event.

From another machine, the owner opens a tunnel of their own. The node knows nothing about it.

```
ssh -o ExitOnForwardFailure=yes -L 127.0.0.1:9100:localhost:9100 -L '[::1]:9100:localhost:9100' <machine>
```

Both addresses are named so that `ssh` stops if another program already holds one of them. A shorter command goes on with the other, and the browser may then pick the wrong one.

### Getting in

Each start writes a small file beside the key of the node, readable by the same account only: a secret of 32 random bytes, a random name, and the port. A restart asked from the page keeps the one that is there. Whoever can read it can read the key next to it, so it gives no new power to anyone. It is not in the data directory, whose copies travel more easily than a key.

**The page lives under that name:** `http://<name>.localhost:9100/`. A browser sends every name that ends in `.localhost` to the machine it runs on.

1. **`bpctl --key <path> dashboard` prints a link,** once it has made sure that the node is the one that answers: that address, then `#<code>`. The code lasts five minutes and works once. The part after `#` is never sent to a server, and the page erases it from the address bar.
2. **The page makes a key pair of its own,** in a form it cannot read back itself, and sends the public half with the code.
3. **The node answers with a pass:** that public key and an end date thirty days away, authenticated with the secret. A page that is used gets a new one.
4. **Every request is signed by the page's key,** over what it asks, the name, the time, and a number that works once. It is refused after thirty seconds.

**A restart from the page signs nobody out.** The node keeps its port open while its program is replaced, so nothing can slip in between, and the name stays the same. **After any other stop, the owner prints a new link:** a crash, a stopped machine, a restart by hand or by a supervisor.

**The page says so, in those words.** A server usually starts a node again by itself after a crash, so this is what an owner will meet most.

- While the node does not answer, the open page says that it is stopped, and keeps trying.
- When it answers again under another name, it refuses the page with a reason of its own. The page then shows "the node restarted, print a new link", with the full command to copy. It never shows a connection error for this.
- An old address opened or reloaded says to print a new link, as the first time, in a page without any script. It shows no command: a program that took the port can still answer at that address, and an owner must not learn to paste what they read there.

**Why a stop ends everything.** While a node is stopped, any program of any account of the machine can take the port. The open page then talks to it, and the browser trusts it as if it were the node: it can use the key kept under that address, and leave behind a worker that answers in place of the real page later. With an address that stays the same, that worker reads the next link and gets in. With a new name, it is never called.

The node keeps no list of passes. To sign every browser out, the owner stops the node and starts it again. Neither the code nor the pass appears in a log. A code that was already used says so: if the owner did not use it, somebody else did.

### What a website can try

Any page open in the owner's browser can send requests to `127.0.0.1`. This is what happens to them:

| Attempt | What stops it |
|---|---|
| Send a request that acts, or read an answer | The signature, which only the page can make. And `Origin`, which the browser writes itself: a request that is not from the page's own address is refused |
| Point a domain name at `127.0.0.1`, to be taken for the page | The `Host` header must be the name of this start, with any port, since a tunnel may change it |
| Use a cookie set by another program of the machine | There is none. Cookies are shared between ports, so the door does not use them |
| Show the page in a frame, and guide a click | The page refuses to be framed |
| Load an image or a script of the page, to learn that this visitor runs a node | The site does not know the name. And the browser marks where a request comes from: only the page itself is served, and its first opening |
| Send very large or very slow requests | The signature is checked on the headers, before the body is read. Ten seconds for the whole request, one megabyte at most, sixty-four at once |
| Publish the door by mistake, through a web server that forwards to it | Everything but the files of the page is a `POST`, whose `Origin` then names the public address. Refused |

- **What the network says is hostile.** Names, objects and addresses come from strangers and are shown on a page that can act. They are only ever inserted as text. The page also carries a content policy: scripts, the worker, WebAssembly, images and connections from its own address only, and nothing written inside the page can run.
- **What is left.** A site can still guess, from the time a refusal takes, that something listens on this port. An extension the owner allowed to act on every page can use this one while it is open. So can another account of the owner's own computer that takes the port there when a tunnel drops, if the owner then reloads the page. And every account of a machine can read the arguments of the programs that run: a link handed to a command that opens it, rather than pasted, can be used by someone else first. The page then says that the code was already used. Section 6 says what that is worth.

**Tried** in Chrome, Firefox, Safari and an iOS 27.0 simulator, with throwaway doors. The three that follow the first were also tried on Linux, in Chrome and Firefox:

- **A hostile page, served from another address.** Without the protections, it learned that a node was there, by an image and by a script, and could frame the page. With them, all eight attempts were refused.
- **The way in, and signed requests.** They work under a name in `.localhost`, and a signature costs less than 20 ms. Refused: a code used twice, a request without a signature, with another body, path or key, with a number already used, or a minute old. The page's key could not be read back.
- **A program that takes the port.** It used the page's key and left its worker, in the four browsers. What it had recorded was refused by the node that came back. Under the old name, its worker read the next link. Under the new one, it was never called.
- **A restart that keeps the port:** four in a row on each system, no request lost, and another program that tried without pause to take the port, tens of thousands of times, never could.
- **The tunnel,** on Linux with OpenSSH 10.2: with one of the two addresses already taken, a command that names neither goes on with the other, and says nothing when it is `::1` that is taken. The command above stops.

A public website, an extension and Windows were not tried.

### What goes through

| Request | Answer |
|---|---|
| The files of the page | Static, inside the program of the node |
| Exchange a code for a pass | A pass |
| `now` | Everything section 5 marks as live, in one record of a few kilobytes |
| `history` | The measures since a given moment |
| `peers`, `delegators`, `journal` | One list each, with a maximum and a continuation |
| The four actions, and a test of the alerts | Section 6 |
| `node`, with a client message in its body | What the node answers a client |
| `feed`, with the last number handled | The announcements that follow, as soon as there is one, or nothing after twenty-five seconds |

All but the first two are signed. The owner's answers are JSON. `node` takes the closed list of the browser entry and goes through the same code, without the limits meant for strangers.

**The feed is asked for piece by piece.** In the node queries design, the reader acknowledges on the stream it reads, which a browser cannot do over HTTP. Here the next question is the acknowledgement. Resuming from a number, or from a snapshot when it is too old, already exists there.

The page asks for `now` every two seconds and follows the feed while it is visible, and stops when it is hidden. A browser opens six connections to one address at most, so tabs left open must not hold one each.

## 4. What the node keeps

One file, `dashboard.bin`, in the data directory. Its size is set once:

| What | How much | Size |
|---|---|---|
| Quarter hours | 14 days | about 170 KB |
| Epochs | the last 256: a few hours at full pace, a day and a half at rest | about 20 KB |
| Days | the last 400 | about 40 KB |
| Missed rounds, grouped | the last 256 groups | about 10 KB |
| Journal | the last 512 lines | about 130 KB |
| Actions asked from the page | the last 256 | about 30 KB |

**These curves are the node's own, and do not depend on the history of the network it keeps.** They cover fourteen days even if the node forgets its rounds after an hour.

Each kind is a ring: the newest takes the place of the oldest. Actions have a ring of their own, so that ordinary lines cannot push out the trace of an intruder. It all lives in memory, and is written whole every five minutes, at each payment of a reward, and at a clean stop, beside the previous one, then in its place. A file that cannot be read is set aside, the curves start again, and the node starts anyway.

**A quarter hour holds** rounds decided, rounds signed, transactions brought, time to sign (sum, count, highest), bytes sent and received, proofs given, processor time, memory, bytes of the database, free space, stake of its own and of others, and the number of peers.

**An epoch or a day holds** what the node earned for its own stake and from others, what its delegators got, the rounds signed and missed, and both stakes at its end.

**A hole is a hole.** What the machine did while the node was off is unknown, and drawn as a gap, never as a zero. Rounds are different: once it has caught up, the node knows from the history which ones it missed, and counts them as missed, because it was stopped. The percentage of the day includes them, as the reward does.

### How it is fed

- **Rounds and transactions** come from the message the node queries design sends once per decided round, after it is written. It must also say which vertices of this node the decision applied, since the reward counts those. The dashboard reads it from its own bounded queue. If that queue is full the message is dropped and the quarter hour is marked as incomplete: the commit never waits.
- **Time to sign, proofs given** are counters the code adds to without a lock.
- **Machine, disk and peers** are read by a goroutine of their own, every five seconds while a page is open and every minute otherwise.
- **Objects kept** come from the pass the node already makes over them at each epoch. It counts them by number of holders on the way.

### Words with an exact meaning

- **A round is signed** when a vertex of this node for that round is in the committed history. The reward counts the same thing, so the curve and the pay agree.
- **A round is missed** when the node was in the committee, the round is too old for a vertex to join it any more, and none did. It is decided a common depth later, less than a minute at rest.
- **The time to sign** goes from the moment the node holds enough of the previous round to the moment it sends its own vertex.
- **Why rounds were missed** is what the node knows about that moment: it was stopped, it had too few peers, it was catching up, or none of these. The last one shows as not known.

## 5. What the page shows

The screens are those of the design work, six pages and the explorer whole beside them.

| Shown | Source | Live |
|---|---|---|
| Rounds signed over 24 hours, time to sign, missed rounds and why | Section 4 | yes |
| The last rounds, transaction by transaction | The feed | yes |
| Missed rounds of the others | `ListNodes`, over its window and not over the day | |
| Earned per epoch, per day, and since a date the page gives | What the settlement paid: to the owner for their stake, to the owner as a share of others' earnings, to delegators. An epoch is paid one epoch late: the last one shows as closed and not paid yet | |
| Earned so far in this epoch, and what missed rounds cost | The settlement formula on the epoch so far, from figures published with `Status`. Marked as estimates | yes |
| Stake behind the node, its own and others', and its change over the week | Section 4 | |
| The key of the node, the key of its owner, and the coin the node pays its fees with | The state | |
| Who is behind it | The delegations as they stood when the epoch opened: key and amount | |
| Objects kept, share of the network, by number of holders | Section 4 | |
| The last twenty objects it signed | Memory only | yes |
| Processor and memory of the node, against what the machine has | Section 4 | yes |
| Disk: free, taken by history, by objects, by the rest, and when it fills up | Section 4. The date comes from the last seven days, and only shows when it is under three months | |
| Peers: delay, bytes, since when, silent or not | The connections | yes |
| What happened | The journal: rewards, stake that comes or goes, groups of missed rounds, starts and stops, returns, actions, alerts | yes |
| Version, running since, the settings in force | The node | |

**What the drawings show and the node cannot honestly say.** The page leaves these out:

- **A slider for the share of rewards put back into stake.** This is one rule for the whole network. It does not exist for one node. What the screen shows instead belongs to the design work.
- **History kept for 3 days, 14 days or for ever.** The forgetting history design keeps 10,000 rounds, about 80 minutes at rest and 9 to 14 GB with 100 validators. The page shows that number, what it takes and how far it reaches.
- **Time to sign of the others, and what each delegator has earned since it came.** Nobody measures the first. The second would grow with the number of delegators, and so would the date each one came.
- **Up to date, or not.** A node has no way to know. It shows its own version.

**In listener mode** the node signs nothing and earns nothing. Its rounds, rewards and stake pages are absent, and so are the actions that need them.

## 6. Actions, and which key signs

A validator has two keys. **The node key** is on the machine, votes, and can ask to leave. **The owner key** is in the owner's wallet, holds the stake, receives the earnings, and decides everything else. The staked entry and clean exit design describes them. The page uses these two names and no other.

Four actions, one at a time. Each asks for a second gesture on the page, and each is written in the journal, whoever asked for it.

| Action | What the node does | Signed by |
|---|---|---|
| Restart | Stops cleanly, then starts the program again with the same options | nobody |
| Free up space | Lowers the history it keeps, down to the least it needs to serve others | nobody |
| Change a setting | Section 7 | nobody |
| Ask to leave | `deregister_validator` | the node key |

**Leaving is the only thing the page can have signed.**

- The page sends the request to leave and nothing else: no amount, no key, no transaction. The node builds the transaction from its own state.
- The stake comes back to the owner, whoever asked. The node cannot change that.
- The fee is paid by a small coin of the node. Without one, the page says so, and that the owner can also leave from their wallet.
- **It shows the real stage, and the dates the network gives:** asked for, by which key, seat lost, stake returned. It shows what the network decided, not that the request was sent.
- Asking twice leaves once.

**What belongs to the wallet:** cancelling a departure, adding stake, withdrawing, changing the address of the node. The page shows the earnings and the stake, since they are the owner's, and beside each of these operations a way to do it elsewhere: a link to the wallet, or a `bpctl` command to copy.

- The link and the command name the operation and the node. They carry no amount and no other key, so a page someone tampered with has nothing useful to change. The wallet shows what it signs, and that is what the owner confirms.
- **The page never asks for the owner key,** has no field for it, and says so where these operations are shown. It does not connect to a wallet either.
- The page shows the owner key the network knows, so that an owner can see it is theirs.

**What someone who controls the page can do.** They can ask to leave, restart the node, and shorten its history. They can move no coin, cannot erase the trace of what they did, and cannot silence the alert of a departure. The owner cancels a departure from the wallet as long as the node holds its seat. That is usually until the epoch ends, and longer when departures are queued. After that the stake returns to the owner, and those who delegated get theirs back and have to choose again. Whoever kept the access could ask again after each cancellation, so the owner first stops the node and starts it again, which ends every access.

**Restart.** The node replaces itself by its program, so it needs no supervisor and keeps its process number under one. If the program was changed on disk, the new one starts: this is how an update takes effect.

1. It first runs that program with the same options and `--check`, which reads the options, the key and the settings, opens nothing, and says whether it would start. An update that removed an option is caught here, while the node still runs.
2. It stops taking requests, waits for those in progress, closes the terminal view, then the storage. After thirty seconds it goes on.
3. It starts the program, and hands over the port, which was never closed.

It refuses to restart within a minute of its start. On a system that cannot replace a program by another, the action is absent. The page waits, then goes on by itself. It warns that the explorer inside starts again with an empty window.

**Free up space.** The space comes back two rounds at a time, and not all at once. The page says how much it will give back, which is at most half of the history. When something else fills the disk, or when the option is fixed on the command line, it says that instead of offering a button that would not help.

## 7. Settings and alerts

**Settings** are saved in `settings.json` in the data directory: the history kept, and which alerts are on. An option given on the command line wins, and the page shows it as fixed there. A change takes effect without a restart. An unreadable file, or a value out of range, stops the start with a message that names it.

**Alerts:**

| Alert | When |
|---|---|
| The node has stopped signing | Ten rounds missed in a row while the others go on, or no round decided for a minute |
| It is losing its peers | Connected to less than two thirds of the stake for five minutes |
| The disk will be full | Within seven days at the present pace, or under 5% free |
| Stake came or went | A tenth of what is behind the node, or more, within an epoch |
| The node leaves | Asked for, then done. This one cannot be switched off |

They show on the page. With `--alert-url <https address>`, the node also posts each one there as a short JSON message, which common notification services accept. An alert is sent once, and again only after it has cleared. No redirect is followed, and a failure is retried three times, then written in the journal.

The address is given on the command line and never through the page, so that nobody can make the node write to an address of their choice from there.

**A stopped machine warns nobody.** The most serious failure is the one the node cannot report. Section 10 comes back to it.

## 8. The page

It is built from the same components as the explorer and the wallet, exported as static files, and carried inside the program of the node. A node built without them still compiles, and its door answers that the page was not included.

The explorer is mounted as it is. It uses the client library, which gains a second transport: one signed HTTP request per client message, on the address the page came from. The door also gives it the network file and a committee. The starting committee is the one of this node, dated by it. The words `proved` and `told` keep their meaning, and an owner who asks their own node has little reason to mind the difference.

The terminal view stays, for a machine without a browser.

## 9. What it touches, and what it waits for

| Where | What |
|---|---|
| `internal/dashboard`, a package of its own | The door, the secret, the measures, their file, the alerts |
| `cmd/node` | `--dashboard`, `--alert-url`, `--check`, `settings.json`, the actions, the restart, a stop that waits for requests in progress |
| `internal/consensus` | What the settlement paid this node, the count during the pass over objects |
| `internal/network` | Delay, bytes and age of each connection |
| `cmd/cli` | `bpctl dashboard` |
| `pkg/client` | The HTTP transport in the browser |

| Waits for | Why |
|---|---|
| Node queries | The message per decided round, with this node's applied vertices, the feed, the closed list |
| Three-round commit (#16) | A node that restarts never signs a round twice. Today it can |
| Rewards settled on frozen stake (#54) | What the node earned, and the delegations of an epoch |
| Staked entry and clean exit | The two keys, and leaving |
| Forgetting history | The setting, and the size of history |
| Browser access | The library, for the explorer and the last rounds, and before it the tests in real browsers, which attack the door |

The door waits for those tests. The measures of the machine, their file and the journal wait for nothing. The rounds wait for the first line, the restart for the second.

## 10. What stays open

- **Watching from elsewhere.** Any other node sees that this one has stopped signing. A wallet could warn its owner, and that is the only alert that survives a dead machine.
- **Several nodes on one page.**

## 11. Tests

- **The door, attacked first.** From a page served at another address, in Chrome, Firefox, Safari and on iOS: read each answer, trigger each action, load each file, frame the page, and do it again under a domain name that resolves to `127.0.0.1`. Nothing is read, nothing happens, and the node's journal stays empty. The same with each protection removed in turn, to show that the test sees it.
- **Getting in:** a code used twice, expired, from another node; a pass with the key of another page, expired, renewed; a request signed for the previous start, or replayed; the name of the previous start, `localhost` and `127.0.0.1` in the address. Neither code nor pass ever appears in the log.
- **The port taken by someone else,** in the four browsers: a program takes it while the node is stopped, records what it receives, uses the key it finds and leaves a worker. Nothing of it works once the node is back, and the next link goes to the real page. The page left open, and the old address reloaded, both show how to print a new link. The port taken on `::1` only: the door does not open.
- **During a restart from the page,** another program tries to take the port without pause, and never does. The page goes on without a new link.
- **Hostile content:** names, objects, addresses and reasons that contain markup are shown as text.
- **Measures:** a node stopped, cut off, or slow gets the right rounds as missed, for the right reason, and a hole where it was off. The rounds signed equal those the settlement counts, and the amounts equal those it paid.
- **Bounds:** ten years of quarter hours, epochs and lines leave a file of the same size. A dashboard that stops reading does not delay a commit, which the test measures with and without it. A node killed during a write starts with the previous file.
- **Actions:** each one accepted, refused, asked twice, and asked while another runs. A departure asked from the page, then cancelled from the wallet in time, while it waits in line, and too late. Without a coin for the fee. Asked by the owner, and shown as such. In every case the stake ends in a coin of the owner.
- **Nothing else gets signed:** every request of the door, sent with every field the node does not expect. The only transaction the node key ever signs from there is a departure.
- **Restart:** the node comes back with the same options, signs again, and never signs a round twice. A missing program, one that refuses an option, and one without `--check` leave the node running. A restart under load, with requests in progress and with the terminal view open.
- **Alerts:** each one raised once, cleared, raised again. A service that is slow, down, or redirects delays nothing.
- **A scenario** opens the door of a node in a cluster, follows its rounds and rewards, restarts it, and makes it leave.

## 12. Decisions

- A door on the machine only, off by default, never the public entry.
- No password. A link printed on the machine, by someone who can read the key of the node, then a key that stays in the browser.
- A stop ends every access, except a restart asked from the page.
- The page may ask to leave, with a second gesture. It moves no money and never asks for the owner key.
- Cancelling a departure, adding stake, withdrawing and changing the address are done in the owner's wallet.
- The time a node is off counts in its percentage of signed rounds.
- No measure while the door is closed.
- Alerts go to one address, given on the command line.

Left to the builder: the layout of the file, the names of the requests, the order of the cards on a small screen.

## 13. Observable changes

- **New, operators:** `--dashboard`, `--alert-url`, `--check`, `settings.json`, a file beside the key, and the measures in the data directory.
- **New, command line:** `bpctl dashboard`.
- **Events:** `dashboard.opened` and `dashboard.unavailable`, with the reason. `node.action`, with the action and its outcome. `node.stopping` gains the reason `restart`.

| Document | What changes |
|---|---|
| Whitepaper, section on the node's surfaces | The local door, who may use it, the one thing it can sign |
| `test/TESTING.md` | The options, the event, the scenario |
| Roadmap | The entry on the node's own page leaves it |
