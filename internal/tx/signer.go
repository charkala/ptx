package tx

import (
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/charkala/peth/internal/ethcrypto"
)

// Signer signs transactions with a private key.
type Signer interface {
	Sign(tx *Transaction, privateKey []byte) (*SignedTransaction, error)
}

// LocalSigner signs transactions locally with secp256k1.
// It emits an EIP-1559 (type 2) transaction when MaxFeePerGas is set,
// otherwise a legacy EIP-155 transaction.
type LocalSigner struct{}

// NewLocalSigner creates a new LocalSigner.
func NewLocalSigner() *LocalSigner {
	return &LocalSigner{}
}

// Sign encodes, signs, and returns the canonical raw transaction.
// Hash is keccak256(RawTx), the hash nodes report for the transaction.
// If tx.From is set it must match the key's address.
func (s *LocalSigner) Sign(tx *Transaction, privateKey []byte) (*SignedTransaction, error) {
	addr, err := ethcrypto.PrivToAddress(privateKey)
	if err != nil {
		return nil, err
	}
	from := ethcrypto.ChecksumAddress(addr)
	if tx.From != "" && !strings.EqualFold(tx.From, from) {
		return nil, fmt.Errorf("from address %s does not match signing key address %s", tx.From, from)
	}
	if tx.From != "" {
		from = tx.From
	}
	if tx.ChainID == 0 {
		return nil, fmt.Errorf("chain ID is required for signing")
	}

	var to []byte
	if tx.To != "" {
		if err := ValidateAddress(tx.To); err != nil {
			return nil, fmt.Errorf("invalid to address: %w", err)
		}
		to, _ = hex.DecodeString(tx.To[2:])
	}
	value, err := parseQuantity(tx.Value)
	if err != nil {
		return nil, fmt.Errorf("invalid value: %w", err)
	}

	var raw []byte
	if tx.MaxFeePerGas != "" {
		raw, err = signDynamicFee(tx, to, value, privateKey)
	} else {
		raw, err = signLegacy(tx, to, value, privateKey)
	}
	if err != nil {
		return nil, err
	}

	return &SignedTransaction{
		RawTx: raw,
		Hash:  "0x" + hex.EncodeToString(ethcrypto.Keccak256(raw)),
		From:  from,
		To:    tx.To,
		Value: tx.Value,
		Nonce: tx.Nonce,
	}, nil
}

// signLegacy builds an EIP-155 transaction:
// rlp([nonce, gasPrice, gas, to, value, data, v, r, s]) with v = recid + chainID*2 + 35.
func signLegacy(tx *Transaction, to []byte, value *big.Int, key []byte) ([]byte, error) {
	gasPrice, err := parseQuantity(tx.GasPrice)
	if err != nil {
		return nil, fmt.Errorf("invalid gas price: %w", err)
	}
	fields := [][]byte{
		rlpUint(tx.Nonce),
		rlpBig(gasPrice),
		rlpUint(tx.GasLimit),
		rlpBytes(to),
		rlpBig(value),
		rlpBytes(tx.Data),
	}
	chainID := new(big.Int).SetUint64(tx.ChainID)
	sigHash := ethcrypto.Keccak256(rlpList(append(fields, rlpBig(chainID), rlpUint(0), rlpUint(0))...))
	sig, err := ethcrypto.Sign(sigHash, key)
	if err != nil {
		return nil, err
	}
	v := new(big.Int).Mul(chainID, big.NewInt(2))
	v.Add(v, big.NewInt(int64(35+sig[64])))
	return rlpList(append(fields, rlpBig(v), rlpBig(new(big.Int).SetBytes(sig[:32])), rlpBig(new(big.Int).SetBytes(sig[32:64])))...), nil
}

// signDynamicFee builds an EIP-1559 transaction:
// 0x02 || rlp([chainId, nonce, maxPriorityFee, maxFee, gas, to, value, data, accessList, yParity, r, s]).
func signDynamicFee(tx *Transaction, to []byte, value *big.Int, key []byte) ([]byte, error) {
	maxFee, err := parseQuantity(tx.MaxFeePerGas)
	if err != nil {
		return nil, fmt.Errorf("invalid max fee per gas: %w", err)
	}
	tip, err := parseQuantity(tx.MaxPriorityFeePerGas)
	if err != nil {
		return nil, fmt.Errorf("invalid max priority fee per gas: %w", err)
	}
	fields := [][]byte{
		rlpUint(tx.ChainID),
		rlpUint(tx.Nonce),
		rlpBig(tip),
		rlpBig(maxFee),
		rlpUint(tx.GasLimit),
		rlpBytes(to),
		rlpBig(value),
		rlpBytes(tx.Data),
		rlpList(), // empty access list
	}
	sigHash := ethcrypto.Keccak256([]byte{0x02}, rlpList(fields...))
	sig, err := ethcrypto.Sign(sigHash, key)
	if err != nil {
		return nil, err
	}
	body := rlpList(append(fields, rlpUint(uint64(sig[64])), rlpBig(new(big.Int).SetBytes(sig[:32])), rlpBig(new(big.Int).SetBytes(sig[32:64])))...)
	return append([]byte{0x02}, body...), nil
}

// parseQuantity parses a non-negative integer given as decimal or 0x-prefixed hex.
// An empty string is zero.
func parseQuantity(s string) (*big.Int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return new(big.Int), nil
	}
	base := 10
	digits := s
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		base = 16
		digits = s[2:]
	}
	n, ok := new(big.Int).SetString(digits, base)
	if !ok || digits == "" || digits[0] == '-' || digits[0] == '+' {
		return nil, fmt.Errorf("not a non-negative integer: %q", s)
	}
	return n, nil
}
