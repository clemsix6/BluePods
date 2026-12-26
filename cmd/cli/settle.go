package main

import (
	"fmt"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/network"
	"BluePods/pkg/client"
)

// settleTimeout bounds how long a command waits for the network's verdict.
const settleTimeout = 30 * time.Second

// settle takes the outcome of a submission and waits for the network's verdict on
// it. Submitting only hands the transaction to one node, so a command that stopped
// there would announce a success the network may refuse. It returns nil once the
// transaction is executed, and the reason of the refusal otherwise.
func settle(cli *client.Client, hash [32]byte, submitErr error) error {
	if submitErr != nil {
		return submitErr
	}

	status, err := cli.WaitForTx(hash, settleTimeout)
	if err != nil {
		return fmt.Errorf("transaction sent, outcome unknown:\n%w", err)
	}

	if status.State != network.TxStateFinalized {
		return fmt.Errorf("refused by the network (%s), transaction %x", consensus.FailReason(status.Reason), hash)
	}

	return nil
}
