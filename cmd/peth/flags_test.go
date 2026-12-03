package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestParseFlags(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantPos []string
		wantGte string
	}{
		{"flags first", []string{"--gte", "1", "0xabc"}, []string{"0xabc"}, "1"},
		{"flags after positional", []string{"0xabc", "--gte", "1"}, []string{"0xabc"}, "1"},
		{"interleaved", []string{"a", "--gte=2", "b"}, []string{"a", "b"}, "2"},
		{"double dash stops parsing", []string{"--", "--gte"}, []string{"--gte"}, ""},
		{"no args", nil, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := flag.NewFlagSet("t", flag.ContinueOnError)
			gte := fs.String("gte", "", "")
			pos, err := parseFlags(fs, tt.args)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(pos, tt.wantPos) {
				t.Errorf("positional = %q, want %q", pos, tt.wantPos)
			}
			if *gte != tt.wantGte {
				t.Errorf("gte = %q, want %q", *gte, tt.wantGte)
			}
		})
	}
}

// rpcStub answers eth_chainId, eth_getBalance and eth_getTransactionReceipt.
func rpcStub(t *testing.T, receiptStatus string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var result string
		switch {
		case strings.Contains(string(body), "eth_getTransactionReceipt"):
			result = fmt.Sprintf(`{"status":%q,"blockNumber":"0x1","gasUsed":"0x5208"}`, receiptStatus)
		case strings.Contains(string(body), "eth_getBalance"):
			result = `"0xde0b6b3a7640000"` // 1 ETH
		default:
			result = `"0x7a69"`
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":%s}`, result)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAssertFlagsAfterPositional(t *testing.T) {
	tests := []struct {
		name    string
		status  string // receipt status returned by the stub
		args    []string
		wantErr bool
	}{
		{"tx success matches", "0x1", []string{"assert", "tx", "0xhash", "--chain", "stub", "--status", "success"}, false},
		{"tx failure flag honored after hash", "0x1", []string{"assert", "tx", "0xhash", "--chain", "stub", "--status", "failure"}, true},
		{"balance gte after address passes", "0x1", []string{"assert", "balance", "0x70997970C51812dc3A010C7d01b09f9e17dc79C8", "--chain", "stub", "--gte", "0.5"}, false},
		{"balance gte after address fails", "0x1", []string{"assert", "balance", "0x70997970C51812dc3A010C7d01b09f9e17dc79C8", "--chain", "stub", "--gte", "2"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(t)
			srv := rpcStub(t, tt.status)
			var out bytes.Buffer
			if err := run([]string{"chain", "add", "--name", "stub", "--rpc", srv.URL, "--chain-id", "999001"}, &out, &out, noopPassthrough, cfg); err != nil {
				t.Fatal(err)
			}
			err := run(tt.args, &out, &out, noopPassthrough, cfg)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v; out=%s", err, tt.wantErr, out.String())
			}
		})
	}
}
