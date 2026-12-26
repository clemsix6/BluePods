package attest

import "testing"

// TestSignerBitmap tests bitmap building and parsing.
func TestSignerBitmap(t *testing.T) {
	tests := []struct {
		indices []int
		total   int
	}{
		{[]int{0}, 8},
		{[]int{7}, 8},
		{[]int{0, 1, 2}, 8},
		{[]int{0, 7}, 8},
		{[]int{0, 8, 15}, 16},
		{[]int{0, 2, 4, 6, 8, 10}, 12},
		{[]int{}, 8},
	}

	for _, tc := range tests {
		bitmap := BuildSignerBitmap(tc.indices, tc.total)
		parsed := ParseSignerBitmap(bitmap)

		// Check length
		expectedBytes := (tc.total + 7) / 8
		if len(bitmap) != expectedBytes {
			t.Errorf("bitmap size for total=%d: got %d, want %d", tc.total, len(bitmap), expectedBytes)
		}

		// Check round-trip
		if len(tc.indices) != len(parsed) {
			t.Errorf("parsed length mismatch: got %d, want %d", len(parsed), len(tc.indices))
			continue
		}

		for i, idx := range tc.indices {
			if parsed[i] != idx {
				t.Errorf("parsed[%d] = %d, want %d", i, parsed[i], idx)
			}
		}
	}
}

// TestSignerBitmapInvalidIndex tests bitmap with out-of-range indices.
func TestSignerBitmapInvalidIndex(t *testing.T) {
	// Negative index should be ignored
	bitmap := BuildSignerBitmap([]int{-1, 0, 1}, 8)
	parsed := ParseSignerBitmap(bitmap)

	if len(parsed) != 2 || parsed[0] != 0 || parsed[1] != 1 {
		t.Errorf("invalid index should be ignored: got %v", parsed)
	}

	// Index >= total should be ignored
	bitmap = BuildSignerBitmap([]int{0, 8}, 8)
	parsed = ParseSignerBitmap(bitmap)

	if len(parsed) != 1 || parsed[0] != 0 {
		t.Errorf("out-of-range index should be ignored: got %v", parsed)
	}
}
