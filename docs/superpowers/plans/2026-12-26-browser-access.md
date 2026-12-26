# Browser access implementation plan

> **For agentic workers:** this plan runs batch by batch through the project's feature pipeline. One agent takes one batch whole. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A web page talks to a node directly, checks by itself what it is told, and signs with a key that never leaves it.

**Architecture:** The node gains an optional WebTransport entry (`internal/web`) that shares the request handlers and the per-address allowance of the client port. The Go client (`pkg/client`) becomes able to run without QUIC and without C, is compiled to WebAssembly, and runs in a worker behind a small JavaScript module (`web/`). The page starts from a committee the site ships, and labels each answer `proved`, `signed` or `told`.

**Tech stack:** Go 1.26, `webtransport-go` 0.10.0, `circl` 1.6.5 (browser build only), WebAssembly, plain JavaScript modules, WebCrypto, IndexedDB.

**Spec:** `docs/superpowers/specs/2026-12-26-browser-access-design.md`. The plan argues from it. Section numbers below refer to it.

## Global constraints

- **Worktree:** the prompt gives its absolute path. Every command runs there. Never `checkout`, `pull`, `rebase`, `amend` or force-push.
- **1 task = 1 commit**, in the project's commit convention, without any footer. The repository is public: no personal name, no path of a machine, no secret, in code, tests or messages.
- **Tests:** run them with the wrapper the prompt gives, one package at a time, in the foreground, with a timeout. Never the whole suite, never a scenario.
- **Style:** the project's Go rules: a docstring on everything, functions of 15 to 25 lines, files of 200 to 300, the smallest public surface, errors wrapped with `\n%w`. A comment states intent, never a value the code holds.
- **No `replace` in `go.mod`.**
- **Allowances per address** are those of the client port, never a second set of numbers. Connections per address become a setting of the node in #55: read it, never write 16.
- **Certificates:** periods of 12 days from the Unix epoch, valid 13 days, 61 periods in a record.
- **Two thirds** is computed by the client's own exact arithmetic (`quorumReached`), never in floating point.
- **The word on an answer comes from the library.** No message carries one.
- **Documents of record** change in the last batch of each delivery, not before.

## Review focus

The inputs the spec implies and that no obvious test covers, each pinned in the task that owns the code:

1. A page put to sleep for an hour, then woken: its session is dead and nothing told it so. The next read reconnects within the deadline and does not hang (task 6.1).
2. Two tabs of the same site open at once: same storage, same allowance. Neither overwrites a more recent committee with its own (task 6.2).
3. A `nodes.json` whose first node was reinstalled with a new key: the page moves to the next one, and the error of the first says so if none answers (task 6.1).
4. A user who refuses or loses the storage (private window, full disk): `keys.create` fails before giving a secret, never after (task 2.3).
5. A node that answers one byte at a time, or announces a length it never sends: the call ends at its deadline, and the other calls go on (tasks 3.2 and 6.1).

## Dependencies: two that this work adds

| Module | Version | Why this one | What it brings |
|---|---|---|---|
| `github.com/cloudflare/circl` | 1.6.5 | The latest. The trial used 1.6.2, which has a calculation error on P-384 ([GO-2026-4550](https://pkg.go.dev/vuln/GO-2026-4550), fixed in 1.6.3): not our curve, but no reason to ship it | `go-ristretto` 1.2.4, unused by us. Moves `x/crypto` from 0.41 to 0.54 and `x/sys` from 0.45 to 0.47, both already indirect |
| `github.com/quic-go/webtransport-go` | 0.10.0 | The only line that works with `quic-go` 0.59, the node's version. Later ones ask for a newer `quic-go`, a change of its own | `httpsfv` 1.1.0, `qpack` 0.6.0 |

`circl` is only imported under the `js` build tag and by tests, so the node's program does not contain it. A test proves it (task 1.1). `x/crypto` is used by `quic-go` in the node: the network tests of batch 1 run with the new version.

## Order

| Batch | Delivers | Waits for |
|---|---|---|
| 1 | The Go client compiles and passes its tests as WebAssembly | nothing |
| 2 | Certificates, entry records, the module, its worker, keys, tests in browsers | batch 1 |
| 3 `review` | The entry in the node | #55, #33 |
| 4 `review` | A committee believed by its age, on both clients | #33, which also brings the birth date of a network (`Network.BornAt`, milliseconds), and the trust file of the forgetting history work |
| 5 | Replicated objects through one node, and the general call | the decision on #95, then #19, #35, batch 3 |
| 6 | The library a site uses, against a real cluster | batches 2 to 5, #84 |
| 7 | Recent rounds, transactions and the live feed | #69 |
| 8 | Documents, weight, a real phone: end of the first delivery | batches 1 to 7 |
| 9 | Proofs of the state, in the node | #58 |
| 10 | Proofs in the library: end of the second delivery | batch 9, object dates |

Batches 3 to 10 stand on work that is not merged. Before each is dispatched, the orchestrator merges `main`, reads what landed, and corrects names and signatures here in a commit of its own. What a batch promises does not change that way.

**Batch 5 may go.** #95 puts the hash of every object's content in the state. If it is accepted, no client collects attestations any more, a page reads an object from any node and compares it with its proven hash, and `purebls` leaves with the gathering. The general call then moves to batch 6. Nothing of batch 5 is written before that decision.

**`review` marks.** Batch 3 lands messages that everything after it speaks, and shared limits whose error would pass its own tests. Batch 4 decides what every later answer is allowed to claim.

---

## Batch 1: the client without QUIC and without C

### Task 1.1: a second BLS implementation (complex)

**Files:**
- Create: `internal/attest/purebls/purebls.go`, `internal/attest/purebls/purebls_test.go`
- Create: `internal/attest/bls_js.go` (`//go:build js`), `internal/attest/bls_common.go`, `internal/attest/vectors_test.go`, `internal/attest/testdata/vectors.json`
- Modify: `internal/attest/bls.go`, `internal/attest/pop.go` (`//go:build !js`; sizes, domain tags, bitmaps and `possessionMessage` move to `bls_common.go`, which has no tag)
- Modify: `go.mod`, `go.sum`

**Interfaces, produced:**

```go
package purebls

// VerifyAggregated reports whether signature is the aggregate of one signature per key over
// message, under the domain separation tag.
func VerifyAggregated(signature, message, tag []byte, publicKeys [][]byte) bool
```

`purebls` imports nothing of `attest`: the tag comes as a parameter, since the two kinds of signature use one each.

Under `js`, package `attest` exposes `VerifyAggregated`, `VerifyKeyPossession` (reading a network file checks each founder's proof), and all that has no build tag. It exposes neither a BLS key pair nor `Verify` nor `AggregateSignatures`: a page holds no BLS key, and what cannot be called cannot be wrong.

The verification uses one product of two pairings. **That product alone is not enough.** With a signature at infinity and keys that add up to infinity, it holds for any message. The node's library refuses these, so the pure one refuses an aggregated key at infinity before computing anything.

- [ ] **Test** `TestAgreesWithNodeLibrary`: signatures made by `attest` (C), 1, 2, 67 and 100 signers, accepted by both. One signer replaced, one key missing, one key added, another message, another domain tag: refused by both.
- [ ] **Test** `TestRefusesSameMalformedPoints`: for a signature and for a key, each of: every single bit of the first and last byte flipped, wrong length by one, the point at infinity, infinity with a stray bit, a coordinate above the field modulus, a point on the curve outside the subgroup, no keys at all. Then the two that a product of pairings accepts: a signature at infinity with one key at infinity, and with the keys P and -P. Both libraries give the same answer in every case, and the test prints the case otherwise. If one case differs, the pure one is made stricter and never looser.
- [ ] **Test** `FuzzAgreesWithNodeLibrary(signature, message, key)`: same verdict, seeds from the two tests above, the two infinity cases included. Run 60 s once and quote the count.
- [ ] **Test** `TestVectors`, in both builds: `testdata/vectors.json` holds signatures, keys, messages and proofs of possession, valid and refused, one per case above, with the verdict the node's library gave. The file is embedded, and written by a native test behind a flag. This is what exercises the pure library as WebAssembly.
- [ ] **Test** `TestNodeDoesNotCarryPureBLS`: `go list -deps ./cmd/node` names no `cloudflare/circl`.
- [ ] Run: `./internal/attest/...`, `./internal/network`, `./internal/aggregation`. Expected: pass.
- [ ] Commit: `A second BLS library, for pages`

### Task 1.2: one way to ask a node, and it can be replaced

**Files:**
- Modify: `internal/network/dial.go`: gains `Ask`
- Create: `pkg/client/transport.go` (from `quic.go`), `pkg/client/quic.go` keeps the QUIC part only
- Modify: `pkg/client/provedtransport.go`, `client.go`, `holders.go`, `pkg/daemon/daemon.go`, `pkg/daemon/aggregation.go`, `test/scenarios/lightclient_helpers_test.go`

**Interfaces, produced:**

```go
package network

// Ask opens a connection to the node at addr, sends one request and returns its answer.
// ctx bounds the whole exchange, and the dial has a shorter bound of its own.
func Ask(ctx context.Context, addr string, request []byte) ([]byte, error)

package client

// Sender carries one request to a node and brings back its answer.
type Sender func(request []byte) ([]byte, error)

// Transport asks a node the questions of a client, whatever carries them.
type Transport struct{ send Sender }

func NewTransport(send Sender) *Transport
func NewQUICTransport(nodeAddr string) *Transport
```

`Ask` keeps the bounds and the size limit the three copies have today. The dial now counts inside the time of the whole exchange, `network.AskTimeout`, which callers without a deadline pass, and cancelling the context ends a read under way. It replaces three copies of the same dial, frame and deadline: `QUICTransport.roundTrip`, `Daemon.roundTripAddr`, `Daemon.attestRoundTrip`. The copy in `cmd/node/registration.go` stays: the staked entry work deletes that file. Every method of `QUICTransport` becomes a method of `Transport`, with the same name and result.

- [ ] **Test** `TestTransport_AsksThroughItsSender`: a fake sender records the request and answers `EncodeStatusResp`. `Status()` returns it, and the request is `EncodeStatus()`.
- [ ] **Test** `TestTransport_ErrorNamesTheQuestion`: a sender that fails gives an error that contains `status` and wraps the cause.
- [ ] **Test** `TestAsk_EndsAtItsDeadline`: a server that accepts and never answers. `Ask` returns within the deadline of its context, plus one second.
- [ ] **Test** `TestAsk_RefusesAnAnswerTooLarge`: an announced length above the limit fails without reading on.
- [ ] Run: `./internal/network`, `./pkg/client`, `./pkg/daemon`, `./cmd/node -run Untrusted`, `go vet ./test/...`.
- [ ] Commit: `One way to ask a node, and it can be replaced`

### Task 1.3: a signer that can be replaced

**Files:**
- Create: `pkg/client/signer.go`, `pkg/client/signer_test.go`
- Modify: `pkg/client/client.go`, `wallet.go`, `transactions.go`, `staking.go`, `domain.go`, `sponsored.go`, their tests
- Modify: `test/scenarios/scenario_sponsored_test.go`, `scenario_hierarchy_test.go` (`SignSponsoredOp` returns an error)

**Interfaces, produced:**

```go
// Signer holds a key and signs with it.
type Signer interface {
	PublicKey() ed25519.PublicKey
	// Sign signs message. tx is the unsigned transaction it stands for, so that a
	// signer can show its user what it signs.
	Sign(tx, message []byte) ([]byte, error)
}

// NewWalletFromSigner creates a wallet whose key is held elsewhere.
func NewWalletFromSigner(s Signer) *Wallet
```

`buildSignedTx`, `buildSignedGasTx` and `buildSignedOpsTx` differ by one argument each and sign in three places. They become one function that takes a `Signer` and returns an error. The one place that signs, sponsored operations included, is `signTx` in `pkg/client/signer.go`: the network identity work adds its prefix there. The bytes produced do not change.

**One other place keeps signing by itself:** `RegisterValidator`, through `genesis.BuildRegisterValidatorRawTx`, which needs a BLS secret. It stays as it is. The staked entry work replaces it by a registration the owner sends from their wallet, without any BLS secret, and that one goes through the `Signer`.

A wallet built from a `Signer` has no secret: `Save` and `RegisterValidator` return an error that says so.

- [ ] **Test** `TestSigner_SameBytesAsBefore`: with a fixed key and fixed arguments, the transactions of `Split`, `Transfer`, `SetObject`, `Reparent`, `DomainRegister` and a sponsored operation are equal, byte for byte, to hexadecimal constants recorded from the code before this task.
- [ ] **Test** `TestSigner_SeesTheTransactionItSigns`: a recording signer receives a `tx` whose BLAKE3 hash is `message`.
- [ ] **Test** `TestSigner_RefusalStopsTheSubmission`: a signer that fails. Nothing is sent, and the error wraps its own.
- [ ] **Test** `TestSigner_WrongSignatureIsNotSent`: a signer that returns 64 bytes that do not verify. The client refuses before submitting, since the network would charge nothing and say little.
- [ ] Run: `./pkg/client`, `./cmd/cli/...`, `go vet ./test/...`.
- [ ] Commit: `The client signs through a signer that can be replaced`

### Task 1.4: the client as WebAssembly (complex, integration)

**Files:**
- `//go:build !js`, whole files: in `internal/network`, every file that imports `quic-go` or serves only those (`node.go`, `peer.go`, `links.go`, `dial.go`, `clientconn.go`, `cert.go`, `blocklist.go`, `dedup.go`); `internal/genesis/state.go`; `pkg/client/quic.go`, `holders.go`; `pkg/daemon/daemon.go`, `aggregation.go`, `submit.go`
- Create: `pkg/client/client_quic.go` (`!js`: `NewClient`), `pkg/client/register.go` (`!js`: what derives a BLS key), `pkg/client/direct.go` and its test, `pkg/daemon/refs.go` (no tag)
- Modify: `pkg/client/client.go`, `transactions.go`; `.github/workflows/ci.yml`, one step in `unit`, after Build
- Create: `.github/workflows/browsers.yml`

**Interfaces, produced:**

```go
package daemon

// ObjectRef names an object a transaction touches, and the version it expects.
type ObjectRef struct { ID [32]byte; Version uint64 }

// ReplicatedRefs returns the objects of rawTx that need attestations. get reads an object.
func ReplicatedRefs(rawTx []byte, get func(id [32]byte) ([]byte, error)) ([]ObjectRef, error)

package client

// submitter sends a signed transaction, with whatever it must carry.
type submitter interface {
	SubmitTransaction(ctx context.Context, rawTx []byte) ([]byte, error)
}

// ErrNeedsAttestations is returned for a transaction that touches an object only some validators keep.
var ErrNeedsAttestations = errors.New("the transaction needs attestations")

// NewClientOver creates a client that asks one node everything, through t.
func NewClientOver(t *Transport, systemPod [32]byte) *Client
```

`Client` holds a `submitter` in place of `*daemon.Daemon`, and loses `nodeAddr`, which nothing reads. `Client.Validators` asks the transport, in both builds. `NewClient` keeps the daemon. The submitter of `NewClientOver`, in `direct.go`, sends as is what touches only objects everyone holds, and returns `ErrNeedsAttestations` for the rest until task 5.2 gives it the attestations. It has no build tag, so it is tested on both sides.

`browsers.yml` runs on a pull request that touches what the page is made of, and nowhere else: the runners are shared. The paths are the packages `go list -deps ./pkg/client` names under `internal/` and `pkg/` today (`attest`, `events`, `genesis`, `index`, `logger`, `network`, `types`, `validators`, `client`, `daemon`), then `internal/web/**`, `web/**`, `cmd/web/**`, `test/browser/**`, `Justfile`, `go.mod` and the workflow itself. In this batch it holds one job, the tests below. Task 2.4 adds the browsers.

- [ ] **Test** `TestDirect_PaysWithoutAttestations`: over a fake sender, a payment between coins is submitted, byte for byte the raw transaction.
- [ ] **Test** `TestDirect_RefusesWhatNeedsAttestations`: a write to an object with three holders returns `ErrNeedsAttestations`, and nothing is submitted.
- [ ] **Check:** `GOOS=js GOARCH=wasm go build ./pkg/client` passes, and goes in `ci.yml`, since any change to `internal/network` can break it.
- [ ] **Check:** `GOOS=js GOARCH=wasm go list -deps ./pkg/client` names neither `quic-go` nor `blst`. It goes in the same step.
- [ ] **Check:** `GOOS=js GOARCH=wasm go test ./internal/attest/... ./internal/index ./internal/genesis ./pkg/client -exec "$(go env GOROOT)/lib/wasm/go_js_wasm_exec"` passes under Node.js. A test moves to a file tagged `!js` only if it needs a network, a disk, a BLS secret or `internal/consensus`, whose database does not compile there. It moves alone, not with its file. No test is skipped, and the report names each one that moved. What must still run there: `TestVectors`, the anchor and committee tests, the signer tests, the two above.
- [ ] **Check, unchanged node:** `go build ./... && go vet ./...`, then `./internal/network`, `./internal/genesis`, `./pkg/client`, `./pkg/daemon`.
- [ ] Commit: `The Go client runs in a browser`

**As built:** two concurrency tests of `internal/index` yield in their loops, since WebAssembly has one thread. `purebls` has no test in that build, `TestVectors` exercises it there. `pkg/client` does not import `attest` in the browser until batch 5.

---

## Batch 2: what a page needs before it can connect

### Task 2.1: certificates, records, `bpctl web-entry`

**Files:**
- Create: `internal/web/certificate.go` (`!js`, with `NewRecord`), `internal/web/record.go` (no tag, the type and `Expires`: the page reads it too), their tests
- Create: `cmd/cli/webentry.go`, `cmd/cli/webentry_test.go`. Modify: `cmd/cli/main.go` (dispatch, usage)

**Interfaces, produced:**

```go
package web

// Certificate returns the certificate the node shows during a period.
func Certificate(key ed25519.PrivateKey, period uint64) (tls.Certificate, error)

// PeriodAt returns the number of the period that holds t.
func PeriodAt(t time.Time) uint64

// Record is how a page finds a node and recognises it.
type Record struct {
	Address      string   `json:"address"`      // Address is the public host and port of the entry
	First        uint64   `json:"first"`        // First is the period of the first fingerprint
	Fingerprints []string `json:"fingerprints"` // Fingerprints holds one hexadecimal SHA-256 per period
}

func NewRecord(key ed25519.PrivateKey, address string, now time.Time) (Record, error)
func (r Record) Expires() time.Time
```

- **Key of a period:** HKDF-SHA256 over the 32-byte seed of the node, no salt, info `bluepods-web-entry` then the period in 8 big-endian bytes then a counter byte. 32 bytes, given to `ecdsa.ParseRawPrivateKey` for P-256. If it refuses them, the counter goes up by one.
- **Certificate:** serial number and common name fixed by the period, from half a day before it to half a day after, created with a nil random source so that the signature follows RFC 6979.
- **`bpctl --key <path> web-entry <host:port>`** prints the record as JSON. It reads the file, never creates one, and contacts nobody. The address needs a host: an empty one, `0.0.0.0` or `[::]` is refused with what to write instead.

- [ ] **Test** `TestCertificate_PinnedFingerprint`: seed `00…1f`, period 1000, one hexadecimal constant. Its comment says that a failure after a toolchain change would lock pages out of every node, and must not be fixed by changing the constant.
- [ ] **Test** `TestCertificate_WithinWhatBrowsersAccept`: P-256, self-signed and verifying under its own key, `NotAfter - NotBefore` equal to 13 days, for periods 0, 1 and 100,000.
- [ ] **Test** `TestCertificate_ValidAcrossTheChange`: at the last second of period n, and at the first of n+1, both certificates are valid.
- [ ] **Test** `TestPeriodAt`: Unix time 0 is period 0, 1,036,799 is 0, 1,036,800 is 1.
- [ ] **Test** `TestRecord_SameFromTwoProcesses`: a child process prints the record of the same key and address, and the bytes are equal.
- [ ] **Test** `TestRecord_CoversTwoYears`: 61 fingerprints, the first being that of the current period. `Expires` is the end of the last one.
- [ ] **Test** `TestWebEntry`: a missing key file is an error and is not created; each refused address; the printed JSON parses back to the same record.
- [ ] Commit: `A node's certificates for browsers, the same each time`

### Task 2.2: the module, the worker and the WebAssembly program

**Files:**
- Create: `cmd/web/main.go` (`//go:build js`), `cmd/web/browsertest.go` (`//go:build js && browsertest`), `web/bluepods.js`, `web/call.js`, `web/worker.js`, `web/bluepods.d.ts`
- Create: `Justfile` with two recipes, `web` and `browsers`

**`just web`** fills `web/build/`, which git already ignores: `bluepods.wasm` (`-trimpath -ldflags="-s -w"`), `wasm_exec.js` copied from the toolchain in use, and the source files. The folder is what a site copies. `just browsers` builds the same with the tag `browsertest` into `build/browsers/`, then runs the tests of task 2.4 on it. The recipe fails if the `wasm_exec.js` copied is not the one of the Go version that built the program.

**The program** registers one function, `bluepods(method, args)`, which returns a promise. **The worker** loads it and passes calls: `{id, method, args}` in, `{id, value}` or `{id, error: {code, message, detail}}` out. **`call.js`** starts the worker once, matches answers to calls, and turns an error into a `BluePodsError` with `code`, `message` and `detail`. **The module** is what a site imports, and goes through it. A test page imports `call.js` directly.

The tagged build adds two methods, so that the chain from the page to the pairing is exercised before there is a node to talk to: `verifySample`, which takes one entry of `vectors.json` and a number of times, checks the aggregate that many times and gives the verdict, and `crash`, which panics. The file stays where it is, in `internal/attest/testdata`: `Serve` gives it to the page, which picks the entries "67 signers" and "67 signers, one replaced".

- [ ] **Check:** with a program that ends or panics, every pending call and every later one is rejected with code `internal`, and none waits for ever. Tested in task 2.4, page `crash`.
- [ ] **Check:** `just web` twice in a row gives the same `bluepods.wasm`, compared by hash.
- [ ] **Check:** the size of the file compressed with Brotli at level 11 is written in the report. It was 1.1 MB in the trial.
- [ ] Commit: `A module, a worker and the client inside it`

### Task 2.3: the key

**Files:**
- Create: `web/keys.js`. Modify: `web/bluepods.js`, `web/bluepods.d.ts`

**Interfaces, produced:**

```ts
export interface Key {
  readonly name: string;
  readonly publicKey: string;                                        // 64 hexadecimal characters
  sign(tx: Uint8Array, message: Uint8Array): Promise<Uint8Array>;    // 64 bytes
}
export const keys: {
  open(name: string): Promise<Key | null>;
  create(name: string): Promise<{ key: Key; secret: string }>;       // the secret is given once
  import(name: string, secret: string): Promise<Key>;
  list(): Promise<string[]>;
};
```

- The secret is the 32-byte Ed25519 seed, in hexadecimal.
- `create` draws the seed, derives the public key through a temporary extractable import, imports the seed again as **not extractable**, stores `{name, publicKey, key}` in IndexedDB (database `bluepods`, store `keys`), **reads it back and signs with it**, and only then returns the secret. If a step fails, nothing is stored and no secret is given.
- `create` on a name already taken fails with code `exists`. So does `import`, unless it brings the same key.
- `create` and `import` ask for `navigator.storage.persist()` and **do not wait for it**: Firefox shows the user a question, and the promise stays open until they answer. A refusal is not an error.
- There is no function that erases a key.

- [ ] **Tests**, in browsers, page `keys` of task 2.4:
  - `exportKey` on the stored key is refused, in the three formats.
  - After a reload, `open` gives the same public key, and a signature that Go's `ed25519.Verify` accepts.
  - `import` of the secret under another name gives the same signature on the same message, equal to Go's `ed25519.Sign`, byte for byte.
  - A secret with a character changed to a non-hexadecimal one, one character short, or empty: code `bad_secret`, nothing stored.
  - With an `indexedDB.open` that fails: `create` rejects with code `storage`, and its error does not contain the secret.
- [ ] Commit: `A key the page cannot read back`

### Task 2.4: tests in real browsers (integration)

**Files:**
- Create: `test/browser/browser.go`, `test/browser/library_test.go`, `test/browser/pages/keys.html`, `sample.html`, `crash.html`
- Modify: `.github/workflows/browsers.yml`, `test/TESTING.md`

**Interfaces, produced:**

```go
package browser

// Names returns the browsers to test, from the BROWSERS variable, Chrome and Firefox by default.
func Names() []string

// Open shows url in a browser without a window, with a profile of its own, and closes it when the test ends.
func Open(t *testing.T, name, url string)

// Serve serves the tagged build and the pages, and returns the address and what the pages report.
// It also answers the pages that ask what Go makes of a signature (see below).
func Serve(t *testing.T) (base string, reports <-chan Report)

// Report is one line a page sends back.
type Report struct {
	Browser string // Browser is the name the test gave in the address
	Check   string // Check names what was checked, "done" for the last one
	Error   string // Error is empty when the check passed
}
```

- `Open` starts the installed Chrome with `--headless=new`, Firefox with `--headless --no-remote`, each with a new profile in `t.TempDir()`, and stops it by its own process, with SIGTERM: Firefox ignores an interrupt. A browser that is not installed fails the test. It never skips.
- **A page can ask Go:** `POST /signature` with a public key, a message, a signature, and a secret when the page has one. The answer says whether `ed25519.Verify` accepts it and, with the secret, whether `ed25519.Sign` gives the same 64 bytes.
- Each page reports each check, then `done`. A test fails on a reported error, on a missing check, and after 60 seconds.
- **The job:** Chrome and Firefox only, one after the other, `timeout-minutes: 10`, on the paths of task 1.4. It prints both versions first. The browsers are those of the runner image, not downloaded.

- [ ] **Test** `TestLibrary_Sample`: the aggregate of 67 signers verified over and over for at least one second, the one with a signer replaced refused, while a timer of the page keeps firing at least every 100 ms. The report gives the longest gap. Run on the page's own thread, the same test must fail: do it once and quote it.
- [ ] **Test** `TestLibrary_Keys`: every check of task 2.3.
- [ ] **Test** `TestLibrary_Crash`: the check of task 2.2.
- [ ] **Check:** break one assertion on purpose, see the test fail in both browsers, restore it. Quote the failure.
- [ ] Commit: `The library is tested in Chrome and Firefox`

**As built, batch 2:**

- `just browsers-build` builds what the browser tests load, and `browsers` depends on it. The recipes share a private one, which looks for the version of the toolchain inside the program built.
- The program does not hold the client yet: no method calls it, so the linker leaves it out. Its weight means something from batch 6 on. Linked for a trial, it was 876 KB compressed.
- `Report` has a `Note`, which carries what a check measured. The server and the script the pages share have files of their own, `server.go` and `pages/report.js`.
- An error of the worker reaches a site through its calls and never as an uncaught error of the page. `TestLibrary_Crash` checks it.
- A failure of WebCrypto itself, such as a browser without Ed25519, still reaches the caller as the browser's own error. Task 6.2 gives it a code, `unsupported`, with the other codes of the library.
- Checking the aggregate of 67 signers takes about 40 ms in Chrome. The time to unpack 67 keys is in it, each time. Batch 8 measures it, and nothing is optimised before that.

---

## Batch 3 `review`: the entry in the node

### Task 3.1: the client allowance serves two doors (complex)

**Files:** Modify `internal/network/clientconn.go` and its test. Create `internal/network/door.go` (`!js`) and its test. Modify `internal/network/messages.go` (`Refusal`).

**Interfaces, produced:**

```go
// ClientStream is one request of a client and its answer.
type ClientStream interface {
	io.ReadWriter
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

// Charge counts n more requests against the client. It may put it in debt: the request being
// served goes on, and the next ones are refused until the allowance is positive again.
type Charge func(n int)

// AdmitClient counts one more connection from addr. The caller calls release when it ends.
func (n *Node) AdmitClient(addr net.Addr) (release func(), err error)

// ServeClient reads one request within the allowance of addr, has handle answer it, and sends
// the answer, whose bytes count until they are sent.
func (n *Node) ServeClient(addr net.Addr, stream ClientStream, handle func(request []byte, charge Charge) ([]byte, error)) error
```

`Refusal{Code uint8, Text string}` can answer any request on the entry. Codes: `other_network`, `other_version`, `not_allowed`, `busy`, `too_large`, `failed`.

**Why a debt and not a failure.** An object kept by 100 validators needs 67 of them, and the burst is 64: failing at the end of the burst would make such an object impossible to attest through the entry.

The client port and the entry both go through `ServeClient`. On the client port, answers stay uncounted: that is a finding reported to the work on limits, not a change of this one.

- [ ] **Test** `TestDoors_ShareOneAllowance`: as many connections as the node's setting allows, split between the two doors, and one more refused on either. Same for streams, tokens and bytes. The numbers come from the gate, not from the test.
- [ ] **Test** `TestDoors_AnswerCountsUntilSent`: a reader that does not read. Its answers fill its bytes, the next request is refused, and everything is given back when the deadline closes the stream.
- [ ] **Test** `TestDoors_AnswerAboveTheAllowanceIsRefused`: `ResourceLimitError`, and the client gets a reason, not a silence.
- [ ] **Test** `TestDoors_ChargeIsADebt`: a handler that charges 100 finishes and its answer is sent. The next request of that address is refused with `busy`, until the time the rate takes to repay. Another address notices nothing.
- [ ] **Test** `TestDoors_TrickledRequestEnds`: one byte per second. The stream ends at its deadline, and other clients are served meanwhile.
- [ ] Commit: `One allowance per address, whatever the door`

### Task 3.2: the entry (complex)

**Files:** Create `internal/web/entry.go`, `internal/web/hello.go`, `internal/web/allowed.go`, their tests. Modify `internal/network/messages.go`, `go.mod`.

**Interfaces, produced:**

```go
// Doors is what the entry needs from the network layer.
type Doors interface { AdmitClient(...); ServeClient(...) }   // as in task 3.1

// Config is what an entry needs to open.
type Config struct {
	Key     ed25519.PrivateKey                               // Key is the key of the node
	Address string                                           // Address is where it listens
	Network [32]byte                                         // Network is the identity of the network
	Doors   Doors                                            // Doors counts and serves the clients
	Handle  func([]byte, network.Charge) ([]byte, error)     // Handle answers a request that passed
}

func Open(cfg Config) (*Entry, error)
func (e *Entry) Addr() net.Addr
func (e *Entry) Close() error
```

New messages, on the entry only: `Hello{Version uint16, Network [32]byte}` and `HelloResp{}`. The path is `/bluepods`.

- One session per connection. Explicit `webtransport` and QUIC settings, with the comment section 4 asks for, naming iOS and what happens without them.
- Certificates come from `GetCertificate`, which picks the period of the moment: a node that runs for months never restarts for it.
- The allowed messages are one table in `allowed.go`, that of section 4. A tag missing from the table is refused.
- Any origin may connect.
- A request is no larger than a submission may be on the client port, one constant for both. A longer announced length is refused with `too_large` before anything is read.
- Lists are charged for what they make the node read, in the unit of the provable state design.

- [ ] **Test** `TestEntry_AnnouncesItsLimits`: a client reads, from the other end, the number of streams and the bytes granted, and one session. This is the trap of section 4: the test says that removing the settings breaks iPhones only.
- [ ] **Test** `TestEntry_NothingBeforeHello`: each allowed tag sent first is refused with `not_allowed`.
- [ ] **Test** `TestEntry_HelloRefusals`: another network, another version. The reason arrives as an answer, and the session stays open long enough to read it.
- [ ] **Test** `TestEntry_RequestTooLarge`: one byte above the limit is refused without its body being read. The largest transaction passes.
- [ ] **Test** `TestEntry_ListsAreCharged`: a list of 1,000 children costs its address more than a list of 10.
- [ ] **Test** `TestEntry_ClosedList`: every tag of `messages.go`, found by parsing the file, is either in the table and served, or refused. A tag added later fails this test until someone decides.
- [ ] **Test** `TestEntry_ManyRequestsOnOneSession`: 1,000 requests one after the other on one session, more than it has streams, within the rate of the allowance.
- [ ] **Test** `TestEntry_ChangesCertificateWithoutRestart`: with a clock moved past a period, a new connection gets the next certificate, and an open one goes on.
- [ ] **Test** `TestEntry_SilentSessionCloses`: after the idle time, and not while a stream is being served.
- [ ] Commit: `An entry that browsers can reach`

### Task 3.3: the node opens it (integration)

**Files:** Modify `cmd/node/config.go`, `node.go`, `handlers.go`, `internal/events/catalog.go`, `internal/events/node.go`, `test/harness/node.go`, `test/harness/options.go`. Create `cmd/node/web.go`, its test, `test/scenarios/scenario_web_entry_test.go`.

- `--web <address:port>` and `--web-address <host:port>`. The second without the first is an error. A validator that opens one logs a warning.
- Event `web.opened`, attribute `address`, once the port listens.
- The harness gains an option that opens the entry of one node, and reads its address from the event.

- [ ] **Test** `TestConfig_Web`: each accepted and refused combination.
- [ ] **Test** `TestNode_NoWebNoPort`: without `--web`, no second UDP port and no event.
- [ ] **Scenario** `TestScenarioWebEntry`: a cluster with a listener that opens the entry. A Go WebTransport client pins the fingerprint from `web.NewRecord`, says hello, reads the status, resolves a name, submits a payment, sees it committed. A client with a wrong fingerprint does not connect. Tasks 5.1 and 7.1 extend it.
- [ ] Commit: `A node opens its browser entry when asked`

---

## Batch 4 `review`: a committee believed by its age

### Task 4.1: the index anchor for the caller's committee (complex)

**Files:** Modify `internal/network/messages.go`, `cmd/node/indexhandlers.go`, `internal/consensus` (where the anchor bundle is gathered), their tests.

`GetIndexAnchor` carries a judge, `[]network.JudgeMember{Key [32]byte, Weight uint64}`, at most 1,000, strictly increasing keys, none of zero weight. The provable state work (#58) has the same type for `GetCut`: whichever lands second uses the one it finds. The node returns the highest round of its window where the members present reach two thirds of the weights given. Without a judge, the request is refused as malformed: both clients send one.

- [ ] **Test** `TestIndexAnchor_JudgeDecidesTheRound`: a judge that holds two thirds at the last round; one that only does three rounds earlier gets that one; one that never does gets `Found` false.
- [ ] **Test** `TestIndexAnchor_RefusesABadJudge`: out of order, twice the same key, 1,001 members, a zero weight, trailing bytes.
- [ ] **Test** `TestIndexAnchor_OneGatheringForManyJudges`: a hundred judges, one pass over the headers.
- [ ] Commit: `The index anchor answers the committee that asks`

### Task 4.2: a committee with a date (complex)

**Files:** Create `pkg/client/committee.go`, its test. Modify `pkg/client/verify.go`, `lightclient.go`, `refusal.go`, `wallet.go`, `client.go`. `Checkpoint` goes.

**Interfaces, produced:**

```go
// Origin says where a committee comes from.
type Origin uint8 // OriginFile, OriginFounders, OriginAgreed

// Committee is who a client believes, and since when.
type Committee struct {
	Set    ValidatorSet // Set holds its members and their weights
	Origin Origin       // Origin is what vouches for it
	Since  time.Time    // Since is the date of the origin, not of the last verification
	Round  uint64       // Round is the highest round verified under it
}

func FromFounders(n *genesis.Network) Committee         // dated by the birth of the network
func FromTrustFile(f genesis.TrustFile) Committee       // the type the forgetting history work brings
func (c Committee) Believed(now time.Time) bool          // seven days, whatever the origin, false before Since minus an hour
func Newest(now time.Time, candidates ...Committee) (Committee, bool) // among those believed only
func NewLightClient(src LightClientSource, c Committee) *LightClient
func (lc *LightClient) Committee() Committee              // what a caller saves
```

**Two shapes of a committee.** A trust file and a network file give keys and weights: enough to judge an anchor. Checking an attestation needs more, namely each BLS key, and the members of zero weight, since a jailed validator still holds objects. So after its first verified anchor, the client always loads the full set through `VerifyValidatorSet`, even when the epoch has not changed. Until then, `VerifyAttested` returns an error that says so.

Rules, each with its test:

- [ ] `TestCommittee_SevenDays`: one second under is believed, one over is not, for each origin. A clock two hours before `Since` believes nothing.
- [ ] `TestLightClient_LoadsTheFullSet`: from a trust file of the present epoch, the set holds the BLS keys and a jailed member after one anchor. A node that serves another set for that root is refused.
- [ ] `TestCommittee_JudgeLeavesOutZeroWeights`: a committee with a jailed member asks for an anchor, and the node does not refuse the request as malformed.
- [ ] `TestCommittee_VerifyingDoesNotMakeItYounger`: after a hundred verified epochs, `Since` has not moved.
- [ ] `TestCommittee_NewestOfThoseBelieved`: when the most recent is not believed, for its date is two hours ahead, the next one is used.
- [ ] `TestCommittee_NewestWinsWhole`: a trust file more recent than the kept committee replaces it, its round included, even when that round is lower.
- [ ] `TestLightClient_NeverBackwards`: an anchor under `Round` is refused with `ErrBackwards`. The same round is accepted.
- [ ] `TestLightClient_FollowsTheEpochTheQuorumNames`: the present test on the epoch label passes unchanged, and an old committee judges a round many epochs later as long as it holds two thirds.
- [ ] `TestLightClient_CommitteeThatLostAThird`: refused, and the error says that a more recent trust file is needed.
- [ ] `TestWallet_KeepsItsCommittee`: saved and read back. A wallet file with the old field is refused, with what to do.
- [ ] Commit: `A client believes a committee for seven days`

### Task 4.3: nodes that agree, and the command line (integration)

**Files:** Create `pkg/client/agree.go`, its test. Modify `cmd/cli/main.go`, `cmd/cli/checkpoint.go` (becomes `trust.go`), `test/scenarios/lightclient_helpers_test.go`, `scenario_domains_test.go`, `test/TESTING.md`.

```go
// Named is a node to ask, and what tells it apart from another: the key of its TLS certificate,
// or in a page the fingerprints of its record.
type Named struct { Identity string; Source LightClientSource }

// Agree asks each node for its committee and returns it when at least two answer and all agree.
func Agree(nodes []Named, now time.Time) (Committee, error)
```

`bpctl --trust-file <path>` replaces `--checkpoint`.

- [ ] **Test** `TestAgree`: two that agree; two that agree and one silent; two that agree and one that differs, refused; a single one, refused; the same node under two addresses counts once, by its identity.
- [ ] **Test** `TestAgree_NothingIsSaved`: a wallet refuses to keep a committee whose origin is agreement.
- [ ] **Scenario**, extended: `TestScenarioDomains` resolves a name with a trust file made ten epochs earlier.
- [ ] Commit: `bpctl reads with a trust file`

---

## Batch 5: replicated objects through one node

### Task 5.1: a node gathers attestations for a visitor (complex)

**Files:** Create `cmd/node/attested.go`, its test. Modify `internal/network/messages.go`, `cmd/node/clienthandlers.go`, `internal/web/allowed.go`, `scenario_web_entry_test.go`.

`GetAttested{ObjectID [32]byte}` answers `{Object []byte, Epoch uint64, Bitmap []byte, Signature []byte}`, the last three empty for an object everyone holds, or a `Refusal`.

- One gathering at a time per object. Those who ask meanwhile share its result.
- The result is kept until the object's version or the epoch changes, 1,000 objects at most, the oldest leaving first.
- Each holder asked is charged to the visitor who started the gathering. Those who share it pay one request.
- 128 questions per second for all visitors, by one bucket of the node. Past it, a visitor waits up to two seconds, then gets `busy`.
- An object the node does not have is found with the same charges, on the entry only.
- **Who holds an object** is computed in one place, `attest.ComputeHolders`, for the node, the Go client and the page. A value drawn by the network is about to enter it: the page then receives that value from the node with its proof, and nothing here computes holders in another way.

- [ ] **Test** `TestAttested_OneRoundForManyVisitors`: 50 visitors, one object, each holder asked once.
- [ ] **Test** `TestAttested_ChargesTheHolders`: an object with ten holders costs eleven requests to the first visitor, and one to the second.
- [ ] **Test** `TestAttested_HoldersNeverSeeMore`: 1,000 objects asked at once. No holder sees more than the limit in any second.
- [ ] **Test** `TestAttested_NewVersionNewGathering`, `TestAttested_NewEpochNewGathering`.
- [ ] **Test** `TestAttested_TooFewHolders`: refused with the number that answered and the number needed.
- [ ] **Test** `TestAttested_BadSignatureLeftOut`: one holder that lies. The others make the quorum, and the lie does not spoil the aggregate.
- [ ] **Scenario:** `TestScenarioWebEntry` reads and writes a replicated object, and a validator without an entry has served attestation questions and nothing else.
- [ ] Commit: `A node gathers attestations for its visitors`

### Task 5.2: the client checks them, and writes with them (complex)

**Files:** Create `pkg/client/attested.go` and its test. Modify `pkg/client/direct.go`, `pkg/daemon/submit.go`, `aggregation.go` so that the assembly of the attested transaction serves both.

```go
// Attested is an object and the proof that a quorum of its holders signed it.
type Attested struct { Object []byte; Epoch uint64; Bitmap, Signature []byte }

// VerifyAttested checks a against the committee, with the number of holders the object claims.
// It protects a writer from paying for nothing. It does not prove the content (spec, section 7).
func (c Committee) VerifyAttested(a Attested) error

```

The submitter of `NewClientOver` (task 1.4) gathers with `GetAttested` what it refused until now, and `ErrNeedsAttestations` goes. `daemon.ReplicatedRefs` leaves out an object the node does not find, and the transaction is then sent as it is: here, an object that is not found is an error, given before anything is sent.

Errors: `ErrChanged` when an object no longer has the version the transaction names, `ErrNoQuorum`, `ErrUnknownEpoch` when the committee of that epoch is not verified, after one more question.

- [ ] **Test** `TestVerifyAttested_Refuses`: a changed byte in each field of the object; holders computed from another committee; one signature short; an aggregate from other signers than the bitmap says; a bit past the last holder; another epoch.
- [ ] **Test** `TestVerifyAttested_JailedMemberCounts`: a jailed holder is still one, for a client that started from a trust file.
- [ ] **Test** `TestVerifyAttested_ProvesNoContent`: an object that claims one holder, signed by that one, passes the check, and the function's own comment and task 6.3 make sure it is given as `told`.
- [ ] **Test** `TestSubmit_ExpiredAttestationGathersAgain`: refused at commit for its epoch. New attestations, **the same signed bytes**, and the signer was called once.
- [ ] **Test** `TestSubmit_ChangedObjectAsksTheCaller`: `ErrChanged`, and the signer was called once.
- [ ] Commit: `A client writes replicated objects through one node`

### Task 5.3: the general call (integration)

**Files:** Modify `pkg/client/transactions.go`, `cmd/cli/commands.go`, `main.go`. Test: `pkg/client/operations_test.go`, `scenario_web_entry_test.go`.

```go
// CallSpec is a call to any pod.
type CallSpec struct {
	Pod      [32]byte   // Pod is the pod to run
	Function string     // Function is its function
	Args     []byte     // Args are its encoded arguments
	Objects  [][32]byte // Objects are those it may change
	Reads    [][32]byte // Reads are those it only reads
	Creates  []uint16   // Creates holds the number of holders of each object it may create
	Gas      [32]byte   // Gas is the coin that pays
	MaxGas   uint64     // MaxGas bounds what it may spend, the client's default when zero
}

func (w *Wallet) Call(c *Client, spec CallSpec) ([32]byte, error)
```

Versions come from the node at the time of the call. `bpctl call <pod> <function> <args-hex> …` uses it.

- [ ] **Test** `TestCall_SameBytesAsSetObject`: a `Call` that spells out `set_object` gives the bytes of `SetObject`.
- [ ] **Scenario:** `TestScenarioWebEntry` calls the system pod through `Call` from the entry.
- [ ] Commit: `Any pod can be called from the client`

---

## Batch 6: the library a site uses

### Task 6.1: sessions (complex)

**Files:** Create `web/session.js`. Modify `web/worker.js`, `cmd/web/main.go`. Test pages `session.html`, `lying.html`; `test/browser/entry.go`, a scripted entry for tests.

The worker owns the connections. The Go program asks through a `client.Sender` that calls `send(bytes) → Promise<bytes>`.

- **Order:** the last node that worked, then the others at random, one at a time, five seconds each. The whole list of fingerprints is given to the browser. The library looks at the dates only to say `entry_expired`.
- **Every wait has a deadline of its own**: opening, `Hello`, opening a stream, each read. A session that misses one is dropped.
- **At most 64 requests at once.** The rest wait in a queue, in order. When the node answers `busy`, or closes a stream without an answer, the call asks again within its deadline. The brake is the one of the Go client (`pkg/client/pace.go`, #84), which the page goes through, and there is no second one here: two would multiply their attempts. Two tabs share the allowance of one address, so a refusal stays possible.
- **Moves to another node** when the session closes, when a request finds no answer, and when the round has not advanced for ten seconds.
- **Asks again by itself** for a read, never for a submission whose fate is unknown: it looks the transaction up by its hash first.
- Codes: `unreachable` with one line per node tried, `entry_expired`, `other_network`, `other_version`, `busy`, `too_large`.

- [ ] **Tests**, against the scripted entry: a wrong fingerprint then a right one; every node down, with its reasons; an expired record, without a connection attempt; a server that opens and never answers; one byte at a time; a length never sent; a session closed between two requests; an answer lost after a submission, submitted once; 500 calls at once, all answered, by an entry that applies the real allowance of a node; a warning in the console 90 days before the end and not 91.
- [ ] **Test**, sleep: the worker's clock jumps an hour and the session is dead. The next read succeeds within ten seconds.
- [ ] Commit: `The library finds a node, and another when it fails`

### Task 6.2: `connect` and where trust starts (complex)

**Files:** Create `web/store.js`. Modify `web/bluepods.js`, `bluepods.d.ts`, `cmd/web/main.go`. Test page `start.html`.

```ts
export function connect(options: {
  network: string; nodes: string; trust?: string;   // addresses of files
}): Promise<Chain>;
export interface Chain {
  readonly start: Start;                 // section 11
  readonly entryExpires: Date;           // when the last record runs out
  close(): void;
}
```

- The identity of the network is the BLAKE3 hash of the bytes received, before any parsing.
- Candidates: the kept committee, the trust file, the founders. The newest believed one, else agreement, else none. A committee from agreement is not kept.
- **Kept per network**, under its identity. Before writing, the library reads what is there in the same transaction and keeps the one with the more recent origin, then the higher round: two tabs do not undo each other.
- **On a first visit, with nothing kept,** the round of two nodes is compared when the list has two. The page goes on with the more advanced one, and both must agree with the committee. It is the only thing that tells an old state from a recent one in this delivery.
- Reading the network file checks each founder's proof of possession, about 10 ms each on a computer. Measure it with 100 founders, and report it.
- A refused storage is not an error here: the library starts from the files each time.
- **`unsupported`** is the code for a browser that lacks what the library needs: WebTransport with fingerprints, or Ed25519 in WebCrypto. `connect` and `keys` both give it, in place of the browser's own error, and its detail names what is missing.

- [ ] **Tests:** each `start.kind`, with its date; a trust file of another network, refused; a file that is not there, `not_found` with its address; two tabs that write in both orders; a newer trust file that brings the round down; a network file with one byte changed, `other_network`; a first visit where the first node is a thousand rounds behind the second. With `WebTransport` removed from the page, and with an `importKey` that refuses Ed25519: `unsupported`.
- [ ] Commit: `A page starts from its site, then checks`

### Task 6.3: reads (complex)

**Files:** Modify `web/bluepods.js`, `bluepods.d.ts`, `cmd/web/main.go`. Create `cmd/web/reads.go`. Test page `reads.html`; `test/browser/liar.go`, a proxy that changes the answers of a real node.

`status`, `validators`, `resolve`, `object`, `children`, `parent`, `coins`, with `Answer<T>` and the words of the first delivery's column in section 7.

- The word is set in one Go function that takes how the answer was checked and `start`. No other code writes a word.
- **Proved reads are asked at the round whose signatures were just checked** (#84): `resolve`, `children`, `coins`, `validators`, and `parent`, whose request needs the same field. Asked at the latest round, they never succeed on a network whose index moves at each one.
- `children` and `coins` go by pages, each proved, as #84 brings them.
- `resolve` gives the entry of the registry: the name, the object it points to, its owner, and `endsAt`. It compares the end of the name with the epoch the quorum names: past it, `object` is `null`, since the network no longer follows the name, while the owner alone can still renew it. The value itself is `null` only when the registry holds no such name, which is proved. If the duration of names moves from epochs to time before this batch, it compares with the network time of the round, and that answer is `told` as long as this time is not proven.
- `coins(key)` lists the objects of a key, `proved`, then reads each: the sum is `told`.
- `object(id)` also gives who must hold it, computed from the verified committee, and never says that they do. The dates of an object and the end of a name can be `null`.

- [ ] **Tests with the liar**, one per line of section 15's list that concerns this delivery. Each lie gives an error or `told`, never more. A table in the test holds the lie, the call and the expected result.
- [ ] **Test**, types: a TypeScript file that uses `value` without looking at `trust` compiles, and one that treats an `Answer` as its value does not. Checked with `tsc --noEmit`, run by `npx` at a fixed version, in the browser job only.
- [ ] Commit: `Reads that say what they are worth`

### Task 6.4: writes

**Files:** Create `cmd/web/writes.go`. Modify `web/bluepods.js`, `bluepods.d.ts`, `web/worker.js` (asks the page to sign when the signer lives there). Test page `writes.html`.

`transfer`, `split`, `create`, `write`, `give`, `attach`, `remove`, `call`, each returning `{ hash, final(): Promise<Answer<Outcome>> }`. `proved()` comes with batch 10.

- Any object with `publicKey` and `sign` is a signer. The library checks the signature before sending.
- `final()` asks until an outcome, or until the transaction can no longer be decided. It ends with code `expired` then, and never waits for ever.
- Codes: `changed`, `refused` with the reason of the node, `no_quorum`.

- [ ] **Tests:** each write on a real cluster, read back; a signer that lies, that refuses, that never answers; `changed` when another client wrote first, with one signature asked; amounts above 2^53 exact, as `bigint`; an amount given as a `number`, refused.
- [ ] Commit: `Writes signed by the page`

### Task 6.5: a page against a real cluster (integration)

**Files:** Create `test/browser/cluster_test.go`, page `journey.html`. Modify `.github/workflows/browsers.yml`, `nightly-corpus.yml`, `test/TESTING.md`.

- [ ] **Test** `TestBrowser_Journey`: four validators and two listeners with an entry. The page connects, resolves a name, verifies it, creates a key, gets coins from the faucet, pays, creates and rewrites a replicated object. The test stops the listener the page uses, and the page goes on with the other within ten seconds. Under two minutes for each browser.
- [ ] The job runs the short path only: this test, and those of batch 2. It gains the steps that build the system pod, as the nightly run does, the path `cmd/node/**`, and 20 minutes at most.
- [ ] `nightly-corpus.yml` gains one job, beside the scenarios, that runs every page of tasks 6.1 to 6.4, the lying node included. Today it only runs `./test/scenarios/`.
- [ ] By hand, before the batch is called green: Safari on the machine, and an iPhone simulator. Quote both results.
- [ ] Commit: `A page reads, pays and writes on a real network`

---

## Batch 7: recent life and the live feed

### Task 7.1: the entry carries them

**Files:** Modify `internal/web/allowed.go`, `internal/web/entry.go`, `scenario_web_entry_test.go`.

The requests of the node queries design pass. A feed is a stream that stays open: it does not count among the 64 requests, it counts among the feeds, and the idle rule of the session leaves it alone.

- [ ] **Test** `TestEntry_FeedKeepsTheSession`, `TestEntry_FeedIsNotARequest`, `TestEntry_NinthFeedRefused`.
- [ ] Commit: `The entry carries the live feed`

### Task 7.2: `live()` and the lists (complex, integration)

**Files:** Create `web/live.js`, `cmd/web/live.go`. Modify `web/bluepods.js`, `bluepods.d.ts`, `web/session.js`. Test page `live.html`; `cluster_test.go`.

Names agreed with the explorer, which is built against them:

```ts
rounds(before?: bigint): Promise<Answer<Page<Round>>>;
round(number: bigint): Promise<Answer<Round | null>>;
transactions(of: { round?: bigint; before?: Position }): Promise<Answer<Page<Tx>>>;
transaction(hash: string): Promise<Answer<TxDetail | null>>;
outcomes(hashes: string[]): Promise<Answer<(Outcome | null)[]>>;
identify(id: string): Promise<Answer<Kinds>>;
live(): AsyncIterable<News>;

interface Page<T> { items: T[]; next: Position | bigint | null }
type News =
  | { kind: "snapshot"; round: bigint; status: Status; validators: Validator[]; rounds: Round[]; transactions: Tx[] }
  | { kind: "update"; round: bigint; vertices: Vertex[]; rounds: Round[]; transactions: Tx[]; omitted: number;
      outcomes: TxOutcome[]; validators: Validator[] };
```

- **The records are those of the explorer's plan** (`2026-12-26-explorer.md`, task 1.2, #82). `transaction(hash)` gives `null` for one never seen, else `pending`, `forgotten` or `decided`. The versions reached and the objects created are computed here. **Versions:** each object it modifies moves one past the version it declares, whether the program succeeded or stopped (`internal/consensus/tracker.go`, `advanceVersions`), and none moves when the transaction is refused. A program that stopped left the contents as they were, but whoever writes next must name the new version. **Objects created:** the first `n` of `types.CreatedObjectID(hash, rank)`, where `n` is the node's word. Both lists are empty while the outcome is not known. A call says whether it is one to the system pod, and which pod only in `transaction(hash)`.
- A snapshot can come at any time, and replaces everything.
- The library acknowledges an announcement when the caller asks for the next one, never on a timer.
- After a cut, it resumes from the last number handled, on the same node or another. Leaving the loop closes the stream.
- Everything here is `told`.

- [ ] **Tests:** no gap and nothing twice, against the events of the node, through a cut; a caller that stops asking for a minute, then gets a snapshot; a change of node gives a snapshot; leaving the loop frees the feed on the node; `omitted` counts under load.
- [ ] Commit: `A page follows the network as it moves`

---

## Batch 8: the first delivery is done

### Task 8.1: documents and an example

**Files:** Modify `docs/WHITEPAPER.md` (sections 5, 11, 12), `docs/ROADMAP.md`, `README.md`, `test/TESTING.md`. Create `web/example/index.html`.

The table of section 17 lists the passages. The example is the ten lines of section 11 on a page.

- [ ] **Test** `TestBrowser_Example`: the example runs as it is written against the cluster of task 6.5.

- [ ] Commit: `The documents describe the browser entry`

### Task 8.2: a real phone (integration)

- [ ] Weight of the library, time to the first answer, time to verify with 5 and with 100 validators: measured in the four browsers, written in the pull request.
- [ ] The three steps of section 15, done with the supervisor. The page runs `journey.html` by itself and ends with "done" or with the step that failed.
- [ ] Until both are done, the pull request says that the first delivery is not.

---

## Batch 9: proofs of the state, in the node

### Task 9.1: the path of a key in a cut (complex)

**Files:** Create `internal/index/stored_proof.go`, its test.

```go
// Prove returns the path of key in the tree, or the path that shows it is absent.
func (t StoredTree) Prove(src LeafSource, key [32]byte) (Proof, error)

// VerifyAt checks a path for a leaf that stands at position itself.
func VerifyAt(root, position [32]byte, leaf []byte, p Proof) bool
```

`Proof` is that of `internal/index`. Its `Verify` cannot check these: it hashes the key to find the position, while this tree uses the key itself. Both share one walk up the path. Reviewed by the author of the tree.

- [ ] **Test** `TestStoredProve`: every key of trees of 0, 1, 2, 1,000 and 100,000 leaves, and as many absent ones, against `VerifyAt` and the root. Absent keys that share 255 bits with a present one.
- [ ] **Test** `TestStoredProve_Refuses`: a changed leaf, a path of another key, an absence for a present key, a truncated path, one hash too many.
- [ ] **Test** `TestStoredProve_ReadsLittle`: the leaves read for one key do not grow with the tree beyond one group.
- [ ] Commit: `A key of the state can be proved`

### Task 9.2: `GetProofs` and the short `GetCut` (complex)

**Files:** Modify `internal/network` messages, `internal/sync` where `GetCut` is served, `internal/web/allowed.go`.

- `GetCut` gains `Short bool`: headers up to two thirds of the judge, the four section roots, the record entries of the signed round, its network time. The lists of the cut are left out.
- `GetProofs{Cut uint64, Keys []ProofKey}`, 64 keys at most, a key being an object, or a transaction with an optional epoch. Each answer is a leaf or nothing, with its path. A transaction without an epoch is looked for in each epoch remembered, one read charged for each, and the list of epochs is joined.
- A cut no longer kept, or none yet: `Found` false with the oldest and the newest available.

- [ ] **Test** for each refusal and each limit above, and `TestGetProofs_CostIsCounted`: 64 absent transactions spend the allowance of one address and no more.
- [ ] Commit: `A node proves an object and the fate of a transaction`

### Task 9.3: on a cluster (integration)

- [ ] **Scenario:** `TestScenarioWebEntry` proves a balance, a replicated object, a successful payment, a refused one, an entrusted one that becomes successful, and a hash that never existed.
- [ ] Commit: `Proofs hold on a real network`

---

## Batch 10: proofs in the library

### Task 10.1: the proven state in the client (complex)

**Files:** Create `pkg/client/state.go`, its test.

```go
// ProvenState is a cut whose root a committee signed.
type ProvenState struct { Round uint64; Time time.Time; /* roots */ }

func (c Committee) VerifyCut(resp *network.GetCutResponse) (ProvenState, error)
func (s ProvenState) Object(p network.ProofAnswer, id [32]byte) (index.ObjectLeaf, bool, error)
func (s ProvenState) Transaction(p network.ProofAnswer, hash [32]byte, epoch uint64) (Status, bool, error)
```

- The root of the cut is computed from its sections, and found in the record entries the signed headers cover.
- With a proven time, a kept committee takes it as its date.

- [ ] **Tests:** the false proofs of section 15, one by one; `TestVerifyCut_TimeMakesACommitteeYounger`, and only when it is proven; a cut signed under the last round seen is refused.
- [ ] Commit: `A client proves what a node says of the state`

### Task 10.2: the words change (complex)

**Files:** Modify `cmd/web/reads.go`, `writes.go`, `web/bluepods.d.ts`. Test pages `reads.html`, `writes.html`.

The second column of section 7: `proved`, `signed`, and `proved` beside a live value. `proved()` on a write. `no_trace` with its epoch. `entrusted` asked again at each cut.

- [ ] **Tests:** each line of the table, before and after a cut; an object that claims one holder and has ten, never `signed`; an object created since the cut, `told`; an older genuine version, `signed` at most; an outcome that goes from `entrusted` to `succeeded`; a node that has just restarted, "not yet" then `proved`.
- [ ] Commit: `Balances, objects and outcomes are proved`

### Task 10.3: documents, and the whole path again (integration)

- [ ] `TestBrowser_Journey` waits for the proof of its payment and of its balance.
- [ ] Whitepaper: what a page proves. Roadmap: what leaves it.
- [ ] The scripted liar of task 6.3 runs again with every lie of section 15.
- [ ] Commit: `The second delivery, in the documents`

---

## Deployment notes

- New options `--web`, `--web-address`. One UDP port to open for whoever wants visitors.
- Breaking for clients: the index anchor request, and the wallet file, which keeps a committee in place of a checkpoint. `bpctl --checkpoint` becomes `--trust-file`.
- `go.mod`: two direct dependencies, and newer `x/crypto` and `x/sys`.

## Coordination

| With | What |
|---|---|
| #33, signatures that cover the network | Task 1.3 leaves one place where the client signs, registration apart. Its task 3.2 adds the identity there |
| Staked entry and clean exit | A validator gets an owner key and a node key. Registration comes from the owner's wallet, without a BLS secret, so a page can send it through `call` |
| #55, limits | Task 3.1 puts a second door on its gate. The number of connections is its setting |
| #35, attestations | Tasks 1.2 and 5.2 touch `pkg/daemon` |
| #84, the page of a key | Reads at a signed round, lists by pages, `ErrBackwards`, and the brake of the client. Whichever lands second uses the names it finds |
| #95, content hashes | Would replace batch 5, see "Order" |
| The signature algorithms | ML-DSA keys are held by Chrome 159, and by neither Firefox 162 nor Safari 27.0. The promise of section 10, a key the page cannot read, holds with Ed25519 only in these two |
| #58, provable state | Tasks 9.1 and 9.2 are reviewed by its author |
| The explorer | Built on the names of task 7.2, in a folder of its own |
