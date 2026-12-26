package consensus

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// registered registers key as a validator, which costs nothing.
func (r *commitRig) registered(t *testing.T, spec rigTx) {
	t.Helper()

	spec.fn, spec.args, spec.reps = "register_validator", registrationArgs(t, spec.key), []uint16{0}
	if v := r.commit(t, r.sign(spec)); !v.Success {
		t.Fatalf("registration refused: %+v", v)
	}
}

// registrationArgs encodes what an honest validator registers: an address, and its
// BLS key with the proof it holds it.
func registrationArgs(t *testing.T, key ed25519.PrivateKey) []byte {
	t.Helper()

	sender := Hash(key.Public().(ed25519.PublicKey))
	bls := testRegistrationBLSKey(t, sender)

	return encodeRegisterValidatorArgsBorsh([]byte("127.0.0.1:9000"), bls.PublicKeyBytes(), bls.ProveKeyPossession(sender))
}

// created commits a transaction expected to create one object and returns its ID.
func (r *commitRig) created(t *testing.T, spec rigTx) Hash {
	t.Helper()

	var id Hash
	r.st.SetOnObjectCreated(func(oid [32]byte, v uint64, rep uint16, fees uint64, kind byte, parent, contentHash [32]byte) {
		id = oid
		r.dag.TrackObject(oid, v, rep, fees, kind, parent, contentHash)
	})

	if v := r.commit(t, r.sign(spec)); !v.Success {
		t.Fatalf("%s refused: %+v", spec.fn, v)
	}

	return id
}

// balance reads the eight bytes a coin keeps its balance in, whatever the object is.
func (r *commitRig) balance(id Hash) uint64 {
	content := types.GetRootAsObject(r.st.GetObject(id), 0).ContentBytes()
	if len(content) < 8 {
		return 0
	}

	return binary.LittleEndian.Uint64(content)
}

// createObjectArgs encodes the system pod's create_object arguments.
func createObjectArgs(owner Hash, replication uint16, metadata []byte) []byte {
	args := append([]byte{}, owner[:]...)
	args = binary.LittleEndian.AppendUint16(args, replication)
	args = binary.LittleEndian.AppendUint32(args, uint32(len(metadata)))

	return append(args, metadata...)
}

// setObjectArgs encodes the system pod's set_object arguments.
func setObjectArgs(id Hash, content []byte) []byte {
	args := append([]byte{}, id[:]...)
	args = binary.LittleEndian.AppendUint32(args, uint32(len(content)))

	return append(args, content...)
}

// amountArgs encodes a bare amount, the arguments of bond and unbond.
func amountArgs(amount uint64) []byte {
	return binary.LittleEndian.AppendUint64(nil, amount)
}

// delegateArgs encodes the arguments of delegate.
func delegateArgs(validator Hash, amount uint64) []byte {
	return binary.LittleEndian.AppendUint64(append([]byte{}, validator[:]...), amount)
}

// objectWithContent builds a plain object at version one.
func objectWithContent(id, owner Hash, replication uint16, content []byte) []byte {
	obj := types.ObjectT{Id: id[:], Version: 1, Owner: owner[:], Replication: replication, Content: content}

	return obj.Encode()
}

// plain is a four-byte application object: eight bytes once serialized, exactly a
// coin's length, and an enormous number when read as one.
var plain = []byte{4, 0, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF}

// forged is an amount no honest account here comes near.
const forged = 1 << 60

// A plain object is not money: nothing that takes a coin takes it.
func TestFakeMoney_PlainObjectIsNotACoin(t *testing.T) {
	key, owner := newAccount(t)
	fake, gas, good := Hash{0xA1}, Hash{0xA2}, Hash{0xA3}

	setup := func(t *testing.T) *commitRig {
		rig := newCommitRig(t, true)
		rig.fund(gas, owner, 100_000)
		rig.fund(good, owner, 100_000)
		rig.registered(t, rigTx{key: key})
		rig.store(objectWithContent(fake, owner, 0, plain))
		return rig
	}

	t.Run("created_by_the_system_pod", func(t *testing.T) {
		rig := setup(t)
		id := rig.created(t, rigTx{key: key, fn: "create_object", args: createObjectArgs(owner, 0, plain[4:]), reps: []uint16{0}, gasCoin: gas[:]})
		rig.commit(t, rig.sign(rigTx{key: key, fn: "bond", args: amountArgs(forged), gasCoin: gas[:], mutable: refAt(id, 0)}))
		if got := rig.dag.validators.Get(owner).SelfStake; got != 0 {
			t.Fatalf("bonded %d from an object", got)
		}
	})

	t.Run("bond", func(t *testing.T) {
		rig := setup(t)
		rig.commit(t, rig.sign(rigTx{key: key, fn: "bond", args: amountArgs(forged), gasCoin: gas[:], mutable: refAt(fake, 1)}))
		if got := rig.dag.validators.Get(owner).SelfStake; got != 0 {
			t.Fatalf("bonded %d from an object", got)
		}
	})

	t.Run("delegate", func(t *testing.T) {
		rig := setup(t)
		rig.commit(t, rig.sign(rigTx{key: key, fn: "delegate", args: delegateArgs(owner, forged), gasCoin: gas[:], mutable: refAt(fake, 1)}))
		if got := rig.dag.validators.Get(owner).DelegatedTotal; got != 0 {
			t.Fatalf("delegated %d from an object", got)
		}
	})

	t.Run("gas", func(t *testing.T) {
		rig := setup(t)
		v := rig.commit(t, rig.sign(rigTx{key: key, fn: "split", args: splitArgs(1, owner), reps: []uint16{0}, gasCoin: fake[:], mutable: refAt(good, 1)}))
		if v.Success {
			t.Fatal("an object paid the fee")
		}
	})

	t.Run("split", func(t *testing.T) {
		rig := setup(t)
		v := rig.commit(t, rig.sign(rigTx{key: key, fn: "split", args: splitArgs(forged, owner), reps: []uint16{0}, gasCoin: gas[:], mutable: refAt(fake, 1)}))
		if v.Success {
			t.Fatal("an object was split into a coin")
		}
	})

	t.Run("merge", func(t *testing.T) {
		rig := setup(t)
		v := rig.commit(t, rig.sign(rigTx{key: key, fn: "merge", gasCoin: gas[:], mutable: append(refAt(good, 1), refAt(fake, 1)...)}))
		if v.Success || rig.balance(good) != 100_000 {
			t.Fatalf("an object was merged into a coin: balance %d", rig.balance(good))
		}
	})

	t.Run("unbond", func(t *testing.T) {
		rig := setup(t)
		rig.commit(t, rig.sign(rigTx{key: key, fn: "bond", args: amountArgs(50_000), gasCoin: gas[:], mutable: refAt(good, 1)}))
		rig.commit(t, rig.sign(rigTx{key: key, fn: "unbond", args: amountArgs(50_000), gasCoin: gas[:], mutable: refAt(fake, 1)}))
		if got := rig.dag.validators.Get(owner).SelfStake; got != 50_000 {
			t.Fatalf("stake %d: the unbonded amount went into an object", got)
		}
	})

	t.Run("undelegate", func(t *testing.T) {
		rig := setup(t)
		rig.commit(t, rig.sign(rigTx{key: key, fn: "delegate", args: delegateArgs(owner, 50_000), gasCoin: gas[:], mutable: refAt(good, 1)}))
		rig.commit(t, rig.sign(rigTx{key: key, fn: "undelegate", args: owner[:], gasCoin: gas[:], mutable: refAt(fake, 1)}))
		if got := rig.dag.validators.Get(owner).DelegatedTotal; got != 50_000 {
			t.Fatalf("delegated %d: the withdrawn amount went into an object", got)
		}
	})

	t.Run("reward", func(t *testing.T) {
		rig := setup(t)
		if err := creditCoin(rig.st, fake, 10); err == nil {
			t.Fatal("a reward was credited to an object")
		}
	})
}

// A coin's bytes are not an application's to rewrite.
func TestFakeMoney_SetObjectOnACoin(t *testing.T) {
	key, owner := newAccount(t)
	coin, gas := Hash{0xB1}, Hash{0xB2}
	rig := newCommitRig(t, true)
	rig.fund(coin, owner, 100_000)
	rig.fund(gas, owner, 100_000)

	small := rig.created(t, rigTx{key: key, fn: "split", args: splitArgs(4, owner), reps: []uint16{0}, gasCoin: gas[:], mutable: refAt(coin, 1)})
	v := rig.commit(t, rig.sign(rigTx{key: key, fn: "set_object", args: setObjectArgs(small, plain[4:]), gasCoin: gas[:], mutable: refAt(small, 0)}))
	if got := rig.balance(small); v.Success || got != 4 {
		t.Fatalf("a coin of 4 now holds %d", got)
	}
}

// A stake position is a claim on stake, not a coin.
func TestFakeMoney_DelegationPositionIsNotACoin(t *testing.T) {
	key, owner := newAccount(t)
	coin, gas := Hash{0xC1}, Hash{0xC2}
	pos := DelegationID(owner, owner)

	setup := func(t *testing.T) *commitRig {
		rig := newCommitRig(t, true)
		rig.fund(coin, owner, 100_000)
		rig.fund(gas, owner, 100_000)
		rig.registered(t, rigTx{key: key})
		rig.commit(t, rig.sign(rigTx{key: key, fn: "delegate", args: delegateArgs(owner, 10), gasCoin: gas[:], mutable: refAt(coin, 1)}))
		if rig.st.GetObject(pos) == nil {
			t.Fatal("no position")
		}
		return rig
	}

	t.Run("gas", func(t *testing.T) {
		rig := setup(t)
		v := rig.commit(t, rig.sign(rigTx{key: key, fn: "split", args: splitArgs(1, owner), reps: []uint16{0}, gasCoin: pos[:], mutable: refAt(coin, 2)}))
		if v.Success {
			t.Fatal("a position paid the fee")
		}
	})

	t.Run("bond", func(t *testing.T) {
		rig := setup(t)
		rig.commit(t, rig.sign(rigTx{key: key, fn: "bond", args: amountArgs(1 << 40), gasCoin: gas[:], mutable: refAt(pos, 0)}))
		if got := rig.dag.validators.Get(owner).SelfStake; got != 0 {
			t.Fatalf("bonded %d from a position of 10", got)
		}
	})
}

// The object a free registration creates is not a coin either.
func TestFakeMoney_ValidatorObjectIsNotACoin(t *testing.T) {
	key, owner := newAccount(t)
	rig := newCommitRig(t, true)
	id := rig.created(t, rigTx{key: key, fn: "register_validator", args: registrationArgs(t, key), reps: []uint16{0}})
	have := rig.balance(id)

	good := Hash{0xD1}
	rig.fund(good, owner, 100_000)
	rig.commit(t, rig.sign(rigTx{key: key, fn: "bond", args: amountArgs(have / 2), gasCoin: good[:], mutable: refAt(id, 0)}))
	if got := rig.dag.validators.Get(owner).SelfStake; got != 0 {
		t.Fatalf("bonded %d from the object of a free registration", got)
	}
}

// attack sends a transaction through the commit path, then straight to the executor.
// Consensus refuses some of these on their wrapper or their references, before any pod
// runs. The checks on a pod's output must hold without that help, for the reason given.
func (r *commitRig) attack(t *testing.T, spec rigTx, refusal string) {
	t.Helper()

	atx := r.sign(spec)
	r.commit(t, atx)

	if err := r.st.Execute(atx); err == nil || !strings.Contains(err.Error(), refusal) {
		t.Fatalf("the executor answers %v, want a refusal saying %q", err, refusal)
	}
}

// The same coin listed twice is one coin.
func TestFakeMoney_MergeCountsACoinOnce(t *testing.T) {
	key, owner := newAccount(t)
	dst, src, gas := Hash{0xE1}, Hash{0xE2}, Hash{0xE3}
	rig := newCommitRig(t, true)
	rig.fund(dst, owner, 10)
	rig.fund(src, owner, 1_000)
	rig.fund(gas, owner, 100_000)

	refs := append(refAt(dst, 1), append(refAt(src, 1), refAt(src, 1)...)...)
	rig.attack(t, rigTx{key: key, fn: "merge", gasCoin: gas[:], mutable: refs}, "appears twice")
	if total := rig.balance(dst) + rig.balance(src); total != 1_010 {
		t.Fatalf("1010 before the merge, %d after", total)
	}
}

// A pod may only change what the transaction declares it changes, because that is
// the only list whose ownership is checked.
func TestFakeMoney_UndeclaredObjectIsOutOfReach(t *testing.T) {
	key, attacker := newAccount(t)
	_, victim := newAccount(t)
	mine, gas, theirs := Hash{0xF1}, Hash{0xF2}, Hash{0xF3}

	t.Run("coin", func(t *testing.T) {
		rig := newCommitRig(t, true)
		rig.fund(mine, attacker, 10)
		rig.fund(gas, attacker, 100_000)
		rig.fund(theirs, victim, 5_000)

		rig.attack(t, rigTx{key: key, fn: "merge", gasCoin: gas[:], mutable: refAt(mine, 1),
			objects: [][]byte{rig.st.GetObject(mine), rig.st.GetObject(theirs)}}, "not a mutable reference")
		if got := rig.balance(theirs); got != 5_000 {
			t.Fatalf("the victim's coin went from 5000 to %d, the attacker's holds %d", got, rig.balance(mine))
		}
	})

	t.Run("object", func(t *testing.T) {
		rig := newCommitRig(t, true)
		rig.fund(mine, attacker, 10)
		rig.fund(gas, attacker, 100_000)
		body := objectWithContent(theirs, victim, 3, []byte{4, 0, 0, 0, 'g', 'o', 'o', 'd'})
		rig.store(body)

		// Reading the object is anyone's right, and hands it to the pod.
		rig.attack(t, rigTx{key: key, fn: "set_object", args: setObjectArgs(theirs, []byte("evil")), gasCoin: gas[:],
			mutable: refAt(mine, 1), read: refAt(theirs, 1), objects: [][]byte{body}}, "not a mutable reference")
		if got := types.GetRootAsObject(rig.st.GetObject(theirs), 0).ContentBytes(); !bytes.HasSuffix(got, []byte("good")) {
			t.Fatalf("the victim's object now reads %q", got)
		}
	})
}

// A name is public: it tells anyone where an object is, and gives nobody the right
// to rewrite it.
func TestNamedObjectIsStillItsOwners(t *testing.T) {
	key, attacker := newAccount(t)
	_, victim := newAccount(t)
	gas, mine, theirs := Hash{0xF4}, Hash{0xF6}, Hash{0xF5}

	for name, replication := range map[string]uint16{"singleton": 0, "replicated": 3} {
		t.Run(name, func(t *testing.T) {
			rig := newCommitRig(t, true)
			rig.fund(gas, attacker, 100_000)
			body := objectWithContent(theirs, victim, replication, []byte{4, 0, 0, 0, 'g', 'o', 'o', 'd'})
			rig.store(body)
			rig.st.SetDomainLeaf("victim.app", theirs, victim, 5)

			// The attacker's own coin is what makes every node execute the call.
			rig.fund(mine, attacker, 10)

			rig.attack(t, rigTx{key: key, fn: "set_object", args: setObjectArgs(theirs, []byte("evil")), gasCoin: gas[:], read: refAt(theirs, 1),
				mutable: append(refAt(mine, 1), genesis.ObjectRefData{Domain: "victim.app"}), objects: [][]byte{body}}, "not a mutable reference")
			if got := types.GetRootAsObject(rig.st.GetObject(theirs), 0).ContentBytes(); !bytes.HasSuffix(got, []byte("good")) {
				t.Fatalf("the victim's object now reads %q", got)
			}
		})
	}
}

// A deposit is refunded for what was paid, not for what the pod chose to create.
func TestFakeMoney_DepositMatchesWhatWasPaid(t *testing.T) {
	key, owner := newAccount(t)
	gas := Hash{0x91}
	rig := newCommitRig(t, true)
	rig.fund(gas, owner, 1_000_000)
	for i := byte(1); i <= 97; i++ {
		rig.dag.validators.Add(Hash{0x77, i}, "", [48]byte{})
	}
	rig.st.SetValidatorCount(rig.dag.validators.Len)

	var id Hash
	rig.st.SetOnObjectCreated(func(oid [32]byte, v uint64, rep uint16, fees uint64, kind byte, parent, contentHash [32]byte) {
		id = oid
		rig.dag.TrackObject(oid, v, rep, fees, kind, parent, contentHash)
	})
	before := rig.balance(gas)
	split := rig.dag.executeTx(types.GetRootAsAttestedTransaction(rig.sign(rigTx{key: key, fn: "create_object",
		args: createObjectArgs(owner, 0, []byte("x")), reps: []uint16{10}, gasCoin: gas[:]}), 0), 1, Hash{}, nil, Hash{})
	<-rig.dag.Committed()

	paid := before - rig.balance(gas) - split.Epoch
	if locked := rig.dag.tracker.getFees(id); locked > paid {
		t.Fatalf("paid a deposit of %d, locked %d", paid, locked)
	}
}

// A coin cannot be destroyed by the transaction it pays for, even when the fee leaves
// nothing in it: the deposit of the deletion would be refunded to a coin that is gone.
func TestFakeMoney_GasCoinIsNotDeletable(t *testing.T) {
	key, owner := newAccount(t)
	coin := Hash{0x83}
	spec := rigTx{key: key, gasCoin: coin[:], mutable: refAt(coin, 1), ops: []genesis.DeclaredOp{{Kind: deleteOp, ObjectID: coin[:]}}}

	// A first node says what the transaction costs, so that the second one's coin
	// holds exactly that.
	rich := newCommitRig(t, true)
	rich.fund(coin, owner, 1_000_000)
	rich.commit(t, rich.sign(spec))
	fee := 1_000_000 - rich.balance(coin)

	rig := newCommitRig(t, true)
	rig.fund(coin, owner, fee)
	if v := rig.commit(t, rig.sign(spec)); v.Success {
		t.Fatal("the transaction deleted the coin that paid for it")
	}
	if rig.st.GetObject(coin) == nil || rig.balance(coin) != 0 {
		t.Fatal("the coin is gone, or did not pay")
	}
}

// Destroying a coin cannot make its balance vanish from the books.
func TestFakeMoney_FundedCoinIsNotDeletable(t *testing.T) {
	key, owner := newAccount(t)
	coin, gas := Hash{0x81}, Hash{0x82}

	setup := func(t *testing.T) *commitRig {
		rig := newCommitRig(t, true)
		rig.fund(coin, owner, 5_000)
		rig.fund(gas, owner, 100_000)
		return rig
	}

	t.Run("declared_operation", func(t *testing.T) {
		rig := setup(t)
		rig.commit(t, rig.sign(rigTx{key: key, gasCoin: gas[:], mutable: refAt(coin, 1), ops: []genesis.DeclaredOp{{Kind: deleteOp, ObjectID: coin[:]}}}))
		if total := rig.st.CoinsTotal(); rig.st.GetObject(coin) == nil && total != rig.balance(gas) {
			t.Fatalf("the counter says %d, the coins hold %d", total, rig.balance(gas))
		}
	})

	t.Run("pod_call", func(t *testing.T) {
		rig := setup(t)
		rig.commit(t, rig.sign(rigTx{key: key, fn: "split", args: splitArgs(1, owner), reps: []uint16{0}, gasCoin: gas[:], mutable: refAt(coin, 1), deleted: coin[:]}))
		if rig.st.GetObject(coin) == nil {
			t.Fatal("a coin of 4999 was dropped with its balance")
		}
	})
}

// Only a real position earns a delegator's share.
func TestFakeMoney_ObjectShapedLikeAPosition(t *testing.T) {
	_, owner := newAccount(t)
	rig := newCommitRig(t, true)

	metadata := append([]byte{}, bytes.Repeat([]byte{7}, 28)...)
	metadata = binary.LittleEndian.AppendUint64(metadata, forged)
	content := append(binary.LittleEndian.AppendUint32(nil, uint32(len(metadata))), metadata...)
	rig.store(objectWithContent(Hash{0x71}, owner, 0, content))

	if got := rig.st.DelegationsFor(Hash(content[:32])); len(got) != 0 {
		t.Fatalf("an object counts as a delegation of %d", got[0].Amount)
	}
}

// Delegating twice to one validator keeps both amounts.
func TestDelegate_TwiceKeepsBoth(t *testing.T) {
	key, owner := newAccount(t)
	coin, gas := Hash{0x61}, Hash{0x62}
	rig := newCommitRig(t, true)
	rig.fund(coin, owner, 100_000)
	rig.fund(gas, owner, 100_000)
	rig.registered(t, rigTx{key: key})

	rig.commit(t, rig.sign(rigTx{key: key, fn: "delegate", args: delegateArgs(owner, 30_000), gasCoin: gas[:], mutable: refAt(coin, 1)}))
	rig.commit(t, rig.sign(rigTx{key: key, fn: "delegate", args: delegateArgs(owner, 10), gasCoin: gas[:], mutable: refAt(coin, 2)}))
	amount, _ := rig.dag.readDelegationAmount(DelegationID(owner, owner), owner)
	if total := rig.dag.validators.Get(owner).DelegatedTotal; amount != total {
		t.Fatalf("bonded %d, withdrawable %d", total, amount)
	}
}

// Withdrawn stake goes back to a coin or stays bonded. An object only its holders
// store would be credited by them alone: they would lower the stake, the other nodes
// would not, and the two halves of the network would no longer weigh votes alike.
func TestFakeMoney_StakeReturnsOnlyToACoin(t *testing.T) {
	key, owner := newAccount(t)
	gas, coin, target := Hash{0x81}, Hash{0x82}, Hash{0x83}

	withdrawals := map[string]struct {
		stake, withdraw rigTx // stake locks the amount, withdraw takes it back
	}{
		"unbond":     {rigTx{fn: "bond", args: amountArgs(20_000)}, rigTx{fn: "unbond", args: amountArgs(20_000)}},
		"undelegate": {rigTx{fn: "delegate", args: delegateArgs(owner, 20_000)}, rigTx{fn: "undelegate", args: owner[:]}},
	}
	targets := map[string]types.ObjectKind{
		"an object shaped like a coin": types.ObjectKindObject,
		"a replicated coin":            types.ObjectKindCoin,
	}

	for name, w := range withdrawals {
		for shape, kind := range targets {
			for _, holds := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s to %s, holder=%v", name, shape, holds), func(t *testing.T) {
					rig := newCommitRig(t, holds)
					rig.fund(gas, owner, 100_000)
					rig.fund(coin, owner, 50_000)
					rig.registered(t, rigTx{key: key})

					obj := types.ObjectT{Id: target[:], Version: 1, Owner: owner[:], Replication: 3, Kind: kind, Content: types.CoinContent(7)}
					body := obj.Encode()
					rig.dag.TrackObject(target, 1, 3, 0, keyRootKind, owner, [32]byte{})
					if holds {
						rig.st.SetObject(body)
					}

					send := func(tx rigTx, id Hash, version uint64) CommittedTx {
						tx.key, tx.gasCoin, tx.mutable = key, gas[:], refAt(id, version)
						return rig.commit(t, rig.sign(tx))
					}
					if v := send(w.stake, coin, 1); !v.Success {
						t.Fatalf("staking refused: %+v", v)
					}

					astray := w.withdraw
					astray.objects = [][]byte{body}
					if v := send(astray, target, 1); v.Success || v.Reason != FailStake {
						t.Fatalf("verdict = %+v, want a refused stake operation", v)
					}
					if info := rig.dag.validators.Get(owner); info.SelfStake+info.DelegatedTotal != 20_000 {
						t.Fatalf("staked %d, want 20000 untouched", info.SelfStake+info.DelegatedTotal)
					}
					if holds && rig.balance(target) != 7 {
						t.Fatalf("the object was credited: %d", rig.balance(target))
					}

					if v := send(w.withdraw, coin, 2); !v.Success || rig.balance(coin) != 50_000 {
						t.Fatalf("verdict = %+v, coin = %d, want the whole stake back", v, rig.balance(coin))
					}
				})
			}
		}
	}
}
