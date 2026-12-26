package state

import (
	"math"
	"strings"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

var (
	rulesPod   = Hash{0x5D} // rulesPod is the system pod in these tests
	otherPod   = Hash{0x5E} // otherPod is a developer's pod
	rulesOwner = Hash{0x01} // rulesOwner sends the transactions and owns the objects
	gasCoinID  = Hash{0x90} // gasCoinID pays for the transactions

	rulesTxHash = Hash{0x77} // rulesTxHash is the hash of the transactions
)

// ruleCase is one pod output judged against the transaction it answers.
type ruleCase struct {
	name     string                  // name describes the case
	pod      Hash                    // pod is the pod called, the system pod when zero
	stored   []*types.ObjectT        // stored is what the node holds
	attached []*types.ObjectT        // attached is what the transaction carries beside it
	refs     []genesis.ObjectRefData // refs are the mutable references
	reps     []uint16                // reps are the declared created replications
	deleted  []Hash                  // deleted is the declared deletion set
	updated  []*types.ObjectT        // updated is what the pod returns as changed
	created  []*types.ObjectT        // created is what the pod returns as new
	refusal  string                  // refusal is part of the expected error, empty when accepted
}

// coin builds a singleton coin owned by rulesOwner.
func coin(id Hash, balance uint64) *types.ObjectT {
	return &types.ObjectT{Id: id[:], Version: 1, Owner: rulesOwner[:], Content: types.CoinContent(balance), Kind: types.ObjectKindCoin}
}

// plainObject builds an application's object owned by rulesOwner.
func plainObject(id Hash, replication uint16, content string) *types.ObjectT {
	return &types.ObjectT{Id: id[:], Version: 1, Owner: rulesOwner[:], Replication: replication, Content: []byte(content)}
}

// changed returns a copy of obj after change.
func changed(obj *types.ObjectT, change func(*types.ObjectT)) *types.ObjectT {
	next := *obj
	change(&next)

	return &next
}

// refsTo references each object mutably by ID.
func refsTo(ids ...Hash) []genesis.ObjectRefData {
	refs := make([]genesis.ObjectRefData, len(ids))
	for i, id := range ids {
		refs[i] = genesis.ObjectRefData{ID: id, Version: 1}
	}

	return refs
}

// podOutput serializes a pod's answer.
func podOutput(updated, created []*types.ObjectT) *types.PodExecuteOutput {
	builder := flatbuffers.NewBuilder(1024)

	vector := func(objects []*types.ObjectT, start func(*flatbuffers.Builder, int) flatbuffers.UOffsetT) flatbuffers.UOffsetT {
		offsets := make([]flatbuffers.UOffsetT, len(objects))
		for i, obj := range objects {
			offsets[i] = obj.Pack(builder)
		}

		start(builder, len(offsets))
		for i := len(offsets) - 1; i >= 0; i-- {
			builder.PrependUOffsetT(offsets[i])
		}

		return builder.EndVector(len(offsets))
	}

	updatedVec := vector(updated, types.PodExecuteOutputStartUpdatedObjectsVector)
	createdVec := vector(created, types.PodExecuteOutputStartCreatedObjectsVector)

	return types.GetRootAsPodExecuteOutput(finishOutput(builder, createdVec, updatedVec, 0), 0)
}

// judge runs one case through the validation every pod output goes through.
func (c ruleCase) judge(t *testing.T, s *State) error {
	t.Helper()

	for _, obj := range c.stored {
		s.SetObject(obj.Encode())
	}

	inputs := make([]*types.Object, len(c.attached))
	for i, obj := range c.attached {
		inputs[i] = types.GetRootAsObject(obj.Encode(), 0)
	}

	pod := c.pod
	if pod == (Hash{}) {
		pod = rulesPod
	}

	body := genesis.BuildUnsignedTxBytesSponsored(rulesOwner[:], pod, "f", nil, c.reps, 0,
		gasCoinID[:], c.refs, nil, genesis.Sponsorship{}, concatIDs(c.deleted), nil)
	tx := types.GetRootAsTransaction(body, 0)

	return s.validateOutput(podOutput(c.updated, c.created), tx, rulesTxHash, s.resolveMutableObjects(tx, inputs))
}

// runRules judges each case on a fresh node.
func runRules(t *testing.T, cases []ruleCase) {
	t.Helper()

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := New(newTestStorage(t), nil)
			s.SetSystemPod(rulesPod)

			err := c.judge(t, s)
			if c.refusal == "" && err != nil {
				t.Fatalf("refused: %v", err)
			}

			if c.refusal != "" && (err == nil || !strings.Contains(err.Error(), c.refusal)) {
				t.Fatalf("error = %v, want one saying %q", err, c.refusal)
			}
		})
	}
}

// TestOutputRules_Created covers what each pod may create.
func TestOutputRules_Created(t *testing.T) {
	source := Hash{0x10}
	split := []*types.ObjectT{coin(source, 60)}
	position := &types.ObjectT{Owner: rulesOwner[:], Content: make([]byte, delegationContentSize), Kind: types.ObjectKindDelegation}
	replicated := changed(coin(Hash{}, 40), func(o *types.ObjectT) { o.Replication = 10 })

	base := ruleCase{stored: []*types.ObjectT{coin(source, 100)}, refs: refsTo(source), reps: []uint16{0}}
	with := func(name string, pod Hash, reps []uint16, updated []*types.ObjectT, created *types.ObjectT, refusal string) ruleCase {
		c := base
		c.name, c.pod, c.reps, c.updated, c.created, c.refusal = name, pod, reps, updated, []*types.ObjectT{created}, refusal

		return c
	}

	runRules(t, []ruleCase{
		with("system pod splits a coin", rulesPod, []uint16{0}, split, coin(Hash{}, 40), ""),
		with("developer pod splits a coin", otherPod, []uint16{0}, split, coin(Hash{}, 40), "cannot create"),
		with("coin out of nothing", rulesPod, []uint16{0}, nil, coin(Hash{}, 40), "0 before execution and 40 after"),
		with("empty coin", rulesPod, []uint16{0}, nil, coin(Hash{}, 0), ""),
		with("replicated coin", rulesPod, []uint16{10}, split, replicated, "not a singleton"),
		with("delegation position", rulesPod, []uint16{0}, nil, position, "cannot create"),
		with("plain object by a developer pod", otherPod, []uint16{10}, nil, plainObject(Hash{}, 10, "data"), ""),
		with("replication below the declared one", otherPod, []uint16{10}, nil, plainObject(Hash{}, 0, "data"), "declared 10"),
		with("replication above the declared one", otherPod, []uint16{0}, nil, plainObject(Hash{}, 10, "data"), "declared 0"),
	})
}

// TestOutputRules_CreatedUnderAnother verifies an object may hang under one the
// same output creates, and only through the one kind of parent that counts it as a
// child: under any other, its parent could be deleted from under it.
func TestOutputRules_CreatedUnderAnother(t *testing.T) {
	parent := computeObjectID(rulesTxHash, 0)
	under := func(name string, kind byte, refusal string) ruleCase {
		child := changed(plainObject(Hash{}, 0, "child"), func(o *types.ObjectT) { o.Owner, o.ParentKind = parent[:], kind })

		return ruleCase{name: name, pod: otherPod, reps: []uint16{0, 0},
			created: []*types.ObjectT{plainObject(Hash{}, 0, "parent"), child}, refusal: refusal}
	}

	runRules(t, []ruleCase{
		under("as its child", parentKindObject, ""),
		under("through an unknown kind of parent", parentKindObject+1, "unauthorized parent"),
	})
}

// TestContentSizes verifies the size limit holds at its exact value, for what a pod
// creates and for what it changes.
func TestContentSizes(t *testing.T) {
	sized := func(size int) []*types.ObjectT {
		return []*types.ObjectT{plainObject(Hash{1}, 0, "small"), plainObject(Hash{2}, 0, strings.Repeat("x", size))}
	}
	full, over := sized(types.MaxObjectContent), sized(types.MaxObjectContent+1)

	cases := map[string]struct {
		updated []*types.ObjectT // updated is what the pod returns as changed
		created []*types.ObjectT // created is what the pod returns as new
		refusal string           // refusal is part of the expected error, empty when accepted
	}{
		"created at the limit":      {created: full},
		"created one byte over":     {created: over, refusal: "created object"},
		"updated at the limit":      {updated: full},
		"updated one byte over":     {updated: over, refusal: "updated object"},
		"both, the second at fault": {updated: over, created: full, refusal: "updated object"},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := validateContentSizes(podOutput(c.updated, c.created))
			if (err != nil) != (c.refusal != "") {
				t.Fatalf("error = %v, want one saying %q", err, c.refusal)
			}
			if err != nil && !strings.Contains(err.Error(), c.refusal) {
				t.Fatalf("error = %v, want one saying %q", err, c.refusal)
			}
		})
	}
}

// TestOutputRules_NoSystemPodNamed verifies a node that was never told which pod is
// the system pod lets none create a coin, the zero pod ID included.
func TestOutputRules_NoSystemPodNamed(t *testing.T) {
	for _, pod := range []Hash{rulesPod, {}} {
		s := New(newTestStorage(t), nil)

		body := genesis.BuildUnsignedTxBytesSponsored(rulesOwner[:], pod, "f", nil, []uint16{0}, 0, nil, nil, nil, genesis.Sponsorship{}, nil, nil)
		output := podOutput(nil, []*types.ObjectT{coin(Hash{}, 0)})

		if err := s.validateCreatedKinds(output, types.GetRootAsTransaction(body, 0)); err == nil {
			t.Errorf("pod %x created a coin on a node with no system pod", pod[:1])
		}
	}
}

// TestOutputRules_Updated covers what a pod may change.
func TestOutputRules_Updated(t *testing.T) {
	a, b, obj, pos := Hash{0x10}, Hash{0x11}, Hash{0x12}, Hash{0x13}

	position := &types.ObjectT{Id: pos[:], Owner: rulesOwner[:], Content: make([]byte, delegationContentSize), Kind: types.ObjectKindDelegation}
	disguised := changed(plainObject(obj, 0, "12345678"), func(o *types.ObjectT) { o.Kind = types.ObjectKindCoin })
	hidden := changed(coin(a, 100), func(o *types.ObjectT) { o.Kind = types.ObjectKindObject })
	former := Hash{0x02}
	stale := changed(plainObject(obj, 10, "old"), func(o *types.ObjectT) { o.Owner = former[:] })

	runRules(t, []ruleCase{
		{name: "merge", stored: []*types.ObjectT{coin(a, 100), coin(b, 40)}, refs: refsTo(a, b),
			updated: []*types.ObjectT{coin(a, 140), coin(b, 0)}},
		{name: "merge by a developer pod", pod: otherPod, stored: []*types.ObjectT{coin(a, 100), coin(b, 40)}, refs: refsTo(a, b),
			updated: []*types.ObjectT{coin(a, 0), coin(b, 140)}},
		{name: "merge that forgets a source", stored: []*types.ObjectT{coin(a, 100), coin(b, 40)}, refs: refsTo(a, b),
			updated: []*types.ObjectT{coin(a, 140)}, refusal: "100 before execution and 140 after"},
		{name: "balance lost", stored: []*types.ObjectT{coin(a, 100)}, refs: refsTo(a),
			updated: []*types.ObjectT{coin(a, 99)}, refusal: "100 before execution and 99 after"},
		{name: "sum past the largest balance", stored: []*types.ObjectT{coin(a, 1), coin(b, 1)}, refs: refsTo(a, b),
			updated: []*types.ObjectT{coin(a, math.MaxUint64), coin(b, 3)}, refusal: "overflow"},
		{name: "coin not declared mutable", stored: []*types.ObjectT{coin(a, 100), coin(b, 40)}, refs: refsTo(a),
			attached: []*types.ObjectT{coin(b, 40)}, updated: []*types.ObjectT{coin(a, 140), coin(b, 0)}, refusal: "not a mutable reference"},
		{name: "same coin twice", stored: []*types.ObjectT{coin(a, 100)}, refs: refsTo(a, a),
			updated: []*types.ObjectT{coin(a, 200), coin(a, 0)}, refusal: "appears twice"},
		{name: "attached copy of a coin with more in it", stored: []*types.ObjectT{coin(a, 100)}, refs: refsTo(a),
			attached: []*types.ObjectT{coin(a, 900)}, updated: []*types.ObjectT{coin(a, 900)}, refusal: "100 before execution and 900 after"},
		{name: "object turned into a coin", stored: []*types.ObjectT{plainObject(obj, 0, "12345678")}, refs: refsTo(obj),
			updated: []*types.ObjectT{disguised}, refusal: "changed its kind"},
		{name: "coin turned into an object", stored: []*types.ObjectT{coin(a, 100)}, refs: refsTo(a),
			updated: []*types.ObjectT{hidden}, refusal: "changed its kind"},
		{name: "coin with a longer content", stored: []*types.ObjectT{coin(a, 100)}, refs: refsTo(a),
			updated: []*types.ObjectT{changed(coin(a, 100), func(o *types.ObjectT) { o.Content = append(o.Content, 0) })}, refusal: "9 bytes"},
		{name: "delegation position", stored: []*types.ObjectT{position}, refs: refsTo(pos),
			updated: []*types.ObjectT{position}, refusal: "not a pod's to change"},
		{name: "replicated object", attached: []*types.ObjectT{plainObject(obj, 10, "old")}, refs: refsTo(obj),
			updated: []*types.ObjectT{plainObject(obj, 10, "new")}},
		{name: "replicated object, over an outdated local copy", stored: []*types.ObjectT{stale}, attached: []*types.ObjectT{plainObject(obj, 10, "old")},
			refs: refsTo(obj), updated: []*types.ObjectT{plainObject(obj, 10, "new")}},
		{name: "replicated object, given back its former owner", stored: []*types.ObjectT{stale}, attached: []*types.ObjectT{plainObject(obj, 10, "old")},
			refs: refsTo(obj), updated: []*types.ObjectT{changed(stale, func(o *types.ObjectT) { o.Content = []byte("new") })}, refusal: "parent"},
		{name: "object the node knows nothing of", refs: refsTo(obj),
			updated: []*types.ObjectT{plainObject(obj, 0, "new")}, refusal: "no current copy"},
	})
}

// TestOutputRules_ReachedByDomain verifies a domain name lets a transaction hang a
// new object under the one it names, and change nothing in it.
func TestOutputRules_ReachedByDomain(t *testing.T) {
	id := Hash{0x20}
	child := changed(plainObject(Hash{}, 0, "child"), func(o *types.ObjectT) { o.Owner, o.ParentKind = id[:], parentKindObject })
	byName := ruleCase{refs: []genesis.ObjectRefData{{Domain: "table.app"}}, reps: []uint16{0}, stored: []*types.ObjectT{plainObject(id, 0, "old")}}

	hang, change := byName, byName
	hang.created = []*types.ObjectT{child}
	change.updated = []*types.ObjectT{plainObject(id, 0, "new")}

	for _, c := range []struct {
		ruleCase
		ok bool // ok reports whether the output stands
	}{{hang, true}, {change, false}} {
		s := New(newTestStorage(t), nil)
		s.domains.set(DomainEntry{Name: "table.app", ObjectID: id})

		if err := c.judge(t, s); (err == nil) != c.ok {
			t.Errorf("error = %v, want accepted: %v", err, c.ok)
		}
	}
}

// TestOutputRules_Deleted covers which coins and positions a transaction may delete.
func TestOutputRules_Deleted(t *testing.T) {
	a, b, obj, pos := Hash{0x10}, Hash{0x11}, Hash{0x12}, Hash{0x13}
	position := &types.ObjectT{Id: pos[:], Owner: rulesOwner[:], Content: make([]byte, delegationContentSize), Kind: types.ObjectKindDelegation}
	two := []*types.ObjectT{coin(a, 100), coin(b, 40)}

	runRules(t, []ruleCase{
		{name: "source emptied by the merge", stored: two, refs: refsTo(a, b), deleted: []Hash{b},
			updated: []*types.ObjectT{coin(a, 140), coin(b, 0)}},
		{name: "destination of the merge", stored: two, refs: refsTo(a, b), deleted: []Hash{a},
			updated: []*types.ObjectT{coin(a, 140), coin(b, 0)}, refusal: "still backs value"},
		{name: "funded coin left alone", stored: two, refs: refsTo(a, b), deleted: []Hash{b}, refusal: "still backs value"},
		{name: "empty coin", stored: []*types.ObjectT{coin(a, 0)}, refs: refsTo(a), deleted: []Hash{a}},
		{name: "empty coin that pays", stored: []*types.ObjectT{coin(gasCoinID, 0)}, refs: refsTo(gasCoinID), deleted: []Hash{gasCoinID},
			refusal: "still backs value"},
		{name: "delegation position", stored: []*types.ObjectT{position}, refs: refsTo(pos), deleted: []Hash{pos}, refusal: "has kind Delegation"},
		{name: "plain object", stored: []*types.ObjectT{plainObject(obj, 0, "data")}, refs: refsTo(obj), deleted: []Hash{obj}},
	})
}

// TestApplyDeletedObjects_OnlyWhatIsReferenced verifies a declared deletion the
// transaction does not also reference mutably removes nothing. Consensus settles
// no deposit for it, and a node that skips the execution would keep the object.
func TestApplyDeletedObjects_OnlyWhatIsReferenced(t *testing.T) {
	s := New(newTestStorage(t), nil)

	kept, dropped := Hash{0x30}, Hash{0x31}
	s.SetObject(plainObject(kept, 0, "kept").Encode())
	s.SetObject(plainObject(dropped, 0, "dropped").Encode())

	body := genesis.BuildUnsignedTxBytesSponsored(rulesOwner[:], rulesPod, "f", nil, nil, 0, nil,
		refsTo(dropped), nil, genesis.Sponsorship{}, concatIDs([]Hash{kept, dropped, dropped}), nil)
	s.applyDeletedObjects(types.GetRootAsTransaction(body, 0))

	if s.GetObject(kept) == nil {
		t.Error("an object the transaction does not reference was deleted")
	}

	if s.GetObject(dropped) != nil {
		t.Error("the referenced object was kept")
	}
}

// TestCountCoins verifies the recount sums the coins alone, whatever else looks
// like one, and says so when the total is impossible.
func TestCountCoins(t *testing.T) {
	db := newTestStorage(t)
	s := New(db, nil)

	if total, err := CountCoins(db); err != nil || total != 0 {
		t.Fatalf("empty state: total=%d err=%v", total, err)
	}

	s.SetTotalSupply(1_000) // a counter, stored beside the objects
	s.SetObject(coin(Hash{0x10}, 100).Encode())
	s.SetObject(coin(Hash{0x11}, 40).Encode())
	s.SetObject(plainObject(Hash{0x12}, 0, "12345678").Encode())
	s.SetObject(buildPositionObject(Hash{0x13}, rulesOwner, Hash{0x02}, 7))

	if total, err := CountCoins(db); err != nil || total != 140 {
		t.Fatalf("total=%d err=%v, want 140", total, err)
	}

	s.SetObject(coin(Hash{0x14}, math.MaxUint64).Encode())
	if _, err := CountCoins(db); err == nil {
		t.Error("a total past the largest balance was reported as a sum")
	}
}
