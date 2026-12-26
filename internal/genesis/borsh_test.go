package genesis

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// TestEncodeDecodeRegisterValidatorRewardCoin round-trips the optional
// reward-coin designation through EncodeRegisterValidatorArgs and
// DecodeRegisterValidatorRewardCoin, alongside the quic address, the BLS key and
// its proof of possession.
func TestEncodeDecodeRegisterValidatorRewardCoin(t *testing.T) {
	quicAddr := []byte("quic://x:1")
	bls := []byte{0xAA, 0xBB, 0xCC}
	pop := []byte{0xDD, 0xEE}
	rewardCoin := [32]byte{0x01, 0x02, 0x03}

	data := EncodeRegisterValidatorArgs(quicAddr, bls, pop, rewardCoin)

	got, ok := DecodeRegisterValidatorRewardCoin(data)
	if !ok {
		t.Fatal("expected a reward coin designation")
	}
	if got != rewardCoin {
		t.Errorf("reward coin = %x, want %x", got, rewardCoin)
	}

	gotQUIC, gotBLS, gotPoP, _ := DecodeRegisterValidatorArgs(data)
	if gotQUIC != string(quicAddr) {
		t.Errorf("quic addr = %q, want %q", gotQUIC, quicAddr)
	}
	if string(gotBLS) != string(bls) {
		t.Errorf("bls pubkey = %x, want %x", gotBLS, bls)
	}
	if string(gotPoP) != string(pop) {
		t.Errorf("bls pop = %x, want %x", gotPoP, pop)
	}
}

// TestEncodeRegisterValidatorArgs_ZeroRewardCoinOmitsField verifies that a zero
// rewardCoin omits the trailing field entirely rather than encoding 32 zero
// bytes, so DecodeRegisterValidatorRewardCoin reports ok=false, distinguishing
// "no designation" from "designated the zero coin".
func TestEncodeRegisterValidatorArgs_ZeroRewardCoinOmitsField(t *testing.T) {
	quicAddr := []byte("quic://x:1")
	bls := []byte{0xAA}
	pop := []byte{0xBB}

	data := EncodeRegisterValidatorArgs(quicAddr, bls, pop, [32]byte{})

	if _, ok := DecodeRegisterValidatorRewardCoin(data); ok {
		t.Fatal("expected ok=false: a zero reward coin must omit the field")
	}

	want := encodeRegisterValidatorArgs(quicAddr, bls, pop)
	if string(data) != string(want) {
		t.Error("zero-reward-coin encoding diverges from the proof-carrying encoding without a reward coin")
	}
}

// TestDecodeRegisterValidatorArgs_AbsentProof checks that args stopping after the
// BLS key decode with a nil proof rather than borrowing bytes from another field:
// the commit path refuses such a registration, so the absence must be visible.
func TestDecodeRegisterValidatorArgs_AbsentProof(t *testing.T) {
	quicAddr := []byte("quic://x:1")
	bls := []byte{0xAA, 0xBB}

	data := EncodeRegisterValidatorArgs(quicAddr, bls, nil, [32]byte{})

	gotQUIC, gotBLS, gotPoP, ok := DecodeRegisterValidatorArgs(data)
	if !ok {
		t.Error("args with an empty proof are well-formed")
	}
	if gotQUIC != string(quicAddr) || string(gotBLS) != string(bls) {
		t.Fatalf("address/key decoding broke: addr=%q key=%x", gotQUIC, gotBLS)
	}
	if len(gotPoP) != 0 {
		t.Errorf("bls pop = %x, want none", gotPoP)
	}
}

// TestDecodeRegisterValidatorArgs_HostileLengths feeds the decoder length prefixes
// that lie about what follows, in every field. The args reach it from committed
// transactions anyone can submit, so a length the data does not back must read as
// an absent field: a panic here would stop every node on the network.
func TestDecodeRegisterValidatorArgs_HostileLengths(t *testing.T) {
	addr, key, proof := []byte("127.0.0.1:9000"), bytes.Repeat([]byte{1}, 48), bytes.Repeat([]byte{2}, 96)

	prefixes := map[string][]byte{
		"address":     nil,
		"key":         encodeRegisterValidatorArgs(addr, nil, nil)[:4+len(addr)],
		"proof":       encodeRegisterValidatorArgs(addr, key, nil)[:4+len(addr)+4+len(key)],
		"reward coin": encodeRegisterValidatorArgs(addr, key, proof),
	}

	for field, prefix := range prefixes {
		for back := uint32(1); back <= 200; back++ {
			args := binary.LittleEndian.AppendUint32(bytes.Clone(prefix), -back)

			for _, trailing := range [][]byte{nil, {0xFF}, bytes.Repeat([]byte{0xFF}, 64)} {
				data := append(bytes.Clone(args), trailing...)

				gotAddr, gotKey, gotProof, wellFormed := DecodeRegisterValidatorArgs(data)
				if wellFormed {
					t.Fatalf("%s: length %d passes for well-formed args", field, -back)
				}

				if _, ok := DecodeRegisterValidatorRewardCoin(data); ok {
					t.Fatalf("%s: length %d decoded as a reward coin", field, -back)
				}

				if field == "address" && gotAddr != "" || field == "key" && gotKey != nil || field == "proof" && gotProof != nil {
					t.Fatalf("%s: length %d was honored without the bytes behind it", field, -back)
				}
			}
		}
	}
}

// TestDecodeRegisterValidatorArgs_EveryTruncation cuts valid args at every byte.
// Each cut must decode the fields that are whole and drop the rest, and only the
// two complete forms, without and with a reward coin, are well-formed.
func TestDecodeRegisterValidatorArgs_EveryTruncation(t *testing.T) {
	addr, key, proof := []byte("127.0.0.1:9000"), bytes.Repeat([]byte{1}, 48), bytes.Repeat([]byte{2}, 96)
	data := EncodeRegisterValidatorArgs(addr, key, proof, [32]byte{3})

	addrEnd := 4 + len(addr)
	keyEnd := addrEnd + 4 + len(key)
	proofEnd := keyEnd + 4 + len(proof)

	for cut := 0; cut <= len(data); cut++ {
		gotAddr, gotKey, gotProof, wellFormed := DecodeRegisterValidatorArgs(data[:cut])
		_, gotCoin := DecodeRegisterValidatorRewardCoin(data[:cut])

		if wellFormed != (cut == proofEnd || cut == len(data)) {
			t.Fatalf("cut at %d of %d: well-formed = %v", cut, len(data), wellFormed)
		}

		if (gotAddr != "") != (cut >= addrEnd) || (gotKey != nil) != (cut >= keyEnd) ||
			(gotProof != nil) != (cut >= proofEnd) || gotCoin != (cut == len(data)) {
			t.Fatalf("cut at %d of %d: address %q, key %d bytes, proof %d bytes, reward coin %v",
				cut, len(data), gotAddr, len(gotKey), len(gotProof), gotCoin)
		}
	}
}

// TestDecodeRegisterValidatorArgs_TrailingBytesAreMalformed checks nothing may follow
// the fields but one whole reward coin: the pod refuses anything else.
func TestDecodeRegisterValidatorArgs_TrailingBytesAreMalformed(t *testing.T) {
	plain := encodeRegisterValidatorArgs([]byte("127.0.0.1:9000"), nil, nil)

	for name, trailing := range map[string][]byte{
		"one byte":          {0},
		"empty coin":        {0, 0, 0, 0},
		"short coin":        append([]byte{31, 0, 0, 0}, make([]byte, 31)...),
		"byte after a coin": append([]byte{32, 0, 0, 0}, make([]byte, 33)...),
	} {
		if _, _, _, ok := DecodeRegisterValidatorArgs(append(bytes.Clone(plain), trailing...)); ok {
			t.Errorf("%s: passes for well-formed args", name)
		}
	}
}
