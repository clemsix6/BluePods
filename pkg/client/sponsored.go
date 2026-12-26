package client

import (
	"crypto/ed25519"
	"fmt"
	"math/rand/v2"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/genesis"
)

// SponsoredOp describes the operation a sender wants a sponsor to pay for. The
// sender fills it and signs the resulting canonical body; the sponsor then adds
// its fee_payer binding, signs the same body, and submits. The two signatures
// cover one shared body hash, so neither can be lifted onto another body.
type SponsoredOp struct {
	Pod         [32]byte                // Pod is the executing pod ID (zero for a declared-op transaction).
	FuncName    string                  // FuncName is the pod function to call (empty for a declared-op transaction).
	Args        []byte                  // Args is the serialized function arguments.
	CreatedReps []uint16                // CreatedReps is the replication of each created object.
	MutableRefs []genesis.ObjectRefData // MutableRefs are the mutated/deleted object references.
	ReadRefs    []genesis.ObjectRefData // ReadRefs are the read-only object references.
	Operations  []genesis.DeclaredOp    // Operations are protocol-declared ops (reparent, delete) in place of a pod call.
}

// SignedSponsoredOp is a sender-signed operation awaiting a sponsor. It carries
// everything the sponsor needs to reconstruct and co-sign the SAME body: the op,
// the gas budget and bound the sponsor will honor, and the sender's signature.
type SignedSponsoredOp struct {
	Op         SponsoredOp       // Op is the operation the sender authorized.
	Sender     ed25519.PublicKey // Sender is the sender's public key.
	GasCoin    [32]byte          // GasCoin is the sponsor's coin that pays gas.
	ValidUntil uint64            // ValidUntil is the last epoch the tx may commit.
	Nonce      uint64            // Nonce is the number the sender drew to make the tx unique.
	SenderSig  []byte            // SenderSig is the sender's signature over the body hash.
}

// SignSponsoredOp builds the canonical sponsored body for op (bound to the
// sponsor's GasCoin and ValidUntil) and signs it with the sender's key. The
// sponsor's pubkey must be supplied so the fee_payer it binds matches the body
// the sender signs. The result is handed to the sponsor for co-signing. It fails
// when the wallet's signer refuses.
func (w *Wallet) SignSponsoredOp(op SponsoredOp, sponsorPubkey [32]byte, gasCoin [32]byte, validUntil uint64) (SignedSponsoredOp, error) {
	terms := genesis.Terms{FeePayer: sponsorPubkey[:], ValidUntil: validUntil, Nonce: rand.Uint64()}

	_, sig, err := signTx(w.signer, w.pubKey, sponsoredBody(w.pubKey, op, gasCoin, terms))
	if err != nil {
		return SignedSponsoredOp{}, fmt.Errorf("sign sponsored op:\n%w", err)
	}

	return SignedSponsoredOp{
		Op:         op,
		Sender:     w.pubKey,
		GasCoin:    gasCoin,
		ValidUntil: validUntil,
		Nonce:      terms.Nonce,
		SenderSig:  sig,
	}, nil
}

// SubmitSponsored co-signs a sender-authorized operation as the sponsor (fee_payer)
// and submits the doubly-signed transaction. The sponsor signs the SAME body hash
// the sender signed; a mismatch (a tampered op) yields a body the sender's
// signature no longer covers, which is rejected at commit. Returns the tx hash
// (the same canonical body hash both parties signed), so a caller can wait on
// tx.committed without recomputing it independently.
func (w *Wallet) SubmitSponsored(c *Client, signed SignedSponsoredOp) ([32]byte, error) {
	terms := genesis.Terms{FeePayer: w.pubKey, ValidUntil: signed.ValidUntil, Nonce: signed.Nonce}
	body := sponsoredBody(signed.Sender, signed.Op, signed.GasCoin, terms)

	hash, sponsorSig, err := signTx(w.signer, w.pubKey, body)
	if err != nil {
		return [32]byte{}, fmt.Errorf("sign sponsored tx:\n%w", err)
	}

	builder := flatbuffers.NewBuilder(1024)
	txOff := genesis.BuildTxTableSponsored(
		builder, signed.Sender, signed.Op.Pod, signed.Op.FuncName, signed.Op.Args, signed.Op.CreatedReps,
		clientMaxGas, signed.GasCoin[:], hash, signed.SenderSig, signed.Op.MutableRefs, signed.Op.ReadRefs, terms, sponsorSig, nil, signed.Op.Operations,
	)
	builder.Finish(txOff)

	if err := c.submit(builder.FinishedBytes()); err != nil {
		return [32]byte{}, fmt.Errorf("submit sponsored tx:\n%w", err)
	}

	return hash, nil
}

// sponsoredBody builds the canonical unsigned body shared by the sender and the
// sponsor. It is the single construction both parties hash, so their signatures
// always cover identical bytes.
func sponsoredBody(sender ed25519.PublicKey, op SponsoredOp, gasCoin [32]byte, terms genesis.Terms) []byte {
	return genesis.BuildUnsignedTxBytesSponsored(
		sender, op.Pod, op.FuncName, op.Args, op.CreatedReps, clientMaxGas, gasCoin[:], op.MutableRefs, op.ReadRefs, terms, nil, op.Operations,
	)
}
