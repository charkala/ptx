package wallet

import (
	"encoding/hex"
	"fmt"
	"strings"

	"golang.org/x/crypto/sha3"
)

// checksumAddress returns the EIP-55 mixed-case form of a 20-byte hex address.
// The input may have a 0x prefix and any letter case.
func checksumAddress(addr string) (string, error) {
	lower := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(addr, "0x"), "0X"))
	if len(lower) != 40 {
		return "", fmt.Errorf("address must be 20 bytes, got %q", addr)
	}
	if _, err := hex.DecodeString(lower); err != nil {
		return "", fmt.Errorf("address is not hex: %q", addr)
	}
	h := sha3.NewLegacyKeccak256()
	h.Write([]byte(lower))
	hash := h.Sum(nil)

	out := []byte("0x" + lower)
	for i := 0; i < 40; i++ {
		c := out[i+2]
		if c < 'a' {
			continue // digit
		}
		nibble := hash[i/2]
		if i%2 == 0 {
			nibble >>= 4
		}
		if nibble&0x0f >= 8 {
			out[i+2] = c - 'a' + 'A'
		}
	}
	return string(out), nil
}
