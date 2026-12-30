package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mockMaintenance(t *testing.T) {
	t.Helper()
	old := cliPath
	t.Cleanup(func() { cliPath = old })
	dir := t.TempDir()
	t.Setenv("CONSOLE_SECRET_FILE", filepath.Join(dir, "password"))
	t.Setenv("MOCK_DIR", dir)
	cliPath = filepath.Join(dir, "noca")
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$MOCK_DIR/calls"
case "$*" in
 '-o json sandbox list') printf '{"sandboxes":[{"id":"desktop","state":"ready","interface":"regular","agent_runtime":"native","linked_vm":"desktop-target"}]}' ;;
 'task list desktop') if [ -f "$MOCK_DIR/busy" ]; then printf '{"tasks":[{"task_id":"running","state":"running","status":"running","revision":2}]}'; else printf '{"tasks":[{"task_id":"finished","state":"completed","status":"succeeded","revision":7},{"task_id":"delegate-finished","state":"failed","status":"failed","revision":4}]}'; fi ;;
 'task result desktop --task-id finished') printf '{"task_id":"finished","state":"completed","original_query":"test","final":{"conclusion":"success"}}' ;;
 'task start desktop --task-id scheduled-'*) if [ -f "$MOCK_DIR/fail-start" ]; then exit 2; fi; printf 'Started' ;;
 *) exit 2 ;;
esac
`
	if err := os.WriteFile(cliPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
}
func maintRequest(t *testing.T, method, path, body string, authenticated bool) *httptest.ResponseRecorder {
	t.Helper()
	r := trustedRequest(method, path, bytes.NewReader([]byte(body)))
	r.Header.Set("Origin", "https://"+publicHost)
	if authenticated {
		addTestSession(t, r)
	}
	w := httptest.NewRecorder()
	serve(w, r)
	return w
}
func TestArchiveBoundary(t *testing.T) {
	mockMaintenance(t)
	pair := workspacePair{target, primaryVM}
	post := func(body string) *httptest.ResponseRecorder {
		return maintRequest(t, "POST", "/api/history-cleanup", body, true)
	}
	if w := maintRequest(t, "GET", "/api/history-cleanup", "", false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := post(`{"action":"archive","tasks":[{"task_id":"finished","revision":6}]}`); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := post(`{"action":"archive","tasks":[{"task_id":"finished","revision":7},{"task_id":"delegate-finished","revision":4}]}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	d, e := loadArchive(pair)
	if e != nil || len(d.Tasks) != 2 {
		t.Fatal(e, d)
	}
	if d2, e := loadArchive(workspacePair{"other", "vm"}); e != nil || len(d2.Tasks) != 0 {
		t.Fatal(e, d2)
	}
	w := maintRequest(t, "GET", "/api/tasks", "", true)
	if w.Code != 200 || strings.Count(w.Body.String(), `"archived":true`) != 2 {
		t.Fatal(w.Code, w.Body.String())
	}
	b, e := annotateArchive([]byte(`{"tasks":[{"task_id":"finished","state":"running","revision":7},{"task_id":"delegate-finished","state":"completed","revision":5}]}`), pair)
	if e != nil || strings.Contains(string(b), `"archived":true`) {
		t.Fatal(e, string(b))
	}
	if w := post(`{"action":"restore","tasks":[{"task_id":"finished","revision":7}]}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	d, e = loadArchive(pair)
	if e != nil || len(d.Tasks) != 1 {
		t.Fatal(e, d)
	}
	w = maintRequest(t, "GET", "/api/task-report?id=finished", "", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Conclusion\nsuccess") || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(w.Code, w.Body.String())
	}
	calls, _ := os.ReadFile(filepath.Join(configDir(), "calls"))
	if strings.Contains(string(calls), "destroy") || strings.Contains(string(calls), "stop") {
		t.Fatal("archive changed runtime", string(calls))
	}
}
func TestScheduleDispatch(t *testing.T) {
	mockMaintenance(t)
	now := time.Now().UTC()
	p := workspacePair{target, primaryVM}
	s := schedule{ID: "schedule1", Pair: p, Name: "Test", Query: "report hostname", Repeat: "daily", Next: now.Add(-time.Minute), Enabled: true}
	if e := saveSchedules([]schedule{s}); e != nil {
		t.Fatal(e)
	}
	schedulerTick(context.Background(), now)
	d, e := loadSchedules()
	if e != nil || len(d) != 1 || !d[0].Enabled || !d[0].Next.After(now) || !strings.HasPrefix(d[0].LastID, "scheduled-") || !strings.HasPrefix(d[0].LastOutcome, "accepted") {
		t.Fatal(e, d)
	}
	calls, _ := os.ReadFile(filepath.Join(configDir(), "calls"))
	if strings.Count(string(calls), "task start") != 1 || strings.Contains(string(calls), "approve-tools") {
		t.Fatal(string(calls))
	}
	schedulerTick(context.Background(), now.Add(time.Minute))
	calls, _ = os.ReadFile(filepath.Join(configDir(), "calls"))
	if strings.Count(string(calls), "task start") != 1 {
		t.Fatal("duplicate dispatch")
	}
	// Interrupted dispatch cannot be retried, even when the next occurrence is due.
	d[0].LastOutcome = "dispatching"
	d[0].Next = now
	saveSchedules(d)
	schedulerTick(context.Background(), now)
	d, e = loadSchedules()
	if e != nil || d[0].Enabled || d[0].LastOutcome != "dispatch outcome unconfirmed" {
		t.Fatal(e, d)
	}
	calls, _ = os.ReadFile(filepath.Join(configDir(), "calls"))
	if strings.Count(string(calls), "task start") != 1 {
		t.Fatal("unsafe retry")
	}
}
func TestScheduleSkipAndBoundary(t *testing.T) {
	mockMaintenance(t)
	now := time.Now().UTC()
	s := schedule{ID: "schedule1", Pair: workspacePair{target, primaryVM}, Name: "Test", Query: "hostname", Repeat: "once", Next: now.Add(-10 * time.Minute), Enabled: true}
	saveSchedules([]schedule{s})
	schedulerTick(context.Background(), now)
	d, _ := loadSchedules()
	if d[0].Enabled || d[0].LastOutcome != "missed occurrence skipped" {
		t.Fatal(d)
	}
	s.Next = now
	s.Enabled = true
	saveSchedules([]schedule{s})
	os.WriteFile(filepath.Join(configDir(), "busy"), nil, 0600)
	schedulerTick(context.Background(), now)
	d, _ = loadSchedules()
	if d[0].Enabled || !strings.Contains(d[0].LastOutcome, "skipped") {
		t.Fatal(d)
	}
	os.Remove(filepath.Join(configDir(), "busy"))
	s.Next = now
	s.Enabled = true
	saveSchedules([]schedule{s})
	os.WriteFile(filepath.Join(configDir(), "fail-start"), nil, 0600)
	schedulerTick(context.Background(), now)
	d, _ = loadSchedules()
	if d[0].Enabled || d[0].LastOutcome != "dispatch outcome unconfirmed" || d[0].LastID == "" {
		t.Fatal(d)
	}
	body, _ := json.Marshal(map[string]any{"action": "create", "name": "test", "query": "hello", "repeat": "weekly", "next": now.Add(time.Hour), "confirm": true})
	if w := maintRequest(t, "POST", "/api/schedules", string(body), false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := maintRequest(t, "POST", "/api/schedules", string(body), true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	d, err := loadSchedules()
	if err != nil || len(d) == 0 || !strings.HasPrefix(d[len(d)-1].ID, "schedule-") {
		t.Fatal("expected a prefixed schedule ID", err)
	}
}
