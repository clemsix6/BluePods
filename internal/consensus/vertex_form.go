package consensus

import (
	"bytes"
	"crypto/ed25519"
	"fmt"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/logger"
	"BluePods/internal/types"
)

// vertexSeal is what the producer adds to a vertex once its content is settled.
type vertexSeal struct {
	identity  Hash   // identity is the header hash the signature is taken over
	bodyHash  Hash   // bodyHash is the commitment the header makes to the body
	signature []byte // signature is the producer's Ed25519 signature over identity
}

// canonicalVertex returns the one serialization a vertex may take on the network. A
// receiver compares it with the bytes it was sent: bytes appended to a vertex, or slipped
// between its fields, are covered by neither its identity nor its signature, so any relay
// could otherwise swell another validator's vertex and have it stored and served that way.
//
// It only reads, but a crafted buffer can panic on any read: the caller recovers.
func canonicalVertex(v *types.Vertex) []byte {
	return sealVertex(v, vertexSeal{
		identity:  hashFrom(v.HashBytes()),
		bodyHash:  hashFrom(v.BodyHashBytes()),
		signature: v.SignatureBytes(),
	})
}

// signVertex derives the identity of an unsigned vertex, signs it, and returns the
// complete vertex in its canonical form. Production emits this and nothing else: written
// any other way, an honest vertex would be refused by every node.
func signVertex(unsigned *types.Vertex, key ed25519.PrivateKey) []byte {
	identity, bodyHash := vertexIdentity(unsigned)

	return sealVertex(unsigned, vertexSeal{
		identity:  identity,
		bodyHash:  bodyHash,
		signature: ed25519.Sign(key, identity[:]),
	})
}

// sealVertex serializes a vertex's header and body with the given seal. Every node must
// emit the same bytes for the same content, so the order of the writes below is part of
// the protocol, as the body's is (see bodyBytes). The fixed-size header fields are written
// at their full size whatever the vertex holds, exactly as the identity reads them.
func sealVertex(v *types.Vertex, seal vertexSeal) []byte {
	header := headerOf(v)
	builder := flatbuffers.NewBuilder(len(v.Table().Bytes))

	body := rebuildBody(builder, v)
	hashVec := builder.CreateByteVector(seal.identity[:])
	sigVec := builder.CreateByteVector(seal.signature)
	producerVec := builder.CreateByteVector(header.producer[:])
	indexRootVec := builder.CreateByteVector(header.indexRoot[:])
	bodyHashVec := builder.CreateByteVector(seal.bodyHash[:])

	types.VertexStart(builder)
	types.VertexAddHash(builder, hashVec)
	types.VertexAddRound(builder, header.round)
	types.VertexAddProducer(builder, producerVec)
	types.VertexAddSignature(builder, sigVec)
	types.VertexAddEpoch(builder, header.epoch)
	types.VertexAddFrontierRound(builder, header.frontierRound)
	types.VertexAddIndexRoot(builder, indexRootVec)
	types.VertexAddBodyHash(builder, bodyHashVec)
	body.addTo(builder)
	builder.Finish(types.VertexEnd(builder))

	return builder.FinishedBytes()
}

// vertexBody is a body re-serialized into a builder, ready to be added to a vertex table.
type vertexBody struct {
	txs        flatbuffers.UOffsetT // txs is the offset of the transactions vector
	feeSummary flatbuffers.UOffsetT // feeSummary is the offset of the fee summary, zero when the vertex declares none
	parents    flatbuffers.UOffsetT // parents is the offset of the parent links vector
	timestamp  uint64               // timestamp is the producer's wall-clock reading
}

// rebuildBody re-serializes a vertex's body into the builder. The bytes the body hash
// covers and the bytes that travel both come from it.
func rebuildBody(builder *flatbuffers.Builder, v *types.Vertex) vertexBody {
	return vertexBody{
		txs:        rebuildTxVector(builder, v),
		feeSummary: rebuildFeeSummary(builder, v.FeeSummary(nil)),
		parents:    rebuildParentsVector(builder, v),
		timestamp:  v.Timestamp(),
	}
}

// addTo adds the body's fields to the vertex table being written.
func (b vertexBody) addTo(builder *flatbuffers.Builder) {
	types.VertexAddParents(builder, b.parents)
	types.VertexAddTransactions(builder, b.txs)

	if b.feeSummary != 0 {
		types.VertexAddFeeSummary(builder, b.feeSummary)
	}

	types.VertexAddTimestamp(builder, b.timestamp)
}

// validateBody checks that the body is the one the signed header commits to, and that the
// received bytes are the vertex's canonical form. It rebuilds the body, so it only ever
// runs on a vertex whose signature was verified.
//
// A crafted FlatBuffer can panic on any read, so an unreadable body is a refusal here,
// never a crash.
func (d *DAG) validateBody(v *types.Vertex, data []byte) (err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.Warn("malformed vertex", "panic", r)
			err = fmt.Errorf("unreadable vertex:\n%w", errBadSignature)
		}
	}()

	if d.onBodyCheck != nil {
		d.onBodyCheck()
	}

	if err := validateBodyHash(v); err != nil {
		return err
	}

	if canonical := canonicalVertex(v); !bytes.Equal(canonical, data) {
		return fmt.Errorf("vertex of %d bytes takes %d in its canonical form:\n%w",
			len(data), len(canonical), errNotCanonical)
	}

	return nil
}

// validateBodyHash re-derives the body hash from the body and requires it to match the one
// the header declares: otherwise the header a light verifier is served would describe a
// different vertex.
func validateBodyHash(v *types.Vertex) error {
	bodyHash := computeBodyHash(v)

	if bodyHash == malformedBody {
		return fmt.Errorf("unreadable vertex body:\n%w", errBadSignature)
	}

	if declared := hashFrom(v.BodyHashBytes()); declared != bodyHash {
		return fmt.Errorf("body_hash mismatch: declared %x, computed %x:\n%w",
			declared[:8], bodyHash[:8], errBadSignature)
	}

	return nil
}
