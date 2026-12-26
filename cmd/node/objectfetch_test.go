package main

import (
	"sync"
	"testing"
	"time"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/consensus"
	"BluePods/internal/network"
	"BluePods/internal/types"
)

const (
	// fetchedVersion is the version the reader of these tests tracks for the object.
	fetchedVersion = 7

	// fetchedReplication is how many holders the object has.
	fetchedReplication = 5
)

// fetchedID is the object these tests read.
var fetchedID = [32]byte{0x42}

// holderAnswer is what a holder sends back for the object. It may never return.
type holderAnswer func() (*network.GetObjectResponse, error)

// answerWith returns a holder that serves the given bytes.
func answerWith(data []byte) holderAnswer {
	return func() (*network.GetObjectResponse, error) {
		return &network.GetObjectResponse{Found: true, Data: data}, nil
	}
}

// answerNotFound is a holder that says it has no copy.
func answerNotFound() (*network.GetObjectResponse, error) {
	return &network.GetObjectResponse{}, nil
}

// copyAt returns the bytes of an object at a version.
func copyAt(id [32]byte, version uint64, replication uint16) []byte {
	b := flatbuffers.NewBuilder(256)
	idVec := b.CreateByteVector(id[:])
	ownerVec := b.CreateByteVector(make([]byte, 32))
	contentVec := b.CreateByteVector([]byte("content"))

	types.ObjectStart(b)
	types.ObjectAddId(b, idVec)
	types.ObjectAddVersion(b, version)
	types.ObjectAddOwner(b, ownerVec)
	types.ObjectAddReplication(b, replication)
	types.ObjectAddContent(b, contentVec)
	b.Finish(types.ObjectEnd(b))

	return b.FinishedBytes()
}

// startHolder starts a network node that answers every request the same way.
func startHolder(t *testing.T, answer holderAnswer) *Node {
	t.Helper()

	n := newFetchTestNode(t)
	n.network.OnRequest(func(*network.Peer, []byte) ([]byte, error) {
		resp, err := answer()
		if err != nil {
			return nil, err
		}

		return network.EncodeGetObjectResp(resp), nil
	})
	if err := n.network.Start(); err != nil {
		t.Fatalf("start holder: %v", err)
	}

	return n
}

// newObjectReader builds a node that holds no copy of the object, in a network whose only
// validators are its holders. The first answers go to the holders ranked first.
func newObjectReader(t *testing.T, answers ...holderAnswer) *Node {
	t.Helper()

	byKey := make(map[consensus.Hash]*Node)
	given := make(map[consensus.Hash]holderAnswer)
	ranked := make(chan struct{})
	var keys []consensus.Hash

	for range answers {
		var key consensus.Hash
		holder := startHolder(t, func() (*network.GetObjectResponse, error) {
			<-ranked
			return given[key]()
		})
		key = holder.myPubkey()

		byKey[key] = holder
		keys = append(keys, key)
	}

	reader := newFetchTestNode(t)
	reader.dag = consensus.New(reader.storage, consensus.NewValidatorSet(keys), nil, reader.systemPod, 0, reader.cfg.PrivateKey, reader.state)
	t.Cleanup(reader.dag.Close)
	reader.dag.TrackObject(fetchedID, fetchedVersion, fetchedReplication, 0, 0, [32]byte{})

	for rank, key := range reader.holdersOf(fetchedID, len(keys)) {
		given[key] = answers[rank]
	}
	close(ranked)

	if err := reader.network.Start(); err != nil {
		t.Fatalf("start reader: %v", err)
	}
	for _, holder := range byKey {
		if _, err := reader.network.Connect(holder.network.Addr()); err != nil {
			t.Fatalf("connect: %v", err)
		}
	}

	return reader
}

// silentHolder returns a holder that takes the request and answers nothing until the test ends.
func silentHolder(t *testing.T) holderAnswer {
	t.Helper()

	over := make(chan struct{})
	t.Cleanup(func() { close(over) })

	return func() (*network.GetObjectResponse, error) {
		<-over
		return &network.GetObjectResponse{}, nil
	}
}

// fetchedAt fetches the object and returns the version served, and whether there was one.
func fetchedAt(t *testing.T, reader *Node) (version uint64, found bool) {
	t.Helper()

	data := reader.fetchObjectFromHolder(fetchedID)
	if data == nil {
		return 0, false
	}

	return types.GetRootAsObject(data, 0).Version(), true
}

// TestFetchObject_SilentHoldersDelayNobodyForLong leaves one holder out of five answering.
// A client gives up after a few seconds, so its copy must come well before the requests to
// the others time out. Several reads run at once, as one alone may find it at the first try.
func TestFetchObject_SilentHoldersDelayNobodyForLong(t *testing.T) {
	silent := silentHolder(t)
	reader := newObjectReader(t, silent, silent, silent, silent, answerWith(copyAt(fetchedID, fetchedVersion, fetchedReplication)))

	var reads sync.WaitGroup
	for range 12 {
		reads.Go(func() {
			start := time.Now()
			if _, found := fetchedAt(t, reader); !found {
				t.Error("the only copy within reach was not served")
			}
			if took := time.Since(start); took > interNodeFetchTimeout/2 {
				t.Errorf("served in %v", took)
			}
		})
	}
	reads.Wait()
}

// TestFetchObject_AWrongAnswerDoesNotEndTheSearch has every holder but the last ranked give
// the same wrong answer. The right copy must be the one served.
func TestFetchObject_AWrongAnswerDoesNotEndTheSearch(t *testing.T) {
	for name, wrong := range map[string]holderAnswer{
		"not found":         answerNotFound,
		"no bytes":          answerWith(nil),
		"not an object":     answerWith([]byte("these bytes were never an object")),
		"cut short":         answerWith(copyAt(fetchedID, fetchedVersion, fetchedReplication)[:40]),
		"another object":    answerWith(copyAt([32]byte{0x43}, fetchedVersion, fetchedReplication)),
		"an old version":    answerWith(copyAt(fetchedID, fetchedVersion-1, fetchedReplication)),
		"other replication": answerWith(copyAt(fetchedID, fetchedVersion, fetchedReplication+1)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			reader := newObjectReader(t, wrong, wrong, wrong, wrong, answerWith(copyAt(fetchedID, fetchedVersion, fetchedReplication)))

			// The holders are not always asked in the same order.
			for range 10 {
				data := reader.fetchObjectFromHolder(fetchedID)
				if data == nil {
					t.Fatal("nothing served")
				}

				served := types.GetRootAsObject(data, 0)
				if [32]byte(served.IdBytes()) != fetchedID || served.Version() != fetchedVersion || served.Replication() != fetchedReplication {
					t.Fatalf("served object %x at version %d, replication %d", served.IdBytes()[:1], served.Version(), served.Replication())
				}
			}
		})
	}
}

// TestFetchObject_LateHoldersStillServe has every holder a little behind the reader, as when
// the object has just changed. The most recent copy is better than none.
func TestFetchObject_LateHoldersStillServe(t *testing.T) {
	older := answerWith(copyAt(fetchedID, fetchedVersion-2, fetchedReplication))
	reader := newObjectReader(t, older, older, answerWith(copyAt(fetchedID, fetchedVersion-1, fetchedReplication)), older, older)

	if version, found := fetchedAt(t, reader); !found || version != fetchedVersion-1 {
		t.Errorf("served version %d (found %v), want %d", version, found, fetchedVersion-1)
	}
}

// TestFetchObject_ASilentHolderDoesNotHoldBackALateCopy has one silent holder among late
// ones. Its answer could be a better copy, but it is not worth the whole search time.
func TestFetchObject_ASilentHolderDoesNotHoldBackALateCopy(t *testing.T) {
	late := answerWith(copyAt(fetchedID, fetchedVersion-1, fetchedReplication))
	reader := newObjectReader(t, late, late, silentHolder(t), late, late)

	start := time.Now()
	if version, found := fetchedAt(t, reader); !found || version != fetchedVersion-1 {
		t.Errorf("served version %d (found %v), want %d", version, found, fetchedVersion-1)
	}
	if took := time.Since(start); took > interNodeFetchTimeout/2 {
		t.Errorf("served in %v", took)
	}
}

// TestFetchObject_AHolderAheadIsBelieved has the holders one version ahead: they committed a
// round this node has not reached.
func TestFetchObject_AHolderAheadIsBelieved(t *testing.T) {
	ahead := answerWith(copyAt(fetchedID, fetchedVersion+1, fetchedReplication))
	reader := newObjectReader(t, ahead, ahead, ahead, ahead, ahead)

	if version, found := fetchedAt(t, reader); !found || version != fetchedVersion+1 {
		t.Errorf("served version %d (found %v), want %d", version, found, fetchedVersion+1)
	}
}

// TestFetchObject_NobodyHasIt has every holder answer that it has no copy: the reader must
// say so at once.
func TestFetchObject_NobodyHasIt(t *testing.T) {
	reader := newObjectReader(t, answerNotFound, answerNotFound, answerNotFound, answerNotFound, answerNotFound)

	start := time.Now()
	if _, found := fetchedAt(t, reader); found {
		t.Error("an object nobody has was served")
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("answered in %v", took)
	}
}

// TestHoldersToAsk_SpreadsTheReads draws the order many times. Each holder must come first at
// some point, none of the other nodes may come before a holder, and nobody is asked twice.
func TestHoldersToAsk_SpreadsTheReads(t *testing.T) {
	const validators = 8

	keys := make([]consensus.Hash, validators)
	for i := range keys {
		keys[i] = consensus.Hash{byte(i + 1)}
	}

	reader := newFetchTestNode(t)
	reader.dag = consensus.New(reader.storage, consensus.NewValidatorSet(keys), nil, reader.systemPod, 0, reader.cfg.PrivateKey, reader.state)
	t.Cleanup(reader.dag.Close)

	holders := make(map[consensus.Hash]bool)
	for _, key := range reader.holdersOf(fetchedID, fetchedReplication) {
		holders[key] = true
	}

	first := make(map[consensus.Hash]bool)
	for range 200 {
		order := reader.holdersToAsk(fetchedID, fetchedReplication)
		first[order[0]] = true

		seen := make(map[consensus.Hash]bool)
		for i, key := range order {
			if holders[key] != (i < fetchedReplication) {
				t.Fatalf("place %d: holder %v", i, holders[key])
			}
			seen[key] = true
		}
		if len(seen) != validators {
			t.Fatalf("%d nodes asked, want %d", len(seen), validators)
		}
	}

	if len(first) != fetchedReplication {
		t.Errorf("%d holders were asked first at some point, want %d", len(first), fetchedReplication)
	}
}
