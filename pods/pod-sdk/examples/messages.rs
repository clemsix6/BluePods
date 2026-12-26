//! Writes the messages the node's structure check is tested against, as the Rust
//! FlatBuffers library lays them out. Run it again when a schema they use changes:
//!
//!   cargo run --example messages -- ../../internal/validation/testdata

use flatbuffers::{FlatBufferBuilder, WIPOffset};
use object_generated::types::*;
use transaction_generated::types::*;

// The SDK itself only links into a pod, so its generated files are taken alone.
#[allow(warnings)]
#[path = "../src/object_generated.rs"]
mod object_generated;
#[allow(warnings)]
#[path = "../src/transaction_generated.rs"]
mod transaction_generated;

fn main() {
    let dir = std::env::args().nth(1).expect("usage: messages <directory>");

    let mut b = FlatBufferBuilder::new();
    let object = object(&mut b);
    b.finish(object, None);
    std::fs::write(format!("{dir}/rust_object.bin"), b.finished_data()).expect("write the object");

    let mut b = FlatBufferBuilder::new();
    let transaction = transaction(&mut b);
    b.finish(transaction, None);
    std::fs::write(format!("{dir}/rust_transaction.bin"), b.finished_data()).expect("write the transaction");
}

/// An object using every field.
fn object<'a>(b: &mut FlatBufferBuilder<'a>) -> WIPOffset<Object<'a>> {
    let id = b.create_vector(&[1u8; 32]);
    let owner = b.create_vector(&[2u8; 32]);
    let content = b.create_vector(&[3u8; 77]);

    Object::create(b, &ObjectArgs {
        id: Some(id),
        version: 3,
        owner: Some(owner),
        replication: 10,
        content: Some(content),
        fees: 5,
        parent_kind: 1,
        ..Default::default()
    })
}

/// A reference to an object, by the byte its ID repeats or by a domain name.
fn reference<'a>(b: &mut FlatBufferBuilder<'a>, id: Option<u8>, domain: Option<&str>) -> WIPOffset<ObjectRef<'a>> {
    let id = id.map(|byte| b.create_vector(&[byte; 32]));
    let domain = domain.map(|name| b.create_string(name));

    ObjectRef::create(b, &ObjectRefArgs { id, version: 7, domain })
}

/// A transaction with references of both forms and two operations, leaving out the
/// fields of a sponsor.
fn transaction<'a>(b: &mut FlatBufferBuilder<'a>) -> WIPOffset<Transaction<'a>> {
    let read_refs = [reference(b, Some(4), None), reference(b, None, Some("name.pod"))];
    let read_refs = b.create_vector(&read_refs);
    let mutable_refs = [reference(b, Some(4), None)];
    let mutable_refs = b.create_vector(&mutable_refs);

    let rented = b.create_vector(&[4u8; 32]);
    let name = b.create_string("a.b");
    let rent = DeclaredOp::create(b, &DeclaredOpArgs { kind: 2, object_id: Some(rented), name: Some(name), term_epochs: 3, ..Default::default() });
    let moved = b.create_vector(&[4u8; 32]);
    let target = b.create_vector(&[9u8; 32]);
    let reparent = DeclaredOp::create(b, &DeclaredOpArgs { object_id: Some(moved), target_kind: 1, target: Some(target), ..Default::default() });
    let operations = b.create_vector(&[rent, reparent]);

    let replication = b.create_vector(&[0u16, 10, 65535]);
    let hash = b.create_vector(&[5u8; 32]);
    let sender = b.create_vector(&[6u8; 32]);
    let signature = b.create_vector(&[7u8; 64]);
    let pod = b.create_vector(&[8u8; 32]);
    let function_name = b.create_string("transfer");
    let args = b.create_vector(&[1u8, 2, 3]);
    let gas_coin = b.create_vector(&[10u8; 32]);

    Transaction::create(b, &TransactionArgs {
        hash: Some(hash),
        read_refs: Some(read_refs),
        mutable_refs: Some(mutable_refs),
        created_objects_replication: Some(replication),
        sender: Some(sender),
        signature: Some(signature),
        pod: Some(pod),
        function_name: Some(function_name),
        args: Some(args),
        max_gas: 1000,
        gas_coin: Some(gas_coin),
        valid_until: 12,
        operations: Some(operations),
        nonce: 99,
        ..Default::default()
    })
}
