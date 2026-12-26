//go:build !js

package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

// childVariable asks a process of this test binary to print a record and leave.
const childVariable = "BLUEPODS_PRINT_RECORD"

// recordTime is the date the records of these tests start from.
var recordTime = time.Date(2027, time.March, 1, 0, 0, 0, 0, time.UTC)

// TestMain prints a record in a child process, and runs the tests otherwise.
func TestMain(m *testing.M) {
	if os.Getenv(childVariable) == "" {
		os.Exit(m.Run())
	}

	raw, err := printedRecord()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	os.Stdout.Write(raw)
}

// printedRecord returns the record of the test key, as JSON.
func printedRecord() ([]byte, error) {
	record, err := NewRecord(testKey(), "node.example:4433", recordTime)
	if err != nil {
		return nil, err
	}

	return json.Marshal(record)
}

func TestRecord_SameFromTwoProcesses(t *testing.T) {
	here, err := printedRecord()
	if err != nil {
		t.Fatalf("record: %v", err)
	}

	child := exec.Command(os.Args[0])
	child.Env = append(os.Environ(), childVariable+"=1")

	there, err := child.Output()
	if err != nil {
		t.Fatalf("child process: %v", err)
	}

	if !bytes.Equal(here, there) {
		t.Errorf("two processes give two records:\n%s\n%s", here, there)
	}
}

func TestRecord_CoversTwoYears(t *testing.T) {
	record, err := NewRecord(testKey(), "node.example:4433", recordTime)
	if err != nil {
		t.Fatalf("record: %v", err)
	}

	if len(record.Fingerprints) != 61 || record.First != PeriodAt(recordTime) {
		t.Fatalf("%d fingerprints from period %d, want 61 from %d", len(record.Fingerprints), record.First, PeriodAt(recordTime))
	}

	sum := sha256.Sum256(parsed(t, record.First).Raw)
	if record.Fingerprints[0] != hex.EncodeToString(sum[:]) {
		t.Errorf("the first fingerprint is not that of the current period")
	}

	end := time.Unix(int64(record.First+61)*int64(periodLength/time.Second), 0)
	if !record.Expires().Equal(end) {
		t.Errorf("Expires() = %v, want %v", record.Expires(), end.UTC())
	}
}
