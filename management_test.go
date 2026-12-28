package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestActivitySummary(t *testing.T) {
	raw := json.RawMessage(`{"event":"model_request","step_id":"s2","timestamp":"2026-12-28T18:01:22Z","messages":[{"parts":[{"content":"state_expired private-prompt-123"}]}]}`)
	rows := summarizeActivity([]auditEvent{{Seq: 1, Kind: "audit", Data: raw}})
	if len(rows) != 1 || rows[0].Title != "Desktop observation expired" {
		t.Fatalf("unexpected rows: %+v", rows)
	}
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), "private-prompt-123") {
		t.Fatal("timeline leaked raw message")
	}
}
func TestBackendBoundaries(t *testing.T) {
	for _, tt := range []struct {
		path, method, peer, origin string
		want                       int
	}{{"/vnc", "GET", "127.0.0.1:1111", "https://sandrone.example.com", 401}, {"/api/management", "GET", "192.0.2.99:1111", "https://sandrone.example.com", 403}, {"/api/action", "POST", "127.0.0.1:1111", "https://other.invalid", 403}} {
		r := httptest.NewRequest(tt.method, "https://sandrone.example.com"+tt.path, nil)
		r.RemoteAddr = tt.peer
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Origin", tt.origin)
		w := httptest.NewRecorder()
		serve(w, r)
		if w.Code != tt.want {
			t.Fatalf("%s: %d != %d", tt.path, w.Code, tt.want)
		}
	}
}
