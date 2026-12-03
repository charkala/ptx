// Package ethcrypto holds the small set of Ethereum crypto helpers peth needs:
// Keccak-256, recoverable secp256k1 signing, and address derivation.
// It wraps decred's secp256k1 and x/crypto/sha3 so callers don't need go-ethereum.
package ethcrypto

import (
	"encoding/hex"
	"errors"
	"fmt"

	secp256k1 "github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"golang.org/x/crypto/sha3"
)

// ErrInvalidPrivateKey is returned for keys that are not 32 bytes in [1, N-1].
var ErrInvalidPrivateKey = errors.New("invalid secp256k1 private key")

// Keccak256 returns the legacy Keccak-256 digest of the concatenated inputs.
func Keccak256(data ...[]byte) []byte {
	h := sha3.NewLegacyKeccak256()
	for _, d := range data {
		h.Write(d)
	}
	return h.Sum(nil)
}

// parsePrivKey validates raw key bytes and returns the decred key.
func parsePrivKey(priv []byte) (*secp256k1.PrivateKey, error) {
	if len(priv) != 32 {
		return nil, fmt.Errorf("%w: expected 32 bytes, got %d", ErrInvalidPrivateKey, len(priv))
	}
	var k secp256k1.ModNScalar
	if overflow := k.SetByteSlice(priv); overflow || k.IsZero() {
		return nil, fmt.Errorf("%w: out of range", ErrInvalidPrivateKey)
	}
	return secp256k1.NewPrivateKey(&k), nil
}

// Sign produces a recoverable signature over a 32-byte hash.
// The result is 65 bytes r||s||v where v is the recovery id (0 or 1).
// Signing is deterministic (RFC 6979) and s is always in the lower half order.
func Sign(hash, priv []byte) ([]byte, error) {
	if len(hash) != 32 {
		return nil, fmt.Errorf("hash must be 32 bytes, got %d", len(hash))
	}
	key, err := parsePrivKey(priv)
	if err != nil {
		return nil, err
	}
	// SignCompact returns [27 + recid][r][s] for uncompressed keys.
	compact := ecdsa.SignCompact(key, hash, false)
	sig := make([]byte, 65)
	copy(sig, compact[1:])
	sig[64] = compact[0] - 27
	return sig, nil
}

// PubkeyToAddress derives a 20-byte address from a public key.
// Accepts 65-byte uncompressed (0x04 prefix), 64-byte raw X||Y, or 33-byte compressed keys.
func PubkeyToAddress(pub []byte) ([]byte, error) {
	if len(pub) == 64 {
		pub = append([]byte{0x04}, pub...)
	}
	pk, err := secp256k1.ParsePubKey(pub)
	if err != nil {
		return nil, fmt.Errorf("parse public key: %w", err)
	}
	return Keccak256(pk.SerializeUncompressed()[1:])[12:], nil
}

// PrivToAddress derives the 20-byte address for a private key.
func PrivToAddress(priv []byte) ([]byte, error) {
	key, err := parsePrivKey(priv)
	if err != nil {
		return nil, err
	}
	return Keccak256(key.PubKey().SerializeUncompressed()[1:])[12:], nil
}

// ChecksumAddress returns the EIP-55 mixed-case hex form of a 20-byte address.
func ChecksumAddress(addr []byte) string {
	lower := hex.EncodeToString(addr)
	hash := Keccak256([]byte(lower))
	out := make([]byte, 2+len(lower))
	out[0], out[1] = '0', 'x'
	for i := 0; i < len(lower); i++ {
		c := lower[i]
		nibble := hash[i/2]
		if i%2 == 0 {
			nibble >>= 4
		}
		if c >= 'a' && nibble&0x0f >= 8 {
			c -= 'a' - 'A'
		}
		out[2+i] = c
	}
	return string(out)
}
