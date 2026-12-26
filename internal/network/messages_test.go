package network

import (
	"bytes"
	"testing"
)

func TestSubmitTxRoundTrip(t *testing.T) {
	body := []byte{0x10, 0x20, 0x30, 0x40}
	enc := EncodeSubmitTx(&SubmitTxRequest{Body: body})

	if !IsClientMessage(enc) {
		t.Fatal("submit-tx not classified as a client message")
	}

	dec, err := DecodeSubmitTx(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	if !bytes.Equal(dec.Body, body) {
		t.Fatalf("body mismatch: %x", dec.Body)
	}
}

func TestSubmitTxRespRoundTrip(t *testing.T) {
	hash := bytes.Repeat([]byte{0xAB}, 32)

	encOK := EncodeSubmitTxResp(&SubmitTxResponse{Hash: hash})
	decOK, err := DecodeSubmitTxResp(encOK)
	if err != nil {
		t.Fatalf("decode ok: %v", err)
	}
	if !bytes.Equal(decOK.Hash, hash) || decOK.Err != "" {
		t.Fatalf("ok mismatch: hash=%x err=%q", decOK.Hash, decOK.Err)
	}

	encErr := EncodeSubmitTxResp(&SubmitTxResponse{Err: "not yet enabled"})
	decErr, err := DecodeSubmitTxResp(encErr)
	if err != nil {
		t.Fatalf("decode err: %v", err)
	}
	if len(decErr.Hash) != 0 || decErr.Err != "not yet enabled" {
		t.Fatalf("err mismatch: hash=%x err=%q", decErr.Hash, decErr.Err)
	}
}

func TestGetObjectRoundTrip(t *testing.T) {
	var id [32]byte
	id[0], id[31] = 0x01, 0xFF

	enc := EncodeGetObject(&GetObjectRequest{ObjectID: id})
	dec, err := DecodeGetObject(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if dec.ObjectID != id {
		t.Fatalf("id mismatch: %x", dec.ObjectID)
	}
}

func TestGetObjectRespRoundTrip(t *testing.T) {
	data := []byte("object-bytes")

	enc := EncodeGetObjectResp(&GetObjectResponse{Found: true, Data: data})
	dec, err := DecodeGetObjectResp(enc)
	if err != nil {
		t.Fatalf("decode found: %v", err)
	}
	if !dec.Found || !bytes.Equal(dec.Data, data) {
		t.Fatalf("found mismatch: %v %x", dec.Found, dec.Data)
	}

	encNF := EncodeGetObjectResp(&GetObjectResponse{Found: false})
	decNF, err := DecodeGetObjectResp(encNF)
	if err != nil {
		t.Fatalf("decode not-found: %v", err)
	}
	if decNF.Found || len(decNF.Data) != 0 {
		t.Fatalf("not-found mismatch: %v %x", decNF.Found, decNF.Data)
	}
}

func TestGetValidatorsRoundTrip(t *testing.T) {
	resp := &GetValidatorsResponse{
		Epoch: 7,
		Validators: []ValidatorEntry{
			{Pubkey: [32]byte{0x01}, BLSPubkey: [48]byte{0xAA}, QUICAddr: "10.0.0.1:9000"},
			{Pubkey: [32]byte{0x02}, BLSPubkey: [48]byte{0xBB}, QUICAddr: ""},
		},
	}

	enc := EncodeGetValidatorsResp(resp)
	dec, err := DecodeGetValidatorsResp(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	if dec.Epoch != 7 || len(dec.Validators) != 2 {
		t.Fatalf("header mismatch: epoch=%d n=%d", dec.Epoch, len(dec.Validators))
	}

	if dec.Validators[0].Pubkey != resp.Validators[0].Pubkey ||
		dec.Validators[0].BLSPubkey != resp.Validators[0].BLSPubkey ||
		dec.Validators[0].QUICAddr != "10.0.0.1:9000" {
		t.Fatalf("entry 0 mismatch: %+v", dec.Validators[0])
	}

	if dec.Validators[1].QUICAddr != "" {
		t.Fatalf("entry 1 addr mismatch: %q", dec.Validators[1].QUICAddr)
	}
}

func TestStatusRoundTrip(t *testing.T) {
	var pod [32]byte
	pod[0], pod[31] = 0xAB, 0xCD

	enc := EncodeStatusResp(&StatusResponse{
		Round:         123,
		EpochLength:   1000,
		Epoch:         2,
		LastCommitted: 120,
		Validators:    5,
		EpochHolders:  4,
		SystemPod:     pod,
	})
	dec, err := DecodeStatusResp(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	if dec.Round != 123 || dec.EpochLength != 1000 || dec.Epoch != 2 {
		t.Fatalf("status mismatch: %+v", dec)
	}

	if dec.LastCommitted != 120 || dec.Validators != 5 || dec.EpochHolders != 4 || dec.SystemPod != pod {
		t.Fatalf("operational fields mismatch: %+v", dec)
	}
}

func TestGetObjectLocalFlagRoundTrip(t *testing.T) {
	var id [32]byte
	id[0] = 0x7F

	enc := EncodeGetObject(&GetObjectRequest{ObjectID: id, LocalOnly: true})
	dec, err := DecodeGetObject(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	if dec.ObjectID != id || !dec.LocalOnly {
		t.Fatalf("local flag mismatch: %+v", dec)
	}

	// A legacy 33-byte request decodes with LocalOnly defaulting to false.
	legacy := []byte{MsgTagGetObject}
	legacy = append(legacy, id[:]...)
	decLegacy, err := DecodeGetObject(legacy)
	if err != nil {
		t.Fatalf("decode legacy: %v", err)
	}
	if decLegacy.LocalOnly {
		t.Fatalf("legacy request should default LocalOnly to false")
	}
}

func TestHealthRoundTrip(t *testing.T) {
	ok, err := DecodeHealthResp(EncodeHealthResp(true))
	if err != nil || !ok {
		t.Fatalf("health true: ok=%v err=%v", ok, err)
	}
}

func TestFaucetRoundTrip(t *testing.T) {
	var pk [32]byte
	pk[0] = 0x09

	enc := EncodeFaucet(&FaucetRequest{Pubkey: pk, Amount: 500})
	dec, err := DecodeFaucet(enc)
	if err != nil {
		t.Fatalf("decode req: %v", err)
	}
	if dec.Pubkey != pk || dec.Amount != 500 {
		t.Fatalf("req mismatch: %+v", dec)
	}

	hash := bytes.Repeat([]byte{0x01}, 32)
	coin := bytes.Repeat([]byte{0x02}, 32)
	encResp := EncodeFaucetResp(&FaucetResponse{Hash: hash, CoinID: coin})
	decResp, err := DecodeFaucetResp(encResp)
	if err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	if !bytes.Equal(decResp.Hash, hash) || !bytes.Equal(decResp.CoinID, coin) || decResp.Err != "" {
		t.Fatalf("resp mismatch: %+v", decResp)
	}
}

func TestDomainResolveRoundTrip(t *testing.T) {
	enc := EncodeDomainResolve(&DomainResolveRequest{Name: "example.bp"})
	dec, err := DecodeDomainResolve(enc)
	if err != nil {
		t.Fatalf("decode req: %v", err)
	}
	if dec.Name != "example.bp" {
		t.Fatalf("name mismatch: %q", dec.Name)
	}

	var id [32]byte
	id[5] = 0x42
	encResp := EncodeDomainResolveResp(&DomainResolveResponse{Found: true, ObjectID: id})
	decResp, err := DecodeDomainResolveResp(encResp)
	if err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	if !decResp.Found || decResp.ObjectID != id {
		t.Fatalf("resp mismatch: %+v", decResp)
	}
}

func TestGetTxStatusRoundTrip(t *testing.T) {
	var hash [32]byte
	hash[0], hash[31] = 0x11, 0x22

	req, err := DecodeGetTxStatus(EncodeGetTxStatus(&GetTxStatusRequest{Hash: hash}))
	if err != nil || req.Hash != hash {
		t.Fatalf("request round-trip failed: %v %x", err, req.Hash)
	}

	resp, err := DecodeGetTxStatusResp(EncodeGetTxStatusResp(&GetTxStatusResponse{State: TxStateFailed, Reason: 1}))
	if err != nil || resp.State != TxStateFailed || resp.Reason != 1 {
		t.Fatalf("response round-trip failed: %v %+v", err, resp)
	}
}

func TestStatusRespRoundTripWithOperationalFields(t *testing.T) {
	in := &StatusResponse{
		Round: 1428, EpochLength: 1000, Epoch: 3, LastCommitted: 1426,
		Validators: 7, EpochHolders: 7, TotalTx: 18392, TPSMilli: 12400, ConnectedPeers: 6,
	}
	in.SystemPod[0] = 0xAB

	out, err := DecodeStatusResp(EncodeStatusResp(in))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.TotalTx != 18392 || out.TPSMilli != 12400 || out.ConnectedPeers != 6 {
		t.Fatalf("operational fields lost: %+v", out)
	}
	if out.Round != 1428 || out.Validators != 7 || out.SystemPod[0] != 0xAB {
		t.Fatalf("base fields lost: %+v", out)
	}
}

func TestClientTagsDoNotCollideWithAttestation(t *testing.T) {
	// Attestation tags are 0x01-0x03; all client tags must be >= 0x04.
	allTags := []byte{
		MsgTagSubmitTx, MsgTagGetObject, MsgTagGetObjectResp,
		MsgTagGetValidators, MsgTagGetValidatorsResp, MsgTagStatus,
		MsgTagStatusResp, MsgTagHealth, MsgTagHealthResp,
		MsgTagFaucet, MsgTagFaucetResp, MsgTagDomainResolve,
		MsgTagDomainResolveResp, MsgTagSubmitTxResp,
	}

	for _, tag := range allTags {
		if tag < 0x04 {
			t.Fatalf("client tag 0x%02x collides with attestation range", tag)
		}
	}

	// Only request tags are classified as inbound client messages; response tags
	// are produced by the node and never received as requests.
	requestTags := []byte{
		MsgTagSubmitTx, MsgTagGetObject, MsgTagGetValidators,
		MsgTagStatus, MsgTagHealth, MsgTagFaucet, MsgTagDomainResolve,
	}

	for _, tag := range requestTags {
		if !IsClientMessage([]byte{tag}) {
			t.Fatalf("request tag 0x%02x not classified as a client message", tag)
		}
	}

	// A snapshot request's FlatBuffer root offset (0x0c) must not be classified
	// as a client message, or it would be misrouted away from the snapshot path.
	if IsClientMessage([]byte{0x0c, 0x00, 0x00, 0x00}) {
		t.Fatal("snapshot root offset 0x0c misclassified as a client message")
	}
}

func TestGossipTxRoundTrip(t *testing.T) {
	body := []byte{0xDE, 0xAD, 0xBE, 0xEF, 0x01, 0x02}

	enc := EncodeGossipTx(body)
	if enc[0] != MsgTagGossipTx {
		t.Fatalf("gossip-tx tag missing: got 0x%02x", enc[0])
	}

	decoded, ok := DecodeGossipTx(enc)
	if !ok {
		t.Fatal("DecodeGossipTx should recognize a tagged gossip transaction")
	}

	if string(decoded) != string(body) {
		t.Fatalf("gossip-tx body mismatch: got %x, want %x", decoded, body)
	}

	// A vertex (untagged FlatBuffer, first byte is a small root offset) must not be
	// classified as a gossiped transaction.
	if _, ok := DecodeGossipTx([]byte{0x0c, 0x00, 0x00, 0x00}); ok {
		t.Fatal("an untagged vertex must not decode as a gossip transaction")
	}
}

// TestGetVertexRoundTrip verifies the mesh vertex-fetch request encodes, classifies
// as a client request (a tag absent from clientRequestTags would never route), and
// round-trips its 32-byte hash.
func TestGetVertexRoundTrip(t *testing.T) {
	var h [32]byte
	for i := range h {
		h[i] = byte(i + 1)
	}

	enc := EncodeGetVertex(&GetVertexRequest{Hash: h})

	if enc[0] != MsgTagGetVertex {
		t.Fatalf("get-vertex tag missing: got 0x%02x", enc[0])
	}

	if !IsClientMessage(enc) {
		t.Fatal("get-vertex request must classify as a client request, or it never routes")
	}

	decoded, err := DecodeGetVertex(enc)
	if err != nil {
		t.Fatalf("DecodeGetVertex: %v", err)
	}

	if decoded.Hash != h {
		t.Fatalf("hash round-trip mismatch: got %x, want %x", decoded.Hash, h)
	}
}

// TestGetVertexRespRoundTrip verifies the vertex-fetch response round-trips both a
// found payload and a not-found result.
func TestGetVertexRespRoundTrip(t *testing.T) {
	body := []byte{0x0c, 0x00, 0x00, 0x00, 0xAA, 0xBB}

	enc := EncodeGetVertexResp(&GetVertexResponse{Found: true, Data: body})

	decoded, err := DecodeGetVertexResp(enc)
	if err != nil {
		t.Fatalf("DecodeGetVertexResp: %v", err)
	}

	if !decoded.Found {
		t.Fatal("expected Found=true")
	}

	if string(decoded.Data) != string(body) {
		t.Fatalf("vertex body mismatch: got %x, want %x", decoded.Data, body)
	}

	notFound, err := DecodeGetVertexResp(EncodeGetVertexResp(&GetVertexResponse{Found: false}))
	if err != nil {
		t.Fatalf("DecodeGetVertexResp not-found: %v", err)
	}

	if notFound.Found {
		t.Fatal("expected Found=false")
	}
}

// TestGetVertexRangeRoundTrip verifies the deep-catch-up range request encodes,
// classifies as a client request, and round-trips its round span.
func TestGetVertexRangeRoundTrip(t *testing.T) {
	enc := EncodeGetVertexRange(&GetVertexRangeRequest{From: 152, To: 207})

	if enc[0] != MsgTagGetVertexRange {
		t.Fatalf("get-vertex-range tag missing: got 0x%02x", enc[0])
	}

	if !IsClientMessage(enc) {
		t.Fatal("get-vertex-range request must classify as a client request, or it never routes")
	}

	decoded, err := DecodeGetVertexRange(enc)
	if err != nil {
		t.Fatalf("DecodeGetVertexRange: %v", err)
	}

	if decoded.From != 152 || decoded.To != 207 {
		t.Fatalf("span round-trip mismatch: got [%d, %d], want [152, 207]", decoded.From, decoded.To)
	}
}

// TestGetVertexRangeRespRoundTrip verifies the range response round-trips a multi-vertex
// chunk in order and tolerates a truncated payload by returning the clean prefix.
func TestGetVertexRangeRespRoundTrip(t *testing.T) {
	vertices := [][]byte{{0xAA}, {0xBB, 0xCC}, {0xDD, 0xEE, 0xFF}}

	enc := EncodeGetVertexRangeResp(&GetVertexRangeResponse{Vertices: vertices})

	decoded, err := DecodeGetVertexRangeResp(enc)
	if err != nil {
		t.Fatalf("DecodeGetVertexRangeResp: %v", err)
	}

	if len(decoded.Vertices) != len(vertices) {
		t.Fatalf("count mismatch: got %d, want %d", len(decoded.Vertices), len(vertices))
	}

	for i := range vertices {
		if string(decoded.Vertices[i]) != string(vertices[i]) {
			t.Fatalf("vertex %d mismatch: got %x, want %x", i, decoded.Vertices[i], vertices[i])
		}
	}

	// A payload truncated mid-vertex yields the clean prefix, never a panic.
	truncated, err := DecodeGetVertexRangeResp(enc[:len(enc)-1])
	if err != nil {
		t.Fatalf("DecodeGetVertexRangeResp truncated: %v", err)
	}

	if len(truncated.Vertices) != len(vertices)-1 {
		t.Fatalf("truncated decode returned %d vertices, want the %d-vertex clean prefix", len(truncated.Vertices), len(vertices)-1)
	}

	empty, err := DecodeGetVertexRangeResp(EncodeGetVertexRangeResp(&GetVertexRangeResponse{}))
	if err != nil {
		t.Fatalf("DecodeGetVertexRangeResp empty: %v", err)
	}

	if len(empty.Vertices) != 0 {
		t.Fatalf("empty response decoded %d vertices, want 0", len(empty.Vertices))
	}
}

// TestGetIndexAnchorRoundTrip verifies the bundle request encodes and
// classifies as a client request, or GetIndexAnchor would never route.
func TestGetIndexAnchorRoundTrip(t *testing.T) {
	enc := EncodeGetIndexAnchor()

	if enc[0] != MsgTagGetIndexAnchor {
		t.Fatalf("get-index-anchor tag missing: got 0x%02x", enc[0])
	}

	if !IsClientMessage(enc) {
		t.Fatal("get-index-anchor request must classify as a client request, or it never routes")
	}
}

// TestGetIndexAnchorRespRoundTrip verifies the bundle response round-trips a
// quorate bundle carrying several fixed-width header records, and a
// not-found response carrying none.
func TestGetIndexAnchorRespRoundTrip(t *testing.T) {
	h1 := bytes.Repeat([]byte{0x11}, IndexAnchorHeaderSize)
	h2 := bytes.Repeat([]byte{0x22}, IndexAnchorHeaderSize)

	in := &GetIndexAnchorResponse{
		Found:         true,
		FrontierRound: 42,
		Epoch:         3,
		Headers:       [][]byte{h1, h2},
	}
	in.IndexRoot[0] = 0xAB

	out, err := DecodeGetIndexAnchorResp(EncodeGetIndexAnchorResp(in))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	if !out.Found || out.FrontierRound != 42 || out.Epoch != 3 || out.IndexRoot[0] != 0xAB {
		t.Fatalf("scalar fields lost: %+v", out)
	}

	if len(out.Headers) != 2 || !bytes.Equal(out.Headers[0], h1) || !bytes.Equal(out.Headers[1], h2) {
		t.Fatalf("headers lost or reordered: %d headers", len(out.Headers))
	}

	notFound, err := DecodeGetIndexAnchorResp(EncodeGetIndexAnchorResp(&GetIndexAnchorResponse{}))
	if err != nil {
		t.Fatalf("decode not-found: %v", err)
	}

	if notFound.Found || len(notFound.Headers) != 0 {
		t.Fatalf("expected an empty not-found response, got %+v", notFound)
	}
}

// TestGetIndexAnchorRespTruncatedHeaderStopsCleanly mirrors the vertex-range
// response's truncation tolerance: a payload cut mid-header returns the
// clean prefix instead of erroring or panicking, so a Byzantine or
// mid-upgrade peer cannot crash the requester. Every header record is the
// same fixed width, so a truncated final record is simply dropped.
func TestGetIndexAnchorRespTruncatedHeaderStopsCleanly(t *testing.T) {
	h1 := bytes.Repeat([]byte{0x11}, IndexAnchorHeaderSize)
	h2 := bytes.Repeat([]byte{0x22}, IndexAnchorHeaderSize)

	enc := EncodeGetIndexAnchorResp(&GetIndexAnchorResponse{
		Found:         true,
		FrontierRound: 1,
		Headers:       [][]byte{h1, h2},
	})

	truncated := enc[:len(enc)-10] // cuts into the second header record

	out, err := DecodeGetIndexAnchorResp(truncated)
	if err != nil {
		t.Fatalf("decode truncated: %v", err)
	}

	if len(out.Headers) != 1 || !bytes.Equal(out.Headers[0], h1) {
		t.Fatalf("truncated decode returned %d headers, want the clean 1-header prefix", len(out.Headers))
	}
}

// TestDecodeWholeVertexRangeResp accepts what a server encodes, up to the limit, and
// refuses every shorter, longer or larger answer the tolerant decoder makes do with.
func TestDecodeWholeVertexRangeResp(t *testing.T) {
	encode := func(vertices ...[]byte) []byte {
		return EncodeGetVertexRangeResp(&GetVertexRangeResponse{Vertices: vertices})
	}
	two := encode([]byte("vertex-a"), []byte("vertex-b"))

	for want, data := range map[int][]byte{0: encode(), 2: two} {
		if got, err := DecodeWholeVertexRangeResp(data, 2); err != nil || len(got.Vertices) != want {
			t.Errorf("%d vertices: %v, %v", want, got, err)
		}
	}

	for size := range two {
		if _, err := DecodeWholeVertexRangeResp(two[:size], 2); err == nil {
			t.Errorf("accepted the first %d bytes of %d", size, len(two))
		}
	}

	refused := map[string][]byte{
		"one vertex too many": encode(nil, nil, nil),
		"bytes left over":     append(bytes.Clone(two), 0),
		"more announced":      {MsgTagGetVertexRangeResp, 0, 0, 0, 1},
		"another message":     {MsgTagGetVertexResp, 0, 0, 0, 0},
	}
	for name, data := range refused {
		if _, err := DecodeWholeVertexRangeResp(data, 2); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
