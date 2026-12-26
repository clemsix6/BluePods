//! Instruments a WASM module with gas metering.
//!
//! A `gas(n)` call is injected at the start of every instruction sequence: the
//! function body and every nested block, loop, and if/else arm, where `n` is the
//! number of instructions directly in that sequence. Because a loop's body
//! sequence is re-entered at the top on each iteration, this charges gas per
//! iteration, so loops and branches are metered, not only the function entry.
//! Each instruction costs 1 gas.
//!
//! An instruction that moves, fills or allocates memory does as much work as its
//! operand asks for, so it also pays for its size, right before it runs. The price is
//! one gas per 32 bytes, below what an ordinary instruction costs in time.

use anyhow::Result;
use walrus::ir::{
    BinaryOp, Binop, Call, Const, Instr, InstrLocId, InstrSeqId, LocalGet, LocalSet, Value,
};
use walrus::{FunctionId, FunctionKind, ImportKind, LocalFunction, LocalId, Module, ValType};

/// instrument injects gas-metering calls into every local function of the module.
pub fn instrument(module: &mut Module) -> Result<()> {
    let meter = Meter {
        gas_fn: add_gas_import(module),
        size: module.locals.add(ValType::I32),
    };

    let func_ids: Vec<FunctionId> = module
        .funcs
        .iter()
        .filter_map(|f| match f.kind {
            FunctionKind::Local(_) => Some(f.id()),
            _ => None,
        })
        .collect();

    for func_id in func_ids {
        instrument_function(module, func_id, &meter);
    }

    Ok(())
}

/// Meter holds what an injected charge refers to.
struct Meter {
    /// gas_fn is the host function a charge calls.
    gas_fn: FunctionId,
    /// size is the local that keeps an instruction's size operand while it is charged.
    size: LocalId,
}

/// add_gas_import returns the existing or newly added `env.gas(i32)` import.
fn add_gas_import(module: &mut Module) -> FunctionId {
    for import in module.imports.iter() {
        if import.module == "env" && import.name == "gas" {
            if let ImportKind::Function(fid) = import.kind {
                return fid;
            }
        }
    }

    let ty = module.types.add(&[ValType::I32], &[]);
    let (func_id, _) = module.add_import_func("env", "gas", ty);

    func_id
}

/// instrument_function charges for every instruction sequence in the function. It
/// collects sequence ids and their original instruction counts first (injection
/// changes counts but never sequence ids), then injects into each.
fn instrument_function(module: &mut Module, func_id: FunctionId, meter: &Meter) {
    let local_func = match &mut module.funcs.get_mut(func_id).kind {
        FunctionKind::Local(l) => l,
        _ => return,
    };

    let mut seqs = Vec::new();
    collect_seqs(local_func, local_func.entry_block(), &mut seqs);

    for (seq_id, count) in seqs {
        if count == 0 {
            continue;
        }
        charge_sequence(local_func, seq_id, count, meter);
    }
}

/// collect_seqs records a sequence id with its instruction count, then recurses
/// into every nested block, loop, and if/else arm.
fn collect_seqs(func: &LocalFunction, seq_id: InstrSeqId, out: &mut Vec<(InstrSeqId, u32)>) {
    let seq = func.block(seq_id);
    out.push((seq_id, seq.instrs.len() as u32));

    for (instr, _) in seq.instrs.iter() {
        match instr {
            Instr::Block(b) => collect_seqs(func, b.seq, out),
            Instr::Loop(l) => collect_seqs(func, l.seq, out),
            Instr::IfElse(ie) => {
                collect_seqs(func, ie.consequent, out);
                collect_seqs(func, ie.alternative, out);
            }
            _ => {}
        }
    }
}

/// charge_sequence inserts `i32.const count; call gas` at the start of a sequence, and
/// a charge for the size of each instruction in it that has one.
fn charge_sequence(func: &mut LocalFunction, seq_id: InstrSeqId, count: u32, meter: &Meter) {
    let block = func.block_mut(seq_id);
    let original = std::mem::take(&mut block.instrs);

    block.instrs.push(injected(i32_const(count as i32)));
    block.instrs.push(injected(Call { func: meter.gas_fn }));

    for (instr, location) in original {
        if let Some((op, bits)) = size_price(&instr) {
            block.instrs.extend(size_charge(op, bits, meter));
        }
        block.instrs.push((instr, location));
    }
}

/// size_price returns the shift that turns the size operand of an instruction into its
/// price, or None for an instruction that always does the same work. Bytes come 32 to
/// the gas, table entries 4, at 8 bytes each in the node's engine, and a page of 64 KB
/// costs 2048. A page count large enough to overflow is one no memory can grow by.
fn size_price(instr: &Instr) -> Option<(BinaryOp, i32)> {
    match instr {
        Instr::MemoryFill(_) | Instr::MemoryCopy(_) | Instr::MemoryInit(_) => {
            Some((BinaryOp::I32ShrU, 5))
        }
        Instr::TableFill(_) | Instr::TableCopy(_) | Instr::TableInit(_) | Instr::TableGrow(_) => {
            Some((BinaryOp::I32ShrU, 2))
        }
        Instr::MemoryGrow(_) => Some((BinaryOp::I32Shl, 11)),
        _ => None,
    }
}

/// size_charge charges for the size operand on top of the stack and leaves it there.
/// Every instruction size_price names takes its size last.
fn size_charge(op: BinaryOp, bits: i32, meter: &Meter) -> [(Instr, InstrLocId); 6] {
    [
        injected(LocalSet { local: meter.size }),
        injected(LocalGet { local: meter.size }),
        injected(i32_const(bits)),
        injected(Binop { op }),
        injected(Call { func: meter.gas_fn }),
        injected(LocalGet { local: meter.size }),
    ]
}

/// i32_const builds the instruction that pushes a constant.
fn i32_const(value: i32) -> Const {
    Const {
        value: Value::I32(value),
    }
}

/// injected wraps an instruction that has no place in the pod's source.
fn injected(instr: impl Into<Instr>) -> (Instr, InstrLocId) {
    (instr.into(), InstrLocId::default())
}

#[cfg(test)]
mod tests {
    use super::*;

    // A function whose work is entirely inside a loop body. The old entry-only
    // instrumentation left this loop body unmetered.
    const LOOP_WAT: &str = r#"
        (module
          (func (export "run") (param $n i32) (result i32)
            (local $i i32)
            (loop $l
              (local.set $i (i32.add (local.get $i) (i32.const 1)))
              (br_if $l (i32.lt_s (local.get $i) (local.get $n))))
            (local.get $i)))
    "#;

    // gas_import_id returns the env.gas function id, if present.
    fn gas_import_id(module: &Module) -> Option<FunctionId> {
        module.imports.iter().find_map(|i| {
            if i.module == "env" && i.name == "gas" {
                if let ImportKind::Function(fid) = i.kind {
                    return Some(fid);
                }
            }
            None
        })
    }

    // loop_body_has_gas walks the function and reports whether every loop body
    // sequence starts with a gas charge (const + call gas), and that at least one
    // loop was checked.
    fn loop_body_has_gas(
        func: &LocalFunction,
        seq_id: InstrSeqId,
        gas_fn: FunctionId,
        loops: &mut usize,
    ) -> bool {
        let seq = func.block(seq_id);
        let mut ok = true;

        for (instr, _) in seq.instrs.iter() {
            match instr {
                Instr::Loop(l) => {
                    *loops += 1;
                    if !starts_with_gas(func, l.seq, gas_fn) {
                        ok = false;
                    }
                    ok &= loop_body_has_gas(func, l.seq, gas_fn, loops);
                }
                Instr::Block(b) => ok &= loop_body_has_gas(func, b.seq, gas_fn, loops),
                Instr::IfElse(ie) => {
                    ok &= loop_body_has_gas(func, ie.consequent, gas_fn, loops);
                    ok &= loop_body_has_gas(func, ie.alternative, gas_fn, loops);
                }
                _ => {}
            }
        }

        ok
    }

    // starts_with_gas reports whether a sequence begins with `i32.const _; call gas`.
    fn starts_with_gas(func: &LocalFunction, seq_id: InstrSeqId, gas_fn: FunctionId) -> bool {
        let seq = func.block(seq_id);
        if seq.instrs.len() < 2 {
            return false;
        }
        let is_const = matches!(seq.instrs[0].0, Instr::Const(_));
        let is_gas_call = matches!(seq.instrs[1].0, Instr::Call(Call { func }) if func == gas_fn);

        is_const && is_gas_call
    }

    fn local_func(module: &Module) -> &LocalFunction {
        module
            .funcs
            .iter()
            .find_map(|f| match &f.kind {
                FunctionKind::Local(l) => Some(l),
                _ => None,
            })
            .expect("a local function")
    }

    #[test]
    fn meters_loop_body_per_iteration() {
        let wasm = wat::parse_str(LOOP_WAT).expect("parse wat");
        let mut module = Module::from_buffer(&wasm).expect("parse wasm");

        instrument(&mut module).expect("instrument");

        let gas_fn = gas_import_id(&module).expect("gas import present");
        let func = local_func(&module);

        // The function body itself must be metered.
        assert!(
            starts_with_gas(func, func.entry_block(), gas_fn),
            "entry sequence not metered"
        );

        // Every loop body must be metered (this is what the entry-only pass missed),
        // and the module must actually contain a loop to make the check meaningful.
        let mut loops = 0usize;
        let ok = loop_body_has_gas(func, func.entry_block(), gas_fn, &mut loops);
        assert!(loops >= 1, "test module has no loop");
        assert!(ok, "a loop body was left unmetered");
    }

    // Every instruction whose work depends on an operand, each with a different size.
    const BULK_WAT: &str = r#"
        (module
          (memory 1)
          (table $t 1 funcref)
          (data $d "abc")
          (elem $e func)
          (func (export "run")
            (memory.fill (i32.const 0) (i32.const 0) (i32.const 101))
            (memory.copy (i32.const 0) (i32.const 0) (i32.const 102))
            (memory.init $d (i32.const 0) (i32.const 0) (i32.const 103))
            (drop (memory.grow (i32.const 104)))
            (table.fill $t (i32.const 0) (ref.null func) (i32.const 105))
            (table.copy $t $t (i32.const 0) (i32.const 0) (i32.const 106))
            (table.init $t $e (i32.const 0) (i32.const 0) (i32.const 107))
            (drop (table.grow $t (ref.null func) (i32.const 108)))))
    "#;

    #[test]
    fn meters_bulk_instructions_by_size() {
        let wasm = wat::parse_str(BULK_WAT).expect("parse wat");
        let mut module = Module::from_buffer(&wasm).expect("parse wasm");

        instrument(&mut module).expect("instrument");

        // The emitted module must still be valid: parsing it again checks its types.
        let module =
            Module::from_buffer(&module.emit_wasm()).expect("instrumented module is valid");
        let gas_fn = gas_import_id(&module).expect("gas import present");
        let func = local_func(&module);
        let instrs: Vec<&Instr> = func
            .block(func.entry_block())
            .instrs
            .iter()
            .map(|(i, _)| i)
            .collect();

        let mut prices = Vec::new();
        for (at, instr) in instrs.iter().enumerate() {
            if size_price(instr).is_none() {
                continue;
            }

            // The six instructions before it price its size operand, then restore it.
            let [Instr::LocalSet(set), Instr::LocalGet(read), Instr::Const(shift), Instr::Binop(price), Instr::Call(charge), Instr::LocalGet(restored)] =
                instrs[at - 6..at]
            else {
                panic!("{instr:?} is not charged for its size");
            };
            assert!(
                set.local == read.local && set.local == restored.local && charge.func == gas_fn
            );
            prices.push(format!("{:?} {:?}", price.op, shift.value));
        }

        let (bytes, entries, pages) = ("I32ShrU I32(5)", "I32ShrU I32(2)", "I32Shl I32(11)");
        assert_eq!(
            prices,
            [bytes, bytes, bytes, pages, entries, entries, entries, entries]
        );
    }

    #[test]
    fn idempotent_gas_import() {
        // Instrumenting twice must not add a second env.gas import.
        let wasm = wat::parse_str(LOOP_WAT).expect("parse wat");
        let mut module = Module::from_buffer(&wasm).expect("parse wasm");

        instrument(&mut module).expect("instrument once");
        instrument(&mut module).expect("instrument twice");

        let gas_imports = module
            .imports
            .iter()
            .filter(|i| i.module == "env" && i.name == "gas")
            .count();
        assert_eq!(gas_imports, 1, "duplicate gas import");
    }

    // A function without a loop: its body, a block and both arms of an if, each of a
    // different length.
    const STRAIGHT_WAT: &str = r#"
        (module
          (func (export "run") (param $n i32) (result i32)
            (block $b
              (br_if $b (local.get $n))
              (local.set $n (i32.const 7)))
            (if (result i32) (local.get $n)
              (then (i32.add (i32.add (local.get $n) (i32.const 1)) (i32.const 2)))
              (else (i32.const 0)))))
    "#;

    // charge_of returns the gas a sequence charges when it is entered, zero if none.
    fn charge_of(func: &LocalFunction, seq_id: InstrSeqId, gas_fn: FunctionId) -> i32 {
        match func.block(seq_id).instrs.as_slice() {
            [(Instr::Const(price), _), (Instr::Call(call), _), ..] if call.func == gas_fn => {
                match price.value {
                    Value::I32(gas) => gas,
                    _ => 0,
                }
            }
            _ => 0,
        }
    }

    #[test]
    fn every_instruction_costs_one_gas() {
        let wasm = wat::parse_str(STRAIGHT_WAT).expect("parse wat");
        let mut module = Module::from_buffer(&wasm).expect("parse wasm");

        instrument(&mut module).expect("instrument");

        let gas_fn = gas_import_id(&module).expect("gas import present");
        let func = local_func(&module);
        let mut seqs = Vec::new();
        collect_seqs(func, func.entry_block(), &mut seqs);
        let charges: Vec<i32> = seqs
            .iter()
            .map(|(seq_id, _)| charge_of(func, *seq_id, gas_fn))
            .collect();

        // The body holds a block, a local.get and an if; then come the block and the arms.
        assert_eq!(charges, [3, 4, 5, 1]);
    }
}
