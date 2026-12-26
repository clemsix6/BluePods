package network

import (
	"encoding/binary"
	"testing"

	"BluePods/test/fuzzguard"
)

// decoders are every decoder this package runs on bytes received from a peer, a
// client or a node. Each one refuses a message whose tag is not its own, so
// running them all on one input costs little and leaves none out.
var decoders = map[string]func([]byte){
	"gossip tx":             func(b []byte) { DecodeGossipTx(b) },
	"submit tx":             func(b []byte) { _, _ = DecodeSubmitTx(b) },
	"submit tx resp":        func(b []byte) { _, _ = DecodeSubmitTxResp(b) },
	"get object":            func(b []byte) { _, _ = DecodeGetObject(b) },
	"get object resp":       func(b []byte) { _, _ = DecodeGetObjectResp(b) },
	"get validators resp":   func(b []byte) { _, _ = DecodeGetValidatorsResp(b) },
	"status resp":           func(b []byte) { _, _ = DecodeStatusResp(b) },
	"health resp":           func(b []byte) { _, _ = DecodeHealthResp(b) },
	"faucet":                func(b []byte) { _, _ = DecodeFaucet(b) },
	"faucet resp":           func(b []byte) { _, _ = DecodeFaucetResp(b) },
	"domain resolve":        func(b []byte) { _, _ = DecodeDomainResolve(b) },
	"domain resolve resp":   func(b []byte) { _, _ = DecodeDomainResolveResp(b) },
	"tx status":             func(b []byte) { _, _ = DecodeGetTxStatus(b) },
	"tx status resp":        func(b []byte) { _, _ = DecodeGetTxStatusResp(b) },
	"get vertex":            func(b []byte) { _, _ = DecodeGetVertex(b) },
	"get vertex resp":       func(b []byte) { _, _ = DecodeGetVertexResp(b) },
	"vertex range":          func(b []byte) { _, _ = DecodeGetVertexRange(b) },
	"vertex range resp":     func(b []byte) { _, _ = DecodeGetVertexRangeResp(b) },
	"index anchor resp":     func(b []byte) { _, _ = DecodeGetIndexAnchorResp(b) },
	"list children":         func(b []byte) { _, _ = DecodeListChildren(b) },
	"list children resp":    func(b []byte) { _, _ = DecodeListChildrenResp(b) },
	"ancestors":             func(b []byte) { _, _ = DecodeGetAncestors(b) },
	"ancestors resp":        func(b []byte) { _, _ = DecodeGetAncestorsResp(b) },
	"validator tree":        func(b []byte) { _, _ = DecodeGetValidatorTree(b) },
	"validator tree resp":   func(b []byte) { _, _ = DecodeGetValidatorTreeResp(b) },
	"state fingerprint":     func(b []byte) { _, _ = DecodeStateFingerprintResp(b) },
	"test control":          func(b []byte) { _, _ = DecodeTestControl(b) },
	"test control resp":     func(b []byte) { _, _ = DecodeTestControlResp(b) },
	"client classification": func(b []byte) { IsClientMessage(b) },
}

// FuzzDecodeMessages checks that no byte string makes a wire decoder panic or
// allocate out of proportion with what it received.
func FuzzDecodeMessages(f *testing.F) {
	const longEnough = 400

	f.Add([]byte{})
	for tag := 0; tag < 64; tag++ {
		f.Add([]byte{byte(tag)})
		f.Add(append([]byte{byte(tag)}, make([]byte, longEnough)...))
	}

	// A validator list announcing millions of entries and carrying none.
	f.Add(binary.BigEndian.AppendUint32(append([]byte{MsgTagGetValidatorsResp}, make([]byte, 8)...), 1<<22))

	f.Fuzz(func(t *testing.T, data []byte) {
		for name, decode := range decoders {
			t.Log(name)
			fuzzguard.Bounded(t, data, func() { decode(data) })
		}
	})
}
