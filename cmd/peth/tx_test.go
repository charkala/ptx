package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// sendStub is a legacy-fee chain that records the methods peth calls.
func sendStub(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		calls = append(calls, req.Method)
		mu.Unlock()
		results := map[string]string{
			"eth_getTransactionCount": `"0x0"`,
			"eth_estimateGas":         `"0xb411"`,
			"eth_gasPrice":            `"0x3b9aca00"`,
			"eth_call":                `"0x"`,
			"eth_sendRawTransaction":  `"0xfeed"`,
		}
		res, ok := results[req.Method]
		if !ok {
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found"}}`)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":%s}`, res)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), calls...) }
}

func TestTxSendEstimatesGasAndSends(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"tx send", []string{"tx", "send", "--to", "0x70997970C51812dc3A010C7d01b50e0d17dc79C8", "--value", "0.1", "--chain", "stub"}, "Transaction sent: 0xfeed"},
		{"token approve", []string{"token", "approve", "--token", "0x5FbDB2315678afecb367f032d93F642f64180aa3", "--spender", "0x70997970C51812dc3A010C7d01b50e0d17dc79C8", "--amount", "1", "--chain", "stub"}, "Approval tx sent: 0xfeed"},
		{"dry run", []string{"tx", "send", "--to", "0x70997970C51812dc3A010C7d01b50e0d17dc79C8", "--chain", "stub", "--dry-run"}, "gas=46097"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(t)
			srv, calls := sendStub(t)
			var out bytes.Buffer
			for _, a := range [][]string{
				{"chain", "add", "--name", "stub", "--rpc", srv.URL, "--chain-id", "999001"},
				{"wallet", "import", "w", "0xac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"},
				{"wallet", "use", "w"},
			} {
				if err := run(a, &out, &out, noopPassthrough, cfg); err != nil {
					t.Fatal(err)
				}
			}
			out.Reset()
			if err := run(tt.args, &out, &out, noopPassthrough, cfg); err != nil {
				t.Fatalf("%v (calls %v)", err, calls())
			}
			if !strings.Contains(out.String(), tt.want) {
				t.Errorf("output %q, want %q", out.String(), tt.want)
			}
			if c := strings.Join(calls(), " "); !strings.Contains(c, "eth_estimateGas") {
				t.Errorf("never estimated gas: %s", c)
			}
		})
	}
}
