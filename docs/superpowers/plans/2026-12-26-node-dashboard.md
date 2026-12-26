# Node dashboard implementation plan

> **For agentic workers:** this plan runs batch by batch through the project's feature pipeline. One agent takes one batch whole. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The owner of a node opens a page on the node's own machine, sees how it is doing, and acts on it.

**Architecture:** One package, `internal/dashboard`, holds the door, the measures and their file, the journal and the alerts. It knows neither the consensus nor the network: the node hands it numbers and functions. The page is static, carried inside the program. Its explorer uses the client library over the same door.

**Tech stack:** Go 1.26, its standard library for HTTP, HMAC and Ed25519, WebCrypto in the page, the components of the design work for the screens.

**Spec:** `docs/superpowers/specs/2026-12-26-node-dashboard-design.md`. The plan argues from it. Section numbers below refer to it.

## Global constraints

- **Worktree:** the prompt gives its absolute path. Every command runs there. Never `checkout`, `pull`, `rebase`, `amend` or force-push.
- **1 task = 1 commit**, in the project's commit convention, without any footer. The repository is public: no personal name, no path of a machine, no secret, in code, tests or messages.
- **Tests:** run them with the wrapper the prompt gives, one package at a time, in the foreground, with a timeout. Never the whole suite, never a scenario.
- **Style:** the project's Go rules: a docstring on everything, functions of 15 to 25 lines, files of 200 to 300, the smallest public surface, errors wrapped with `\n%w`. A comment states intent, never a value the code holds.
- **A node without `--dashboard` does nothing new:** no goroutine, no file, no counter that costs a lock.
- **Nothing here may delay a commit.** The commit loop never waits for this package, and never takes a lock it holds.
- **No new Go dependency.**
- **The words of the page** are "node key" and "owner key". Never "server key". The page has no field for a key.
- **A node signs one thing from the page:** a departure.
- **Time** comes through a `now func() time.Time` in every type that needs it, so that tests do not sleep.

## Review focus

The inputs the spec implies and that no obvious test covers, each pinned in the task that owns the code:

1. The clock of the owner's computer is ten minutes off, which is common on a laptop that slept. Every signed request would be too old. The page takes the time from the node's answers (task 1.2, and 6.2 in the page).
2. The browser sends the same request twice by itself after a cut connection. The action happens once, and the second one is told that the number was used (task 1.1).
3. The disk is full, which is when the owner opens the page. `dashboard.bin` cannot be written: the node goes on, the page works from memory and says it (task 2.1).
4. The node starts for the first time, or has just joined. No measure, no epoch, no reward: each screen says "nothing yet", and no percentage is computed out of zero (tasks 2.4 and 3.2).
5. The machine's clock jumps back an hour. The owner stays in, since requests are judged on a clock that never goes back (task 1.1). Quarter hours never go backwards and none is written twice (task 2.1).

## Order

| Batch | Delivers | Waits for |
|---|---|---|
| 1 `review` | The door, the way in, and the attacks against it | batch 2 of the browser access plan (#72), for its browser tests |
| 2 | What the node measures by itself, the file, the journal | batch 1 |
| 3 `review` | Rounds signed, missed, and why. The feed over the door | #69, #16, batch 3 of #72 |
| 4 | Settings, restart, departure, alerts | #16, the staked entry work, the forgetting history work |
| 5 | What the node earns, and who is behind it | #54, the staked entry work |
| 6 | The page | the design work, batch 6 of #72 |
| 7 | Documents, and the whole path | all of the above |

Batches 1 and 2 start as soon as the test package of #72 exists: this branch then takes that one in. Batches 3 to 7 stand on work that is not merged. Before each is dispatched, the orchestrator merges `main`, reads what landed, and corrects names and signatures here in a commit of its own. What a batch promises does not change that way.

**`review` marks.** Batch 1 is the authorization rule of all that follows, and an error in it would pass its own tests. Batch 3 defines what "signed" and "missed" mean: the pay, the alerts and the page rely on it.

---

## Batch 1 `review`: the door

### Task 1.1: who may come in (complex)

**Files:** Create `internal/dashboard/access.go`, `access_test.go`, `accessfile.go`, `accessfile_test.go`.

**Interfaces, produced:**

```go
package dashboard

// Access is what one start of the door accepts.
type Access struct {
	Port   uint16   // Port is the port of the door
	Name   string   // Name is the first label of the page's address, drawn at random
	Secret [32]byte // Secret authenticates codes and passes
}

// NewAccess draws the access of a new start and writes it beside the key.
func NewAccess(keyPath string, port uint16) (Access, error)

// ReadAccess reads the access of the running node.
func ReadAccess(keyPath string) (Access, error)

// Link returns an address that lets one browser in, for five minutes, once.
func (a Access) Link(now time.Time) string

// Gate decides who comes in, and remembers what was used.
type Gate struct { /* … */ }

// NewGate opens a gate. handed is what the program before this one left, nil on an ordinary start.
func NewGate(a Access, now func() time.Time, handed *Handover) *Gate

func (g *Gate) Enter(code string, key ed25519.PublicKey) (pass string, err error)
func (g *Gate) Check(r *http.Request) (ed25519.PublicKey, error) // everything but the body
func (g *Gate) Time() time.Time                                  // the clock of requests, which never goes back
func (g *Gate) HandOver() Handover

// Handover is what a restart asked from the page must not forget.
type Handover struct { /* the numbers and the codes used, with their end, and the clock of requests */ }
```

- **The file** is `<key path>.dashboard`, JSON, mode 0600, written beside and renamed. `ReadAccess` refuses a file others can read, and says so.
- **The name** is 128 random bits in lowercase hexadecimal. It fits in one label of a host name.
- **A code** is `<end>.<mac>` and lasts five minutes, a pass is `<public key>.<end>.<mac>` and lasts thirty days. The MAC is HMAC-SHA256 over a label of its own, then the fields, each with its length. Compared in constant time.
- **A used code** is remembered with the key it let in, until its end. The same code with the same key gives a pass again: an answer lost on the way must not look like an intruder. With another key it is "already used".
- **A signed request** has the headers `Pass`, `Number`, `Time`, `Body-Hash`, `Signature`. The signature is Ed25519 over: a label, the method, the path with its query, the host, the number, the time, the SHA-256 of the body, one per line. The hash travels in its header so that the signature is checked before the body is read. The body is then read and compared, and nothing acts on it before that.
- **Order of the checks:** pass, time within thirty seconds either way, signature, number. A number is 128 random bits, remembered for its key and only after a good signature, so a stranger cannot fill the memory. It is forgotten once its time is refused anyway.
- **Two clocks.** Requests are judged on `Gate.Time`, which starts from the machine's clock and then only goes forward: a machine whose clock is set back an hour keeps its owner in. Codes and passes follow the machine's clock, which `bpctl` uses.
- **A restart from the page hands over** the numbers, the codes and the clock, in the access file, written once the door accepts nothing more and erased by the program that reads it. So nothing works twice across a restart, and a request signed just before it is still good just after. The clock goes on from the later of the two, the one handed over and the machine's.

- [ ] **Test** `TestCode`: once, twice, one second before and after its end, one of another access, one character changed. The refusals differ in their reason only for "already used".
- [ ] **Test** `TestPass`: the same, with the public key replaced by another valid one.
- [ ] **Test** `TestSigned_EachFieldCounts`: for a good request, change one at a time the method, path, query, host, number, time, body and label. Each is refused as a bad signature.
- [ ] **Test** `TestSigned_BodyIsTheOneHashed`: a good signature over the hash of another body. The body is refused, and the handler was never called.
- [ ] **Test** `TestSigned_NumberOnce`: the same request twice, the second refused as already used. A hundred at once with one number: exactly one passes.
- [ ] **Test** `TestSigned_MemoryIsBounded`: 100,000 requests with bad signatures leave nothing. A million good ones over an hour of a false clock leave at most a minute's worth.
- [ ] **Test** `TestGate_HandedOver`: a code and a request used before the handover, a request dated twenty seconds ahead among them, are refused after it. A request signed before and sent after passes once. Without the handover, the test sees each of them pass.
- [ ] **Test** `TestGate_ClockSetBack`: the machine's clock goes back an hour, then ahead by two. The page that was in stays in, and a new link works in both cases.
- [ ] **Test** `TestGate_LostAnswer`: the same code with the same key gives a pass that works, with another key it does not.
- [ ] **Test** `TestSigned_NumbersArePerKey`: two pages that draw the same number both pass.
- [ ] **Test** `TestAccessFile`: mode, a file readable by others, a damaged one, none, a write that fails in the middle and leaves the previous one whole.
- [ ] Commit: `Who may enter the local page of a node`

### Task 1.2: the door (complex)

**Files:** Create `internal/dashboard/door.go`, `door_test.go`, `guard.go`, `guard_test.go`, `listen.go`, `listen_test.go`.

**Interfaces, produced:**

```go
// Config is what a door needs to open.
type Config struct {
	Gate    *Gate                           // Gate decides who comes in
	Command string                          // Command prints a new link, shown to a page that lost its access
	Files   fs.FS                           // Files is the page, nil when the program was built without it
	Answers map[string]Handler              // Answers holds the signed requests, by path
}

// Handler answers one signed request. body has been read and checked.
type Handler func(ctx context.Context, body []byte) (any, error)

func Listen(port uint16) ([]net.Listener, error)       // 127.0.0.1, and ::1 when the machine has it
func Open(cfg Config, on []net.Listener) *Door
func (d *Door) Close(ctx context.Context) error        // waits for the requests in progress
```

- **`Listen`** fails if either address is taken. A machine without IPv6 is not an error.
- **The guard** comes before anything else, in this order. Host: exactly `<name>.localhost`, any port. `Sec-Fetch-Site`: `same-origin`, or `none` for the page itself, or absent for a `GET` of a file. `Origin`: on a `POST`, exactly `http://` then the host.
- **Another name in `.localhost`** gets the reason `other_start` on a `POST`, and on a `GET` of the page a text without script that says to print a new link, as the first time, and shows no command. An owner must not learn to paste what an old address shows: a program that took the port can still answer there. Same rules of site and origin as above. The page left open gets the reason, and knows the command to show since it entered.
- **Every answer** carries the headers of the trial: content policy (`default-src 'none'`, then own address only for scripts, worker, WebAssembly, styles, images, connections, no frame), `Cross-Origin-Resource-Policy`, `nosniff`, `no-referrer`, `no-store`, and `Node-Time`, the clock of the gate, which is where the page takes the time from. A refusal carries it as well.
- **Only the page, its files, and `POST`** exist. A `GET` of an address that is no file and has no extension gives the page, since the explorer inside has addresses of its own and an owner reloads them. A missing file is a 404. Reasons are short codes in JSON, with the status.
- **The policy is never loosened for the page.** A page that needs a script written inside its HTML does not start here: task 6.5 checks what is carried.
- **Bounds:** headers read in five seconds, the whole request in ten, which bounds reading and not the answer, since the feed holds one for longer, one megabyte, sixty-four at once, counted **after** the signature is checked. Connections that have not signed anything yet are 256 at most: past that, the oldest of them is closed, so that strangers push out strangers and never keep the owner waiting.
- `POST /enter` takes `{code, key}` and gives `{pass, command}`. `POST /renew` gives a new pass to a signed request.

- [ ] **Test** `TestGuard`: a table of every combination of host, site, origin and method that matters, with the verdict. It includes `127.0.0.1`, `localhost`, `[::1]`, the name in capitals, the name with a final dot, a name that ends in `.localhost.evil.example`, an empty host, two `Host` values, and a public address as a proxy would write it.
- [ ] **Test** `TestDoor_EveryPathNeedsASignature`: walks the routes of the door, and fails for a route added later that answers without one.
- [ ] **Test** `TestDoor_HeadersEverywhere`: refusals and errors carry them too.
- [ ] **Test** `TestDoor_StrangersDoNotLockOut`: a thousand connections, half that send one byte per second and half that send unsigned requests without pause, then the owner arrives, last. They are answered within a second. With the closing of the oldest removed, the test fails.
- [ ] **Test** `TestDoor_OtherStart`: the reason, the page, no script and no command in it.
- [ ] **Test** `TestDoor_InnerAddress`: `/`, an address of the explorer, a file, a missing file, each opened and reloaded.
- [ ] **Test** `TestDoor_LongAnswer`: a handler that answers after thirty seconds is not cut.
- [ ] **Test** `TestDoor_CloseWaits`: a request in progress ends, a new one is refused, and the time limit of the context holds.
- [ ] **Test** `TestListen`: `::1` taken alone, `127.0.0.1` taken alone: an error, and nothing left open.
- [ ] Commit: `A door on the machine only`

### Task 1.3: the node opens it

**Files:** Modify `cmd/node/config.go`, `node.go`, `internal/events/catalog.go`, `internal/events/node.go`, `cmd/cli/main.go`, `test/harness/options.go`, `node.go`. Create `cmd/node/dashboard.go`, `cmd/node/dashboard_test.go`, `cmd/cli/dashboard.go`, its test.

- `--dashboard <port>`, 0 for none. Without `--key`, an error that says why.
- **The order of a start:** take the port, then write the access file, then answer. The file is erased at a normal stop, and when the door does not open.
- **`bpctl --key <path> dashboard`** prints the link on its output, and beside it, on the error output, to paste it in the address bar. The help says not to hand it to a command that opens it: every account of a machine can read the arguments of a program, and use the code first.
- **It first makes sure that the node answers.** It enters by itself, on each of the two addresses, with a key it throws away, and checks the pass with the secret, which only the node can satisfy. Else it says that the node is stopped, that it was started without `--dashboard`, or that another program holds the port, and prints no link.
- Events `dashboard.opened`, attribute `port`, and `dashboard.unavailable`, attribute `reason`. Neither carries the name, a code or a link. A taken port is the second event, a warning in the log, and a node that runs.
- The door opens before the node joins or replays, so the page can say that it is catching up. A node that joins sets its DAG later (`cmd/node/sync.go`), while the page already asks: the door reads it through an atomic pointer, and `now` has no round before it is there. It closes in `Node.Close`, before the snapshot manager.
- One answer to begin with, `now`: version, from `debug.ReadBuildInfo` (the revision, and whether it was modified, or absent), public key, address, mode, running since, stage (joining, resuming, running), round, epoch, peers.

- [ ] **Test** `TestConfig_Dashboard`: each accepted and refused combination.
- [ ] **Test** `TestNode_NoDashboardNothing`: no option, no goroutine, no file, no port.
- [ ] **Test** `TestNode_PortTaken`: the node runs, and the event says so.
- [ ] **Test** `TestLogs_NoSecret`: a full run through entering, a refusal and closing, at debug level: neither the name, the code, the pass nor the secret is in the log.
- [ ] **Test** `TestBpctlDashboard`: the printed link enters a door opened on the same file. No link, and the right reason: no file, a file left by a node that crashed, a port held by a program that answers everything with 200, one that holds a single address of the two.
- [ ] **Test** `TestNow_WhileJoining`: asked without pause during a join, under `-race`.
- [ ] Commit: `A node opens a local page for its owner`

### Task 1.4: attacked in browsers (integration)

**Files:** Create `test/browser/door_test.go`, pages `door-site.html`, `door-owner.html`, `door-thief.html`. Modify `.github/workflows/browsers.yml` (path `internal/dashboard/**`), `test/TESTING.md`.

The trials of the design are the model: a door with and without its protections, a hostile site at another address, and a program that takes the port.

- [ ] **Test** `TestDoor_HostileSite`: read, simple `POST`, `POST` with headers, image, script, frame, form, and a domain that resolves to `127.0.0.1`, against the real door: nothing. Then with each protection removed in turn, where the test must see the attempt that this one stops succeed: `Host`, `Origin`, `Sec-Fetch-Site`, the policy against frames, the one on resources.
  - **The door has no switch for that.** The test puts a proxy of its own in front of the real door, which rewrites one request header or drops one answer header at a time, and which receives the reports of the pages, since the policy of the door lets them talk to nobody else.
- [ ] **Test** `TestDoor_Owner`: enters, signs, reloads and is still in. The key of the page cannot be exported. A code used twice is refused.
- [ ] **Test** `TestDoor_PortStolen`: the node stops, a program takes the port, records, uses the key, installs a worker. The node starts again. Nothing recorded passes, the page left open shows how to print a link, and the new link reaches the real page with no worker in the way.
- [ ] By hand, before the batch is called green: Safari on the machine, and an iPhone simulator. Quote both.
- [ ] Commit: `The local door, attacked from a browser`

---

## Batch 2: what the node measures by itself

### Task 2.1: rings, and their file (complex)

**Files:** Create `internal/dashboard/ring.go`, `measures.go`, `file.go`, their tests.

**Interfaces, produced:**

```go
// Ring keeps the last entries of one kind, in a size fixed once.
type Ring[T any] struct { /* … */ }
func NewRing[T any](size int) *Ring[T]
func (r *Ring[T]) Add(v T)
func (r *Ring[T]) Since(n uint64) (items []T, next uint64)

// Quarter is a quarter hour. Its zero value is a hole.
type Quarter struct { /* one field per measure of section 4, and Start, Machine, Rounds: which parts are known */ }

// Measures holds everything the page draws over time.
type Measures struct { Quarters *Ring[Quarter]; Epochs *Ring[Epoch]; Days *Ring[Day]; Missed *Ring[MissedGroup]; Journal *Ring[Line]; Actions *Ring[Line] }

func Load(path string) (*Measures, error)
func (m *Measures) Save(path string) error
```

- **Fixed records**, little-endian, with a version and a checksum for the whole file. A text is cut to what its field holds, on a whole character.
- **Written** beside, flushed, renamed: every five minutes, at each settlement, at a clean stop. A failed write is logged once until it works again, and `now` says it.
- **A quarter hour starts on the clock's quarter.** If the clock goes back, the present one goes on until the clock has caught up. If it jumps ahead, the ones in between are holes.
- One lock, held to add or to copy, never during a write to disk.

- [ ] **Test** `TestFile_SizeNeverChanges`: empty, full, and after ten years of entries of every kind.
- [ ] **Test** `TestFile_Damaged`: cut at every hundredth byte, one bit changed, another version: set aside under another name, and new measures.
- [ ] **Test** `TestFile_StopDuringWrite`: a write stopped at each step leaves the previous file or the new one.
- [ ] **Test** `TestFile_DiskFull`: a file system that refuses. The error is returned, the measures stay.
- [ ] **Test** `TestQuarters_Clock`: normal, one hour back, one hour ahead, a week off.
- [ ] **Test** `TestRing_Since`: from the start, from the middle, from a number already gone, from the future.
- [ ] Commit: `Curves in a file of fixed size`

### Task 2.2: machine, disk and peers

**Files:** Create `internal/dashboard/machine.go`, `machine_linux.go`, `machine_darwin.go`, their tests, `internal/network/peerstats.go`, its test. Modify `internal/storage/storage.go`.

```go
// Machine is what the node uses, and what the machine has. A zero total means not known.
type Machine struct { CPUSeconds float64; Cores int; Memory, MemoryTotal, DiskFree, DiskTotal uint64 }
func ReadMachine(dataPath string) (Machine, error)

// PeerStats is what a connection knows of itself.
type PeerStats struct { Key [32]byte; Address string; Delay time.Duration; Sent, Received uint64; Since, LastHeard time.Time }
func (n *Node) PeerStats() []PeerStats

// Sizes returns the bytes on disk under each prefix, estimated by the database.
func (s *Storage) Sizes(prefixes ...[]byte) []uint64
```

- Processor time from `getrusage`. Memory of the process from `/proc/self/statm` on Linux, from `ps` on macOS. No estimate stands in for a figure that cannot be read: it is absent.
- Bytes of closed connections are added to a total, so the curve never goes down.
- Read every five seconds while a page asks, every minute otherwise.

- [ ] **Tests:** a figure that cannot be read is absent and not zero; processor time over an interval, on several cores; a peer that leaves and comes back; the sizes of a database filled with known amounts of random content under two prefixes and then flushed, within a tenth: what is not flushed is not counted, and what repeats is compressed.
- [ ] Commit: `What a node uses of its machine`

### Task 2.3: the journal

**Files:** Create `internal/dashboard/journal.go`, its test. Modify `cmd/node/dashboard.go`.

A line has a time, a kind, up to three numbers, a key, and a short text. The page turns kinds into words, so the file holds no sentence. `journal` gives its lines and those of the actions, in one order. Later batches add their own kinds: groups of missed rounds (3.2), actions (4.1 to 4.3), alerts raised and cleared (4.4), rewards and stake that comes or goes (5.2). Kinds of this batch: started, stopped with its reason, resumed, joined, a peer lost for five minutes, a peer back, measures set aside, the file cannot be written.

- [ ] **Tests:** a hundred peers lost at once give one line with the number; an unclean stop is seen at the next start, by the absence of its line; a text from a peer is cut and kept as is, markup included.
- [ ] Commit: `What happened to a node, in lines`

### Task 2.4: the page's questions about it (integration)

**Files:** Modify `cmd/node/dashboard.go`, `internal/consensus/scanner.go` (counts by number of holders), `internal/aggregation/handler.go` (proofs given). Create `internal/dashboard/answers.go`, its test, and the benchmark of the commit loop in `internal/consensus` if #69 has not brought its own by then.

`now` gains the machine, the disk, the objects kept, the proofs given and the last twenty objects this node signed, which live in memory only. A quarter hour gains the stake of this node, own and delegated, read from the validator set. New: `history {kind, since}`, `peers {after}`, `journal {after}`, a hundred lines each at most, with a continuation. The date the disk fills up comes from the last seven days: at least two days of measures, a rise, and less than three months away, or it is absent.

- [ ] **Tests:** each list at its limit and past it; a node with no measure at all; the filling date with a flat disk, a falling one, two days, one hour; the count of objects equal to what the state holds after an epoch.
- [ ] **Check:** the benchmark of the commit loop, with the dashboard open and a page asking, against none: within 5%. Quote both.
- [ ] Commit: `The local page can ask how the node is doing`

---

## Batch 3 `review`: rounds

### Task 3.1: which of this node's vertices were applied (complex)

**Files:** Modify the message per decided round that #69 brings, `internal/consensus/commit.go`, their tests.

The message gains the vertices of this node that the decision applied, by round, and whether the node was in the committee of each round that can no longer receive a vertex. It is the count the settlement uses, taken at the same place.

- [ ] **Test** `TestDecided_OwnVerticesMatchTheSettlement`: over an epoch with missed rounds, a late vertex, a vertex applied by a later anchor, two epochs that meet: the sum of what the messages say equals what the settlement counts, for each validator taken as "this node".
- [ ] Commit: `A decided round says which vertices of this node it applied`

### Task 3.2: signed, missed, and why (complex)

**Files:** Create `internal/dashboard/rounds.go`, its test. Modify `cmd/node/dashboard.go`, `internal/consensus/dag.go` (time to sign).

- The reader has a queue of its own, of a fixed length. Full, the message is dropped and the quarter hour is marked incomplete.
- A missed round takes its reason from what the node knew at that moment: stopped, too few peers, catching up, else not known. Rounds of the time off are filled from the history after catching up. A node that was off for longer than the history others keep never receives those rounds: they count as missed all the same when it was in the committee before and after, since it signed none of them, and the quarter hours are marked as incomplete when it was not.
- Missed rounds in a row, with the same reason, make one group.
- The percentage over 24 hours is signed out of due. Nothing due: no percentage.
- The time to sign starts when the previous round reaches its quorum, and ends when the vertex is handed to the network. It is measured outside the production lock.

- [ ] **Tests:** each reason; a stop of an hour, then the return; a stop longer than the history others keep, in the committee and out of it; a queue that overflows; a node that enters or leaves the committee in the middle; the first quarter hour of a new node; a listener has no rounds.
- [ ] Commit: `Rounds a node signed, and why it missed the others`

### Task 3.3: the explorer's questions, and the feed

**Files:** Create `internal/dashboard/node.go`, its test. Modify `cmd/node/dashboard.go`.

`POST /node` takes one client message and gives the answer, from the closed list of the browser entry and through the same handler, without the limits for strangers. `POST /feed {series, after}` gives the announcements after a number, at once if there are some, or empty after twenty-five seconds. It uses the buffer of #69 as one more reader. `POST /network` gives the network file and the committee of this node, dated by it, which is where the library starts (task 6.1).

- [ ] **Tests:** a message outside the list is refused; an answer above the size of the door's answers; the feed resumes, gives a snapshot for another series, returns at once when the node closes; two tabs do not take each other's announcements; the committee given is the one the node holds, before and after an epoch.
- [ ] Commit: `The explorer works through the local door`

### Task 3.4: on a cluster (integration)

- [ ] **Scenario** `TestScenarioDashboard`: a validator with the door. A Go client enters with the link of `bpctl`. It stops one node for a while, and that node then shows the right rounds as missed, because it was stopped. The rounds signed equal those counted from the journal of another node.
- [ ] Commit: `A node knows its missed rounds on a real network`

---

## Batch 4: actions and alerts

### Task 4.1: settings, and space

**Files:** Create `internal/dashboard/settings.go`, its test. Modify `cmd/node/config.go`, `dashboard.go`.

- `settings.json` in the data directory: history kept, alerts that are on. Read strictly: an unknown field, a value out of range or a damaged file stops the start with its name.
- The command line wins, and the answer says which ones are fixed there.
- `act/free-space` lowers the history to its minimum. The answer gives what it will give back.
- **Every action** writes the event `node.action`, with the action and its outcome, and a line among the actions, whoever asked. This task brings both, for the space and the settings. Tasks 4.2 and 4.3 use them.

- [ ] **Tests:** each refusal; written beside and renamed; a change takes effect without a restart; an option given on the command line cannot be changed from the page; the departure alert has no switch, and a file that tries to turn it off is refused.
- [ ] Commit: `A node's settings change without a restart`

### Task 4.2: a restart that keeps the port (complex)

**Files:** Create `cmd/node/restart.go`, `restart_unix.go`, `restart_other.go`, their tests. Modify `cmd/node/main.go`, `config.go` (`--check`), `node.go`, `internal/network/node.go` (close waits), `cmd/node/tui/dashboard.go` (closes from outside).

- `--check` reads the options, the key, the settings and the system pod, opens no database and no port, prints what is wrong, and exits. A program that does not know `--check` fails, which is a refusal.
- **Order:** the check, the door answers `restarting` to all that comes before its gate looks at it, requests in progress end, the terminal view closes, the node closes, then the program replaces itself. Thirty seconds at most before the last step. Just before it, the door stops accepting, what arrives then waits in the system for the next program, and the gate writes its handover (task 1.1).
- **One goroutine owns the end of a node,** the main one. The door only asks it. Today the terminal view, a signal and an error each lead to `Node.Close`, and a second call would panic on a closed channel: `Close` does its work once, and whoever calls it again waits for the first. Only the main goroutine leaves the program or replaces it.
- **Absent while the node joins,** since nothing serves yet, as on a system that cannot replace a program by another. Absent from `now`, it is absent from the page.
- **The two sockets go to the new program** through inherited descriptors, named in one variable of the environment that it reads, checks and erases. It takes its access from the file beside the key instead of drawing a new one. A descriptor that is not a listener on the right port is refused, and the door opens as on any start.
- Refused within a minute of the start, and while another restart runs. The delay is a field of the type that restarts, which the tests set to zero, all but the one that checks the refusal.
- `node.stopping` gains the reason `restart`.
- If replacing the program fails, the node has already closed: it logs why and exits with an error, so that a supervisor starts it.

- [ ] **Test** `TestCheck`: a good set of options, an unknown one, a missing key, a damaged settings file. No file is created or changed.
- [ ] **Test** `TestRestart_KeepsThePort`, on Linux and macOS: a real child process, restarted ten times, a client that asks without pause and never fails, and another program that tries to take the port without pause and never does.
- [ ] **Test** `TestRestart_KeepsTheAccess`: the same page goes on, a request sent twice across the restart acts once, and a code used before it is refused after it.
- [ ] **Test** `TestClose_Once`: a signal, the terminal view and a restart at the same moment, in each order. One close, one end.
- [ ] **Test** `TestRestart_Refused`: the program gone, replaced by one that refuses an option, by one without `--check`: the node still answers.
- [ ] **Test** `TestRestart_UnderLoad`: requests of clients and peers in progress. No read of a closed database.
- [ ] Commit: `A node restarts without closing its door`

### Task 4.3: asking to leave (complex)

**Files:** Create `cmd/node/leave.go`, its test. Modify `cmd/node/dashboard.go`.

- `act/leave` has an empty body. Anything in it is refused. The node builds `deregister_validator` with its own key, on a coin of its own.
- The answer gives the hash. `now` gives the stage from the state: none, asked for and by which key, seat lost, stake returned, with the network time of each, and whether the node's coin covers the fee.
- Refused when a departure is already under way, without a coin, and in listener mode, each with its reason.

- [ ] **Test** `TestDoor_SignsOnlyADeparture`: sends every request of the door with every field of a transaction added, and counts what the key of the node signed. A departure asked: one. Everything else: none.
- [ ] **Tests:** each refusal; two clicks give one departure; one asked by the owner shows as such; the version of the coin moves under the request.
- [ ] Commit: `A node asks to leave from its local page`

### Task 4.4: alerts

**Files:** Create `internal/dashboard/alerts.go`, `notify.go`, their tests. Modify `cmd/node/config.go` (`--alert-url`).

- The five of section 7, each a rule over the measures, the stake of task 2.4 among them, looked at every ten seconds. Raised once, cleared once.
- Sent as `{"node": …, "alert": …, "text": …, "since": …}` over HTTPS, no redirect followed, ten seconds, three tries with growing pauses, from a queue of its own of thirty-two. `text` is one plain sentence, since most services show only that.
- `act/test-alert` sends one, at most once a minute.

- [ ] **Tests:** each rule at its limit and just under, then cleared, then again; a service that is slow, that redirects, that answers an error; a full queue drops the oldest and keeps the departure; an address that is not HTTPS is refused at start.
- [ ] Commit: `A node warns its owner`

### Task 4.5: on a cluster (integration)

- [ ] **Scenario** `TestScenarioDashboard`, extended: the node restarts from its door, keeps its access and signs again, never a round twice. It asks to leave, the owner cancels in time, it asks again and leaves. The stake is in a coin of the owner. The alerts reached a local service, the departure included.
- [ ] Commit: `A node restarts and leaves from its page, on a real network`

---

## Batch 5: what it earns

### Task 5.1: the settlement says what it paid this node (complex)

**Files:** Modify the settlement of #54 and the `Status` record of #69, their tests.

At each settlement: the epoch it pays, what goes to the owner for the stake, to the owner as a share of others' earnings, to the delegators, both stakes, rounds signed and due. With `Status`: what the estimate of the running epoch needs. Published, never read under the commit lock.

- [ ] **Test** `TestSettlement_PublishedEqualsPaid`: over ten epochs with delegations that come and go, a missed epoch and a rounding, the published amounts equal the changes of the coins and positions.
- [ ] Commit: `A settlement says what it paid`

### Task 5.2: earnings and delegators (integration)

**Files:** Create `internal/dashboard/earnings.go`, its test. Modify `cmd/node/dashboard.go`, the scenario.

- Epochs and days, and a total since the first one kept, whose date is given. The last closed epoch shows as not paid yet.
- The estimate uses the settlement's own function on the epoch so far, and is marked as such, like the cost of missed rounds.
- `delegators {after}`: key and amount, from the set frozen at the start of the epoch.
- Both keys of the validator, and the node's coin.

- [ ] **Tests:** a crash between two settlements loses nothing that was paid; the estimate at the last round of an epoch equals the pay; a day that holds two epochs, an epoch over midnight; ten thousand delegators by pages.
- [ ] **Scenario:** the amounts of the page equal those of the coin of the owner, over three epochs.
- [ ] Commit: `What a node earns, and who is behind it`

---

## Batch 6: the page

Who writes the screens is settled with the design work before this batch is dispatched. The tasks stay the same.

### Task 6.1: the library over the door

**Files:** Modify `web/bluepods.js`, `bluepods.d.ts`, `session.js`. Create `web/door.js`, its test page.

`connect({ door: signedFetch })`: one request per message, the feed piece by piece. The committee the door gives is that of the node, dated by it.

- [ ] **Tests:** every read of the library gives the same value and the same word through the door and through the entry; the feed without gap nor repeat through a restart of the node.
- [ ] Commit: `The library works through the local door`

### Task 6.2: entering, and staying in (complex)

**Files:** Create the page's `access.js` and its test pages.

- Reads the code, erases it from the address, makes the key, stores it with the pass, asks for a new pass once a day.
- Takes the time from `Node-Time`: the difference with its own clock, corrected by each answer. **It follows a time that falls behind, and refuses one more than thirty seconds ahead of what its own clock expected:** it then stops and asks to be reloaded. A program that takes the port can so never obtain a request it could keep for later.
- A request refused for its time alone is signed again and sent once more, with the time the refusal gives. A computer that slept needs it.
- Four states with a screen each: no access, stopped, restarted ("the node restarted, print a new link", with the command to copy), restarting from the page.

- [ ] **Tests:** a clock an hour off, in both directions; a node's time that jumps an hour ahead under an open page, which then signs nothing more; one that falls an hour behind, which it follows; the four states, each reached for real; no text of the browser's own errors on the screen; two tabs; a hidden tab asks for nothing.
- [ ] Commit: `The owner's page opens, and knows when it no longer can`

### Task 6.3: the screens

The six pages and the explorer, from the design work's components, over the answers of batches 1 to 5. What a listener does not have is absent. Each figure without data says so in words.

- [ ] **Tests:** each screen on a node that has just started, on one that runs for two weeks, on a listener, on one that is leaving; names and reasons that contain markup; the widths of the design work.
- [ ] Commit: `The six pages of a node`

### Task 6.4: actions on the page

- Two gestures each, with what will happen in between. A failure shows its reason.
- What belongs to the wallet: a link and a command, with the operation and the node, no amount. One sentence says that this page never asks for the owner key.

- [ ] **Test** `TestPage_NoFieldForAKey`: no field of any screen accepts free text but the search of the explorer.
- [ ] **Tests:** each action to its end on a real node; the restart comes back by itself.
- [ ] Commit: `Restart, free space, change a setting, ask to leave`

### Task 6.5: inside the program (integration)

- **What is carried holds no script written inside its HTML,** which the policy of the door would refuse. The export puts the script that starts the page in a file. The build reads each HTML file and fails on one that holds any.
- The page is built by a recipe and embedded under a build tag. Without it, the node compiles and its door says that the page was not included. The build of releases uses the tag, and CI checks both.

- [ ] **Test** `TestBrowser_OwnerJourney`, Chrome and Firefox: the link of `bpctl`, the six pages, a payment seen in the feed, a restart, a stop and the message, a new link.
- [ ] By hand: Safari, an iPhone through a tunnel, and a tunnel from another computer, with the command of section 3, then with one of the two addresses already taken there: `ssh` must stop. Quote each.
- [ ] Commit: `A node carries its page`

---

## Batch 7: documents

### Task 7.1: documents of record (integration)

**Files:** Modify `docs/WHITEPAPER.md`, `docs/ROADMAP.md`, `README.md`, `test/TESTING.md`, as section 13 lists.

- [ ] The hostile site, the stolen port and the signature test run again on the finished page.
- [ ] Weight added to the program, memory and processor of an open door with a page and without: measured, written in the pull request.
- [ ] Commit: `The documents describe the owner's page`

---

## Deployment notes

- New options `--dashboard`, `--alert-url`, `--check`. Nothing to open in a firewall.
- A file beside the key, readable by the node's account only.
- A supervisor must restart the node when it exits with an error, as today.

## Coordination

| With | What |
|---|---|
| #72, browser access | `test/browser` for batch 1, the closed list for batch 3, the library for batch 6 |
| #69, node queries | Task 3.1 adds a field to its message, task 3.3 reads its buffer |
| #54, rewards | Task 5.1 publishes what its settlement computes |
| Staked entry and clean exit | Task 4.3 builds its operation, and shows its stages |
| Forgetting history | Task 4.1 sets its number of rounds. `--check` replaces nothing there |
| Design work | Batch 6 |
