package wallet

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/charkala/peth/internal/ethcrypto"
)

// checksumAddress returns the EIP-55 mixed-case form of a 20-byte hex address.
// The input may have a 0x prefix and any letter case.
func checksumAddress(addr string) (string, error) {
	b, err := hex.DecodeString(strings.TrimPrefix(strings.TrimPrefix(addr, "0x"), "0X"))
	if err != nil || len(b) != 20 {
		return "", fmt.Errorf("address must be 20 hex bytes, got %q", addr)
	}
	return ethcrypto.ChecksumAddress(b), nil
}

// deriveAddress returns the EIP-55 address for secp256k1 private key bytes.
func deriveAddress(privBytes []byte) (string, error) {
	addr, err := ethcrypto.PrivToAddress(privBytes)
	if err != nil {
		return "", err
	}
	return ethcrypto.ChecksumAddress(addr), nil
}
