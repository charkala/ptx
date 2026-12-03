package tx

import "math/big"

// Minimal RLP encoder. Covers byte strings, unsigned integers, and lists,
// which is all transaction encoding needs. List items must already be encoded.

// rlpBytes encodes a byte string.
func rlpBytes(b []byte) []byte {
	if len(b) == 1 && b[0] < 0x80 {
		return []byte{b[0]}
	}
	return append(rlpHeader(0x80, len(b)), b...)
}

// rlpUint encodes an unsigned integer as a big-endian string with no leading zeros.
func rlpUint(u uint64) []byte {
	return rlpBytes(trimUint(u))
}

// rlpBig encodes a non-negative big integer. nil encodes as zero.
func rlpBig(n *big.Int) []byte {
	if n == nil {
		return rlpBytes(nil)
	}
	return rlpBytes(n.Bytes())
}

// rlpList wraps already-encoded items in a list header.
func rlpList(items ...[]byte) []byte {
	size := 0
	for _, it := range items {
		size += len(it)
	}
	out := rlpHeader(0xc0, size)
	for _, it := range items {
		out = append(out, it...)
	}
	return out
}

// rlpHeader returns the prefix for a payload of the given size.
// base is 0x80 for strings and 0xc0 for lists.
func rlpHeader(base byte, size int) []byte {
	if size < 56 {
		return []byte{base + byte(size)}
	}
	lenBytes := trimUint(uint64(size))
	return append([]byte{base + 55 + byte(len(lenBytes))}, lenBytes...)
}

// trimUint returns the minimal big-endian encoding of u (empty for zero).
func trimUint(u uint64) []byte {
	var buf [8]byte
	i := 8
	for u > 0 {
		i--
		buf[i] = byte(u)
		u >>= 8
	}
	return buf[i:]
}
