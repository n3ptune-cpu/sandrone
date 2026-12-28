package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEndpointValidation(t *testing.T) {
	for _, s := range []string{"http://192.0.2.52:8805", "https://llm.example.com", "http://[::1]:8000", "https://host.example/"} {
		if !validEndpoint(s) {
			t.Fatal("valid endpoint rejected", s)
		}
	}
	for _, s := range []string{"", "file:///tmp/secret", "http://user:pass@host", "https://host/v1", "https://host?key=secret", "https://host/#x", "https://host:65536", "http://a\nb", "https://host/%2f", "http://host:0", "http://host:bad"} {
		if validEndpoint(s) {
			t.Fatal("unsafe endpoint accepted", s)
		}
	}
}
func TestProviderValidation(t *testing.T) {
	cases := []struct {
		edit providerEdit
		ok   bool
	}{
		{providerEdit{Action: "create", Name: "qwen-local", Type: "local", Endpoint: "http://192.0.2.52:8805"}, true},
		{providerEdit{Action: "create", Name: "qwen-local", Type: "local", Endpoint: "http://host:8080", APIKey: "test-key"}, false},
		{providerEdit{Action: "create", Name: "qwen-local", Type: "local", Endpoint: "https://host", APIKey: "test-key"}, true},
		{providerEdit{Action: "create", Name: "cloud", Type: "openai", APIKey: "test-key"}, true},
		{providerEdit{Action: "create", Name: "cloud", Type: "openai", Endpoint: "https://custom-host", APIKey: "test-key"}, false},
		{providerEdit{Action: "create", Name: "cloud", Type: "openai"}, false},
		{providerEdit{Action: "create", Name: "--help", Type: "local", Endpoint: "http://host"}, false},
		{providerEdit{Action: "create", Name: "sk-secret", Type: "local", Endpoint: "http://host"}, false},
		{providerEdit{Action: "create", Name: "bad", Type: "local", Endpoint: "https://host", APIKey: "a\nb"}, false},
		{providerEdit{Action: "edit", Name: "qwen", Type: "local", Endpoint: "http://new:8000", ExpectedEndpoint: "http://old:8000"}, true},
		{providerEdit{Action: "edit", Name: "qwen", Type: "local", Endpoint: "http://new:8000", ExpectedEndpoint: "http://old:8000", APIKey: "key"}, false},
	}
	for i, c := range cases {
		if validProviderEdit(c.edit) != c.ok {
			t.Fatal("validation case", i)
		}
	}
}
func TestPublicProviders(t *testing.T) {
	p := providerList{Providers: []providerRecord{{Name: "local", Type: "local", Endpoint: "http://host:8000", Status: "ok"}, {Name: "cloud", Type: "openai", Endpoint: "https://user:private@host", KeyLabel: "ncu1:private-reference", Status: "ok"}}}
	result := publicProviders(p)
	b, _ := json.Marshal(result)
	if strings.Contains(string(b), "private") || !result[0].Editable || result[1].Editable || !result[1].CredentialConfigured {
		t.Fatal("private credential metadata escaped or wrong editability")
	}
}
func TestModelTestValidation(t *testing.T) {
	if !validTestResponse([]byte(`{"choices":[{"message":{"content":"OK"}}]}`), "chat") || validTestResponse([]byte(`{"choices":[{"message":{"content":""}}]}`), "chat") {
		t.Fatal("chat validation")
	}
	good := `{"choices":[{"message":{"tool_calls":[{"type":"function","function":{"name":"check_connection","arguments":"{\"status\":\"OK\"}"}}]}}]}`
	if !validTestResponse([]byte(good), "tool") {
		t.Fatal("valid tool response rejected")
	}
	for _, raw := range []string{strings.Replace(good, "check_connection", "other", 1), strings.Replace(good, `\"OK\"`, `\"FAIL\"`, 1), `{"choices":[{"message":{"content":"OK"}}]}`, `{}`} {
		if validTestResponse([]byte(raw), "tool") {
			t.Fatal("invalid tool response accepted")
		}
	}
	p := testPayload("noca/planning", "tool")
	if p["model"] != "noca/planning" || p["tools"] == nil || p["tool_choice"] == nil {
		t.Fatal("missing fixed tool schema")
	}
	if testPayload("noca/general", "chat")["tools"] != nil {
		t.Fatal("chat test exposes tools")
	}
}
func TestModelsBoundary(t *testing.T) {
	for _, path := range []string{"/api/provider-edit", "/api/model-test"} {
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
func TestProviderCreateViaCLI(t *testing.T) {
	old := cliPath
	defer func() { cliPath = old }()
	dir := t.TempDir()
	t.Setenv("SANDRONE_MOCK_DIR", dir)
	ref := "ncu1:" + strings.Repeat("a", 32) + ":provider:" + strings.Repeat("b", 64) + ":" + strings.Repeat("c", 32)
	t.Setenv("SANDRONE_MOCK_REF", ref)
	cliPath = filepath.Join(dir, "noca")
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$SANDRONE_MOCK_DIR/args"
case "$*" in
 'task list desktop') printf '{"tasks":[]}' ;;
 '-o json sandbox list') printf '{"sandboxes":[{"id":"desktop","state":"ready","interface":"regular","agent_runtime":"native","linked_vm":"desktop-target"}]}' ;;
 '-o json router provider list') if [ -f "$SANDRONE_MOCK_DIR/created" ]; then printf '{"providers":[{"name":"cloud","type":"openai","endpoint":"https://api.openai.com","key_label":"%s","status":"ok"}]}' "$SANDRONE_MOCK_REF"; else printf '{"providers":[]}'; fi ;;
 'credentials put --family=provider --resource=cloud') test "$(cat)" = 'fake-test-key'; printf '{"reference":"%s"}' "$SANDRONE_MOCK_REF" ;;
 "router provider create --name=cloud --type=openai --api-key-ref=$SANDRONE_MOCK_REF") touch "$SANDRONE_MOCK_DIR/created" ;;
 *) exit 2 ;;
esac
`
	if err := os.WriteFile(cliPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/provider-edit", strings.NewReader(`{"action":"create","name":"cloud","type":"openai","apiKey":"fake-test-key"}`))
	providerEditHandler(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	b, _ := os.ReadFile(filepath.Join(dir, "args"))
	if strings.Contains(string(b), "fake-test-key") || strings.Contains(w.Body.String(), "fake-test-key") || strings.Contains(w.Body.String(), ref) {
		t.Fatal("secret or reference exposed")
	}
}
