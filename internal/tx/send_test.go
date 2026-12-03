package tx

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// mockRPC is a JSON-RPC test server that dispatches on method name.
type mockRPC struct {
	mu       sync.Mutex
	handlers map[string]func(params []json.RawMessage) (interface{}, *rpcError)
	calls    map[string][][]json.RawMessage
	srv      *httptest.Server
}

func newMockRPC(t *testing.T) *mockRPC {
	t.Helper()
	m := &mockRPC{
		handlers: map[string]func([]json.RawMessage) (interface{}, *rpcError){},
		calls:    map[string][][]json.RawMessage{},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
			return
		}
		m.mu.Lock()
		m.calls[req.Method] = append(m.calls[req.Method], req.Params)
		h := m.handlers[req.Method]
		m.mu.Unlock()
		resp := map[string]interface{}{"jsonrpc": "2.0", "id": 1}
		if h == nil {
			resp["error"] = rpcError{Code: -32601, Message: "method not found: " + req.Method}
		} else if res, rerr := h(req.Params); rerr != nil {
			resp["error"] = rerr
		} else {
			resp["result"] = res
		}
		json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockRPC) on(method string, result interface{}) {
	m.handlers[method] = func([]json.RawMessage) (interface{}, *rpcError) { return result, nil }
}

func (m *mockRPC) fail(method, msg string) {
	m.handlers[method] = func([]json.RawMessage) (interface{}, *rpcError) {
		return nil, &rpcError{Code: 3, Message: msg}
	}
}

func (m *mockRPC) count(method string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls[method])
}

func (m *mockRPC) params(method string, i int) []json.RawMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[method][i]
}

// captureRaw records the raw tx broadcast via eth_sendRawTransaction.
func (m *mockRPC) captureRaw(hash string) *string {
	var raw string
	m.handlers["eth_sendRawTransaction"] = func(p []json.RawMessage) (interface{}, *rpcError) {
		json.Unmarshal(p[0], &raw)
		return hash, nil
	}
	return &raw
}

func TestSendTxFillsMissingFields(t *testing.T) {
	m := newMockRPC(t)
	m.on("eth_chainId", "0x7a69")
	m.on("eth_getTransactionCount", "0x5")
	m.on("eth_estimateGas", "0x5208")
	m.on("eth_feeHistory", map[string]interface{}{
		"baseFeePerGas": []string{"0x3b9aca00", "0x3b9aca00"},
		"reward":        [][]string{{"0x1", "0x3b9aca00", "0x2"}},
	})
	raw := m.captureRaw("0xfeed")

	in := &Transaction{To: testToAnvil, Value: "1000"}
	res, err := SendTx(m.srv.URL, testKey(t), in, GasStrategySlow)
	if err != nil {
		t.Fatalf("SendTx error: %v", err)
	}

	if res.Hash != "0xfeed" || res.Status != "pending" {
		t.Errorf("result = %+v", res)
	}
	want := Transaction{
		To: testToAnvil, From: testFrom, Value: "1000", Nonce: 5, GasLimit: 21000, ChainID: 31337,
		MaxFeePerGas: "2000000000", MaxPriorityFeePerGas: "1000000000",
	}
	if !reflect.DeepEqual(*res.Tx, want) {
		t.Errorf("filled tx =\n%+v\nwant\n%+v", *res.Tx, want)
	}
	if in.Nonce != 0 || in.GasLimit != 0 {
		t.Error("SendTx mutated the caller's transaction")
	}

	// Nonce must be the pending count for the signer's address.
	p := m.params("eth_getTransactionCount", 0)
	if !strings.EqualFold(string(p[0]), `"`+testFrom+`"`) || string(p[1]) != `"pending"` {
		t.Errorf("eth_getTransactionCount params = %s %s", p[0], p[1])
	}

	signed, err := NewLocalSigner().Sign(&want, testKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if *raw != "0x"+hex.EncodeToString(signed.RawTx) {
		t.Errorf("broadcast raw tx does not match locally signed tx")
	}
}

func TestSendTxKeepsCallerValues(t *testing.T) {
	m := newMockRPC(t)
	m.captureRaw("0xbeef")

	in := &Transaction{To: testToAnvil, From: testFrom, Nonce: 9, GasLimit: 50000, GasPrice: "7", ChainID: 1}
	res, err := SendTx(m.srv.URL, testKey(t), in, GasStrategyNormal)
	if err != nil {
		t.Fatalf("SendTx error: %v", err)
	}
	for _, method := range []string{"eth_chainId", "eth_getTransactionCount", "eth_estimateGas", "eth_feeHistory", "eth_gasPrice"} {
		if n := m.count(method); n != 0 {
			t.Errorf("%s called %d times, want 0", method, n)
		}
	}
	if res.Tx.Nonce != 9 || res.Tx.GasLimit != 50000 || res.Tx.GasPrice != "7" {
		t.Errorf("tx = %+v", res.Tx)
	}
}

func TestSendTxLegacyFallback(t *testing.T) {
	m := newMockRPC(t)
	m.on("eth_getTransactionCount", "0x0")
	m.on("eth_estimateGas", "0x5208")
	m.fail("eth_feeHistory", "not supported")
	m.on("eth_gasPrice", "0x64") // 100
	m.captureRaw("0x01")

	res, err := SendTx(m.srv.URL, testKey(t), &Transaction{To: testToAnvil, ChainID: 56}, "")
	if err != nil {
		t.Fatalf("SendTx error: %v", err)
	}
	// Empty strategy defaults to normal (1.2x).
	if res.Tx.GasPrice != "120" || res.Tx.MaxFeePerGas != "" {
		t.Errorf("tx fees = %+v", res.Tx)
	}
}

func TestSendTxErrors(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(m *mockRPC)
		tx      Transaction
		key     []byte
		wantErr string
	}{
		{
			name:    "bad key",
			tx:      Transaction{To: testToAnvil, ChainID: 1},
			key:     make([]byte, 32),
			wantErr: "private key",
		},
		{
			name:    "from mismatch",
			tx:      Transaction{To: testToAnvil, From: "0x0000000000000000000000000000000000000001", ChainID: 1},
			wantErr: "does not match",
		},
		{
			name:    "chain id rpc error",
			setup:   func(m *mockRPC) { m.fail("eth_chainId", "down") },
			tx:      Transaction{To: testToAnvil},
			wantErr: "eth_chainId",
		},
		{
			name:    "nonce rpc error",
			setup:   func(m *mockRPC) { m.fail("eth_getTransactionCount", "boom") },
			tx:      Transaction{To: testToAnvil, ChainID: 1},
			wantErr: "nonce",
		},
		{
			name: "estimate reverts",
			setup: func(m *mockRPC) {
				m.on("eth_getTransactionCount", "0x0")
				m.fail("eth_estimateGas", "execution reverted: nope")
			},
			tx:      Transaction{To: testToAnvil, ChainID: 1},
			wantErr: "execution reverted: nope",
		},
		{
			name: "fee estimate error",
			setup: func(m *mockRPC) {
				m.on("eth_getTransactionCount", "0x0")
				m.on("eth_estimateGas", "0x5208")
				m.fail("eth_feeHistory", "x")
				m.fail("eth_gasPrice", "y")
			},
			tx:      Transaction{To: testToAnvil, ChainID: 1},
			wantErr: "gas",
		},
		{
			name:    "bad strategy",
			setup:   func(m *mockRPC) { m.on("eth_getTransactionCount", "0x0"); m.on("eth_estimateGas", "0x5208") },
			tx:      Transaction{To: testToAnvil, ChainID: 1},
			wantErr: "strategy",
		},
		{
			name:    "broadcast rejected",
			setup:   func(m *mockRPC) { m.fail("eth_sendRawTransaction", "nonce too low") },
			tx:      Transaction{To: testToAnvil, Nonce: 1, GasLimit: 21000, GasPrice: "1", ChainID: 1},
			wantErr: "nonce too low",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newMockRPC(t)
			if tt.setup != nil {
				tt.setup(m)
			}
			key := tt.key
			if key == nil {
				key = testKey(t)
			}
			strategy := GasStrategyNormal
			if tt.name == "bad strategy" {
				strategy = "warp"
			}
			tx := tt.tx
			_, err := SendTx(m.srv.URL, key, &tx, strategy)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestWaitForReceipt(t *testing.T) {
	defer func(d time.Duration) { receiptPollInterval = d }(receiptPollInterval)
	receiptPollInterval = time.Millisecond

	tests := []struct {
		name       string
		nullsFirst int
		receipt    interface{}
		timeout    time.Duration
		wantStatus string
		wantErr    error
	}{
		{
			name:       "success after pending",
			nullsFirst: 2,
			receipt:    map[string]string{"transactionHash": "0xabc", "status": "0x1", "blockNumber": "0x10", "gasUsed": "0x5208"},
			timeout:    time.Second,
			wantStatus: "success",
		},
		{
			name:       "reverted",
			receipt:    map[string]string{"transactionHash": "0xabc", "status": "0x0", "blockNumber": "0x2", "gasUsed": "0x6000"},
			timeout:    time.Second,
			wantStatus: "failed",
		},
		{
			name:       "timeout",
			nullsFirst: 1 << 30,
			timeout:    20 * time.Millisecond,
			wantErr:    ErrReceiptTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newMockRPC(t)
			n := 0
			m.handlers["eth_getTransactionReceipt"] = func([]json.RawMessage) (interface{}, *rpcError) {
				n++
				if n <= tt.nullsFirst {
					return nil, nil
				}
				return tt.receipt, nil
			}
			r, err := WaitForReceipt(m.srv.URL, "0xabc", tt.timeout)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("WaitForReceipt error: %v", err)
			}
			if r.Status != tt.wantStatus || r.TxHash != "0xabc" || r.BlockNumber == 0 || r.GasUsed == 0 {
				t.Errorf("receipt = %+v", r)
			}
		})
	}
}

func TestWaitForReceiptRPCError(t *testing.T) {
	m := newMockRPC(t)
	m.fail("eth_getTransactionReceipt", "bad hash")
	if _, err := WaitForReceipt(m.srv.URL, "0xabc", time.Second); err == nil || !strings.Contains(err.Error(), "bad hash") {
		t.Errorf("err = %v", err)
	}
}

func TestSimulateReportsEstimatedGas(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(m *mockRPC)
		wantSuccess bool
		wantGas     uint64
		wantReason  string
	}{
		{
			name: "success with gas",
			setup: func(m *mockRPC) {
				m.on("eth_call", "0x")
				m.on("eth_estimateGas", "0x5208")
			},
			wantSuccess: true,
			wantGas:     21000,
		},
		{
			name: "call ok but estimate reverts",
			setup: func(m *mockRPC) {
				m.on("eth_call", "0x")
				m.fail("eth_estimateGas", "execution reverted: out of gas")
			},
			wantReason: "out of gas",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newMockRPC(t)
			tt.setup(m)
			res, err := NewRPCSimulator().Simulate(m.srv.URL, &Transaction{From: testFrom, To: testToAnvil, Value: "0x10"})
			if err != nil {
				t.Fatalf("Simulate error: %v", err)
			}
			if res.Success != tt.wantSuccess || res.GasUsed != tt.wantGas || res.RevertReason != tt.wantReason {
				t.Errorf("result = %+v", res)
			}
			var call map[string]string
			json.Unmarshal(m.params("eth_call", 0)[0], &call)
			if call["value"] != "0x10" {
				t.Errorf("call value = %q, want 0x10", call["value"])
			}
		})
	}
}

func TestFillThenMaxFee(t *testing.T) {
	m := newMockRPC(t)
	m.on("eth_getTransactionCount", "0x0")
	m.on("eth_estimateGas", "0x5208")
	m.fail("eth_feeHistory", "not supported")
	m.on("eth_gasPrice", "0x64")

	filled, err := Fill(m.srv.URL, testKey(t), &Transaction{To: testToAnvil, ChainID: 56}, "")
	if err != nil {
		t.Fatal(err)
	}
	if m.count("eth_sendRawTransaction") != 0 {
		t.Error("Fill must not broadcast")
	}
	if got := filled.MaxFeeWei().String(); got != "2520000" { // 21000 gas * 120 wei
		t.Errorf("legacy max fee = %s", got)
	}
	dyn := &Transaction{GasLimit: 5, MaxFeePerGas: "10", GasPrice: ""}
	if got := dyn.MaxFeeWei().String(); got != "50" {
		t.Errorf("1559 max fee = %s", got)
	}
}
