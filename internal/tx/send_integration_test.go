//go:build integration

package tx

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"os/exec"
	"testing"
	"time"
)

// startAnvil launches anvil on a free port and returns its RPC URL.
func startAnvil(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("anvil")
	if err != nil {
		t.Skip("anvil not on PATH")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	cmd := exec.Command(bin, "--port", fmt.Sprint(port), "--silent")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start anvil: %v", err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})

	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := rpcUint(url, "eth_chainId"); err == nil {
			return url
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("anvil did not become ready")
	return ""
}

func balance(t *testing.T, url, addr string) *big.Int {
	t.Helper()
	res, err := callRPC(url, "eth_getBalance", []interface{}{addr, "latest"})
	if err != nil {
		t.Fatal(err)
	}
	var s string
	json.Unmarshal(res, &s)
	n, err := parseQuantity(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSendTxAnvil(t *testing.T) {
	url := startAnvil(t)
	key, _ := hex.DecodeString(testKeyHex)

	tests := []struct {
		name string
		tx   Transaction
	}{
		{"eip1559 0.1 ETH", Transaction{To: testToAnvil, Value: "100000000000000000"}},
		{"legacy 0.1 ETH", Transaction{To: testToAnvil, Value: "100000000000000000", GasPrice: "3000000000"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := balance(t, url, testToAnvil)
			tx := tt.tx
			res, err := SendTx(url, key, &tx, GasStrategyNormal)
			if err != nil {
				t.Fatalf("SendTx: %v", err)
			}
			rcpt, err := WaitForReceipt(url, res.Hash, 10*time.Second)
			if err != nil {
				t.Fatalf("WaitForReceipt: %v", err)
			}
			if rcpt.Status != "success" || rcpt.GasUsed != 21000 {
				t.Errorf("receipt = %+v", rcpt)
			}
			delta := new(big.Int).Sub(balance(t, url, testToAnvil), before)
			if delta.String() != tt.tx.Value {
				t.Errorf("recipient balance grew by %s wei, want %s", delta, tt.tx.Value)
			}
		})
	}
}
