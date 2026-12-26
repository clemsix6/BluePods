package scenarios

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// injectedFault is one deliberate defect and the scenario it is planted in.
type injectedFault struct {
	name     string // name is the fault the node code looks for
	node     string // node is the index of the node that misbehaves, "all", or "any" for the first node to reach the fault
	round    int    // round is the round from which the fault may fire
	scenario string // scenario is the test run with the fault planted
}

func TestScenarioFaultNone(t *testing.T) {
	runFault(t, injectedFault{"none", "2", 0, "TestProbeTeardownOnly"})
}

func TestScenarioFaultSkipRound(t *testing.T) {
	runFault(t, injectedFault{"skip_round", "2", 180, "TestProbeTeardownOnly"})
}

func TestScenarioFaultTxLost(t *testing.T) {
	runFault(t, injectedFault{"tx_lost", "2", 140, "TestProbeTeardownOnly"})
}

func TestScenarioFaultValidatorLive(t *testing.T) {
	runFault(t, injectedFault{"validator_live", "2", 180, "TestProbeTeardownOnly"})
}

func TestScenarioFaultFreezeOne(t *testing.T) {
	runFault(t, injectedFault{"freeze_commit", "2", 180, "TestProbeTeardownOnly"})
}

func TestScenarioFaultFreezeAll(t *testing.T) {
	runFault(t, injectedFault{"freeze_commit", "all", 180, "TestProbeTeardownOnly"})
}

func TestScenarioFaultVersionOne(t *testing.T) {
	runFault(t, injectedFault{"version_singleton", "2", 140, "TestProbeTeardownOnly"})
}

func TestScenarioFaultVersionAll(t *testing.T) {
	runFault(t, injectedFault{"version_singleton", "all", 140, "TestProbeTeardownOnly"})
}

func TestScenarioFaultBalanceOne(t *testing.T) {
	runFault(t, injectedFault{"balance_off", "2", 140, "TestProbeTeardownOnly"})
}

func TestScenarioFaultBalanceAll(t *testing.T) {
	runFault(t, injectedFault{"balance_off", "all", 140, "TestProbeTeardownOnly"})
}

func TestScenarioFaultReplicaContent(t *testing.T) {
	runFault(t, injectedFault{"replica_content", "2", 60, "TestScenarioObjects"})
}

func TestScenarioFaultReplicaVersion(t *testing.T) {
	runFault(t, injectedFault{"replica_version", "2", 60, "TestScenarioObjects"})
}

func TestScenarioFaultExecLost(t *testing.T) {
	runFault(t, injectedFault{"exec_lost", "any", 60, "TestScenarioAggregation"})
}

func TestScenarioFaultHoldersOff(t *testing.T) {
	runFault(t, injectedFault{"holders_off", "2", 60, "TestScenarioEpochs"})
}

// runFault plays the scenario in a process of its own with the fault planted. It
// passes when the scenario fails, and fails when the harness saw nothing or the fault
// never happened. The fault named "none" is the control: its scenario must pass.
func runFault(t *testing.T, f injectedFault) {
	trace := filepath.Join(t.TempDir(), "fired")

	cmd := exec.Command(os.Args[0], childArgs(f.scenario)...)
	cmd.Env = append(os.Environ(), "BP_FAULT="+f.name, "BP_FAULT_NODE="+f.node,
		"BP_FAULT_ROUND="+strconv.Itoa(f.round), "BP_FAULT_LOG="+trace)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)

	fired := firedLines(trace)
	report(f, fired, err, string(out))

	switch {
	case f.name == "none" && err != nil:
		t.Fatalf("control: %s fails with no fault planted: %v", f.scenario, err)
	case f.name == "none":
		return
	case len(fired) == 0:
		t.Fatalf("%s never happened: this run proves nothing", f.name)
	case err == nil:
		t.Fatalf("%s went unseen: %s passed", f.name, f.scenario)
	}
}

// childArgs builds the arguments that make this test binary run one scenario, keeping
// the artifact settings of the current run.
func childArgs(scenario string) []string {
	args := []string{"-test.run=^" + scenario + "$", "-test.v", "-test.count=1", "-test.timeout=20m"}

	if kept := flag.Lookup("test.artifacts"); kept != nil && kept.Value.String() == "true" {
		args = append(args, "-test.artifacts", "-test.outputdir="+flag.Lookup("test.outputdir").Value.String())
	}

	return args
}

// firedLines returns what the nodes wrote when the fault happened.
func firedLines(trace string) []string {
	data, _ := os.ReadFile(trace)

	var fired []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "fault=") && !strings.HasPrefix(line, "fault=cursor") {
			fired = append(fired, line)
		}
	}

	return fired
}

// report prints the outcome in the form the corpus workflow shows for every run, green
// ones included: how often the fault fired, and which checks the scenario failed on.
func report(f injectedFault, fired []string, err error, out string) {
	fmt.Printf("--- fault %s node=%s in %s: fired=%d scenario=%v\n", f.name, f.node, f.scenario, len(fired), err)

	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "_test.go:") || strings.Contains(line, "cluster.go:") {
			if !strings.Contains(line, ": node ") && !strings.Contains(line, "--- node") {
				fmt.Printf("--- seen: %.300s\n", strings.TrimSpace(line))
			}
		}
	}
}
