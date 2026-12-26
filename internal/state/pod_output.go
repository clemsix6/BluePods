package state

import (
	"fmt"

	"BluePods/internal/types"
)

// readPodOutput opens what a pod returned and reads every part of it once. The
// bytes are the pod's own, so an offset may point anywhere, and the generated
// accessors panic on one that leaves the buffer. That panic becomes a refusal here,
// before anything is applied: whatever comes back can be read safely afterwards.
func readPodOutput(data []byte) (output *types.PodExecuteOutput, err error) {
	defer func() {
		if r := recover(); r != nil {
			output, err = nil, fmt.Errorf("unreadable pod output: %v", r)
		}
	}()

	data = data[:len(data):len(data)] // nothing past the output may be read as part of it
	output = types.GetRootAsPodExecuteOutput(data, 0)

	readObjects(output.UpdatedObjectsLength(), output.UpdatedObjects)
	readObjects(output.CreatedObjectsLength(), output.CreatedObjects)
	_, _, _ = output.Error(), output.DeletedObjectsBytes(), output.RegisteredDomainsLength()

	return output, checkLogs(output, len(data))
}

// readObjects reads every field of every object in one of a pod output's vectors.
// The count is the pod's claim like the rest, so nothing is sized from it: a count
// the output cannot hold runs into the end of the buffer.
func readObjects(count int, at func(obj *types.Object, i int) bool) {
	var obj types.Object
	for i := 0; i < count; i++ {
		if at(&obj, i) {
			obj.UnPack()
		}
	}
}

// checkLogs reads the log lines and refuses more text than the output holds. Lines
// may point at the same bytes, so a small output could otherwise make every node
// copy the same text over and over.
func checkLogs(output *types.PodExecuteOutput, size int) error {
	total := 0
	for i := 0; i < output.LogsLength(); i++ {
		total += len(output.Logs(i))
		if total > size {
			return fmt.Errorf("pod logs are larger than the pod output")
		}
	}

	return nil
}
