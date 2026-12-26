package consensus

import "testing"

// TestRegisterValidator_HostileArgsDoNotStopTheNode commits free registrations
// whose args lie about their own lengths, which every node decodes at commit. The
// node must get through them, admit nobody, and still commit what comes next.
func TestRegisterValidator_HostileArgsDoNotStopTheNode(t *testing.T) {
	hostile, attacker := newAccount(t)
	key, owner := newAccount(t)
	coin, gas := Hash{0xC1}, Hash{0xC2}

	rig := newCommitRig(t, true)
	rig.fund(coin, owner, 500_000)
	rig.fund(gas, owner, 500_000)

	for _, args := range [][]byte{
		nil,
		{0xFF, 0xFF, 0xFF, 0xFF},
		{0xFC, 0xFF, 0xFF, 0xFF},
		{0, 0, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF},
		{0, 0, 0, 0, 0, 0, 0, 0, 0xF8, 0xFF, 0xFF, 0xFF},
		{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xF0, 0xFF, 0xFF, 0xFF},
	} {
		verdict := rig.commit(t, rig.sign(rigTx{key: hostile, fn: "register_validator", args: args, reps: []uint16{0}}))
		if verdict.Success || verdict.Reason != FailAuth {
			t.Fatalf("args %x: want a refused registration, got %+v", args, verdict)
		}
	}

	if rig.dag.validators.Contains(attacker) || rig.dag.committedMembers[attacker] {
		t.Fatal("a refused registration admitted its sender to the validator set")
	}

	verdict := rig.commit(t, rig.sign(rigTx{key: key, fn: "split", args: splitArgs(1000, owner), reps: []uint16{0},
		gasCoin: gas[:], mutable: refAt(coin, rig.bodyVersion(t, coin))}))
	if !verdict.Success {
		t.Fatalf("an ordinary transaction no longer commits: %+v", verdict)
	}
}
