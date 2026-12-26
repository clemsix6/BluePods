package events

import "log/slog"

// TxCommitted marks a transaction decided at commit, success or typed failure.
// reason is empty on success and one of the fixed set otherwise: version_conflict,
// fee_rejected, ownership, proof_failed, authenticity_failed, duplicate,
// expired, valid_until_too_far, execution_error.
//
// success and reason tell what this node saw. status tells what every node knows of
// the transaction, so it is the one to compare between nodes: refused, succeeded,
// failed or entrusted. It is empty when this appearance of the transaction leaves
// nothing to remember.
func TxCommitted(tx, vertex [32]byte, round uint64, success bool, reason, status string) {
	emit(EvTxCommitted,
		hexAttr("tx", tx),
		hexAttr("vertex", vertex),
		slog.Uint64("round", round),
		slog.Bool("success", success),
		slog.String("reason", reason),
		slog.String("status", status))
}

// TxExecuted marks the executor call for tx returning, independent of the
// commit-level outcome recorded by TxCommitted. errorCode is empty on success.
func TxExecuted(tx [32]byte, success bool, errorCode string) {
	emit(EvTxExecuted, hexAttr("tx", tx), slog.Bool("success", success), slog.String("error_code", errorCode))
}
