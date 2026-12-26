package genesis

import (
	"encoding/binary"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/types"
)

// InitialState is the ledger a network starts from, written directly (no transactions).
type InitialState struct {
	Coins  [][]byte // Coins are the serialized starting coins, one singleton per coin of the file
	Supply uint64   // Supply is the total supply: every coin and every stake
	Bonded uint64   // Bonded is the part of the supply locked in the founders' stakes
}

// InitialState builds the ledger every founder of the network starts from. The stakes
// come on top of the coins, never out of them.
func (n *Network) InitialState() InitialState {
	var is InitialState

	for _, c := range n.Coins {
		is.Coins = append(is.Coins, buildGenesisCoin(GenesisCoinID(c.Owner), c.Owner, c.Amount))
		is.Supply += c.Amount
	}

	for _, f := range n.Founders {
		is.Bonded += f.Stake
	}

	is.Supply += is.Bonded

	return is
}

// buildGenesisCoin serializes a singleton Coin object owned by owner with the
// given little-endian balance and no locked storage deposit.
func buildGenesisCoin(coinID, owner [32]byte, balance uint64) []byte {
	content := make([]byte, 8)
	binary.LittleEndian.PutUint64(content, balance)

	b := flatbuffers.NewBuilder(256)
	idVec := b.CreateByteVector(coinID[:])
	ownerVec := b.CreateByteVector(owner[:])
	contentVec := b.CreateByteVector(content)

	types.ObjectStart(b)
	types.ObjectAddId(b, idVec)
	types.ObjectAddVersion(b, 0)
	types.ObjectAddOwner(b, ownerVec)
	types.ObjectAddReplication(b, 0)
	types.ObjectAddContent(b, contentVec)
	types.ObjectAddFees(b, 0)
	b.Finish(types.ObjectEnd(b))

	return b.FinishedBytes()
}
