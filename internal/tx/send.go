package tx

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/charkala/peth/internal/ethcrypto"
)

// ErrReceiptTimeout is returned when no receipt appears before the deadline.
var ErrReceiptTimeout = errors.New("timed out waiting for transaction receipt")

// receiptPollInterval is how often WaitForReceipt polls. Tests shorten it.
var receiptPollInterval = 500 * time.Millisecond

// Receipt is the subset of eth_getTransactionReceipt peth uses.
type Receipt struct {
	TxHash          string
	Status          string // "success" or "failed"
	BlockNumber     uint64
	GasUsed         uint64
	ContractAddress string
}

// Fill returns a copy of tx with the fields SendTx needs.
//
// Fields the caller already set are kept. Otherwise:
//   - From is derived from privKey (a non-empty From must match it)
//   - ChainID comes from eth_chainId
//   - Nonce comes from eth_getTransactionCount(from, "pending") when it is 0
//   - GasLimit comes from eth_estimateGas
//   - fees come from RPCGasEstimator with strategy (empty means normal),
//     unless GasPrice or MaxFeePerGas is set
//
// The caller's tx is not modified.
func Fill(rpcURL string, privKey []byte, tx *Transaction, strategy GasStrategy) (*Transaction, error) {
	addr, err := ethcrypto.PrivToAddress(privKey)
	if err != nil {
		return nil, err
	}
	from := ethcrypto.ChecksumAddress(addr)
	t := *tx
	if t.From == "" {
		t.From = from
	} else if !strings.EqualFold(t.From, from) {
		return nil, fmt.Errorf("from address %s does not match signing key address %s", t.From, from)
	}
	if strategy == "" {
		strategy = GasStrategyNormal
	}

	if t.ChainID == 0 {
		if t.ChainID, err = rpcUint(rpcURL, "eth_chainId"); err != nil {
			return nil, err
		}
	}
	if t.Nonce == 0 {
		if t.Nonce, err = rpcUint(rpcURL, "eth_getTransactionCount", t.From, "pending"); err != nil {
			return nil, fmt.Errorf("fetch nonce: %w", err)
		}
	}
	if t.GasLimit == 0 {
		if t.GasLimit, err = NewRPCSimulator().EstimateGas(rpcURL, &t); err != nil {
			return nil, err
		}
	}
	if t.GasPrice == "" && t.MaxFeePerGas == "" {
		est, err := NewRPCGasEstimator().Estimate(rpcURL, strategy)
		if err != nil {
			return nil, fmt.Errorf("estimate fees: %w", err)
		}
		if est.IsEIP1559 {
			t.MaxFeePerGas, t.MaxPriorityFeePerGas = est.MaxFeePerGas, est.MaxPriorityFeePerGas
		} else {
			t.GasPrice = est.GasPrice
		}
	}

	return &t, nil
}

// SendTx fills in missing fields (see Fill), signs with privKey, and
// broadcasts. SendResult.Tx holds the signed values.
func SendTx(rpcURL string, privKey []byte, tx *Transaction, strategy GasStrategy) (*SendResult, error) {
	t, err := Fill(rpcURL, privKey, tx, strategy)
	if err != nil {
		return nil, err
	}
	signed, err := NewLocalSigner().Sign(t, privKey)
	if err != nil {
		return nil, err
	}
	res, err := NewRPCSender().SendRaw(rpcURL, signed.RawTx)
	if err != nil {
		return nil, err
	}
	if res.Hash == "" {
		res.Hash = signed.Hash
	}
	res.Tx = t
	return res, nil
}

// MaxFeeWei is the most t can pay in fees: gas limit times the max fee per
// gas (EIP-1559) or the gas price.
func (t *Transaction) MaxFeeWei() *big.Int {
	price := t.MaxFeePerGas
	if price == "" {
		price = t.GasPrice
	}
	p, err := parseQuantity(price)
	if err != nil || p == nil {
		p = new(big.Int)
	}
	return p.Mul(p, new(big.Int).SetUint64(t.GasLimit))
}

// WaitForReceipt polls eth_getTransactionReceipt until the transaction is mined
// or timeout elapses. A reverted transaction returns a Receipt with Status "failed"
// and no error.
func WaitForReceipt(rpcURL, hash string, timeout time.Duration) (*Receipt, error) {
	deadline := time.Now().Add(timeout)
	for {
		result, err := callRPC(rpcURL, "eth_getTransactionReceipt", []interface{}{hash})
		if err != nil {
			return nil, fmt.Errorf("eth_getTransactionReceipt: %w", err)
		}
		if len(result) > 0 && string(result) != "null" {
			var raw struct {
				TransactionHash string  `json:"transactionHash"`
				Status          string  `json:"status"`
				BlockNumber     string  `json:"blockNumber"`
				GasUsed         string  `json:"gasUsed"`
				ContractAddress *string `json:"contractAddress"`
			}
			if err := json.Unmarshal(result, &raw); err != nil {
				return nil, fmt.Errorf("parse receipt: %w", err)
			}
			r := &Receipt{
				TxHash:      raw.TransactionHash,
				Status:      "failed",
				BlockNumber: parseHexBigInt(raw.BlockNumber).Uint64(),
				GasUsed:     parseHexBigInt(raw.GasUsed).Uint64(),
			}
			if raw.Status == "0x1" {
				r.Status = "success"
			}
			if raw.ContractAddress != nil {
				r.ContractAddress = *raw.ContractAddress
			}
			return r, nil
		}
		if !time.Now().Add(receiptPollInterval).Before(deadline) {
			return nil, fmt.Errorf("%w: %s after %s", ErrReceiptTimeout, hash, timeout)
		}
		time.Sleep(receiptPollInterval)
	}
}

// rpcUint calls a method whose result is a hex quantity and returns it as uint64.
func rpcUint(rpcURL, method string, params ...interface{}) (uint64, error) {
	if params == nil {
		params = []interface{}{}
	}
	result, err := callRPC(rpcURL, method, params)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", method, err)
	}
	var s string
	if err := json.Unmarshal(result, &s); err != nil {
		return 0, fmt.Errorf("%s: parse result: %w", method, err)
	}
	n, err := parseQuantity(s)
	if err != nil || !n.IsUint64() || !strings.HasPrefix(s, "0x") {
		return 0, fmt.Errorf("%s: invalid quantity %q", method, s)
	}
	return n.Uint64(), nil
}
