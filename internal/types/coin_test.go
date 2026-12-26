package types

import (
	"reflect"
	"testing"
)

// TestObjectT_EncodeKeepsEveryField copies an object whose every field is set. The
// first check is what makes the second one hold for a field added to the schema: a
// field this test forgets to set fails it.
func TestObjectT_EncodeKeepsEveryField(t *testing.T) {
	full := ObjectT{
		Id: []byte{1}, Version: 2, Owner: []byte{3}, Replication: 4, Content: []byte{5},
		Fees: 6, ParentKind: 7, Kind: ObjectKindDelegation,
	}

	fields := reflect.ValueOf(full)
	for i := 0; i < fields.NumField(); i++ {
		if fields.Field(i).IsZero() {
			t.Errorf("field %s is not set by this test", fields.Type().Field(i).Name)
		}
	}

	if got := GetRootAsObject(full.Encode(), 0).UnPack(); !reflect.DeepEqual(*got, full) {
		t.Errorf("copy = %+v, want %+v", *got, full)
	}
}

// TestCoinBalance covers what counts as a coin.
func TestCoinBalance(t *testing.T) {
	coin := ObjectT{Content: CoinContent(42), Kind: ObjectKindCoin}

	cases := []struct {
		name   string         // name describes the case
		change func(*ObjectT) // change turns the coin into the object under test
		ok     bool           // ok reports whether it is still a coin
	}{
		{"coin", func(*ObjectT) {}, true},
		{"object with a coin's content", func(o *ObjectT) { o.Kind = ObjectKindObject }, false},
		{"delegation position", func(o *ObjectT) { o.Kind = ObjectKindDelegation }, false},
		{"kind outside the schema", func(o *ObjectT) { o.Kind = 200 }, false},
		{"replicated", func(o *ObjectT) { o.Replication = 1 }, false},
		{"no content", func(o *ObjectT) { o.Content = nil }, false},
		{"content too short", func(o *ObjectT) { o.Content = o.Content[:7] }, false},
		{"content too long", func(o *ObjectT) { o.Content = append(CoinContent(42), 0) }, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			obj := coin
			c.change(&obj)

			balance, err := CoinBalance(GetRootAsObject(obj.Encode(), 0))
			if c.ok != (err == nil) || (c.ok && balance != 42) {
				t.Fatalf("balance=%d err=%v, want a coin: %v", balance, err, c.ok)
			}
		})
	}
}
