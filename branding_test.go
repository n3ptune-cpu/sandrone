package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func trustedRequest(method, path string, body *bytes.Reader) *http.Request {
	r := httptest.NewRequest(method, "https://"+publicHost+path, body)
	r.RemoteAddr = trustedProxy + ":1234"
	r.Header.Set("X-Forwarded-Proto", "https")
	return r
}
func TestBrandingBoundaries(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CONSOLE_SECRET_FILE", filepath.Join(dir, "password"))
	var img bytes.Buffer
	im := image.NewRGBA(image.Rect(0, 0, 20, 20))
	im.Set(1, 1, color.RGBA{10, 20, 30, 255})
	png.Encode(&img, im)
	post := func(auth, origin bool, body []byte) *httptest.ResponseRecorder {
		r := trustedRequest("POST", "/api/branding?kind=icon", bytes.NewReader(body))
		if origin {
			r.Header.Set("Origin", "https://"+publicHost)
		}
		if auth {
			addTestSession(t, r)
		}
		w := httptest.NewRecorder()
		serve(w, r)
		return w
	}
	if w := post(false, true, img.Bytes()); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := post(true, false, img.Bytes()); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := post(true, true, []byte("<svg onload='alert(1)'/>")); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := post(true, true, img.Bytes()); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	st, e := os.Stat(filepath.Join(dir, "branding-icon.png"))
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("wrong image mode", e)
	}
	r := trustedRequest("GET", "/branding/icon", bytes.NewReader(nil))
	w := httptest.NewRecorder()
	serve(w, r)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
		t.Fatal(w.Code)
	}
	if _, e = png.Decode(w.Body); e != nil {
		t.Fatal(e)
	}
	r = trustedRequest("GET", "/", bytes.NewReader(nil))
	w = httptest.NewRecorder()
	serve(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "login-strip") {
		t.Fatal("missing login page")
	}
	r = trustedRequest("GET", "/missing", bytes.NewReader(nil))
	addTestSession(t, r)
	w = httptest.NewRecorder()
	serve(w, r)
	if w.Code != 404 || !strings.Contains(w.Body.String(), "Return to Sandrone") {
		t.Fatal(w.Code, w.Body.String())
	}
	r = trustedRequest("GET", "/api/branding", bytes.NewReader(nil))
	w = httptest.NewRecorder()
	serve(w, r)
	if w.Code != 401 || w.Header().Get("Content-Type") != "application/json" {
		t.Fatal("API error not JSON")
	}
}
func TestAgentRecordsAndContext(t *testing.T) {
	t.Setenv("CONSOLE_SECRET_FILE", filepath.Join(t.TempDir(), "password"))
	p := workspacePair{target, primaryVM}
	d, e := loadAgentRecords(p)
	if e != nil {
		t.Fatal(e)
	}
	d.Profiles = append(d.Profiles, agentProfile{"custom", "Custom", "Be concise"})
	d.Conversations = append(d.Conversations, conversation{ID: "thread", Title: "Test", Turns: []conversationTurn{{TaskID: "old", Query: "Old action"}, {TaskID: "unfinished", Query: "Never replay this"}}})
	if e = saveAgentRecords(d); e != nil {
		t.Fatal(e)
	}
	got, e := loadAgentRecords(p)
	if e != nil || len(got.Conversations) != 1 || len(got.Profiles) != 1 {
		t.Fatal(e, got)
	}
	other, e := loadAgentRecords(workspacePair{"another", "desktop-2"})
	if e != nil || len(other.Profiles) != 0 {
		t.Fatal("workspace leakage")
	}
	profile, _ := profileByID(got, "custom")
	q := composeAgentQuery("New action", profile, got.Conversations[0].Turns, map[string]string{"old": "Done"})
	if !strings.Contains(q, "Be concise") || !strings.Contains(q, "CURRENT REQUEST:\nNew action") || strings.Contains(q, "Never replay this") {
		t.Fatal(q)
	}
}
func TestDelegationBoundary(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CONSOLE_SECRET_FILE", filepath.Join(dir, "password"))
	token := strings.Repeat("a", 64)
	h := sha256.Sum256([]byte(token))
	b, _ := json.Marshal(delegationSettings{hex.EncodeToString(h[:]), target, primaryVM})
	os.WriteFile(filepath.Join(dir, "delegation.json"), b, 0600)
	d, e := delegationConfig()
	if e != nil {
		t.Fatal(e)
	}
	r := trustedRequest("GET", "/integration/v1/tasks", bytes.NewReader(nil))
	r.Header.Set("Authorization", "Bearer "+token)
	if !delegationAuthorized(r, d) {
		t.Fatal("valid token rejected")
	}
	r.Header.Set("Origin", "https://"+publicHost)
	if delegationAuthorized(r, d) {
		t.Fatal("browser origin accepted")
	}
	r.Header.Del("Origin")
	r.URL.Path = "/api/tasks"
	w := httptest.NewRecorder()
	serve(w, r)
	if w.Code != 401 {
		t.Fatal("token authenticated UI", w.Code)
	}
	r.URL.Path = "/integration/v1/tasks"
	r.Header.Del("Authorization")
	addTestSession(t, r)
	w = httptest.NewRecorder()
	serve(w, r)
	if w.Code != 401 {
		t.Fatal("session authenticated integration", w.Code)
	}
	os.Chmod(filepath.Join(dir, "delegation.json"), 0644)
	if _, e = delegationConfig(); e == nil {
		t.Fatal("insecure file accepted")
	}
}
func TestPortableListen(t *testing.T) {
	for _, s := range []string{"0.0.0.0:17890", "[::]:17890", "localhost:17890", "127.0.0.1:80", "127.0.0.1:99999"} {
		if validListen(s) {
			t.Fatal(s)
		}
	}
	if !validListen("127.0.0.1:17890") {
		t.Fatal("valid local listener rejected")
	}
}
