package index

import (
	"math/rand"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// answers is one pass of every query over a fixed set of names and IDs.
type answers struct {
	domains    []DomainAnswer
	children   []ChildrenAnswer
	ancestors  []AncestorAnswer
	validators ValidatorAnswer
}

// ask runs every query against m.
func ask(m *Manager, names []string, ids [][32]byte) answers {
	var a answers
	for _, name := range names {
		a.domains = append(a.domains, m.ResolveDomain(name))
	}
	for _, id := range ids {
		a.children = append(a.children, m.ListChildren(id))
		a.ancestors = append(a.ancestors, m.Ancestors(id))
	}
	a.validators = m.ValidatorSet()

	return a
}

// randomChange applies one random write of the commit path to m.
func randomChange(rng *rand.Rand, m *Manager, names []string, ids [][32]byte) {
	id, parent := ids[rng.Intn(len(ids))], ids[rng.Intn(len(ids))]
	name := names[rng.Intn(len(names))]

	switch rng.Intn(10) {
	case 0, 1:
		m.RemoveObject(id)
	case 2:
		m.RemoveDomain(name)
	case 3:
		m.ApplyDomain(name, id, parent, rng.Uint64())
	case 4:
		m.RebuildValidators([]ValidatorLeaf{{Pubkey: id, CappedStake: rng.Uint64()}, {Pubkey: parent}})
	default:
		m.ApplyEdge(id, byte(rng.Intn(2)), parent)
	}
}

// queryPool returns the names and IDs the random changes draw from, few enough that
// entries are overwritten, moved, removed and created again.
func queryPool() (names []string, ids [][32]byte) {
	for i := 0; i < 12; i++ {
		names = append(names, string(rune('a'+i))+".pod")
	}
	for i := 0; i < 40; i++ {
		ids = append(ids, testID("object", i))
	}

	return names, ids
}

// TestManager_QueriesTakeNoLockOfTheCommit asks every query while the commit path is in
// the middle of a write. A query that needed the lock would never return.
func TestManager_QueriesTakeNoLockOfTheCommit(t *testing.T) {
	m := NewManager()
	names, ids := queryPool()
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 200; i++ {
		randomChange(rng, m, names, ids)
	}
	m.SetFrontier(1)

	m.treeMu.Lock()
	defer m.treeMu.Unlock()

	answered := make(chan struct{})
	go func() {
		ask(m, names, ids)
		close(answered)
	}()

	select {
	case <-answered:
	case <-time.After(30 * time.Second):
		t.Fatal("a query waits for the lock the commit path holds")
	}
}

// TestManager_CommitNeverWaitsForReaders counts the writes that find the lock of the trees
// taken while readers list a large parent without a pause. It counts them rather than
// timing them, so a loaded machine changes nothing to the result.
func TestManager_CommitNeverWaitsForReaders(t *testing.T) {
	if runtime.GOARCH == "wasm" {
		t.Skip("readers and a writer at the same time need several threads, and a page has one")
	}

	const children, readers, writes = 20000, 8, 2000
	m := NewManager()
	owner := testID("owner", 0)
	for i := 0; i < children; i++ {
		m.ApplyEdge(testID("child", i), KeyRootKind, owner)
	}
	m.SetFrontier(1)

	var stop atomic.Bool
	var started, finished sync.WaitGroup
	started.Add(readers)
	for range readers {
		finished.Go(func() {
			m.ListChildren(owner)
			started.Done()
			for !stop.Load() {
				m.ListChildren(owner)
				m.Ancestors(owner)
				m.ResolveDomain("a.pod")
				m.ValidatorSet()
			}
		})
	}
	started.Wait()

	waits := 0
	for i := 0; i < writes; i++ {
		if m.treeMu.TryLock() {
			m.treeMu.Unlock()
		} else {
			waits++
		}
		m.ApplyEdge(testID("late", i), KeyRootKind, testID("other", i))
		m.SetFrontier(uint64(i + 2))
	}
	stop.Store(true)
	finished.Wait()

	if waits != 0 {
		t.Errorf("%d writes out of %d found the lock taken by a reader, want 0", waits, writes)
	}
}

// TestManager_OnlyLongEnumerationsWaitTheirTurn verifies that a short enumeration goes
// through while a long one runs, and that a long one that had to wait answers from the
// version of the moment, not from the one it found when it was asked.
func TestManager_OnlyLongEnumerationsWaitTheirTurn(t *testing.T) {
	m := NewManager()
	large, small := testID("large", 0), testID("small", 0)
	for i := 0; i < longEnumeration; i++ {
		m.ApplyEdge(testID("child", i), KeyRootKind, large)
	}
	m.ApplyEdge(testID("only", 0), KeyRootKind, small)
	m.SetFrontier(1)

	m.listMu.Lock()
	if got := len(m.ListChildren(small).Children); got != 1 {
		t.Errorf("short enumeration returned %d children, want 1", got)
	}

	answer := make(chan ChildrenAnswer)
	go func() { answer <- m.ListChildren(large) }()
	select {
	case <-answer:
		t.Error("a long enumeration ran beside another one")
	case <-time.After(50 * time.Millisecond):
	}

	m.ApplyEdge(testID("late", 0), KeyRootKind, large)
	m.SetFrontier(2)
	m.listMu.Unlock()

	if got := <-answer; got.Anchor.Round != 2 || len(got.Children) != longEnumeration+1 {
		t.Errorf("answered round %d with %d children, want round 2 with %d", got.Anchor.Round, len(got.Children), longEnumeration+1)
	}
}

// TestManager_AnswersStayAtTheRecordedRound verifies that what the commit path writes after
// a round shows in no answer before the next round is recorded, and then shows in all.
func TestManager_AnswersStayAtTheRecordedRound(t *testing.T) {
	m := NewManager()
	names, ids := queryPool()
	rng := rand.New(rand.NewSource(2))

	for round := uint64(1); round <= 60; round++ {
		before := ask(m, names, ids)
		for i := 0; i < 25; i++ {
			randomChange(rng, m, names, ids)
		}
		if during := ask(m, names, ids); !reflect.DeepEqual(before, during) {
			t.Fatalf("round %d: an answer changed before the round was recorded", round)
		}

		m.SetFrontier(round)
		assertAnswersProve(t, m, ask(m, names, ids), round, names, ids)
	}
}

// TestManager_OldVersionNeverChanges keeps the version of a round, writes many more rounds,
// and requires the old one to hold exactly what it held, down to the last proof.
func TestManager_OldVersionNeverChanges(t *testing.T) {
	m := NewManager()
	names, ids := queryPool()
	rng := rand.New(rand.NewSource(3))
	for i := 0; i < 300; i++ {
		randomChange(rng, m, names, ids)
	}
	m.SetFrontier(1)

	kept := &Manager{}
	kept.published.Store(m.published.Load())
	want := ask(kept, names, ids)

	for round := uint64(2); round < 80; round++ {
		for i := 0; i < 25; i++ {
			randomChange(rng, m, names, ids)
		}
		m.SetFrontier(round)
	}

	if got := ask(kept, names, ids); !reflect.DeepEqual(got, want) {
		t.Fatal("a version changed after it was published")
	}
	assertAnswersProve(t, m, want, 1, names, ids)
}

// TestManager_IgnoredRoundPublishesNothing records a round again, then an older one, after
// more writes. Neither counts, so no answer may show those writes.
func TestManager_IgnoredRoundPublishesNothing(t *testing.T) {
	m := NewManager()
	names, ids := queryPool()
	rng := rand.New(rand.NewSource(5))
	for i := 0; i < 100; i++ {
		randomChange(rng, m, names, ids)
	}
	m.SetFrontier(5)
	want := ask(m, names, ids)

	for i := 0; i < 100; i++ {
		randomChange(rng, m, names, ids)
	}
	for _, round := range []uint64{5, 4} {
		m.SetFrontier(round)
		if got := ask(m, names, ids); !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d is ignored, and yet an answer changed", round)
		}
	}
}

// TestManager_AnswersCanBeWrittenOver writes over every byte it is given. The trees are
// shared by all the readers, so none of it may reach them.
func TestManager_AnswersCanBeWrittenOver(t *testing.T) {
	m := NewManager()
	names, ids := queryPool()
	rng := rand.New(rand.NewSource(6))
	for i := 0; i < 300; i++ {
		randomChange(rng, m, names, ids)
	}
	m.RebuildValidators([]ValidatorLeaf{{Pubkey: ids[0], CappedStake: 1}, {Pubkey: ids[1], CappedStake: 2}})
	m.SetFrontier(1)

	given := ask(m, names, ids)
	for _, answer := range given.domains {
		clear(answer.Value)
	}
	for _, answer := range given.children {
		clear(answer.Children)
	}
	for _, answer := range given.ancestors {
		for _, edge := range answer.Edges {
			clear(edge.Value)
		}
	}
	for _, value := range given.validators.Values {
		clear(value)
	}

	assertAnswersProve(t, m, ask(m, names, ids), 1, names, ids)
}

// TestManager_ReadersBesideTheCommit has readers check the proofs of what they are given
// while rounds go by. Under -race it also shows that a reader never writes to a tree.
func TestManager_ReadersBesideTheCommit(t *testing.T) {
	m := NewManager()
	names, ids := queryPool()
	rng := rand.New(rand.NewSource(4))
	m.SetFrontier(1)

	var stop atomic.Bool
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for !stop.Load() {
				assertProvenBesideTheCommit(t, m, names, ids)
			}
		})
	}

	for round := uint64(2); round < 200; round++ {
		for i := 0; i < 20; i++ {
			randomChange(rng, m, names, ids)
		}
		m.SetFrontier(round)
	}
	stop.Store(true)
	readers.Wait()
}

// assertProvenBesideTheCommit runs every query once and requires each answer to verify
// against the roots it names, whichever round that is.
func assertProvenBesideTheCommit(t *testing.T, m *Manager, names []string, ids [][32]byte) {
	t.Helper()

	for _, name := range names {
		if a := m.ResolveDomain(name); !Verify(a.Anchor.Roots.Domain, []byte(name), a.Value, a.Proof) {
			t.Error("the proof of a name does not verify")
		}
	}
	for _, id := range ids {
		assertChildrenAnswer(t, m, m.ListChildren(id), id)

		walk := m.Ancestors(id)
		for _, edge := range walk.Edges {
			if !Verify(walk.Anchor.Roots.Parent, edge.ChildID[:], edge.Value, edge.Proof) {
				t.Error("the proof of an edge does not verify")
			}
		}
	}
	assertValidatorAnswer(t, m.ValidatorSet())
}

// assertValidatorAnswer requires the leaves of the validator set to rebuild its root.
func assertValidatorAnswer(t *testing.T, a ValidatorAnswer) {
	t.Helper()

	leaves := make([]ValidatorLeaf, len(a.Values))
	for i, value := range a.Values {
		leaf, ok := DecodeValidatorLeaf(value)
		if !ok {
			t.Error("a validator leaf does not decode")
			return
		}
		leaves[i] = leaf
	}
	if ValidatorRootOf(leaves) != a.Anchor.Roots.Validator {
		t.Error("the validator set does not rebuild its root")
	}
}

// assertAnswersProve requires every answer to be anchored at round and to verify against
// the root recorded for it.
func assertAnswersProve(t *testing.T, m *Manager, a answers, round uint64, names []string, ids [][32]byte) {
	t.Helper()
	recorded, _ := m.RootAt(round)

	for i, answer := range a.domains {
		if answer.Anchor.Round != round || answer.Anchor.Roots.Combined != recorded {
			t.Fatalf("round %d: a name is answered at round %d", round, answer.Anchor.Round)
		}
		if !Verify(answer.Anchor.Roots.Domain, []byte(names[i]), answer.Value, answer.Proof) {
			t.Fatalf("round %d: the proof of a name does not verify", round)
		}
	}
	for i := range ids {
		assertChildrenAnswer(t, m, a.children[i], ids[i])
		for _, edge := range a.ancestors[i].Edges {
			if !Verify(a.ancestors[i].Anchor.Roots.Parent, edge.ChildID[:], edge.Value, edge.Proof) {
				t.Fatalf("round %d: the proof of an edge does not verify", round)
			}
		}
	}
	assertValidatorAnswer(t, a.validators)
}

// assertChildrenAnswer requires an enumeration to be complete against the root recorded
// for the round it names.
func assertChildrenAnswer(t *testing.T, m *Manager, a ChildrenAnswer, parent [32]byte) {
	t.Helper()
	if recorded, ok := m.RootAt(a.Anchor.Round); !a.Anchor.Anchored || !ok || recorded != a.Anchor.Roots.Combined {
		t.Errorf("an enumeration names round %d, whose root is another one", a.Anchor.Round)
		return
	}

	var value []byte
	if a.Found {
		value = a.SubtreeRoot[:]
	}
	if !Verify(a.Anchor.Roots.Children, parent[:], value, a.Proof) {
		t.Error("the proof of an enumeration does not verify")
	}
	if root, ok := ChildrenSubtreeRoot(a.Children); a.Found && (!ok || root != a.SubtreeRoot) {
		t.Error("an enumeration does not rebuild its subtree root")
	}
}
