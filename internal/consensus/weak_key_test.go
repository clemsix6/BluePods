package consensus

import (
	"bytes"
	"crypto/ed25519"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// secretless builds a sponsored transaction in which sender or sponsor may be a key
// nobody holds the secret of. A nil secret is replaced by the same constant bytes,
// which verify under a small-order key for one message out of a few: the expiry is
// moved until they do, as an attacker would.
func (r *commitRig) secretless(t *testing.T, spec rigTx, sender, sponsor Hash, senderKey, sponsorKey ed25519.PrivateKey) []byte {
	t.Helper()

	var pod Hash
	if spec.fn != "" {
		pod = r.pod
	}

	constant := append([]byte{1}, make([]byte, ed25519.SignatureSize-1)...)
	sign := func(key ed25519.PrivateKey, hash Hash) []byte {
		if key == nil {
			return constant
		}
		return ed25519.Sign(key, hash[:])
	}

	const maxGas, attempts = 1000, 500
	for expiry := uint64(1); expiry <= attempts; expiry++ {
		terms := genesis.Sponsorship{FeePayer: sponsor[:], ValidUntil: expiry}
		body := genesis.BuildUnsignedTxBytesSponsored(sender[:], pod, spec.fn, spec.args, spec.reps, maxGas,
			spec.gasCoin, spec.mutable, nil, terms, nil, spec.ops)
		hash := Hash(blake3.Sum256(body))

		builder := flatbuffers.NewBuilder(1024)
		tx := genesis.BuildTxTableSponsored(builder, sender[:], pod, spec.fn, spec.args, spec.reps, maxGas,
			spec.gasCoin, hash, sign(senderKey, hash), spec.mutable, nil, terms, sign(sponsorKey, hash), nil, spec.ops)
		atx := finishRigATX(builder, tx, nil, nil)

		if verifyTxAuthenticity(types.GetRootAsAttestedTransaction(atx, 0).Transaction(nil)) == nil {
			return atx
		}
	}

	t.Fatal("no expiry makes the constant signature verify")
	return nil
}

// TestWeakKey_NobodySpendsForIt gives an object and a coin to a key without a secret,
// the way an object is frozen or a coin burned, then signs for that key. The
// signature verifies, and the transaction must still be refused without a trace.
func TestWeakKey_NobodySpendsForIt(t *testing.T) {
	key, attacker := newAccount(t)
	object, coin, gas := Hash{0xA1}, Hash{0xA2}, Hash{0xA3}
	content := borshBytes("frozen")

	take := genesis.DeclaredOp{Kind: reparentOp, ObjectID: object[:], TargetKind: keyRootKind, Target: attacker[:]}

	attacks := map[string]struct {
		tx   rigTx // tx is the transaction the attacker wants through
		pays bool  // pays makes the weak key the sponsor, instead of the sender
	}{
		"rewrite its object":   {tx: rigTx{fn: "set_object", args: append(bytes.Clone(object[:]), borshBytes("thawed")...), gasCoin: gas[:], mutable: refAt(object, 1)}},
		"spend its coin":       {tx: rigTx{fn: "split", args: splitArgs(40_000, attacker), reps: []uint16{0}, gasCoin: gas[:], mutable: refAt(coin, 1)}},
		"take its object":      {tx: rigTx{gasCoin: gas[:], mutable: refAt(object, 1), ops: []genesis.DeclaredOp{take}}},
		"pay fees in its name": {tx: rigTx{fn: "nothing", gasCoin: coin[:]}, pays: true},
	}
	weakKeys := map[string]Hash{"zero": {}, "one": {1}}

	for name, attack := range attacks {
		for label, weak := range weakKeys {
			t.Run(name+", key "+label, func(t *testing.T) {
				rig := newCommitRig(t, true)
				rig.store(objectBody(object, weak, 1, 0, content))
				rig.fund(coin, weak, 50_000)
				rig.fund(gas, attacker, 100_000)

				atx := rig.secretless(t, attack.tx, weak, attacker, nil, key)
				if attack.pays {
					atx = rig.secretless(t, attack.tx, attacker, weak, key, nil)
				}

				if v := rig.commit(t, atx); v.Success || v.Reason != FailOps {
					t.Fatalf("verdict = %+v, want a malformed transaction", v)
				}

				body := types.GetRootAsObject(rig.st.GetObject(object), 0)
				if !bytes.Equal(body.ContentBytes(), content) || Hash(body.OwnerBytes()) != weak {
					t.Fatal("the object changed")
				}
				for _, id := range []Hash{object, coin, gas} {
					rig.requireInStep(t, id, 1)
				}
				if a, b := rigBalance(t, rig, coin), rigBalance(t, rig, gas); a != 50_000 || b != 100_000 || rig.pooled != 0 {
					t.Fatalf("coins at %d and %d, pool at %d, want nothing moved", a, b, rig.pooled)
				}
			})
		}
	}
}
