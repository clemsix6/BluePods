package validation

// fieldKind tells how a field of a table is stored.
type fieldKind uint8

const (
	// scalarField is a number stored in the table itself.
	scalarField fieldKind = iota

	// vectorField is a list of numbers, a byte string or a text.
	vectorField

	// tableField is a nested table.
	tableField

	// tablesField is a list of nested tables.
	tablesField
)

// field describes one field of a table.
type field struct {
	name     string      // name is the field's name in the schema
	kind     fieldKind   // kind is how the field is stored
	size     uint64      // size is the width of the scalar, or of one element of the vector
	exactly  uint64      // exactly is the only length allowed for the vector, zero for any
	required bool        // required refuses a table that leaves the field out
	shape    *tableShape // shape is the nested table's, or that of the message a byte string holds
}

// inlineSize returns how many bytes the field occupies in the table itself.
func (f *field) inlineSize() uint64 {
	if f.kind == scalarField {
		return f.size
	}

	return offsetSize
}

// writtenOut returns how many bytes the field takes when it is written out and empty:
// its place in the table, and the length of the vector it leads to.
func (f *field) writtenOut() uint64 {
	if f.kind == vectorField || f.kind == tablesField {
		return f.inlineSize() + offsetSize
	}

	return f.inlineSize()
}

// tableShape describes a table: its fields, in the schema's order, which is the order
// of their slots.
type tableShape struct {
	name   string  // name is the table's name in the schema
	fields []field // fields are the table's fields
	atMost uint64  // atMost is the largest content allowed for the table, zero for any
}

// maxTransactionContent is the largest content of an attested transaction, its objects
// and proofs included. The verifier says how content is counted.
const maxTransactionContent = 1 << 20

// scalar describes a number of size bytes.
func scalar(name string, size uint64) field {
	return field{name: name, kind: scalarField, size: size}
}

// blob describes a byte string or a text of any length.
func blob(name string) field {
	return field{name: name, kind: vectorField, size: 1}
}

// fixed describes a byte string that must be present and hold exactly length bytes.
func fixed(name string, length uint64) field {
	return field{name: name, kind: vectorField, size: 1, exactly: length, required: true}
}

// numbers describes a list of numbers of size bytes each.
func numbers(name string, size uint64) field {
	return field{name: name, kind: vectorField, size: size}
}

// message describes a byte string that must hold a serialized message.
func message(name string, shape *tableShape) field {
	return field{name: name, kind: vectorField, size: 1, required: true, shape: shape}
}

// table describes a nested table.
func table(name string, shape *tableShape) field {
	return field{name: name, kind: tableField, shape: shape}
}

// tables describes a list of nested tables.
func tables(name string, shape *tableShape) field {
	return field{name: name, kind: tablesField, shape: shape}
}

// must makes a field mandatory.
func must(f field) field {
	f.required = true
	return f
}

// The shapes below mirror the schemas in types/. A field is mandatory, or of a fixed
// length, only where nothing can be done with the message otherwise: a vertex without
// an identity, a parent link naming no vertex, a transaction that is not there. Every
// other rule on a field's content belongs to the code that gives it its meaning.

var objectShape = &tableShape{name: "Object", fields: []field{
	blob("id"),
	scalar("version", 8),
	blob("owner"),
	scalar("replication", 2),
	blob("content"),
	scalar("fees", 8),
	scalar("parent_kind", 1),
	scalar("kind", 1),
}}

var objectRefShape = &tableShape{name: "ObjectRef", fields: []field{
	blob("id"),
	scalar("version", 8),
	blob("domain"),
}}

var declaredOpShape = &tableShape{name: "DeclaredOp", fields: []field{
	scalar("kind", 1),
	blob("object_id"),
	scalar("target_kind", 1),
	blob("target"),
	blob("name"),
	scalar("term_epochs", 4),
}}

var transactionShape = &tableShape{name: "Transaction", fields: []field{
	blob("hash"),
	tables("read_refs", objectRefShape),
	tables("mutable_refs", objectRefShape),
	numbers("created_objects_replication", 2),
	blob("sender"),
	blob("signature"),
	blob("pod"),
	blob("function_name"),
	blob("args"),
	scalar("max_create_domains", 2),
	scalar("max_gas", 8),
	blob("gas_coin"),
	blob("fee_payer"),
	blob("sponsor_signature"),
	scalar("valid_until", 8),
	blob("deleted_objects"),
	tables("operations", declaredOpShape),
}}

var quorumProofShape = &tableShape{name: "QuorumProof", fields: []field{
	blob("object_id"),
	blob("bls_signature"),
	blob("signer_bitmap"),
}}

var attestedTxShape = &tableShape{name: "AttestedTransaction", atMost: maxTransactionContent, fields: []field{
	must(table("transaction", transactionShape)),
	tables("objects", objectShape),
	tables("proofs", quorumProofShape),
	scalar("attestation_epoch", 8),
}}

var vertexLinkShape = &tableShape{name: "VertexLink", fields: []field{
	fixed("hash", 32),
	fixed("producer", 32),
}}

var feeSummaryShape = &tableShape{name: "FeeSummary", fields: []field{
	scalar("total_fees", 8),
	scalar("total_burned", 8),
	scalar("total_epoch", 8),
}}

var vertexShape = &tableShape{name: "Vertex", fields: []field{
	fixed("hash", 32),
	scalar("round", 8),
	fixed("producer", 32),
	blob("signature"),
	tables("parents", vertexLinkShape),
	tables("transactions", attestedTxShape),
	scalar("epoch", 8),
	table("fee_summary", feeSummaryShape),
	scalar("timestamp", 8),
	scalar("frontier_round", 8),
	blob("index_root"),
	blob("body_hash"),
}}

var snapshotObjectShape = &tableShape{name: "SnapshotObject", fields: []field{
	blob("id"),
	message("data", objectShape),
}}

var snapshotVertexShape = &tableShape{name: "SnapshotVertex", fields: []field{
	scalar("round", 8),
	message("data", vertexShape),
	scalar("committed", 1),
}}

var objectVersionShape = &tableShape{name: "ObjectVersion", fields: []field{
	blob("id"),
	scalar("version", 8),
	scalar("replication", 2),
	scalar("fees", 8),
	scalar("parent_kind", 1),
	blob("parent"),
	scalar("child_count", 4),
}}

var objectSigShape = &tableShape{name: "ObjectSig", fields: []field{
	blob("id"),
	scalar("version", 8),
	blob("sig"),
}}

var snapshotDomainShape = &tableShape{name: "SnapshotDomain", fields: []field{
	blob("name"),
	blob("object_id"),
	blob("owner"),
	scalar("expiry_epoch", 8),
}}

var snapshotShape = &tableShape{name: "Snapshot", fields: []field{
	scalar("version", 4),
	scalar("last_committed_round", 8),
	tables("objects", snapshotObjectShape),
	blob("validators"),
	blob("checksum"),
	tables("vertices", snapshotVertexShape),
	tables("object_versions", objectVersionShape),
	tables("domains", snapshotDomainShape),
	tables("signatures", objectSigShape),
	scalar("total_supply", 8),
	scalar("coins_total", 8),
	scalar("issuance_rate_micro", 8),
	blob("epoch_state"),
	blob("committed_txs"),
}}
