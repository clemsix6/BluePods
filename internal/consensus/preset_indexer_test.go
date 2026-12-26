package consensus

import "BluePods/internal/index"

// presetIndexer wires an index a test has already filled: it skips the
// construction backfill's rebuild, which would replace those trees with the
// ones derived from the DAG's own state. Every other feed reaches the wrapped
// index.
type presetIndexer struct{ indexer }

// BuildFromState does nothing, keeping the trees the test prepared.
func (presetIndexer) BuildFromState([]index.TrackerEntry, []index.DomainLeaf, []index.ValidatorLeaf) {
}
