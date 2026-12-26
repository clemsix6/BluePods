package attest

import "testing"

// TestVerifyAggregatedBatchEmpty checks that an empty batch returns an empty,
// non-nil result.
func TestVerifyAggregatedBatchEmpty(t *testing.T) {
	got := VerifyAggregatedBatch(nil)
	if got == nil || len(got) != 0 {
		t.Errorf("empty batch: got %v, want empty slice", got)
	}
}
