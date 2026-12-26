package harness

import (
	"crypto/ed25519"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// Link is a parent as a vertex names it. The producer is only a claim: nothing stops
// a forged vertex from naming the wrong one.
type Link struct {
	Hash     [32]byte // Hash is the identity of the parent
	Producer [32]byte // Producer is who the vertex says signed the parent
}

// Forged is a vertex written and signed by hand.
type Forged struct {
	Link         // Link is how a later vertex names this one
	Round uint64 // Round is the round the vertex claims
	Data  []byte // Data is the vertex as it travels
}

// anchor is the committed state a vertex vouches for. A forged vertex repeats the one of
// an honest vertex, so that it is judged on its lie and not on a stale anchor.
type anchor struct {
	epoch         uint64   // epoch is the epoch the producer claims to live in
	frontierRound uint64   // frontierRound is the committed round the index root belongs to
	indexRoot     [32]byte // indexRoot is the root of the verifiable index at that round
}

// vertexContent is everything a forged vertex says.
type vertexContent struct {
	round     uint64 // round is the round the vertex claims
	timestamp uint64 // timestamp is the clock reading it carries, which also tells two otherwise equal vertices apart
	anchor    anchor // anchor is the committed state it vouches for
	parents   []Link // parents are the vertices it names, real or not
	filler    []byte // filler is the argument of the one transaction it carries, or nil for a vertex without any
}

// seal is what signing adds to a vertex.
type seal struct {
	identity  [32]byte // identity is the hash of the header
	bodyHash  [32]byte // bodyHash is the hash the header holds of the body
	signature []byte   // signature is the producer's, over the identity
}

// forge signs content with key, in the exact form a node writes. Any other form is
// refused for its form alone, and the lie inside would never be judged.
//
// This file is the only place that knows how a vertex is written: a change of its form
// in the consensus package is repeated here, and TestForge fails until it is.
func forge(key ed25519.PrivateKey, content vertexContent) Forged {
	producer := [32]byte(key.Public().(ed25519.PublicKey))

	var tx []byte
	if content.filler != nil {
		tx = genesis.BuildAttestedTx(key, [32]byte{}, "", content.filler, nil, 0, nil)
	}

	identity, bodyHash, _ := consensus.VertexIdentity(writeVertex(producer, content, tx, seal{}))
	signed := seal{identity: identity, bodyHash: bodyHash, signature: ed25519.Sign(key, identity[:])}

	return Forged{
		Link:  Link{Hash: identity, Producer: producer},
		Round: content.round,
		Data:  writeVertex(producer, content, tx, signed),
	}
}

// writeVertex serializes a vertex, with tx as its only transaction when there is one. The
// order of the writes decides the bytes, so it follows the one of the consensus package.
func writeVertex(producer [32]byte, content vertexContent, tx []byte, s seal) []byte {
	b := flatbuffers.NewBuilder(1024 + len(tx))

	txs := writeTransactions(b, tx)
	fees := writeFeeSummary(b)
	parents := writeLinks(b, content.parents)

	identity := b.CreateByteVector(s.identity[:])
	signature := b.CreateByteVector(s.signature)
	producerVec := b.CreateByteVector(producer[:])
	indexRoot := b.CreateByteVector(content.anchor.indexRoot[:])
	bodyHash := b.CreateByteVector(s.bodyHash[:])

	types.VertexStart(b)
	types.VertexAddHash(b, identity)
	types.VertexAddRound(b, content.round)
	types.VertexAddProducer(b, producerVec)
	types.VertexAddSignature(b, signature)
	types.VertexAddEpoch(b, content.anchor.epoch)
	types.VertexAddFrontierRound(b, content.anchor.frontierRound)
	types.VertexAddIndexRoot(b, indexRoot)
	types.VertexAddBodyHash(b, bodyHash)
	types.VertexAddParents(b, parents)
	types.VertexAddTransactions(b, txs)
	types.VertexAddFeeSummary(b, fees)
	types.VertexAddTimestamp(b, content.timestamp)
	b.Finish(types.VertexEnd(b))

	return b.FinishedBytes()
}

// writeTransactions serializes the transactions of a vertex: tx alone, or none.
func writeTransactions(b *flatbuffers.Builder, tx []byte) flatbuffers.UOffsetT {
	if tx == nil {
		types.VertexStartTransactionsVector(b, 0)
		return b.EndVector(0)
	}

	inner := genesis.RebuildTxInBuilder(b, types.GetRootAsAttestedTransaction(tx, 0).Transaction(nil))

	types.AttestedTransactionStartObjectsVector(b, 0)
	objects := b.EndVector(0)
	types.AttestedTransactionStartProofsVector(b, 0)
	proofs := b.EndVector(0)

	types.AttestedTransactionStart(b)
	types.AttestedTransactionAddTransaction(b, inner)
	types.AttestedTransactionAddObjects(b, objects)
	types.AttestedTransactionAddProofs(b, proofs)
	types.AttestedTransactionAddAttestationEpoch(b, 0)
	attested := types.AttestedTransactionEnd(b)

	types.VertexStartTransactionsVector(b, 1)
	b.PrependUOffsetT(attested)

	return b.EndVector(1)
}

// writeFeeSummary serializes the summary of a vertex whose transaction, if any, pays
// nothing.
func writeFeeSummary(b *flatbuffers.Builder) flatbuffers.UOffsetT {
	types.FeeSummaryStart(b)
	types.FeeSummaryAddTotalFees(b, 0)
	types.FeeSummaryAddTotalBurned(b, 0)
	types.FeeSummaryAddTotalEpoch(b, 0)

	return types.FeeSummaryEnd(b)
}

// writeLinks serializes the parents a vertex names, in the order given.
func writeLinks(b *flatbuffers.Builder, links []Link) flatbuffers.UOffsetT {
	offsets := make([]flatbuffers.UOffsetT, len(links))
	for i, link := range links {
		hash := b.CreateByteVector(link.Hash[:])
		producer := b.CreateByteVector(link.Producer[:])

		types.VertexLinkStart(b)
		types.VertexLinkAddHash(b, hash)
		types.VertexLinkAddProducer(b, producer)
		offsets[i] = types.VertexLinkEnd(b)
	}

	types.VertexStartParentsVector(b, len(offsets))
	for i := len(offsets) - 1; i >= 0; i-- {
		b.PrependUOffsetT(offsets[i])
	}

	return b.EndVector(len(offsets))
}
