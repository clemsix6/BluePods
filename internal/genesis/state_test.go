package genesis

import (
	"encoding/binary"
	"testing"

	"BluePods/internal/types"
)

// TestInitialState checks the ledger built from a file: one singleton per coin, under
// its owner's key, whether or not that owner is a founder, and a supply that counts the
// stakes on top of the coins.
func TestInitialState(t *testing.T) {
	for _, founders := range []int{1, 4} {
		network := testNetwork(t, founders)
		network.Founders[0].Stake += 5
		network.Coins = append(network.Coins, Coin{Owner: Hex32{0xEE}, Amount: 0}, Coin{Owner: Hex32{0xEF}, Amount: 33})

		is := network.InitialState()

		bonded := uint64(founders)*MinValidatorStake + 5
		if want := bonded + uint64(founders)*10 + 33; is.Bonded != bonded || is.Supply != want {
			t.Errorf("%d founders: supply %d with %d bonded, want %d with %d", founders, is.Supply, is.Bonded, want, bonded)
		}
		if len(is.Coins) != len(network.Coins) {
			t.Fatalf("%d founders: %d coins, want %d", founders, len(is.Coins), len(network.Coins))
		}

		for i, c := range network.Coins {
			coin := types.GetRootAsObject(is.Coins[i], 0)
			if [32]byte(coin.IdBytes()) != GenesisCoinID(c.Owner) || Hex32(coin.OwnerBytes()) != c.Owner {
				t.Errorf("coin %d has not the ID or the owner of the file", i)
			}
			if got := binary.LittleEndian.Uint64(coin.ContentBytes()); got != c.Amount || coin.Replication() != 0 || coin.Fees() != 0 {
				t.Errorf("coin %d: balance %d, replication %d, deposit %d, want a singleton of %d", i, got, coin.Replication(), coin.Fees(), c.Amount)
			}
		}
	}
}
