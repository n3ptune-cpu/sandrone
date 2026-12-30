package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInputName(t *testing.T) {
	for _, s := range []string{"", "../file.png", "C:\\file.exe", "a\nb.txt", "foo\x00bar"} {
		if _, e := inputName(s); e == nil {
			t.Errorf("accepted %q", s)
		}
	}
	a, e := inputName("diagram.PNG")
	if e != nil || !strings.HasSuffix(a, ".png") || !strings.HasPrefix(a, "sandrone-input-") {
		t.Fatal(a, e)
	}
	b, e := inputName("diagram.PNG")
	if e != nil || a == b {
		t.Fatal("name collision")
	}
	c, e := inputName("weird.ext-with-punctuation")
	if e != nil || !strings.HasSuffix(c, ".bin") {
		t.Fatal(c, e)
	}
}

func TestInputUploadBoundaries(t *testing.T) {
	mockTargets(t)
	dir := os.Getenv("TARGET_MOCK_DIR")
	script, err := os.ReadFile(cliPath)
	if err != nil {
		t.Fatal(err)
	}
	script = bytes.Replace(script, []byte(" *) exit 2 ;;"), []byte(" '-o json sandbox upload desktop '* ) [ \"$#\" = 7 ]; cp -- \"$6\" \"$TARGET_MOCK_DIR/uploaded\"; printf '%s' \"$7\" > \"$TARGET_MOCK_DIR/dest\"; printf '{}' ;;\n '-o json transfer list desktop --task-id smoke') printf '{\"transfers\":[]}' ;;\n *) exit 2 ;;"), 1)
	if err = os.WriteFile(cliPath, script, 0700); err != nil {
		t.Fatal(err)
	}
	b := []byte{0, 1, 2, 255, 42}
	post := func(path string, data []byte, auth, origin bool) *httptest.ResponseRecorder {
		r := trustedRequest("POST", path, bytes.NewReader(data))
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
	path := "/api/input-upload?name=image.png"
	if w := post(path, b, false, true); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := post(path, b, true, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := post(path+"&sandbox=agent-2&vm=desktop-2", b, true, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := post(path, nil, true, true); w.Code != 413 {
		t.Fatal(w.Code)
	}
	if w := post(path, make([]byte, maxInputBytes+1), true, true); w.Code != 413 {
		t.Fatal(w.Code)
	}
	if err := os.WriteFile(filepath.Join(dir, "active"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if w := post(path, b, true, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if err := os.Remove(filepath.Join(dir, "active")); err != nil {
		t.Fatal(err)
	}
	w := post(path, b, true, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, _ := os.ReadFile(filepath.Join(dir, "uploaded"))
	if !bytes.Equal(b, got) {
		t.Fatal("wrong contents")
	}
	dest, _ := os.ReadFile(filepath.Join(dir, "dest"))
	if !strings.HasPrefix(string(dest), "/app/workspace/sandrone-input-") || !strings.HasSuffix(string(dest), ".png") {
		t.Fatal(string(dest))
	}
	if !strings.Contains(w.Body.String(), string(dest)) {
		t.Fatal("no receipt")
	}
	r := trustedRequest("GET", "/api/transfers?id=smoke", bytes.NewReader(nil))
	addTestSession(t, r)
	w = httptest.NewRecorder()
	serve(w, r)
	if w.Code != 200 || w.Header().Get("Content-Disposition") == "" {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestImageUploadPreservesOriginal(t *testing.T) {
	mockTargets(t)
	dir := os.Getenv("TARGET_MOCK_DIR")
	script, err := os.ReadFile(cliPath)
	if err != nil {
		t.Fatal(err)
	}
	replacement := []byte(" '-o json sandbox upload desktop '* ) [ \"$#\" = 7 ]; cp -- \"$6\" \"$TARGET_MOCK_DIR/uploaded\"; printf '%s' \"$7\" > \"$TARGET_MOCK_DIR/dest\"; printf '{}' ;;\n *) exit 2 ;;")
	script = bytes.Replace(script, []byte(" *) exit 2 ;;"), replacement, 1)
	if err := os.WriteFile(cliPath, script, 0700); err != nil {
		t.Fatal(err)
	}

	data := testPNG(t, 12, 8)
	r := trustedRequest("POST", "/api/input-upload?name=diagram.png", bytes.NewReader(data))
	r.Header.Set("Origin", "https://"+publicHost)
	addTestSession(t, r)
	w := httptest.NewRecorder()
	serve(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("image upload failed: status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "vision") {
		t.Fatal("file receipt must not claim model inspection")
	}
	var result struct {
		Path           string `json:"path"`
		Bytes          int    `json:"bytes"`
		Sandbox        string `json:"sandbox"`
		IsImage        bool   `json:"is_image"`
		MediaType      string `json:"media_type"`
		Width          int    `json:"width"`
		Height         int    `json:"height"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.IsImage ||
		result.MediaType != "image/png" || result.Width != 12 || result.Height != 8 ||
		result.Bytes != len(data) || result.Sandbox != "desktop" {
		t.Fatalf("unexpected image upload receipt: %+v", result)
	}
	uploaded, err := os.ReadFile(filepath.Join(dir, "uploaded"))
	if err != nil || !bytes.Equal(uploaded, data) {
		t.Fatalf("original image was not uploaded intact: read error=%v", err)
	}
	dest, err := os.ReadFile(filepath.Join(dir, "dest"))
	if err != nil || string(dest) != result.Path || !strings.HasSuffix(result.Path, ".png") {
		t.Fatalf("unexpected sandbox destination: path=%q receipt=%q err=%v", dest, result.Path, err)
	}
}
