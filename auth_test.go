package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func addTestSession(t *testing.T, r *http.Request) {
	t.Helper()
	w := httptest.NewRecorder()
	if e := issueSession(w, r, loginSession{Method: "Local password", User: "Test", Until: time.Now().Add(time.Hour), Role: "admin"}); e != nil {
		t.Fatal(e)
	}
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	t.Cleanup(func() { removeSession(sessionID(r)) })
}
func TestSessions(t *testing.T) {
	r := httptest.NewRequest("GET", "https://"+publicHost+"/", nil)
	addTestSession(t, r)
	s, ok := requestSession(r)
	if !ok || s.User != "Test" {
		t.Fatal("session missing")
	}
	id := sessionID(r)
	if len(id) < 40 {
		t.Fatal("weak session ID")
	}
	w := httptest.NewRecorder()
	logoutSession(w, r)
	if _, ok = requestSession(r); ok {
		t.Fatal("logout failed")
	}
	authMu.Lock()
	loginSessions[id] = loginSession{Method: "Test", User: "Test", Until: time.Now().Add(-time.Minute), Role: "admin"}
	authMu.Unlock()
	if _, ok = validSession(id); ok {
		t.Fatal("expired session accepted")
	}
}
func TestFlowBinding(t *testing.T) {
	state := "example-state"
	authMu.Lock()
	loginFlows[state] = loginFlow{"nonce", "verifier", time.Now().Add(time.Minute)}
	authMu.Unlock()
	r := httptest.NewRequest("GET", "https://"+publicHost+"/auth/callback?state="+state, nil)
	if _, ok := consumeFlow(r); ok {
		t.Fatal("unbound state accepted")
	}
	r.AddCookie(&http.Cookie{Name: flowCookie, Value: state})
	if f, ok := consumeFlow(r); !ok || f.Nonce != "nonce" {
		t.Fatal("valid state rejected")
	}
	if _, ok := consumeFlow(r); ok {
		t.Fatal("replay accepted")
	}
}
func TestOIDCConfig(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "pocket-id.json")
	if c, e := loadOIDC(p); e != nil || c != nil {
		t.Fatal("missing config should disable OIDC")
	}
	b := []byte(`{"issuer":"https://id.example.com","client_id":"client","client_secret":"secret","allowed_group":"admins"}`)
	os.WriteFile(p, b, 0600)
	if c, e := loadOIDC(p); e != nil || c.Group != "admins" {
		t.Fatal("valid config rejected")
	}
	os.Chmod(p, 0644)
	if _, e := loadOIDC(p); e == nil {
		t.Fatal("insecure file accepted")
	}
	if httpsURL("http://id.example.com") || httpsURL("https://user:pass@id.example.com") || httpsURL("https://id.example.com?q=x") || groupAllowed(nil, "admins") || groupAllowed([]string{"other"}, "admins") || !groupAllowed([]string{"admins"}, "admins") {
		t.Fatal("authorization validation failure")
	}
}
func TestAuthBoundary(t *testing.T) {
	for _, path := range []string{"/api/auth-status", "/api/tasks", "/vnc"} {
		r := httptest.NewRequest("GET", "https://"+publicHost+path, nil)
		r.RemoteAddr = trustedProxy + ":1234"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.AddCookie(&http.Cookie{Name: "nsx_console", Value: "old-cookie"})
		w := httptest.NewRecorder()
		serve(w, r)
		if w.Code != 401 {
			t.Fatal(path, w.Code)
		}
	}
	r := httptest.NewRequest("GET", "https://"+publicHost+"/api/auth-status", nil)
	r.RemoteAddr = trustedProxy + ":1234"
	r.Header.Set("X-Forwarded-Proto", "https")
	addTestSession(t, r)
	w := httptest.NewRecorder()
	serve(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Test") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestLocalLogin(t *testing.T) {
	old := secret
	secret = "test-password"
	defer func() { secret = old }()
	post := func(value, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://"+publicHost+"/login", strings.NewReader("password="+value))
		r.RemoteAddr = trustedProxy + ":1234"
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		serve(w, r)
		return w
	}
	if w := post("test-password", "https://wrong.example"); w.Code != 403 {
		t.Fatal("wrong origin accepted", w.Code)
	}
	if w := post("wrong", "https://"+publicHost); w.Code != 401 {
		t.Fatal("wrong password accepted", w.Code)
	}
	w := post("test-password", "https://"+publicHost)
	if w.Code != 303 {
		t.Fatal("login failed", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			defer removeSession(c.Value)
			s, ok := validSession(c.Value)
			if !ok || s.Method != "Local password" || !c.HttpOnly || !c.Secure {
				t.Fatal("bad local session")
			}
			return
		}
	}
	t.Fatal("missing session cookie")
}
