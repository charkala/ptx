package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestDevchainCommandsNeedRunningChain(t *testing.T) {
	for _, sub := range [][]string{{"stop"}, {"snapshot"}, {"revert", "0x1"}, {"fund", "0xabc", "1"}} {
		var out bytes.Buffer
		err := run(append([]string{"devchain"}, sub...), &out, &out, noopPassthrough, testConfig(t))
		if err == nil || !strings.Contains(err.Error(), "no devchain running") {
			t.Errorf("devchain %v: err = %v, want 'no devchain running'", sub, err)
		}
	}
}

func TestDevchainSnapshotUsesSavedPort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x5"}`))
	}))
	defer srv.Close()
	_, portStr, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))

	cfg := testConfig(t)
	os.MkdirAll(strings.TrimSuffix(cfg.devchainPath, "/devchain.json"), 0700)
	var port int
	json.Unmarshal([]byte(portStr), &port)
	data, _ := json.Marshal(devchainState{PID: 0, Tool: "anvil", Port: port, ChainID: 31337})
	os.WriteFile(cfg.devchainPath, data, 0600)

	var out bytes.Buffer
	if err := run([]string{"devchain", "snapshot"}, &out, &out, noopPassthrough, cfg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Snapshot: 0x5") {
		t.Errorf("out = %q", out.String())
	}
}
