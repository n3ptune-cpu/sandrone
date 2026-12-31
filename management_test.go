package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestActivitySummary(t *testing.T) {
	raw := json.RawMessage(`{"event":"model_request","step_id":"s2","timestamp":"2026-12-28T18:01:22Z","messages":[{"parts":[{"part_kind":"retry-prompt","content":"Computer Interaction rejected the request: state_expired private-prompt-123"}]}]}`)
	rows := summarizeActivity([]auditEvent{{Seq: 1, Kind: "audit", Data: raw}})
	if len(rows) != 1 || rows[0].Detail != "Desktop observation expired" || rows[0].Title != "Model request" {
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

func TestRetryPrivacyAndTiming(t *testing.T) {
	var events []auditEvent
	for i, raw := range []string{
		`{"event":"model_request","request_id":"r","timestamp":"2026-12-31T12:00:00Z","messages":[{"parts":[{"part_kind":"user-prompt","content":"Computer Interaction rejected the request: state_expired"}]}]}`,
		`{"event":"tool_validation_error","tool":"computer_action","error":"private-payload"}`,
		`{"event":"model_response","request_id":"r","timestamp":"2026-12-31T12:00:09.2Z","usage":{"input_tokens":42}}`,
		`{"event":"model_request","messages":[{"parts":[{"part_kind":"retry-prompt","content":"Computer Interaction rejected the request: invalid_target private-payload"}]}]}`,
		`{"event":"model_request","messages":[{"parts":[{"part_kind":"retry-prompt","content":"Plan rejected (invalid_result_reuse): private-payload"}]}]}`,
	} {
		events = append(events, auditEvent{Seq: int64(i), Data: json.RawMessage(raw)})
	}
	rows := summarizeActivity(events)
	if len(rows) != 5 || rows[0].Level != "neutral" || rows[1].Level != "error" ||
		rows[2].Input != 42 || !strings.Contains(rows[2].Detail, "9.2s") ||
		!strings.Contains(rows[3].Detail, "Invalid desktop") || !strings.Contains(rows[4].Detail, "Planner") {
		t.Fatalf("unexpected activity: %+v", rows)
	}
	out, _ := json.Marshal(rows)
	if strings.Contains(string(out), "private-payload") {
		t.Fatal("private correction content leaked")
	}
}
