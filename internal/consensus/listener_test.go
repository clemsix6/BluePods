package consensus

import "testing"

// TestListenerKeepsNoSubmittedTransaction gives transactions to a listener. It has no
// vertex to put them in, so keeping them would fill its memory for as long as it runs.
func TestListenerKeepsNoSubmittedTransaction(t *testing.T) {
	vals, vs := seededValidatorSet(1)
	d := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithListenerMode(), WithDeferredStart())
	t.Cleanup(func() { d.Close() })

	for range 3 {
		d.SubmitTx([]byte("transaction"))
	}

	if kept := len(d.pendingTxs); kept != 0 {
		t.Fatalf("the listener kept %d transactions", kept)
	}
}
