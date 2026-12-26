package validation

import (
	"crypto/ed25519"
	"fmt"

	"github.com/zeebo/blake3"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

const (
	// hashSize is the expected size of a transaction hash.
	hashSize = 32

	// senderSize is the expected size of an Ed25519 public key.
	senderSize = 32

	// signatureSize is the expected size of an Ed25519 signature.
	signatureSize = 64

	// podSize is the expected size of a pod identifier.
	podSize = 32

	// maxObjectRefs is the maximum total number of object references per transaction.
	// Spec: 8 standard objects + 32 singletons = 40 max refs.
	maxObjectRefs = 40

	// maxDeclaredOps is the maximum number of declared operations per
	// transaction. It is deliberately the SAME bound as maxObjectRefs: each
	// operation is priced, but every one of them also rewrites leaves every
	// node re-hashes into its anchored roots, so the bound keeps that work
	// proportionate to the reference-capped baseline the rest of the fee
	// schedule is sized against. Moving one cap without the other breaks that
	// proportion.
	maxDeclaredOps = maxObjectRefs
)

// ValidateTx validates a raw Transaction's structure before it enters consensus.
// It checks structural integrity, hash correctness, and the Ed25519 signature.
func ValidateTx(data []byte) (retErr error) {
	// FlatBuffers panics on malformed data, recover gracefully
	defer func() {
		if r := recover(); r != nil {
			retErr = fmt.Errorf("malformed transaction data")
		}
	}()

	if len(data) < 8 {
		return fmt.Errorf("transaction data too short")
	}

	tx := types.GetRootAsTransaction(data, 0)

	if err := validateFieldSizes(tx); err != nil {
		return err
	}

	// The shape gate is the network-wide rule set, shared verbatim with the
	// commit path; the empty-intent check below is the ingress's own, a
	// courtesy to a client that built nothing rather than a rule a node could
	// be forced to enforce.
	if err := ValidateShape(tx); err != nil {
		return err
	}

	if err := validateIntent(tx); err != nil {
		return err
	}

	if err := validateHash(tx); err != nil {
		return err
	}

	return validateSignature(tx)
}

// validateFieldSizes checks that all fixed-size fields have the correct length.
func validateFieldSizes(tx *types.Transaction) error {
	if len(tx.HashBytes()) != hashSize {
		return fmt.Errorf("invalid hash size: got %d, want %d", len(tx.HashBytes()), hashSize)
	}

	if len(tx.SenderBytes()) != senderSize {
		return fmt.Errorf("invalid sender size: got %d, want %d", len(tx.SenderBytes()), senderSize)
	}

	if len(tx.SignatureBytes()) != signatureSize {
		return fmt.Errorf("invalid signature size: got %d, want %d", len(tx.SignatureBytes()), signatureSize)
	}

	if len(tx.PodBytes()) != podSize {
		return fmt.Errorf("invalid pod size: got %d, want %d", len(tx.PodBytes()), podSize)
	}

	// gas_coin must be 0 (absent) or 32 bytes
	gasCoinLen := len(tx.GasCoinBytes())
	if gasCoinLen != 0 && gasCoinLen != 32 {
		return fmt.Errorf("invalid gas_coin size: got %d, want 0 or 32", gasCoinLen)
	}

	return nil
}

// ValidateShape enforces the shape rules a transaction must satisfy WHEREVER it is
// seen. It is the single gate two sites run: client
// ingress, before a submission is wrapped and gossiped, and the commit path,
// on every node, for every transaction a vertex carries. Ingress alone binds
// only polite clients — a byzantine producer includes what it likes and a
// forged submission arrives wrapped in an ATX — so a rule that costs value
// when broken has to be re-checked where every node agrees.
//
// Neither the sender nor the sponsor is a key anyone can sign for.
//
// The references are bounded, well-formed and unique, each by an ID or by a domain
// name but never both: each one costs every node a lookup, and a repeated one would
// make "the object this reference names" ambiguous for every rule built on it.
//
// A transaction is either declared operations or a pod call, never both: that
// is what keeps a transaction's semantics atomic without asking non-holders to
// observe a pod revert. The exclusivity extends to
// created_objects_replication, because only a pod call creates objects: the
// entries an operations transaction declares price a storage deposit that is
// debited from the gas coin, locked on no object and never pooled. The bound
// on the list is here for the same reason it cannot live at ingress alone — it
// caps the leaf-rewriting work one transaction imposes on every node, and that
// work is done before any fee is charged.
//
// A transaction that declares no operations answers to the rules above only: it
// is a pod call, whose replication entries are exactly the objects it creates.
func ValidateShape(tx *types.Transaction) error {
	if signedByNobody(tx) {
		return fmt.Errorf("transaction is signed for a small-order key, which has no secret")
	}

	if err := validateObjectRefs(tx); err != nil {
		return err
	}

	count := tx.OperationsLength()
	if count == 0 {
		return nil
	}

	if txHasPodCall(tx) {
		return fmt.Errorf("transaction carries both declared operations and a pod call")
	}

	if tx.CreatedObjectsReplicationLength() > 0 {
		return fmt.Errorf("transaction carries both declared operations and created-object replication entries")
	}

	if count > maxDeclaredOps {
		return fmt.Errorf("too many declared operations: %d (max %d)", count, maxDeclaredOps)
	}

	return nil
}

// ValidateWrapper bounds what a wrapper carries beside its transaction: at most one
// object copy and one proof per reference. It runs where ValidateShape does and after
// it, since that is what bounds the references. An entry repeated in the wrapper weighs
// a few bytes while checking its signature is the most expensive thing a node does, so
// the excess is refused before anyone looks at a proof.
func ValidateWrapper(atx *types.AttestedTransaction) error {
	tx := atx.Transaction(nil)
	refs := tx.MutableRefsLength() + tx.ReadRefsLength()

	if atx.ObjectsLength() > refs || atx.ProofsLength() > refs {
		return fmt.Errorf("wrapper carries %d copies and %d proofs for %d references", atx.ObjectsLength(), atx.ProofsLength(), refs)
	}

	return nil
}

// validateIntent rejects a transaction that asks for nothing: no pod call to
// run and no operation to apply. Unlike the shape rules it is an ingress-only
// courtesy — such a transaction pays its fee and changes nothing, so no node
// has to be protected from it — which is why the commit path does not run it.
func validateIntent(tx *types.Transaction) error {
	if len(tx.FunctionName()) == 0 && tx.OperationsLength() == 0 {
		return fmt.Errorf("transaction has neither a function name nor declared operations")
	}

	return nil
}

// txHasPodCall reports whether a transaction carries a pod call: a non-empty
// function name, or a non-zero pod ID. Mirrors internal/consensus/ops.go's
// txHasPodCall exactly, so the gate and the commit path's own reading of the
// exclusivity family agree on the boundary between a pod call and a
// declared-ops transaction.
func txHasPodCall(tx *types.Transaction) bool {
	if len(tx.FunctionName()) > 0 {
		return true
	}

	for _, b := range tx.PodBytes() {
		if b != 0 {
			return true
		}
	}

	return false
}

// validateObjectRefs checks that object references are well-formed and within limits.
func validateObjectRefs(tx *types.Transaction) error {
	readCount := tx.ReadRefsLength()
	mutableCount := tx.MutableRefsLength()
	totalRefs := readCount + mutableCount

	if totalRefs > maxObjectRefs {
		return fmt.Errorf("too many object refs: %d (max %d)", totalRefs, maxObjectRefs)
	}

	return validateNoDuplicateRefs(tx)
}

// validateNoDuplicateRefs ensures no object ID or domain name appears twice across read and mutable refs.
func validateNoDuplicateRefs(tx *types.Transaction) error {
	seen := make(map[[32]byte]bool)
	seenDomains := make(map[string]bool)

	if err := checkRefDuplicates(tx, true, seen, seenDomains); err != nil {
		return err
	}

	return checkRefDuplicates(tx, false, seen, seenDomains)
}

// checkRefDuplicates scans ObjectRef entries for duplicate IDs or domain names.
func checkRefDuplicates(tx *types.Transaction, mutable bool, seen map[[32]byte]bool, seenDomains map[string]bool) error {
	var count int
	if mutable {
		count = tx.MutableRefsLength()
	} else {
		count = tx.ReadRefsLength()
	}

	fieldName := "read_refs"
	if mutable {
		fieldName = "mutable_refs"
	}

	var ref types.ObjectRef
	for i := 0; i < count; i++ {
		if mutable {
			tx.MutableRefs(&ref, i)
		} else {
			tx.ReadRefs(&ref, i)
		}

		// A reference names its object one way. Every reader takes the ID when there is
		// one, so an ID beside a name would escape the uniqueness check: made-up names
		// would hand one object to a pod several times. The signed body also leaves out
		// an ID it reads as absent, so a relay could add one the sender never signed.
		if len(ref.Domain()) > 0 {
			if len(ref.IdBytes()) > 0 {
				return fmt.Errorf("object ref in %s carries both an ID and a domain name", fieldName)
			}

			domain := string(ref.Domain())
			if seenDomains[domain] {
				return fmt.Errorf("duplicate domain ref: %q", domain)
			}
			seenDomains[domain] = true
			continue
		}

		idBytes := ref.IdBytes()
		if len(idBytes) != 32 {
			return fmt.Errorf("invalid object ref ID size in %s: got %d, want 32", fieldName, len(idBytes))
		}

		var id [32]byte
		copy(id[:], idBytes)

		if seen[id] {
			return fmt.Errorf("duplicate object ref in %s: %x", fieldName, id[:8])
		}

		seen[id] = true
	}

	return nil
}

// validateHash recomputes the transaction hash and compares it to the declared hash.
// The hash is blake3 of the unsigned transaction (all fields except hash and signature).
func validateHash(tx *types.Transaction) error {
	unsignedBytes := rebuildUnsignedTx(tx)
	expected := blake3.Sum256(unsignedBytes)

	hash := tx.HashBytes()

	for i := 0; i < hashSize; i++ {
		if hash[i] != expected[i] {
			return fmt.Errorf("hash mismatch")
		}
	}

	return nil
}

// rebuildUnsignedTx reconstructs the unsigned transaction bytes for hash verification.
// Must match the client's BuildUnsignedTxBytesWithRefs construction order exactly.
func rebuildUnsignedTx(tx *types.Transaction) []byte {
	mutableRefs := extractRefData(tx, true)
	readRefs := extractRefData(tx, false)
	cor := extractCreatedObjectsReplication(tx)

	return genesis.BuildUnsignedTxBytesSponsored(
		tx.SenderBytes(),
		extractPod(tx),
		string(tx.FunctionName()),
		tx.ArgsBytes(),
		cor,
		tx.MaxGas(),
		tx.GasCoinBytes(),
		mutableRefs,
		readRefs,
		genesis.Sponsorship{FeePayer: tx.FeePayerBytes(), ValidUntil: tx.ValidUntil()},
		tx.DeletedObjectsBytes(),
		genesis.ExtractOperations(tx),
	)
}

// extractCreatedObjectsReplication extracts the created_objects_replication vector from a tx.
func extractCreatedObjectsReplication(tx *types.Transaction) []uint16 {
	count := tx.CreatedObjectsReplicationLength()
	if count == 0 {
		return nil
	}

	result := make([]uint16, count)
	for i := 0; i < count; i++ {
		result[i] = tx.CreatedObjectsReplication(i)
	}

	return result
}

// extractRefData extracts ObjectRefData from a transaction's refs.
func extractRefData(tx *types.Transaction, mutable bool) []genesis.ObjectRefData {
	var count int
	if mutable {
		count = tx.MutableRefsLength()
	} else {
		count = tx.ReadRefsLength()
	}

	if count == 0 {
		return nil
	}

	refs := make([]genesis.ObjectRefData, count)
	var ref types.ObjectRef

	for i := 0; i < count; i++ {
		if mutable {
			tx.MutableRefs(&ref, i)
		} else {
			tx.ReadRefs(&ref, i)
		}

		if idBytes := ref.IdBytes(); len(idBytes) == 32 {
			copy(refs[i].ID[:], idBytes)
		}

		refs[i].Version = ref.Version()
		refs[i].Domain = string(ref.Domain())
	}

	return refs
}

// extractPod extracts the pod ID from a transaction as [32]byte.
func extractPod(tx *types.Transaction) [32]byte {
	var pod [32]byte
	if b := tx.PodBytes(); len(b) == 32 {
		copy(pod[:], b)
	}
	return pod
}

// validateSignature verifies the Ed25519 signature over the transaction hash.
func validateSignature(tx *types.Transaction) error {
	sender := tx.SenderBytes()
	hash := tx.HashBytes()
	sig := tx.SignatureBytes()

	if !ed25519.Verify(sender, hash, sig) {
		return fmt.Errorf("invalid signature")
	}

	return nil
}
