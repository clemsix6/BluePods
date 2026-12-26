package harness

import (
	"fmt"

	"BluePods/internal/network"
)

// objectVersion names one version of one object.
type objectVersion struct {
	id      [32]byte // id is the object identifier
	version uint64   // version is the version of its body
}

// heldCopy is the first copy seen of an object version, and where.
type heldCopy struct {
	node   int      // node is the index of the node holding the copy
	digest [32]byte // digest is the copy's content digest
}

// checkObjects verifies the bodies nodes hold, which the convergence checksum
// cannot cover for a replicated object: on each node a body carries the version
// and the owner the tracker says, and two holders of one object at one version
// hold the same bytes. Comparing per version keeps the check valid between nodes
// at different rounds. It is a pure function so it can be unit tested against a
// fabricated sweep.
func checkObjects(fps map[int]network.FingerprintResponse) error {
	seen := make(map[objectVersion]heldCopy)

	for i, fp := range fps {
		for _, o := range fp.Objects {
			if err := checkHeldObject(i, o); err != nil {
				return err
			}

			key := objectVersion{id: o.ID, version: o.Version}
			if first, ok := seen[key]; ok && first.digest != o.Digest {
				return fmt.Errorf("objects: nodes %d and %d hold different bytes for object %x at version %d",
					first.node, i, o.ID[:4], o.Version)
			}
			seen[key] = heldCopy{node: i, digest: o.Digest}
		}
	}

	return nil
}

// checkHeldObject verifies one held body against its own node's tracker.
func checkHeldObject(node int, o network.HeldObject) error {
	if o.Version != o.TrackedVersion {
		return fmt.Errorf("objects: node %d holds object %x at version %d, its tracker says %d",
			node, o.ID[:4], o.Version, o.TrackedVersion)
	}

	if !o.OwnerTracked {
		return fmt.Errorf("objects: node %d holds object %x with an owner its tracker does not know", node, o.ID[:4])
	}

	return nil
}

// checkFrozenSets verifies that all nodes froze the same validator set for each
// epoch. The convergence checksum covers the LIVE set only, while the frozen one
// decides who holds an object and whose vote counts. The last freeze of an epoch
// is what is compared, because the genesis committee is refrozen on every
// registration until it is complete. It is a pure function of the nodes' journals.
func checkFrozenSets(nodes []*Node) error {
	rootByEpoch := make(map[uint64]string)

	for _, n := range nodes {
		for epoch, root := range lastFrozenRoots(n) {
			if existing, ok := rootByEpoch[epoch]; ok && existing != root {
				return fmt.Errorf("validators: epoch %d frozen with two different sets: roots %s and %s (contradiction observed on node %d)",
					epoch, existing, root, n.Index)
			}
			rootByEpoch[epoch] = root
		}
	}

	return nil
}

// lastFrozenRoots returns the last validator-set root a node froze per epoch.
func lastFrozenRoots(n *Node) map[uint64]string {
	roots := make(map[uint64]string)

	for _, e := range n.Journal().Events("epoch.validators.frozen") {
		epoch, ok := attrUint64(e.Attrs["epoch"])
		root, isString := e.Attrs["root"].(string)
		if ok && isString {
			roots[epoch] = root
		}
	}

	return roots
}
