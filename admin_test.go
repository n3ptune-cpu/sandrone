package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestObserverRoleIsolation(t *testing.T) {
	mockMaintenance(t)
	old := pocket
	t.Cleanup(func() { pocket = old })
	pocket = &oidcSettings{Group: "sandrone-admins"}
	pair := workspacePair{target, primaryVM}
	cfg := observerSettings{Observers: []observerRule{{"reader", pair}, {"other", workspacePair{"other", "vm"}}}}
	if role, _ := chooseAccess([]string{"reader", "other"}, "sandrone-admins", cfg); role != "" {
		t.Fatal("ambiguous grants accepted")
	}
	if role, _ := chooseAccess([]string{"reader", "sandrone-admins"}, "sandrone-admins", cfg); role != "admin" {
		t.Fatal("existing admin denied")
	}
	if role, p := chooseAccess([]string{"reader"}, "sandrone-admins", cfg); role != "observer" || p != pair {
		t.Fatal("observer grant incorrect")
	}
	// Only an authenticated admin can add grants, and only for a valid pair.
	r := maintRequest(t, "POST", "/api/access", `{"action":"add","group":"reader","workspace":{"sandbox":"desktop","vm":"desktop-target"},"confirm":true}`, true)
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	request := func(method, path string) *httptest.ResponseRecorder {
		r := trustedRequest(method, path, bytes.NewReader(nil))
		r.Header.Set("Origin", "https://"+publicHost)
		w := httptest.NewRecorder()
		if e := issueSession(w, r, loginSession{Method: "Pocket ID", User: "reader", Until: time.Now().Add(time.Hour), Role: "observer", Pair: pair, Groups: []string{"reader"}}); e != nil {
			t.Fatal(e)
		}
		for _, c := range w.Result().Cookies() {
			r.AddCookie(c)
		}
		t.Cleanup(func() { removeSession(sessionID(r)) })
		w = httptest.NewRecorder()
		serve(w, r)
		return w
	}
	for _, path := range []string{"/api/management", "/api/targets", "/api/access", "/api/tasks", "/api/result?id=finished", "/vnc", "/api/task-report?id=finished", "/deployment.js"} {
		if w := request("GET", path); w.Code != 403 {
			t.Fatalf("observer accessed %s: %d", path, w.Code)
		}
	}
	if w := request("POST", "/api/action"); w.Code != 403 {
		t.Fatal("observer mutation accepted")
	}
	if w := request("GET", "/?sandbox=other&vm=vm"); w.Code != 200 || !strings.Contains(w.Body.String(), "finished") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("GET", "/observer/report?id=finished&sandbox=other&vm=vm"); w.Code != 200 || !strings.Contains(w.Body.String(), "Workspace: desktop") {
		t.Fatal(w.Code, w.Body.String())
	}
	r = maintRequest(t, "POST", "/api/access", `{"action":"remove","group":"reader","workspace":{"sandbox":"desktop","vm":"desktop-target"},"confirm":true}`, true)
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	if w := request("GET", "/"); w.Code != 403 {
		t.Fatal("revoked grant accepted", w.Code)
	}
}
func TestCredentialMigrationSemantics(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CONSOLE_SECRET_FILE", filepath.Join(dir, "password"))
	path := filepath.Join(dir, "vnc-password")
	old := systemdCredential
	t.Cleanup(func() { systemdCredential = old })
	systemdCredential = func(_ string, in []byte, enc bool) ([]byte, error) {
		if enc {
			return append([]byte("sealed:"), in...), nil
		}
		if !bytes.HasPrefix(in, []byte("sealed:")) {
			return nil, errors.New("bad ciphertext")
		}
		return append([]byte{}, in[7:]...), nil
	}
	if e := writePrivateAtomic(path, []byte("testpass\n")); e != nil {
		t.Fatal(e)
	}
	if e := writePrivateCredential(path, []byte("testpass\n"), true); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("plaintext remains")
	}
	b, e := desktopPassword()
	if e != nil || string(b) != "testpass" {
		t.Fatal("cannot decrypt", e)
	}
	if e := saveMapping("other-vm", desktopMapping{15942, "newpass"}); e != nil {
		t.Fatal(e)
	}
	other, _ := mappingPath("other-vm")
	if !encryptedExists(other) {
		t.Fatal("new mapping not encrypted")
	}
	m, e := loadMapping("other-vm")
	if e != nil || m.Password != "newpass" {
		t.Fatal(e)
	}
	// A corrupt encrypted credential never falls back to a stale plaintext copy.
	if e := writePrivateAtomic(path, []byte("stale")); e != nil {
		t.Fatal(e)
	}
	if e := writePrivateAtomic(path+".cred", []byte("corrupt")); e != nil {
		t.Fatal(e)
	}
	if _, e := desktopPassword(); e == nil {
		t.Fatal("insecure fallback")
	}
}
func TestHealthProbes(t *testing.T) {
	for _, s := range []string{"localhost", "http://example.com", "127.0.0.1", "0.0.0.0", "169.254.1.1", "::1"} {
		if controllerIP(s) != "" {
			t.Fatal("unsafe endpoint", s)
		}
	}
	if controllerIP("192.0.2.19") != "192.0.2.19" {
		t.Fatal("valid IP rejected")
	}
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Skip(e)
	}
	defer l.Close()
	checks := []endpointHealth{{Name: "test", Address: l.Addr().String()}}
	probeEndpoints(context.Background(), checks)
	if !checks[0].Reachable {
		t.Fatal("probe failed")
	}
	if w := maintRequest(t, http.MethodGet, "/api/target-health?target=bad%2Fname", "", true); w.Code != 400 {
		t.Fatal(w.Code)
	}
}
