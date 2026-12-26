package genesis

import "BluePods/internal/types"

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

// buildGenesisCoin serializes a singleton coin owned by owner with no locked
// storage deposit.
func buildGenesisCoin(coinID, owner [32]byte, balance uint64) []byte {
	coin := types.ObjectT{
		Id:      coinID[:],
		Owner:   owner[:],
		Content: types.CoinContent(balance),
		Kind:    types.ObjectKindCoin,
	}

	return coin.Encode()
}
