package consensus

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/record"
)

// TestRoundIsWrittenWholeOrNotAtAll kills a node after every single write it
// issues while it receives and commits a history of real transactions. Whatever
// the write, the restarted node must hold the exact state of a complete round,
// and after catching up it must be identical to a node that never stopped.
//
// Writes reach the write-ahead log in the order they are issued and a killed
// process loses only its tail, so cutting the log after each record produces
// exactly the directories a kill can leave behind.
func TestRoundIsWrittenWholeOrNotAtAll(t *testing.T) {
	w := newCrashWorld(t)
	dir := t.TempDir()

	seeded := openCrashNode(t, w, dir)
	seeded.seedLedger()
	seeded.close(t)

	// Reopening starts a fresh log, so it holds the writes of the history alone.
	complete, final := runUninterrupted(t, w, dir)
	writes := readLog(t, dir)
	t.Logf("%d writes over %d committed rounds", len(writes), len(complete)-1)
	w.requireWholeLog(t, writes, len(complete)-1)

	for i := range writes {
		t.Run(fmt.Sprintf("write_%04d", i+1), func(t *testing.T) {
			t.Parallel()

			n := openCrashNode(t, w, cutLog(t, dir, writes[i].end))
			defer n.close(t)

			cursor := n.dag.lastCommitted
			if diff := diffState(complete[cursor], n.committedState(t)); diff != "" {
				t.Errorf("killed after writing %s: not the state of a complete round (cursor %d): %s", writes[i].keys, cursor, diff)
			}

			n.catchUp()
			if diff := diffState(final, n.fullState(t)); diff != "" {
				t.Errorf("killed after writing %s: differs from a node that never stopped: %s", writes[i].keys, diff)
			}
		})
	}
}

// requireWholeLog checks that no write escaped the reading of the log, which would
// shrink the test without failing it: every vertex received and every round
// committed is a write of its own.
func (w *crashWorld) requireWholeLog(t *testing.T, writes []logWrite, committed int) {
	t.Helper()

	least := committed
	for _, layer := range w.rounds {
		least += len(layer)
	}
	if len(writes) < least {
		t.Fatalf("read %d writes from the log, want at least %d", len(writes), least)
	}
}

// runUninterrupted replays the whole history without a crash. It returns the
// committed state after each complete round, by commit cursor, and the state the
// node ends in.
func runUninterrupted(t *testing.T, w *crashWorld, dir string) (complete map[uint64]map[string]string, final map[string]string) {
	t.Helper()

	n := openCrashNode(t, w, dir)
	complete = map[uint64]map[string]string{0: n.committedState(t)}

	for round := range w.rounds {
		n.receive(round)
		n.commit(func() { complete[n.dag.lastCommitted] = n.committedState(t) })
	}

	n.requireExpectedVerdicts(t)
	requireEveryStatus(t, complete)
	n.requireSupplyBalances(t)
	final = n.fullState(t)
	n.close(t)

	return complete, final
}

// TestCommitWaitsForTheWiring restarts a node that has undecided rounds on disk
// and takes its time to wire the fee system. No round may be decided before the
// loops are started, or it would be committed without its fees.
func TestCommitWaitsForTheWiring(t *testing.T) {
	w := newCrashWorld(t)

	reference := t.TempDir()
	seeded := openCrashNode(t, w, reference)
	seeded.seedLedger()
	seeded.close(t)
	_, final := runUninterrupted(t, w, reference)

	dir := t.TempDir()
	stopped := openCrashNode(t, w, dir)
	stopped.seedLedger()
	for round := range w.rounds {
		stopped.receive(round)
	}
	stopped.close(t)

	restarted := openCrashNode(t, w, dir)
	defer restarted.close(t)
	time.Sleep(4 * commitCheckInterval)
	if cursor := restarted.dag.LastCommittedRound(); cursor != 0 {
		t.Fatalf("the node decided %d rounds before it was started", cursor)
	}

	restarted.dag.Start()
	deadline := time.Now().Add(10 * time.Second)
	for restarted.dag.LastCommittedRound() < uint64(crashTopRound) && time.Now().Before(deadline) {
		time.Sleep(commitCheckInterval)
	}
	if diff := diffState(final, restarted.fullState(t)); diff != "" {
		t.Errorf("the restarted node differs from one that never stopped: %s", diff)
	}
}

// catchUp replays the history from the start, as peers would serve it again.
func (n *crashNode) catchUp() {
	for round := range n.world.rounds {
		n.receive(round)
		n.commit(func() {})
	}
}

// requireEveryStatus guards the history too: it must remember a transaction of each
// status, or a crash around the missing one would go untested.
func requireEveryStatus(t *testing.T, complete map[uint64]map[string]string) {
	t.Helper()

	seen := make(map[txStatus]bool)
	for _, state := range complete {
		for key, value := range state {
			if strings.HasPrefix(key, string(committedTxPrefix)) {
				seen[txStatus(value[0])] = true
			}
		}
	}

	for status := statusRefused; status <= statusEntrusted; status++ {
		if !seen[status] {
			t.Errorf("no transaction of the history is %s", status)
		}
	}
}

// requireExpectedVerdicts guards the history itself: a transaction rejected by
// accident would leave its writes out of the test without saying so.
func (n *crashNode) requireExpectedVerdicts(t *testing.T) {
	t.Helper()

	committed := 0
	for len(n.dag.committed) > 0 {
		tx := <-n.dag.committed
		committed++
		if want := n.world.reasons[tx.Hash]; tx.Reason != want {
			t.Errorf("transaction %q ends with reason %v, want %v", tx.Function, tx.Reason, want)
		}
	}
	if committed != len(n.world.txs) {
		t.Fatalf("%d transactions committed, want %d", committed, len(n.world.txs))
	}
}

// requireSupplyBalances checks that every token is accounted for.
func (n *crashNode) requireSupplyBalances(t *testing.T) {
	t.Helper()

	var deposits uint64
	for _, e := range n.dag.tracker.Export() {
		deposits += e.Fees
	}

	held := n.st.CoinsTotal() + n.dag.totalBonded() + deposits + n.dag.totalEpochFees()
	if held != n.st.TotalSupply() {
		t.Errorf("coins %d + bonded %d + deposits %d + fees %d = %d, want the total supply %d",
			n.st.CoinsTotal(), n.dag.totalBonded(), deposits, n.dag.totalEpochFees(), held, n.st.TotalSupply())
	}
}

// committedState reads everything the commit path persists. Vertices, their
// round index and the marks a node keeps about its peers are left out: they are
// written as they arrive, not by a round.
func (n *crashNode) committedState(t *testing.T) map[string]string {
	t.Helper()

	received := [][]byte{prefixVertex, prefixRound, prefixQuarantine, prefixFault, metaKey("latestRound")}
	out := make(map[string]string)

	err := n.db.IteratePrefix(nil, func(key, value []byte) error {
		for _, prefix := range received {
			if bytes.HasPrefix(key, prefix) {
				return nil
			}
		}
		out[string(key)] = string(value)
		return nil
	})
	if err != nil {
		t.Fatalf("read state: %v", err)
	}

	return out
}

// fullState adds to the committed state what the node holds in memory, so a
// memory that drifted from its disk is caught as well.
func (n *crashNode) fullState(t *testing.T) map[string]string {
	t.Helper()

	n.dag.commitMu.Lock()
	defer n.dag.commitMu.Unlock()

	root := n.idx.Root()
	out := n.committedState(t)
	out["memory:cursor"] = strconv.FormatUint(n.dag.lastCommitted, 10)
	out["memory:validators"] = string(encodeLiveValidators(n.dag.validators))
	out["memory:regime"] = string(n.dag.encodeRegimeState())
	out["memory:issuance"] = strconv.FormatUint(n.dag.issuanceRateMicro, 10)
	out["memory:supply"] = fmt.Sprint(n.st.TotalSupply(), n.st.CoinsTotal())
	out["memory:index"] = string(root[:])

	return out
}

// diffState names the entries that differ between two states, or returns "".
func diffState(want, got map[string]string) string {
	names := make(map[string]bool)
	for key := range want {
		if value, ok := got[key]; !ok || value != want[key] {
			names[describeKey([]byte(key))] = true
		}
	}
	for key := range got {
		if _, ok := want[key]; !ok {
			names[describeKey([]byte(key))+" (unexpected)"] = true
		}
	}

	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)

	return strings.Join(sorted, ", ")
}

// describeKey renders a storage key readably: its prefix as written, any raw
// identifier in short hexadecimal.
func describeKey(key []byte) string {
	if i := bytes.IndexAny(key, ":/"); i > 0 && i < 10 && isPrintable(key[:i]) {
		if rest := key[i+1:]; !isPrintable(rest) {
			return string(key[:i+1]) + hex.EncodeToString(rest[:4])
		}
		return string(key)
	}

	return "object " + hex.EncodeToString(key[:4])
}

// isPrintable reports whether b is plain ASCII text.
func isPrintable(b []byte) bool {
	for _, c := range b {
		if c < ' ' || c > '~' {
			return false
		}
	}

	return true
}

// logWrite is one record of the write-ahead log: one atomic write.
type logWrite struct {
	end  int64  // end is the log offset just past the record
	keys string // keys names what the record writes
}

// readLog lists the writes in the write-ahead log of a closed storage.
func readLog(t *testing.T, dir string) []logWrite {
	t.Helper()

	path := logFile(t, dir)
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open log: %v", err)
	}
	defer file.Close()

	number, err := strconv.ParseUint(strings.TrimSuffix(filepath.Base(path), ".log"), 10, 64)
	if err != nil {
		t.Fatalf("log number: %v", err)
	}

	var writes []logWrite
	reader := record.NewReader(file, pebble.FileNum(number))
	for {
		next, err := reader.Next()
		if errors.Is(err, io.EOF) || errors.Is(err, record.ErrZeroedChunk) || errors.Is(err, record.ErrInvalidChunk) {
			return writes
		}
		if err != nil {
			t.Fatalf("read log: %v", err)
		}

		data, err := io.ReadAll(next)
		if err != nil {
			t.Fatalf("read record: %v", err)
		}
		if keys := recordKeys(t, data); keys != "" {
			writes = append(writes, logWrite{end: reader.Offset(), keys: keys})
		}
	}
}

// recordKeys names the keys one log record writes, or "" for a bare sync marker.
func recordKeys(t *testing.T, data []byte) string {
	t.Helper()

	var batch pebble.Batch
	if err := batch.SetRepr(data); err != nil {
		t.Fatalf("decode record: %v", err)
	}

	var names []string
	reader := batch.Reader()
	for {
		kind, key, _, ok, err := reader.Next()
		if err != nil {
			t.Fatalf("decode record: %v", err)
		}
		if !ok {
			break
		}
		if kind != pebble.InternalKeyKindLogData {
			names = append(names, describeKey(key))
		}
	}

	if len(names) > 4 {
		names = append(names[:4], fmt.Sprintf("and %d more", len(names)-4))
	}

	return strings.Join(names, " + ")
}

// logFile returns the only write-ahead log in dir. The history fits in one
// memtable, so nothing is ever flushed out of it.
func logFile(t *testing.T, dir string) string {
	t.Helper()

	logs, err := filepath.Glob(filepath.Join(dir, "*.log"))
	if err != nil || len(logs) != 1 {
		t.Fatalf("want exactly one write-ahead log, got %v (%v)", logs, err)
	}

	return logs[0]
}

// cutLog copies dir with its write-ahead log cut at end, which is what a process
// killed right after that write leaves behind.
func cutLog(t *testing.T, dir string, end int64) string {
	t.Helper()

	cut := t.TempDir()
	if err := os.CopyFS(cut, os.DirFS(dir)); err != nil {
		t.Fatalf("copy storage: %v", err)
	}
	if err := os.Truncate(logFile(t, cut), end); err != nil {
		t.Fatalf("cut log: %v", err)
	}

	return cut
}
