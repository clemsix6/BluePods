package storage

import (
	"testing"

	"github.com/cockroachdb/pebble/vfs"
)

// TestReplaceLeavesOnlyTheNewContent replaces the content of a storage, empty or
// not, and cuts the power at every byte: what is found again is the old content
// whole or the new one whole.
func TestReplaceLeavesOnlyTheNewContent(t *testing.T) {
	disk := vfs.NewMem()
	s, err := open("db", disk)
	if err != nil {
		t.Fatal(err)
	}

	steps := []struct {
		pairs []KeyValue // pairs is the new content
		want  string     // want is everything the storage must then hold
	}{
		{pairs: []KeyValue{{Key: []byte("a"), Value: []byte("1")}, {Key: []byte("m"), Value: []byte("1")}, {Key: []byte{0xff, 0xff}, Value: []byte("1")}}, want: "a=1 m=1 \xff\xff=1"},
		{pairs: []KeyValue{{Key: []byte("m"), Value: []byte("2")}, {Key: []byte("z"), Value: []byte("2")}}, want: "m=2 z=2"},
		{pairs: nil, want: ""},
		{pairs: []KeyValue{{Key: []byte("b"), Value: []byte("3")}}, want: "b=3"},
	}

	complete := map[string]bool{"": true}
	for i, step := range steps {
		if err := s.Replace(step.pairs); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if got := dump(t, s); got != step.want {
			t.Errorf("step %d: the storage holds %q, want %q", i, got, step.want)
		}
		complete[step.want] = true
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	requireCutsLeave(t, disk, complete)
}
