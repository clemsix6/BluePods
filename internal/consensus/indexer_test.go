package consensus

import (
	"testing"

	"BluePods/internal/index"
)

// newIndexedDAG builds a DAG over the given founders with a real index manager wired at
// construction, as the node does.
func newIndexedDAG(t *testing.T, founders *ValidatorSet, opts ...Option) (*DAG, *index.Manager) {
	t.Helper()

	idx := index.NewManager()
	opts = append(opts, WithIndexer(idx), WithDomainStore(newMockDomainStore()), WithDeferredStart())
	dag := New(newTestStorage(t), newLiveSet(founders.All()), nil, testSystemPod, 0, newTestValidator().privKey, nil, opts...)
	t.Cleanup(func() { dag.Close() })

	return dag, idx
}

// TestValidatorTreeUnchangedByEpoch0Registration_Critical guards the validator tree of
// the index against a fork inside epoch 0: a registration and a bond committed there
// leave the root of a running node equal to the one a restarted node rebuilds. Both
// must read the founders. A running node that kept its boot tree while a restarted one
// rebuilt from the live set would anchor another root than the rest of the network.
func TestValidatorTreeUnchangedByEpoch0Registration_Critical(t *testing.T) {
	_, founders := newTestValidatorSet(2)
	registrant := newTestValidator()

	running, live := newIndexedDAG(t, founders)
	atBoot := live.Root()

	admitCommittedMember(running, registrant, testStake)

	if live.Root() != atBoot {
		t.Fatal("a registration in epoch 0 moved the validator tree of a running node")
	}

	_, rebuilt := newIndexedDAG(t, founders, WithSyncedValidators(running.validators.All()))
	if rebuilt.Root() != atBoot {
		t.Fatalf("a restarted node rebuilds root %x, the running one holds %x", rebuilt.Root(), atBoot)
	}
}
