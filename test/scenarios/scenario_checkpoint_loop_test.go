package scenarios

import (
	"testing"
	"time"

	"BluePods/internal/index"
	"BluePods/pkg/client"
	"BluePods/test/harness"
)

// TestScenarioCheckpointLoop mints checkpoints without a pause over several short epochs,
// the way main did and the way this branch does, and counts those that cover no head.
func TestScenarioCheckpointLoop(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, domainsScenarioSize, harness.WithEpochLength(domainsEpochLength))
	waitNextBoundary(t, c.Node(0))

	for name, mint := range map[string]func(*testing.T, *client.QUICTransport) client.Checkpoint{
		"before": mintCheckpointBefore, "after": mintCheckpoint,
	} {
		t.Run(name, func(t *testing.T) {
			transport := client.NewQUICTransport(c.Node(2).QUICAddr)
			tried, useless := 0, 0
			for start := time.Now(); time.Since(start) < 45*time.Second; tried++ {
				if _, err := client.NewLightClient(c.Client(2), mint(t, transport)).Anchor(); err != nil {
					useless++
					t.Logf("%v", err)
				}
				time.Sleep(300 * time.Millisecond) // the node limits how often one address may ask
			}
			t.Logf("measured: %s: %d checkpoints of %d cover no head", name, useless, tried)
			if useless > 0 {
				t.Fail()
			}
		})
	}
}

func mintCheckpointBefore(t *testing.T, transport *client.QUICTransport) client.Checkpoint {
	t.Helper()

	bundle, err := transport.GetIndexAnchor()
	requireNoErr(t, err)
	if !bundle.Found {
		t.Fatalf("no quorate index anchor bundle to mint a checkpoint from")
	}

	vt, err := transport.GetValidatorTree(bundle.Epoch)
	requireNoErr(t, err)
	if !vt.Found {
		vt, err = transport.GetValidatorTree(vt.Epoch)
		requireNoErr(t, err)
	}
	if !vt.Found {
		t.Fatalf("node serves no validator tree for its own reported epoch %d", vt.Epoch)
	}

	leaves := make([]index.ValidatorLeaf, 0, len(vt.Leaves))
	for i, raw := range vt.Leaves {
		leaf, ok := index.DecodeValidatorLeaf(raw)
		if !ok {
			t.Fatalf("validator tree epoch %d: leaf %d does not decode", vt.Epoch, i)
		}
		leaves = append(leaves, leaf)
	}

	return client.Checkpoint{
		Epoch:            vt.Epoch,
		IndexRoot:        bundle.IndexRoot,
		ValidatorSetHash: index.ValidatorRootOf(leaves),
	}
}
