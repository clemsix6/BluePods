package consensus

import "BluePods/internal/types"

// CommitATX runs one attested transaction through the commit path. It is there for
// the tests that live outside this package because they need one that imports it.
func (d *DAG) CommitATX(atx []byte) {
	d.executeTx(types.GetRootAsAttestedTransaction(atx, 0), 1, Hash{}, nil, Hash{})
}
