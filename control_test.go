package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIdleTaskList(t *testing.T) {
	for _, tt := range []struct {
		raw  string
		want bool
	}{
		{`{"tasks":[]}`, true}, {`{"tasks":[{"state":"completed"},{"status":"stopped"}]}`, true}, {`{"tasks":[{"state":"awaiting_feedback"}]}`, false}, {`{"tasks":[{"state":"running"}]}`, false}, {`{"tasks":[{}]}`, false}, {`{"tasks":null}`, false}, {`{}`, false}, {`invalid`, false}} {
		if idleTaskList([]byte(tt.raw)) != tt.want {
			t.Fatal(tt.raw)
		}
	}
}
func TestRouteEditValidation(t *testing.T) {
	base := routeEdit{Alias: "noca/general", Model: "qwen/qwen4-35b-a3b", Timeout: 600, ExpectedModel: "qwen/qwen4-35b-a3b", ExpectedProvider: "qwen-local", ExpectedTimeout: 600}
	if !validRouteEdit(base) {
		t.Fatal("valid route rejected")
	}
	for _, bad := range []string{"--help", "/root/model.gguf", "https://x/model", "qwen;echo test", "qwen/sk-secret", "hf_test"} {
		a := base
		a.Model = bad
		if validRouteEdit(a) {
			t.Fatal("invalid model accepted", bad)
		}
	}
	a := base
	a.Alias = "noca/other"
	if validRouteEdit(a) {
		t.Fatal("unknown route accepted")
	}
	a = base
	a.Timeout = 1801
	if validRouteEdit(a) {
		t.Fatal("bad timeout accepted")
	}
}
func TestControlEndpointBoundary(t *testing.T) {
	for _, path := range []string{"/api/route-edit", "/api/router-probe"} {
		for _, tt := range []struct {
			peer, origin string
			cookie       bool
			want         int
		}{{"127.0.0.1:1111", "https://sandrone.example.com", false, 401}, {"192.0.2.11:1111", "https://sandrone.example.com", true, 403}, {"127.0.0.1:1111", "https://other.invalid", true, 403}, {"127.0.0.1:1111", "https://sandrone.example.com", true, 400}} {
			r := httptest.NewRequest("POST", "https://sandrone.example.com"+path, strings.NewReader(`{}`))
			r.RemoteAddr = tt.peer
			r.Header.Set("Origin", tt.origin)
			r.Header.Set("X-Forwarded-Proto", "https")
			if tt.cookie {
				addTestSession(t, r)
			}
			w := httptest.NewRecorder()
			serve(w, r)
			if w.Code != tt.want {
				t.Fatalf("%s: %d != %d", path, w.Code, tt.want)
			}
		}
	}
}

func TestSingleSandbox(t *testing.T) {
	if !singleSandbox([]byte(`{"sandboxes":[{"id":"desktop"}]}`)) {
		t.Fatal("single target rejected")
	}
	for _, s := range []string{`{"sandboxes":[]}`, `{"sandboxes":[{"id":"desktop"},{"id":"other"}]}`, `{"sandboxes":[{"id":"other"}]}`, `{}`} {
		if singleSandbox([]byte(s)) {
			t.Fatal("shared or missing sandbox accepted")
		}
	}
}
