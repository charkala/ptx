package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Pinchtab v0.15 behavior: eval results can be any JSON value, snapshots
// issue a vocabulary token that ref actions must echo, and errors carry a code.

func TestEvalNonStringResults(t *testing.T) {
	tests := []struct{ body, want string }{
		{`{"result":"hello"}`, "hello"},
		{`{"result":null}`, "null"},
		{`{"result":42}`, "42"},
		{`{"result":{"a":1}}`, `{"a":1}`},
		{`{"result":true}`, "true"},
	}
	for _, tt := range tests {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, tt.body)
		}))
		got, err := New(srv.URL).Eval("x")
		srv.Close()
		if err != nil || got != tt.want {
			t.Errorf("Eval with %s = %q, %v; want %q", tt.body, got, err, tt.want)
		}
	}
}

func TestEvalSendsAwaitPromise(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		io.WriteString(w, `{"result":"ok"}`)
	}))
	defer srv.Close()
	New(srv.URL).Eval("x")
	if got["awaitPromise"] != true {
		t.Errorf("awaitPromise = %v, want true", got["awaitPromise"])
	}
}

func TestActionsEchoSnapshotVocab(t *testing.T) {
	var actionBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/snapshot" {
			w.Header().Set("X-PinchTab-Vocab", "v-123")
			io.WriteString(w, `{"nodes":[],"vocabularyToken":"v-123"}`)
			return
		}
		json.NewDecoder(r.Body).Decode(&actionBody)
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()

	c := New(srv.URL)
	if err := c.Click("e1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := actionBody["vocab"]; ok {
		t.Error("vocab sent before any snapshot")
	}
	c.Snap()
	c.Click("e1")
	if actionBody["vocab"] != "v-123" {
		t.Errorf("click vocab = %v, want v-123", actionBody["vocab"])
	}
	c.Fill("e2", "x")
	if actionBody["vocab"] != "v-123" {
		t.Errorf("fill vocab = %v, want v-123", actionBody["vocab"])
	}
}

func TestErrorIncludesPinchtabCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"code":"evaluate_disabled","error":"evaluate is disabled"}`)
	}))
	defer srv.Close()
	_, err := New(srv.URL).Eval("x")
	if err == nil || !strings.Contains(err.Error(), "evaluate_disabled") || !strings.Contains(err.Error(), "allowEvaluate") {
		t.Errorf("err = %v, want code and allowEvaluate hint", err)
	}
}

func TestFromEnv(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		io.WriteString(w, `{"status":"ok"}`)
	}))
	defer srv.Close()
	t.Setenv("PINCHTAB_URL", srv.URL)
	t.Setenv("PINCHTAB_TOKEN", "secret")
	if _, err := FromEnv("http://unused:1", "").Health(); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer secret" {
		t.Errorf("Authorization = %q", auth)
	}
}
