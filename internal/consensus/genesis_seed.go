package consensus

import (
	"BluePods/internal/events"
	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// SeedGenesis writes the state the network starts from and makes it the node's own.
// Genesis is state, not transactions. The founders' stakes are not in it: they are in
// the set given to New, which the adoption record persists.
//
// Everything lands in one write, whatever the number of coins. A start recognizes a
// seeded directory by its fingerprint alone, so a node killed at any moment finds
// either nothing, and seeds again, or the whole genesis, and never seeds twice: that
// would bring every balance back to its first value.
//
// It must be called after SetFeeSystem, which gives the coin store, and before Start,
// on an empty data directory. It decides no round.
func (d *DAG) SeedGenesis(is genesis.InitialState, network [32]byte) {
	d.commitMu.Lock()
	defer d.commitMu.Unlock()

	d.store.ledger.Begin()

	for _, coin := range is.Coins {
		d.seedCoin(coin)
	}

	// The stakes were never in a coin: they count in the supply and as bonded.
	d.coinStore.SetTotalSupply(is.Supply)
	d.coinStore.SetCoinsTotal(is.Supply - is.Bonded)

	d.recordAdoption(network)
	d.store.ledger.Commit()

	events.GenesisSeeded(network, d.validators.Len(), is.Supply)
}

// seedCoin stores one starting coin and tracks it like every object a transaction
// creates. The tracker selects the singletons hashed into the convergence
// fingerprint and feeds the index: an untracked coin would escape both.
func (d *DAG) seedCoin(data []byte) {
	d.coinStore.SetObject(data)

	coin := types.GetRootAsObject(data, 0)

	var id, owner [32]byte
	copy(id[:], coin.IdBytes())
	copy(owner[:], coin.OwnerBytes())

	d.TrackObject(id, coin.Version(), coin.Replication(), coin.Fees(), coin.ParentKind(), owner)
}
