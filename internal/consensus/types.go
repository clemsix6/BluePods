package consensus

import "BluePods/internal/validators"

const (
	// channelBuffer is the buffer size for output channels.
	channelBuffer = 1024

	// registerValidatorFunc is the function name for validator registration.
	registerValidatorFunc = "register_validator"

	// deregisterValidatorFunc is the function name for voluntary validator departure.
	deregisterValidatorFunc = "deregister_validator"

	// bondFunc is the function name for bonding self-stake.
	bondFunc = "bond"

	// unbondFunc is the function name for withdrawing self-stake.
	unbondFunc = "unbond"

	// delegateFunc is the function name for delegating stake to a validator.
	delegateFunc = "delegate"

	// undelegateFunc is the function name for withdrawing a delegation.
	undelegateFunc = "undelegate"
)

// Hash is a 32-byte identifier for vertices and validators.
// It aliases validators.Hash so consensus code stays unchanged.
type Hash = validators.Hash

// ValidatorInfo holds information about a validator.
// It aliases validators.ValidatorInfo.
type ValidatorInfo = validators.ValidatorInfo

// ValidatorSet holds the active validators with their network addresses.
// It aliases validators.ValidatorSet.
type ValidatorSet = validators.ValidatorSet

// NewValidatorSet creates a validator set from a list of pubkeys.
// It forwards to validators.NewValidatorSet.
func NewValidatorSet(pubkeys []validators.Hash) *validators.ValidatorSet {
	return validators.NewValidatorSet(pubkeys)
}

// FailReason explains why a committed transaction did not apply. FailNone means
// the transaction executed successfully.
type FailReason uint8

const (
	FailNone    FailReason = 0 // FailNone means the transaction executed successfully
	FailVersion FailReason = 1 // FailVersion is a version conflict on a referenced object
	FailFee     FailReason = 2 // FailFee is a missing, unowned, or underfunded gas coin, or a gas budget out of bounds
	FailOwner   FailReason = 3 // FailOwner is a mutable-ref ownership mismatch
	FailAuth    FailReason = 4 // FailAuth is a failed proof, signature, or hash check, or a refused validator registration
	FailRevert  FailReason = 5 // FailRevert is a pod execution error
	FailExpired FailReason = 6 // FailExpired is a transaction past its last epoch: it can never commit again
	FailOps     FailReason = 7 // FailOps is a rejected declared-operation list, a declared deletion of a parented object or outside global execution, or a transaction the commit-path shape gate refuses before any state touch
	FailStake   FailReason = 8 // FailStake is a refused bond, unbond, delegate or undelegate, which moved no stake
	FailTooFar  FailReason = 9 // FailTooFar is a transaction whose last epoch is too far ahead: refused for now, the same bytes can commit later
)

// String returns a short human-readable label for the reason.
func (r FailReason) String() string {
	switch r {
	case FailNone:
		return "none"
	case FailVersion:
		return "version"
	case FailFee:
		return "fee"
	case FailOwner:
		return "owner"
	case FailAuth:
		return "auth"
	case FailRevert:
		return "revert"
	case FailExpired:
		return "expired"
	case FailOps:
		return "ops"
	case FailStake:
		return "stake"
	case FailTooFar:
		return "valid_until_too_far"
	default:
		return "unknown"
	}
}

// CommittedTx represents a finalized transaction from the DAG.
type CommittedTx struct {
	Hash     Hash       // Hash is the transaction hash
	Round    uint64     // Round is the committed round that decided the transaction
	Success  bool       // Success is true if executed, false if it failed
	Reason   FailReason // Reason explains a failure; FailNone on success
	Function string     // Function is the function name (e.g., "register_validator")
	Sender   Hash       // Sender is the sender pubkey
}

// Broadcaster sends vertices to the network.
type Broadcaster interface {
	// Gossip sends data to a subset of peers who will relay it.
	//
	// Implementations must be safe for concurrent use. tryProduceVertex calls
	// Gossip outside roundMu (see its doc comment), and it is reached from both
	// the livenessLoop goroutine's ticker and every SubmitTx caller's own
	// goroutine (including handleSubmitTx, inline on the client's request
	// goroutine) — so two or more calls into Gossip on the same Broadcaster can
	// race.
	Gossip(data []byte, fanout int) error
}
