package consensus

import (
	"testing"

	"BluePods/internal/genesis"
)

// TestFounderKeepsItsRewardCoin checks that a founder's reward coin reaches the live set
// of a fresh chain. Without one, the founder's liquid reward share has no coin to land
// in at any boundary.
func TestFounderKeepsItsRewardCoin(t *testing.T) {
	founder := newTestValidator()
	coin := Hash(genesis.GenesisCoinID(founder.pubKey))

	founders := stakedSet([]Hash{founder.pubKey})
	founders.SetRewardCoin(founder.pubKey, coin)

	dag := openFounded(t, newTestStorage(t), founders)
	network := &genesis.Network{Coins: []genesis.Coin{{Owner: genesis.Hex32(founder.pubKey), Amount: 1000}}}
	dag.SeedGenesis(network.InitialState(), network.ID())

	if got := dag.validators.Get(founder.pubKey); got.RewardCoin != coin {
		t.Errorf("founder reward coin = %x, want its own starting coin %x", got.RewardCoin, coin)
	}
}
