//! Checks the compiled system pod against what makes a call end the same way on every
//! node. Nodes run on different processors, so a pod must not hold anything whose result
//! or limit depends on one.
//!
//! These tests read the pod that the release build writes, so they are ignored unless
//! asked for: `cargo test --test system_pod -- --ignored`.

use std::collections::{BTreeMap, BTreeSet};
use wasmparser::{
    ElementItems, FuncType, KnownCustom, Name, Operator, Parser, Payload, TypeRef, Validator,
    WasmFeatures,
};

/// POD is where the release build leaves the instrumented system pod.
const POD: &str = concat!(
    env!("CARGO_MANIFEST_DIR"),
    "/../pods/pod-system/build/pod.wasm"
);

/// ALLOCATOR names the only code that may lead back to itself: the allocator takes the
/// memory of its small sizes from its large one, a single level down.
const ALLOCATOR: &str = "wee_alloc";

/// Code is what the tests need to know of a module.
#[derive(Default)]
struct Code {
    /// types are the signatures the module declares.
    types: Vec<FuncType>,
    /// signatures gives the type of each function, imported ones first.
    signatures: Vec<u32>,
    /// imported counts the functions the module takes from its host.
    imported: usize,
    /// imports are the names of what the module takes from its host.
    imports: BTreeSet<String>,
    /// names gives each function the name its compiler kept.
    names: BTreeMap<u32, String>,
    /// in_table are the functions that an indirect call can reach.
    in_table: BTreeSet<u32>,
    /// calls gives the functions each function calls directly.
    calls: BTreeMap<u32, BTreeSet<u32>>,
    /// indirect gives the types each function calls through the table.
    indirect: BTreeMap<u32, BTreeSet<u32>>,
    /// starts tells whether the module runs code as soon as it is loaded.
    starts: bool,
}

impl Code {
    /// read collects the code of a module.
    fn read(wasm: &[u8]) -> Code {
        let mut code = Code::default();

        for payload in Parser::new(0).parse_all(wasm) {
            code.add(payload.expect("the pod is a valid module"));
        }

        code
    }

    /// add takes in one section, or one function body.
    fn add(&mut self, payload: Payload) {
        match payload {
            Payload::TypeSection(types) => self
                .types
                .extend(types.into_iter_err_on_gc_types().map(Result::unwrap)),
            Payload::ImportSection(imports) => {
                for import in imports.into_imports().map(Result::unwrap) {
                    self.imports
                        .insert(format!("{}.{}", import.module, import.name));
                    if let TypeRef::Func(signature) = import.ty {
                        self.signatures.push(signature);
                        self.imported += 1;
                    }
                }
            }
            Payload::FunctionSection(functions) => self
                .signatures
                .extend(functions.into_iter().map(Result::unwrap)),
            Payload::StartSection { .. } => self.starts = true,
            Payload::ElementSection(segments) => {
                for segment in segments.into_iter().map(Result::unwrap) {
                    match segment.items {
                        ElementItems::Functions(ids) => {
                            self.in_table.extend(ids.into_iter().map(Result::unwrap))
                        }
                        ElementItems::Expressions(..) => panic!("a table filled by expressions"),
                    }
                }
            }
            Payload::CodeSectionEntry(body) => self.add_body(body),
            Payload::CustomSection(section) => {
                if let KnownCustom::Name(names) = section.as_known() {
                    self.add_names(names);
                }
            }
            _ => {}
        }
    }

    /// add_body records what the next function calls. Bodies come in the order of the
    /// functions, after the imported ones.
    fn add_body(&mut self, body: wasmparser::FunctionBody) {
        let id = (self.imported + self.calls.len()) as u32;
        let (mut direct, mut indirect) = (BTreeSet::new(), BTreeSet::new());

        for operator in body.get_operators_reader().unwrap() {
            match operator.unwrap() {
                Operator::Call { function_index } => {
                    direct.insert(function_index);
                }
                Operator::CallIndirect { type_index, .. } => {
                    indirect.insert(type_index);
                }
                _ => {}
            }
        }

        self.calls.insert(id, direct);
        self.indirect.insert(id, indirect);
    }

    /// add_names records the names of the functions.
    fn add_names(&mut self, names: wasmparser::NameSectionReader) {
        for subsection in names.into_iter().map(Result::unwrap) {
            if let Name::Function(functions) = subsection {
                for naming in functions.into_iter().map(Result::unwrap) {
                    self.names.insert(naming.index, naming.name.to_string());
                }
            }
        }
    }

    /// callees returns every function that one may call, through the table included.
    fn callees(&self, id: u32) -> BTreeSet<u32> {
        let mut out = self.calls.get(&id).cloned().unwrap_or_default();

        for wanted in self.indirect.get(&id).into_iter().flatten() {
            let wanted = &self.types[*wanted as usize];
            out.extend(self.in_table.iter().filter(|f| {
                let signature = self.signatures[**f as usize];
                self.types[signature as usize] == *wanted
            }));
        }

        out
    }

    /// recursive returns the functions that a chain of calls can lead back to.
    fn recursive(&self) -> BTreeSet<u32> {
        self.calls
            .keys()
            .copied()
            .filter(|id| self.reaches_itself(*id))
            .collect()
    }

    /// reaches_itself tells whether a function can end up calling itself.
    fn reaches_itself(&self, id: u32) -> bool {
        let mut seen = BTreeSet::new();
        let mut next: Vec<u32> = self.callees(id).into_iter().collect();

        while let Some(callee) = next.pop() {
            if callee == id {
                return true;
            }
            if seen.insert(callee) {
                next.extend(self.callees(callee));
            }
        }

        false
    }
}

/// system_pod reads the module that nodes run.
fn system_pod() -> Vec<u8> {
    std::fs::read(POD).expect("build the system pod first: make release, in pods/pod-system")
}

/// The bits of a floating point result that is not a number, vector instructions and
/// threads all depend on the processor.
#[test]
#[ignore = "reads the compiled system pod"]
fn holds_nothing_a_processor_decides() {
    let exact =
        WasmFeatures::MUTABLE_GLOBAL | WasmFeatures::SIGN_EXTENSION | WasmFeatures::BULK_MEMORY;

    Validator::new_with_features(exact)
        .validate_all(&system_pod())
        .expect("the system pod uses an instruction whose result depends on the processor");
}

/// How deep calls can go before the stack is full depends on the processor too, so no
/// call may reach a depth that its input chooses.
#[test]
#[ignore = "reads the compiled system pod"]
fn has_no_recursion_but_in_its_allocator() {
    let code = Code::read(&system_pod());
    let recursive = code.recursive();
    assert!(
        !recursive.is_empty(),
        "the allocator is no longer recursive: drop the exception"
    );

    for id in recursive {
        let name = code.names.get(&id).map_or("", String::as_str);
        assert!(
            name.contains(ALLOCATOR),
            "function {id} ({name}) can call itself"
        );
    }
}

/// Code that runs while a module is loaded runs before its call has a gas budget, and a
/// host function that nodes do not offer keeps the pod from loading.
#[test]
#[ignore = "reads the compiled system pod"]
fn relies_only_on_its_host() {
    let code = Code::read(&system_pod());
    assert!(!code.starts, "the system pod runs code while it is loaded");

    let host = [
        "env.gas",
        "env.input_len",
        "env.read_input",
        "env.write_output",
    ];
    assert_eq!(code.imports, host.map(String::from).into());
}

/// A check that lets everything through would also pass on the system pod.
#[test]
fn refuses_what_it_looks_for() {
    let float = wat::parse_str("(module (func (result f64) (f64.const 1)))").unwrap();
    assert!(Validator::new_with_features(WasmFeatures::MUTABLE_GLOBAL)
        .validate_all(&float)
        .is_err());

    let calls = r#"(module (type $t (func)) (table 1 funcref) (elem (i32.const 0) $a)
        (func $a (call $b)) (func $b (call_indirect (type $t) (i32.const 0)))
        (func $c (call $a)) (func $d (call $d)) (start $c))"#;
    let code = Code::read(&wat::parse_str(calls).unwrap());
    assert_eq!(code.recursive(), BTreeSet::from([0, 1, 3]));
    assert!(code.starts);
    assert_eq!(code.names[&3], "d");
}
