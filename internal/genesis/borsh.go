package genesis

import "encoding/binary"

// EncodeSplitArgs encodes split arguments in Borsh format.
// Format: u64 amount (little-endian) + [u8; 32] new_owner
func EncodeSplitArgs(amount uint64, newOwner [32]byte) []byte {
	buf := make([]byte, 8+32)
	binary.LittleEndian.PutUint64(buf[0:8], amount)
	copy(buf[8:], newOwner[:])

	return buf
}

// encodeRegisterValidatorArgs encodes register_validator arguments in Borsh format.
// Format: u32 len + quic_address bytes + u32 len + bls_pubkey bytes + u32 len +
// bls_pop bytes. bls_pop proves possession of bls_pubkey (see
// attest.ProveKeyPossession); the commit path refuses a registration that claims
// a key without it.
// Note: ed25519 pubkey is taken from tx.sender, not from args.
func encodeRegisterValidatorArgs(quicAddr, blsPubkey, blsPoP []byte) []byte {
	buf := make([]byte, 0, 12+len(quicAddr)+len(blsPubkey)+len(blsPoP))
	lenBuf := make([]byte, 4)

	// Each field is a Borsh Vec<u8>: u32 length prefix + bytes.
	for _, field := range [][]byte{quicAddr, blsPubkey, blsPoP} {
		binary.LittleEndian.PutUint32(lenBuf, uint32(len(field)))
		buf = append(buf, lenBuf...)
		buf = append(buf, field...)
	}

	return buf
}

// EncodeRegisterValidatorArgs encodes register_validator arguments in Borsh
// format, optionally designating a reward coin. A zero rewardCoin omits the
// trailing field entirely, mirroring DecodeRegisterValidatorRewardCoin's
// ok=false absence case.
func EncodeRegisterValidatorArgs(quicAddr, blsPubkey, blsPoP []byte, rewardCoin [32]byte) []byte {
	buf := encodeRegisterValidatorArgs(quicAddr, blsPubkey, blsPoP)
	if rewardCoin == ([32]byte{}) {
		return buf
	}

	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, uint32(len(rewardCoin)))
	buf = append(buf, lenBuf...)
	buf = append(buf, rewardCoin[:]...)

	return buf
}

// MaxAddressLength is the longest network address a validator may publish, in bytes.
// It fits the longest domain name and a port. Every node keeps the address of every
// validator, and a validator record is persisted with a bounded address length.
const MaxAddressLength = 260

// DecodeRegisterValidatorArgs decodes register_validator arguments from Borsh
// format. Returns the QUIC address, the claimed BLS public key, and the proof of
// possession behind it. ok is false unless the args are exactly what
// EncodeRegisterValidatorArgs writes: the three fields, whole, then nothing or a
// reward coin. An empty address, key or proof still decodes: whether
// it may register is for the commit path to say.
func DecodeRegisterValidatorArgs(data []byte) (quicAddr string, blsPubkey, blsPoP []byte, ok bool) {
	quicAddr, blsPubkey, blsPoP, rewardCoin := decodeRegisterValidatorArgs(data)

	fields := 4 + len(quicAddr) + 4 + len(blsPubkey) + 4 + len(blsPoP)
	if rewardCoin != nil {
		fields += 4 + len(rewardCoin)
	}

	coinOK := rewardCoin == nil || len(rewardCoin) == 32

	return quicAddr, blsPubkey, blsPoP, blsPoP != nil && coinOK && len(data) == fields
}

// DecodeRegisterValidatorRewardCoin decodes the optional reward-coin designation
// that trails a register_validator's args (a Borsh Vec<u8> after the proof of
// possession). It returns ok=false when no 32-byte reward coin is present, so an
// absent designation is distinguishable from a zero one.
func DecodeRegisterValidatorRewardCoin(data []byte) (rewardCoin [32]byte, ok bool) {
	_, _, _, raw := decodeRegisterValidatorArgs(data)
	if len(raw) != 32 {
		return rewardCoin, false
	}

	copy(rewardCoin[:], raw)
	return rewardCoin, true
}

// decodeRegisterValidatorArgs parses the quic address, the claimed BLS key, its
// proof of possession, and the optional reward-coin bytes from
// register_validator args. Each field after the address is an independent Borsh
// Vec<u8> (u32 length prefix + bytes); a missing field yields a nil slice.
func decodeRegisterValidatorArgs(data []byte) (quicAddr string, blsPubkey, blsPoP, rewardCoin []byte) {
	addr, rest, ok := readBorshVec(data)
	if !ok {
		return "", nil, nil, nil
	}
	quicAddr = string(addr)

	blsPubkey, rest, ok = readBorshVec(rest)
	if !ok {
		return quicAddr, nil, nil, nil
	}

	blsPoP, rest, ok = readBorshVec(rest)
	if !ok {
		return quicAddr, blsPubkey, nil, nil
	}

	rewardCoin, _, _ = readBorshVec(rest)
	return quicAddr, blsPubkey, blsPoP, rewardCoin
}

// readBorshVec reads a Borsh Vec<u8> (u32 little-endian length + bytes) from the
// front of data. It returns the bytes, what follows them, and ok=false when the
// field is absent or truncated. The declared length comes from a transaction
// anyone can write, so it is compared to the bytes actually there before it
// slices or allocates anything, in a type no u32 can overflow.
func readBorshVec(data []byte) (value, rest []byte, ok bool) {
	const prefix = 4

	if len(data) < prefix {
		return nil, nil, false
	}

	length := uint64(binary.LittleEndian.Uint32(data))
	data = data[prefix:]

	if uint64(len(data)) < length {
		return nil, nil, false
	}

	value = make([]byte, length)
	copy(value, data)

	return value, data[length:], true
}
