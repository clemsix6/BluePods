package consensus

import (
	"encoding/binary"
	"strings"
	"testing"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// forgedRecord is an address holding, past its first bytes, the persisted record of a
// validator nobody registered. Its length wraps to zero in the field it is stored
// under, so a node reading its validators back would take the address for the records
// that follow.
func forgedRecord(ghost Hash, stake uint64) string {
	record := make([]byte, 32) // the hostile validator's reward coin
	record = append(record, ghost[:]...)
	record = append(record, make([]byte, blsKeyLen)...)
	record = binary.BigEndian.AppendUint64(record, stake)

	addr := make([]byte, 1<<16)
	copy(addr, record)

	return string(addr)
}

// TestRegisterValidator_Bounds verifies who may join. Whatever is refused leaves no
// trace, an honest validator still joins next, and a node that restarts reads back
// exactly the validators that registered.
func TestRegisterValidator_Bounds(t *testing.T) {
	const honestAddr = "10.0.0.1:9000"
	ghost := Hash{0xEE, 0xEE}
	nullKey := make([]byte, blsKeyLen)

	cases := map[string]struct {
		addr   string   // addr is the address registered
		noKey  bool     // noKey registers without a BLS key
		key    []byte   // key replaces the sender's own BLS key, under the same proof
		reps   []uint16 // reps replaces the declared creations, one singleton
		reason string   // reason is the refusal expected, empty when the validator joins
	}{
		"ordinary address":          {addr: honestAddr},
		"one byte":                  {addr: "x"},
		"longest address":           {addr: strings.Repeat("a", genesis.MaxAddressLength)},
		"one byte too long":         {addr: strings.Repeat("a", genesis.MaxAddressLength+1), reason: reasonMalformedArgs},
		"no address":                {addr: "", reason: reasonMalformedArgs},
		"forged validator records":  {addr: forgedRecord(ghost, 1<<40), reason: reasonMalformedArgs},
		"no key":                    {addr: honestAddr, noKey: true, reason: reasonBLSPoPInvalid},
		"null key":                  {addr: honestAddr, key: nullKey, reason: reasonBLSPoPInvalid},
		"point at infinity as key":  {addr: honestAddr, key: append([]byte{0xC0}, nullKey[1:]...), reason: reasonBLSPoPInvalid},
		"key shorter than it is":    {addr: honestAddr, key: nullKey[:47], reason: reasonBLSPoPInvalid},
		"nothing but empty lengths": {addr: "", noKey: true, reason: reasonMalformedArgs},
		"replicated creation":       {addr: honestAddr, reps: []uint16{5}, reason: reasonMalformedArgs},
		"one creation too many":     {addr: honestAddr, reps: []uint16{0, 0}, reason: reasonMalformedArgs},
		"no creation":               {addr: honestAddr, reps: []uint16{}, reason: reasonMalformedArgs},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newCommitRig(t, true)
			want := make(map[Hash]readBack)
			for _, v := range rig.dag.validators.All() {
				want[v.Pubkey] = readBack{addr: v.QUICAddr, stake: v.SelfStake}
			}

			sender, senderID := newAccount(t)
			honest, honestID := newAccount(t)

			own := testRegistrationBLSKey(t, senderID)
			key, proof := own.PublicKeyBytes(), own.ProveKeyPossession(senderID)
			if c.key != nil {
				key = c.key
			}
			if c.noKey {
				key, proof = nil, nil
			}

			reps := []uint16{0}
			if c.reps != nil {
				reps = c.reps
			}

			register := rigTx{key: sender, fn: "register_validator", reps: reps,
				args: encodeRegisterValidatorArgsBorsh([]byte(c.addr), key, proof)}
			atx := rig.sign(register)
			verdict := rig.commit(t, atx)

			joins := c.reason == ""
			if verdict.Success != joins || (!joins && verdict.Reason != FailAuth) {
				t.Fatalf("verdict = %+v, want joined=%v", verdict, joins)
			}
			if !joins {
				tx := types.GetRootAsAttestedTransaction(atx, 0).Transaction(nil)
				if got := rig.dag.handleRegisterValidator(tx); got != c.reason {
					t.Fatalf("refused as %q, want %q", got, c.reason)
				}
			}
			if rig.dag.committedMembers[senderID] != joins {
				t.Fatalf("committed member = %v, want %v", !joins, joins)
			}

			next := testRegistrationBLSKey(t, honestID)
			register = rigTx{key: honest, fn: "register_validator", reps: []uint16{0},
				args: encodeRegisterValidatorArgsBorsh([]byte(honestAddr), next.PublicKeyBytes(), next.ProveKeyPossession(honestID))}
			if v := rig.commit(t, rig.sign(register)); !v.Success {
				t.Fatalf("an honest validator no longer joins: %+v", v)
			}

			want[honestID] = readBack{addr: honestAddr}
			if joins {
				want[senderID] = readBack{addr: c.addr}
			}
			requireReadBack(t, rig, want)
		})
	}
}

// readBack is what a restarting node must read back of one validator.
type readBack struct {
	addr  string // addr is its network address
	stake uint64 // stake is its self-stake, zero for one that only registered
}

// requireReadBack checks the validators a restarting node reads back are exactly
// want, by identity, address and stake.
func requireReadBack(t *testing.T, rig *commitRig, want map[Hash]readBack) {
	t.Helper()

	back := decodeLiveValidators(encodeLiveValidators(rig.dag.validators))
	if len(back) != len(want) {
		t.Fatalf("%d validators read back, want %d", len(back), len(want))
	}

	for _, v := range back {
		if w, ok := want[v.Pubkey]; !ok || w != (readBack{addr: v.QUICAddr, stake: v.SelfStake}) {
			t.Fatalf("read back %x at %d bytes of address with stake %d", v.Pubkey[:4], len(v.QUICAddr), v.SelfStake)
		}
	}
}
