package state

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"runtime"
	"strings"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// claimLength overwrites the length a pod output declares for the vector at a
// field's vtable slot, leaving the entries as they are.
func claimLength(t *testing.T, output []byte, slot flatbuffers.VOffsetT, length uint32) []byte {
	t.Helper()

	forged := bytes.Clone(output)
	table := types.GetRootAsPodExecuteOutput(forged, 0).Table()

	field := table.Offset(slot)
	if field == 0 {
		t.Fatalf("the output has no vector at slot %d", slot)
	}

	pos := table.Pos + flatbuffers.UOffsetT(field)
	pos += flatbuffers.GetUOffsetT(forged[pos:])
	binary.LittleEndian.PutUint32(forged[pos:], length)

	return forged
}

// repeatedLog builds an output whose log lines all point at the same text.
func repeatedLog(size, lines int) []byte {
	builder := flatbuffers.NewBuilder(size + 1024)
	text := builder.CreateString(strings.Repeat("x", size))

	types.PodExecuteOutputStartLogsVector(builder, lines)
	for range lines {
		builder.PrependUOffsetT(text)
	}
	logs := builder.EndVector(lines)

	types.PodExecuteOutputStart(builder)
	types.PodExecuteOutputAddLogs(builder, logs)
	builder.Finish(types.PodExecuteOutputEnd(builder))

	return builder.FinishedBytes()
}

// TestReadPodOutput_Hostile verifies bytes no honest pod returns are refused
// instead of stopping the node or making it reserve memory for what they claim.
func TestReadPodOutput_Hostile(t *testing.T) {
	const updatedSlot, createdSlot = 6, 8

	honest := podOutput([]*types.ObjectT{coin(Hash{1}, 5)}, []*types.ObjectT{coin(Hash{}, 5)}).Table().Bytes

	if _, err := readPodOutput(honest); err != nil {
		t.Fatalf("an honest output is refused: %v", err)
	}

	cases := map[string][]byte{
		"one byte":                 {1},
		"root past the end":        {0xFF, 0xFF, 0xFF, 0x7F},
		"cut short":                honest[:len(honest)/2],
		"a billion updated":        claimLength(t, honest, updatedSlot, 1<<30),
		"a billion created":        claimLength(t, honest, createdSlot, 1<<30),
		"one log line, many times": repeatedLog(1<<10, 1<<10),
	}

	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := readPodOutput(data)
			runtime.ReadMemStats(&after)

			if err == nil {
				t.Fatal("accepted")
			}
			if reserved := after.TotalAlloc - before.TotalAlloc; reserved > 1<<20 {
				t.Fatalf("reading %d bytes reserved %d", len(data), reserved)
			}
		})
	}
}

// TestProcessOutput_CorruptedNeverHalfApplies corrupts an honest output at random.
// Whatever the damage, the node must keep running, and an output it refuses must
// leave the coin exactly as it was.
func TestProcessOutput_CorruptedNeverHalfApplies(t *testing.T) {
	source := Hash{0x10}
	before := coin(source, 100).Encode()
	honest := podOutput([]*types.ObjectT{coin(source, 60)}, []*types.ObjectT{coin(Hash{}, 40)}).Table().Bytes

	body := genesis.BuildUnsignedTxBytesSponsored(rulesOwner[:], rulesPod, "f", nil, []uint16{0}, 0,
		gasCoinID[:], refsTo(source), nil, genesis.Sponsorship{}, nil, nil)
	tx := types.GetRootAsTransaction(body, 0)

	s := New(newTestStorage(t), nil)
	s.SetSystemPod(rulesPod)

	random := rand.New(rand.NewSource(1))
	refused := 0

	for range 20_000 {
		s.SetObject(before)

		data := bytes.Clone(honest)
		for range 1 + random.Intn(4) {
			data[random.Intn(len(data))] = byte(random.Intn(256))
		}

		if err := s.processOutput(data, rulesTxHash, tx, s.resolveMutableObjects(tx, nil)); err == nil {
			continue
		}

		refused++
		if !bytes.Equal(s.GetObject(source), before) {
			t.Fatalf("a refused output changed the coin: %x", data)
		}
	}

	if refused == 0 {
		t.Fatal("no corruption was refused, the test exercises nothing")
	}
}
