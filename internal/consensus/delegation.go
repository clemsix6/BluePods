package consensus

import (
	"encoding/binary"

	"github.com/zeebo/blake3"

	"BluePods/internal/types"
	"BluePods/internal/validators"
)

// delegationContentSize is the serialized length of a delegation position's
// content: validator pubkey (32) followed by the delegated amount (8 LE).
const delegationContentSize = 32 + 8

// DelegationID derives the deterministic ID of a delegator's stake position with
// a validator. There is no per-position counter: a delegator holds at most one
// position per validator, so the ID is a domain-separated hash of the pair.
func DelegationID(delegator, validator [32]byte) [32]byte {
	h := blake3.New()
	_, _ = h.Write([]byte("bluepods/delegation/v1"))
	_, _ = h.Write(delegator[:])
	_, _ = h.Write(validator[:])

	var id [32]byte
	copy(id[:], h.Sum(nil))

	return id
}

// encodeDelegationContent serializes a delegation position's content:
// validator(32) followed by amount(8, little-endian).
func encodeDelegationContent(validator [32]byte, amount uint64) []byte {
	content := make([]byte, delegationContentSize)
	copy(content[:32], validator[:])
	binary.LittleEndian.PutUint64(content[32:], amount)

	return content
}

// decodeDelegationContent parses a delegation position's content into its
// validator and amount. ok is false when the content is not exactly the
// expected length (so non-delegation objects are filtered out cleanly).
func decodeDelegationContent(content []byte) (validator [32]byte, amount uint64, ok bool) {
	if len(content) != delegationContentSize {
		return validator, 0, false
	}

	copy(validator[:], content[:32])
	amount = binary.LittleEndian.Uint64(content[32:])

	return validator, amount, true
}

// delegationRecordSize is the serialized length of one frozen delegation: the
// delegator's pubkey, then the amount.
const delegationRecordSize = 32 + 8

// appendDelegations appends a count-prefixed list of frozen delegations to buf.
func appendDelegations(buf []byte, delegations []validators.Delegation) []byte {
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(delegations)))
	for _, del := range delegations {
		buf = append(buf, del.Delegator[:]...)
		buf = binary.BigEndian.AppendUint64(buf, del.Amount)
	}

	return buf
}

// decodeDelegations reads a list written by appendDelegations and returns the number
// of bytes consumed. ok is false when data is too short for the count it announces,
// which is checked before anything is allocated: a snapshot comes from a peer.
func decodeDelegations(data []byte) (delegations []validators.Delegation, n int, ok bool) {
	if len(data) < 4 {
		return nil, 0, false
	}

	count := int(binary.BigEndian.Uint32(data))
	n = 4 + count*delegationRecordSize
	if len(data) < n {
		return nil, 0, false
	}

	delegations = make([]validators.Delegation, count)
	for i := range delegations {
		record := data[4+i*delegationRecordSize:]
		copy(delegations[i].Delegator[:], record[:32])
		delegations[i].Amount = binary.BigEndian.Uint64(record[32:delegationRecordSize])
	}

	return delegations, n, true
}

// splitValidatorReward divides a validator's epoch reward between the validator
// (its self-stake share plus a fixed commission on the delegated portion) and its
// delegators (pro-rata to amount). The products are exact; the integer-division
// rounding remainder goes to the validator so the split conserves the reward exactly.
func splitValidatorReward(reward, selfStake, commissionBPS uint64, dels []validators.Delegation) (validatorAmount uint64, delegatorAmounts []validators.Delegation) {
	delegatedTotal := sumDelegations(dels)
	total := safeAdd(selfStake, delegatedTotal)
	if total == 0 || len(dels) == 0 {
		return reward, nil
	}

	selfShare := mulDiv(reward, selfStake, total)
	delegatedPortion := reward - selfShare
	commission := mulDiv(delegatedPortion, commissionBPS, bpsMax)
	toDelegators := delegatedPortion - commission

	delegatorAmounts = splitProRata(toDelegators, delegatedTotal, dels)

	validatorAmount = reward - sumDelegations(delegatorAmounts)
	return validatorAmount, delegatorAmounts
}

// splitProRata distributes pool across dels in proportion to each delegation's
// amount, truncating per delegator (the remainder is reclaimed by the caller for
// the validator). delegatedTotal is the sum of input amounts and must be > 0.
func splitProRata(pool, delegatedTotal uint64, dels []validators.Delegation) []validators.Delegation {
	out := make([]validators.Delegation, len(dels))
	for i, d := range dels {
		out[i] = validators.Delegation{
			Delegator: d.Delegator,
			Amount:    mulDiv(pool, d.Amount, delegatedTotal),
		}
	}

	return out
}

// sumDelegations sums the amounts over a set of delegation shares.
func sumDelegations(dels []validators.Delegation) uint64 {
	var total uint64
	for _, d := range dels {
		total = safeAdd(total, d.Amount)
	}

	return total
}

// buildDelegationObject constructs the serialized stake-position Object owned by
// the delegator. Its ID is deterministic in the (delegator, validator) pair and
// its content carries the target validator and the delegated amount. Version is
// 0: the position is protocol-managed, not version-tracked like a coin.
func buildDelegationObject(delegator, validator [32]byte, amount uint64) []byte {
	id := DelegationID(delegator, validator)

	position := types.ObjectT{
		Id:      id[:],
		Owner:   delegator[:],
		Content: encodeDelegationContent(validator, amount),
		Kind:    types.ObjectKindDelegation,
	}

	return position.Encode()
}
