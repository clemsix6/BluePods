package consensus

import (
	"testing"

	"BluePods/internal/attest"
)

// TestIngress_VertexDoesNotDependOnTheReceiversCommittee sends a transaction on a
// replicated object, whose fee depends on how many validators the reader counts, to a
// peer with the producer's committee and to one that already committed one more
// registration. Both must store the vertex, or the second could never follow the first.
func TestIngress_VertexDoesNotDependOnTheReceiversCommittee(t *testing.T) {
	vals, _ := newTestValidatorSet(3)
	open := func(registered int) *ingressNode {
		node := newIngressNode(t, vals)
		params := DefaultFeeParams()
		node.SetFeeSystem(newMockCoinStore(), &params, func(id [32]byte, replication int) []Hash {
			return attest.ComputeHolders(node.validators, id, replication)
		})
		for range registered {
			node.AddValidator(newTestValidator().pubKey, "", [48]byte{})
		}

		return node
	}

	producer, same, ahead := open(0), open(0), open(1)
	atx := buildReplicatedTransferATX(t, Hash{0x01}, Hash{0x0B}, Hash{0x01}, 2, Hash{0xCC}, 1000)
	data := producer.buildVertex(0, nil, [][]byte{atx})

	if !same.AddVertex(data) {
		t.Fatal("setup: a peer with the same committee refuses the vertex")
	}
	if !ahead.AddVertex(data) {
		t.Error("a peer that committed one more registration refuses the same vertex for good")
	}
	requireSameStored(t, same, ahead, 0)
}
