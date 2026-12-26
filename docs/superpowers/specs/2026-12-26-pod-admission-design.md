# What a pod may contain

**Goal:** Every node that runs a pod gets the same result for the same gas, whatever its processor, and no pod makes a node work without paying for it. A pod is checked once, when it enters. A developer gets the same answer on their own machine, before paying anything.

**Why now:** The node compiles any module it is given. Only the system pod runs today, so nothing is exposed, but no pod from a third party can enter before these checks. The network file also seals the fingerprint of the system pod, and this design changes what that fingerprint covers: it has to land before a network that lasts is launched.

## 1. In short, for a developer

- Write ordinary Rust, compile it, send the file as it comes out of the compiler. There is no tool to run on it.
- Common libraries work: text, JSON, dates, decimals, big numbers, hashes, signatures. Decimal numbers of the processor (`f64`) are allowed and give the same result everywhere.
- Not allowed: vector instructions, threads, code that runs when the module loads, and any function of the outside world other than reading the input and writing the output. Rust uses none of them unless asked to.
- A pod can weigh up to 1 MiB. The system pod weighs 70 KB, and the largest ordinary contracts found on other networks 420 to 810 KB.
- A function can call itself hundreds to thousands of times. Past the limit the call fails, at the same place on every node.
- The memory a pod starts with is paid at each call. The SDK asks for little by default.
- `bluepods pod check my_pod.wasm` says yes, or names the function and the reason. It is the code the nodes run.
- A change in the price of gas never asks anyone to compile a pod again.
- A pod answers one hour after its deployment when the network rests, nine minutes when it is busy. On a network at home, two seconds.

## 2. Scope

**In:** what a module may contain, how its gas and its stack are counted, what the node keeps, the limits, and the check a developer runs.

**Out:** the transaction that deploys a pod, the price and the storage of its code, and how it is replaced. Section 9 lists what this design asks of them.

## 3. What was proven

The system pod, sixteen pods written for the purpose around common libraries, four contracts published on other networks, and about sixty hostile modules were compiled on a Mac, a Linux ARM machine and a Linux Intel machine, with the engine of the node (wazero 1.11). The first seventeen were also run.

| Today | Seen |
|---|---|
| The bits of an invalid floating point result differ | `...f87f` on ARM, `...f8ff` on Intel |
| A recursion stops at a depth that depends on the machine | 3,367 calls on ARM, 3,369 on Intel, 2,000 on a machine without the compiler of the engine |
| The gas counter is added by whoever builds the pod | A module without it never stops |
| A few bytes make a node work | 42 bytes reserve 4.6 GB. 9 KB take 1.6 s to compile, 17 KB take 7.8 s |
| Calling the node at each block of code costs more than the code | 43 ns per paid instruction in a short loop, against 0.3 for ordinary code |

## 4. Approaches

**Who adds the counter**

| Approach | Why not |
|---|---|
| The developer, and the node checks it | Checking takes as much code as adding. Above all, the identity of the pod would cover the prices: changing one would ask every developer to compile and deploy again |
| **The node, on the module as compiled** (chosen) | One more pass at load, 14 ms for 1.25 MB |

NEAR, CosmWasm, Stylus and the Internet Computer all add it in the node.

**Floating point**

| Approach | Developer | Node |
|---|---|---|
| Refuse it | `serde_json` is refused, even for data without a decimal number: 3 of the 16 ordinary pods, and 2 of the 4 published contracts | Nothing to do |
| **Accept it, and replace every invalid result by one value** (chosen) | Nothing to know | Seven instructions after each operation that can give one: 9% on Intel and 77% on ARM for a program that does nothing else |

Every floating point instruction was run on five million rounds of values, limits and invalid ones included. Without the replacement, ARM, Intel and the interpreter of the engine give three different results. With it, all give the same one. The standard fixes everything else exactly, and the engine uses no fused operation. CosmWasm and the Internet Computer made the same choice.

A refusal could be lifted later and an acceptance cannot be withdrawn, so this rests on those tests. They stay in CI, on both architectures (section 10).

## 5. What a module may contain

The node reads the module once, and refuses it at the first thing that is not in this list.

| Part | Allowed |
|---|---|
| Instructions | WebAssembly 1.0, plus sign extension, saturating conversions, several results, `memory.copy` and `memory.fill`. No vectors, threads, tail calls, exceptions, or other operations on tables |
| Imports | `env.input_len`, `env.read_input`, `env.write_output`, with their exact types |
| Exports | `execute`, which returns a number, and `memory`. Others are ignored. A name starting with `b:` is refused |
| Memory | Exactly one, 16 MB at most |
| Tables | One at most |
| Start function | None |
| Initial data | Entirely inside the initial memory and table, at constant places |
| References | Every function, variable, global, type and label exists in the module as it was sent |

**The last line protects the counter.** The node adds its own globals and functions after those of the pod. A pod that wrote to a global it does not have would otherwise reach the counter.

After the pass, the engine validates the result as it does for any module. What it refuses is refused.

**The limits:**

| Limit | Value | System pod | Largest found | Why |
|---|---|---|---|---|
| Size | 1 MiB | 70 KB | 1.25 MB, an Ethereum engine in one contract; 805 KB otherwise | Every validator keeps it. Compiling takes 0.3 to 0.45 ms per KB |
| Functions | 5,000 | 91 | 2,205 | |
| Variables of a function, parameters included | 500 | 34 | 96 | 42 bytes can declare millions |
| Nested blocks | 500 | 24 | 132 | |
| Table entries | 4,096 | 5 | 413 | Built at each call |
| Globals | 128 | 3 | 3 | Built at each call |
| Results of a function | 16 | 1 | 1 | |
| Compile estimate of a function | 1,000 | 36 | 528 | Below |
| Compile estimate of the module | 3,000 | 103 | 2,875, the Ethereum engine; 1,297 otherwise | Below |

**The compile estimate.** The time the engine takes grows with the square of the number of jumps to one place, times the number of variables: 4,000 jumps in 17 KB take 7.8 s. No limit on size prevents that. The node computes an estimate from what it counts while reading: size, blocks, jumps, jumps to each label, variables, nested loops, values. One unit is about one millisecond on the slowest machine measured. It overestimates every real module, by 2 to 8 times, and underestimates the worst hostile one by 1.6 times. A pod at the limit takes about 5 s at most, once, away from the rounds (section 8).

## 6. What the node adds

**Gas.** A global holds the gas that remains. Each stretch of code that runs without a possible detour takes its cost from it at its start. The value is checked at the entry of each function and at each turn of a loop: between two checks, a pod can only run to the end of a function. If it is below zero at the end of the call, the call has failed too. This replaces the `gas` function of the node, which disappears from the interface.

What changes for a pod: it pays for the branch it takes. Today every branch of a `match` is paid.

**Stack.** A second global holds the stack that remains, out of 32 MiB. Each function takes its size at its start and gives it back at its end. The size of a function is an upper bound computed from its code: its variables, the values it produces, and one more for each variable written inside a block where several paths meet. It was above the real size for all 11,600 functions measured, hostile ones included, by a factor of at least 1.6 on Intel and 1.8 on ARM. The engine always gives at least 50 MB, so its own limit, which depends on the processor, is never reached.

| | Bound | Nested calls |
|---|---|---|
| A small function | about 1 KB | 32,000 |
| The largest of the system pod | 31 KB | 1,080 |
| The largest found, of the Ethereum engine | 129 KB | 260 |

A function that calls nothing and stays under 64 KiB is not counted.

**Floating point.** Section 4.

Everything is added at the end of each list of the module, so nothing is renumbered. Measured on the 21 real modules: the code grows by 34% at most. The seventeen that can run here give the same results as before, and the same gas with the compiler and the interpreter of the engine. Twelve of them, timed, take 1% longer on average on ARM and 30% on Intel, with a wide spread from one pod to the next.

**The function of the outside world that receives a pointer outside the memory stops the pod.** Today it does nothing, without a word.

## 7. Prices

**The rule: no paid instruction takes more than 8 ns on the slowest machine measured.** Each instruction costs one, as today, and only what breaks the rule has its own price. With it, 2,500 gas, the most a transaction can declare in the transaction line design, take at most 20 ms. Ordinary code takes less than 0.25 ns per instruction, so 0.6 ms.

| What | Measured, slowest machine | Price in instructions |
|---|---|---|
| Any instruction | 7.4 ns at worst, reading at random in 16 MB | 1 |
| Copying or filling 32 bytes, input and output included | 1.8 ns | 1 more, as today |
| Starting with one page of 64 KB of memory | 6 µs | 2,048. Free today |
| Growing the memory by one page | 46 µs, because the engine copies what was there | 8,192, against 2,048 today |
| Going 64 KiB deeper in the stack than ever in this call | 7.5 µs | 2,048. Free today |

A call to an empty pod takes about 12 µs once the node builds the functions it offers to pods only once, instead of 40 to 80 µs today. That is well below the smallest gas a transaction can declare, so it has no price of its own.

**A Rust pod starts with 17 pages, because the compiler reserves 1 MB of stack for itself.** That is 35 gas per call, and 60 to 110 µs of work. The SDK sets this stack to 64 KB, which leaves 2 or 3 pages and 6 gas.

These prices belong to the code of the pass. `instructions_per_gas` stays in the network file.

## 8. Identity, versions, and when to compile

**The identity of a pod is the hash of the module as it was sent.** The metered module is derived: a node keeps it beside, with the compiled code, and anyone can compute it again. Both are local, and never sent.

**The pass is part of the rules of the protocol.** A new price, limit or instruction is a new version of the rules (rule changes design), and every node applies it from the same epoch. **A pod that was accepted stays accepted**: a new version may allow more, or refuse new pods. If it has to stop an existing one, it says so by name.

**A node never compiles during a round.** A pod can be called a fixed number of rounds after its deployment, set by the network file: **7,200** on a network that lasts, one hour at rest and nine minutes under load. Every node compiles it in the background meanwhile.

It is counted in rounds rather than in epochs for the developer who tries a pod at home. An epoch cannot be shorter than 50 rounds, which is 25 seconds at rest. A test network sets this delay to 4 rounds instead, so a pod answers in two seconds, whatever its epoch.

A new version of the rules still starts with an epoch: a node prepares every pod for it from the moment it is decided. A node that is not ready waits, and falls behind like a slow one. It never skips a pod. On restart, it takes the compiled code from its disk.

**Changing the version of the engine** is not a change of rules, since both follow the same standard. The tests of section 10 have to pass with the old and the new one before it is released.

## 9. What this asks of the deployment design

- The check of section 5 runs before the pod is stored, on every node, and its result is that of the transaction.
- Its price covers reading the module and its compile estimate, on every validator.
- **A pod can take several transactions to arrive.** In the transaction line design, a transaction of 2,500 gas carries 400 KB at most, at 160 bytes per gas. The system pod fits in one, a pod of 1 MiB takes three. The deployment design says how the pieces are paid, joined and dropped when some never come. The check runs once, on the whole module.
- The delay of section 8 starts when the pod is whole and accepted.
- The compiled code of a pod takes several times its size in the memory of each node. How many a node keeps ready, and what an old pod costs to wake up, is to be measured there.

## 10. The check a developer runs, and the tests

`bluepods pod check file.wasm` is a command of the node. It prints the size, the gas a call starts with, and each limit with the share used, or the reason of the refusal:

```
refused: vector instruction i8x16.add
  in image::blur::row, at byte 16161
  build without -C target-feature=+simd128
```

The name comes from the symbols of the file, when they are there. The SDK runs the same check when it builds a pod. `wasm-gas` disappears.

**Tests:**

- **The same result everywhere.** CI runs on Intel and ARM, compiler and interpreter, and compares one hash: every floating point instruction, the real pods, and random modules generated from a fixed seed. The gas is compared too.
- **The counter is exact.** An independent counter, one instruction at a time in the interpreter, gives the same gas for each real pod.
- **The counter cannot be reached.** For each kind of index, a module that points just after its own is refused.
- **The stack.** For each hostile shape, the limit of the protocol is reached before that of the engine, at the same depth on both architectures.
- **The compile estimate.** Each hostile module at the limit compiles in less than 10 s on the CI machine.
- **The reader never crashes.** It is fuzzed, on random bytes and on real modules with changed bytes.
- **A scenario** with a pod that recurses without end, one that loops, and one that computes with invalid numbers: every node gives the same status, and they stay together.

The scenario needs a way to load a second pod on every node of a test network. A list of files given at start, refused outside a test network, is enough.

## 11. What changes

- **Breaking, pods:** `env.gas` is gone, and a pod already metered is refused.
- **Breaking, network file:** `system_pod` is the hash of the module before metering. The delay before a pod can be called is a new value.
- **Gas used:** lower for most calls, higher for the memory at the start. No fee changes, since a transaction pays what it declares. The system pod stays under the smallest gas a transaction can declare: about 45 for a call that fails at once, to be measured for each function.
- **Removed:** `wasm-gas/`, its CI step, and its place in the build of the system pod.
- **Whitepaper:** the interface has three functions. "Gas metering" is written again, and the sentence that says the counter cannot be bypassed becomes true. The limits and the check enter "WASM runtime".
- **`test/TESTING.md`:** the way to load a second pod.

## 12. Risks

- **A bug in the pass splits nothing, since every node runs the same code, but it can give free work or a wrong result.** It is about 600 lines in a prototype that already runs every module of section 3. It gets the independent counter, the fuzzing, and a review of its own.
- **Worse shapes to compile may exist.** Compiling away from the rounds turns a surprise into seconds of work on one core, once per deployment paid.
- **A bug of the engine on one architecture** would give two results with none of this at fault. The random modules of section 10 are there to look for one.
- **16 MB of memory is what makes the worst instruction slow**: 7.4 ns at random in 16 MB, against 0.7 in 1 MB. If rounds need more room, lowering this limit is the first thing to look at.
