package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readySandbox(id, vm string) sandboxSummary {
	return sandboxSummary{ID: id, State: "ready", Interface: "regular", AgentRuntime: "native", LinkedVM: vm}
}
func TestWorkspaceSelection(t *testing.T) {
	for _, tt := range []struct {
		q    string
		want workspacePair
		ok   bool
	}{
		{"", workspacePair{target, primaryVM}, true}, {"?sandbox=agent-2&vm=desktop-2", workspacePair{"agent-2", "desktop-2"}, true},
		{"?sandbox=agent-2", workspacePair{}, false}, {"?sandbox=&vm=", workspacePair{}, false}, {"?sandbox=../x&vm=desktop-2", workspacePair{}, false}, {"?sandbox=--help&vm=desktop-2", workspacePair{}, false}, {"?sandbox=abc&sandbox=def&vm=desktop-2", workspacePair{}, false},
	} {
		p, e := requestedPair(httptest.NewRequest("GET", "/api/tasks"+tt.q, nil))
		if (e == nil) != tt.ok || (tt.ok && p != tt.want) {
			t.Fatalf("%s: %v %v", tt.q, p, e)
		}
	}
	ss := sandboxSummaries{Sandboxes: []sandboxSummary{readySandbox(target, primaryVM), readySandbox("agent-2", "desktop-2")}}
	if !pairMatches(workspacePair{target, primaryVM}, ss) || !pairMatches(workspacePair{"agent-2", "desktop-2"}, ss) || pairMatches(workspacePair{"agent-2", primaryVM}, ss) || pairMatches(workspacePair{target, "desktop-2"}, ss) {
		t.Fatal("wrong workspace validation")
	}
	ss.Sandboxes[0].LinkedVM = "desktop-2"
	if pairMatches(workspacePair{"agent-2", "desktop-2"}, ss) {
		t.Fatal("duplicate binding accepted")
	}
	ss.Sandboxes[0].LinkedVM = primaryVM
	ss.Sandboxes[1].ImageVerificationSkipped = true
	if pairMatches(workspacePair{"agent-2", "desktop-2"}, ss) {
		t.Fatal("unsigned image accepted")
	}
}
func TestDesktopMappingPrivate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CONSOLE_SECRET_FILE", filepath.Join(dir, "password"))
	m := desktopMapping{15942, "example-vnc-secret"}
	if !validMapping(m) {
		t.Fatal("valid mapping rejected")
	}
	if validMapping(desktopMapping{22, "secret"}) || validMapping(desktopMapping{15941, "secret"}) || validMapping(desktopMapping{15942, "a\nb"}) {
		t.Fatal("invalid mapping accepted")
	}
	if _, e := mappingPath("../x"); e == nil {
		t.Fatal("traversal accepted")
	}
	if _, e := mappingPath(primaryVM); e == nil {
		t.Fatal("primary mapping editable")
	}
	if e := saveMapping("desktop-2", m); e != nil {
		t.Fatal(e)
	}
	p, _ := mappingPath("desktop-2")
	st, e := os.Stat(p)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("credential permissions")
	}
	got, e := loadMapping("desktop-2")
	if e != nil || got != m {
		t.Fatal("mapping not preserved")
	}
	b, _ := json.Marshal(publicDesktop{VMFixture(), m.Port, true, false})
	if strings.Contains(string(b), m.Password) || strings.Contains(string(b), "password") {
		t.Fatal("credential exposed")
	}
	if e = os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = loadMapping("desktop-2"); e == nil {
		t.Fatal("public credential file accepted")
	}
}
func VMFixture() vmSummary { return vmSummary{ID: "desktop-2", Status: "ready"} }
func TestSandboxEditValidation(t *testing.T) {
	valid := sandboxEdit{Action: "link", Sandbox: "agent-2", VM: "desktop-2", Confirm: true}
	if !validSandboxEdit(valid) {
		t.Fatal("valid link rejected")
	}
	for _, bad := range []sandboxEdit{{Action: "link", Sandbox: target, VM: "desktop-2", Confirm: true}, {Action: "link", Sandbox: "agent-2", VM: primaryVM, Confirm: true}, {Action: "link", Sandbox: "agent-2", VM: "--help", Confirm: true}, {Action: "create", Sandbox: "agent-2"}, {Action: "unlink", Sandbox: target, ExpectedVM: primaryVM, Confirm: true}, {Action: "destroy", Sandbox: "agent-2", Confirm: true}} {
		if validSandboxEdit(bad) {
			t.Fatal("invalid operation accepted", bad)
		}
	}
}
func TestTargetsEndpointBoundary(t *testing.T) {
	for _, path := range []string{"/api/targets", "/api/sandbox-edit", "/api/desktop-edit"} {
		method := "POST"
		if path == "/api/targets" {
			method = "GET"
		}
		for _, tt := range []struct {
			peer, origin string
			cookie       bool
			want         int
		}{{trustedProxy + ":1234", "https://" + publicHost, false, 401}, {"192.0.2.11:1234", "https://" + publicHost, true, 403}, {trustedProxy + ":1234", "https://other.invalid", true, 403}, {trustedProxy + ":1234", "https://" + publicHost, true, 400}} {
			if method == "GET" && tt.want == 400 {
				continue
			}
			if method == "GET" && tt.origin == "https://other.invalid" {
				continue
			}
			r := httptest.NewRequest(method, "https://"+publicHost+path, strings.NewReader("{}"))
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
func mockTargets(t *testing.T) {
	t.Helper()
	old := cliPath
	t.Cleanup(func() { cliPath = old })
	dir := t.TempDir()
	t.Setenv("TARGET_MOCK_DIR", dir)
	t.Setenv("CONSOLE_SECRET_FILE", filepath.Join(dir, "password"))
	cliPath = filepath.Join(dir, "noca")
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$TARGET_MOCK_DIR/args"
case "$*" in
 '-o json sandbox list')
   vm=''; if [ -f "$TARGET_MOCK_DIR/linked" ]; then vm='desktop-2'; fi
   if [ -f "$TARGET_MOCK_DIR/deleted" ]; then printf '{"sandboxes":[{"id":"desktop","state":"ready","interface":"regular","agent_runtime":"native","linked_vm":"desktop-target"}]}'; else
   printf '{"sandboxes":[{"id":"desktop","state":"ready","interface":"regular","agent_runtime":"native","linked_vm":"desktop-target"},{"id":"agent-2","state":"ready","interface":"regular","agent_runtime":"native","linked_vm":"%s"}]}' "$vm"; fi ;;
 '-o json vm list') printf '{"vms":[{"id":"desktop-target","status":"ready","linked_sandbox":"desktop"},{"id":"desktop-2","status":"ready"}]}' ;;
 'task list desktop'|'task list agent-2') if [ -f "$TARGET_MOCK_DIR/active" ]; then printf '{"tasks":[{"state":"running"}]}'; else printf '{"tasks":[]}'; fi ;;
 'sandbox link agent-2 desktop-2') touch "$TARGET_MOCK_DIR/linked" ;;
 'sandbox unlink agent-2') rm -f "$TARGET_MOCK_DIR/linked" ;;
 'sandbox destroy agent-2') touch "$TARGET_MOCK_DIR/deleted" ;;
 'task start agent-2 --task-id smoke --query test') printf 'Started' ;;
 *) exit 2 ;;
esac
`
	if e := os.WriteFile(cliPath, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
}
func TestSandboxLinkAndScopedAction(t *testing.T) {
	mockTargets(t)
	dir := os.Getenv("TARGET_MOCK_DIR")
	send := func(body string) int {
		w := httptest.NewRecorder()
		sandboxEditHandler(w, httptest.NewRequest("POST", "/api/sandbox-edit", strings.NewReader(body)))
		return w.Code
	}
	link := `{"action":"link","sandbox":"agent-2","vm":"desktop-2","confirm":true}`
	if e := os.WriteFile(filepath.Join(dir, "active"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	if c := send(link); c != 409 {
		t.Fatal("active task not blocked", c)
	}
	os.Remove(filepath.Join(dir, "active"))
	if c := send(link); c != 200 {
		t.Fatal("link failed", c)
	}
	r := httptest.NewRequest("POST", "/api/action?sandbox=agent-2&vm=desktop-2", strings.NewReader(`{"action":"start","id":"smoke","query":"test"}`))
	w := httptest.NewRecorder()
	action(w, r)
	if w.Code != 200 {
		t.Fatal("scoped action failed", w.Code, w.Body.String())
	}
	r = httptest.NewRequest("POST", "/api/action?sandbox=agent-2&vm=desktop-target", strings.NewReader(`{"action":"start","id":"smoke","query":"test"}`))
	w = httptest.NewRecorder()
	action(w, r)
	if w.Code != 409 {
		t.Fatal("mismatched workspace not blocked", w.Code)
	}
	unlink := `{"action":"unlink","sandbox":"agent-2","expectedVM":"desktop-2","confirm":true}`
	release := reserveViewer("desktop-2")
	if c := send(unlink); c != 409 {
		release()
		t.Fatal("active viewer not blocked", c)
	}
	release()
	if c := send(unlink); c != 200 {
		t.Fatal("unlink failed", c)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "args"))
	if strings.Contains(string(b), "task start desktop") || strings.Count(string(b), "task start agent-2") != 1 {
		t.Fatal("wrong dispatch", string(b))
	}
}

func TestSandboxDestroy(t *testing.T) {
	mockTargets(t)
	dir := os.Getenv("TARGET_MOCK_DIR")
	send := func(body string) int {
		w := httptest.NewRecorder()
		sandboxEditHandler(w, httptest.NewRequest("POST", "/api/sandbox-edit", strings.NewReader(body)))
		return w.Code
	}
	good := `{"action":"destroy","sandbox":"agent-2","confirm":true,"confirmation":"agent-2"}`
	if c := send(`{"action":"destroy","sandbox":"desktop","confirm":true,"confirmation":"desktop"}`); c != 400 {
		t.Fatal("primary deletion accepted", c)
	}
	if c := send(`{"action":"destroy","sandbox":"agent-2","confirm":true,"confirmation":"wrong"}`); c != 400 {
		t.Fatal("wrong confirmation accepted", c)
	}
	os.WriteFile(filepath.Join(dir, "active"), nil, 0600)
	if c := send(good); c != 409 {
		t.Fatal("active deletion accepted", c)
	}
	os.Remove(filepath.Join(dir, "active"))
	os.WriteFile(filepath.Join(dir, "linked"), nil, 0600)
	if c := send(good); c != 409 {
		t.Fatal("linked deletion accepted", c)
	}
	os.Remove(filepath.Join(dir, "linked"))
	if c := send(good); c != 200 {
		t.Fatal("deletion failed", c)
	}
	if c := send(good); c != 409 {
		t.Fatal("missing sandbox accepted", c)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "args"))
	if strings.Count(string(b), "sandbox destroy agent-2") != 1 || strings.Contains(string(b), "sandbox destroy desktop") {
		t.Fatal("incorrect dispatch", string(b))
	}
}
