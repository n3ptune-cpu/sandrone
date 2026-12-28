package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var providerNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
var providerRefPattern = regexp.MustCompile(`^ncu1:[0-9a-f]{32}:provider:[0-9a-f]{64}:[0-9a-f]{32}$`)

type providerRecord struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Endpoint string `json:"endpoint"`
	KeyLabel string `json:"key_label"`
	Status   string `json:"status"`
}
type providerList struct {
	Providers []providerRecord `json:"providers"`
}
type publicProvider struct {
	Name                 string `json:"name"`
	Type                 string `json:"type"`
	Endpoint             string `json:"endpoint"`
	CredentialConfigured bool   `json:"credential_configured"`
	Status               string `json:"status"`
	Editable             bool   `json:"editable"`
}

// A provider base URL is an origin, without /v1: NOCA supplies its API paths.
func validEndpoint(raw string) bool {
	if len(raw) == 0 || len(raw) > 1024 || strings.ContainsAny(raw, "\x00\r\n\t ") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return false
	}
	if strings.ContainsAny(u.Hostname(), "/%\\") {
		return false
	}
	if u.Port() != "" {
		n, e := strconv.Atoi(u.Port())
		if e != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return true
}
func readProviders(ctx context.Context) (providerList, error) {
	var out providerList
	raw, err := runArgs(ctx, "-o", "json", "router", "provider", "list")
	if err != nil {
		return out, err
	}
	if err = json.Unmarshal(raw, &out); err != nil {
		return out, err
	}
	if out.Providers == nil {
		return out, errors.New("invalid provider inventory")
	}
	return out, nil
}
func publicProviders(p providerList) []publicProvider {
	out := make([]publicProvider, 0, len(p.Providers))
	for _, v := range p.Providers {
		endpoint := v.Endpoint
		if endpoint != "" && !validEndpoint(endpoint) {
			endpoint = "[nonstandard endpoint hidden]"
		}
		status := v.Status
		if status != "ok" && status != "missing" && status != "error" {
			status = "unknown"
		}
		out = append(out, publicProvider{Name: v.Name, Type: v.Type, Endpoint: endpoint, CredentialConfigured: v.KeyLabel != "", Status: status, Editable: v.Type == "local" && v.KeyLabel == "" && validEndpoint(v.Endpoint)})
	}
	return out
}
func providerByName(p providerList, name string) *providerRecord {
	for i := range p.Providers {
		if p.Providers[i].Name == name {
			return &p.Providers[i]
		}
	}
	return nil
}

// Configuration mutations must be serialized with console task starts. External
// CLI users must also avoid changing shared router state during active tasks.
func modelsIdle(ctx context.Context) bool {
	ss, err := readSandboxes(ctx)
	return err == nil && allIdle(ctx, ss)
}

type providerEdit struct {
	Action           string `json:"action"`
	Name             string `json:"name"`
	Type             string `json:"type"`
	Endpoint         string `json:"endpoint"`
	ExpectedEndpoint string `json:"expectedEndpoint"`
	APIKey           string `json:"apiKey"`
}

func validProviderEdit(a providerEdit) bool {
	if !providerNamePattern.MatchString(a.Name) || secretModelPattern.MatchString(a.Name) {
		return false
	}
	if len(a.APIKey) > 8192 || strings.ContainsAny(a.APIKey, "\x00\r\n\t ") {
		return false
	}
	if a.Action == "edit" {
		return a.Type == "local" && a.APIKey == "" && validEndpoint(a.ExpectedEndpoint) && validEndpoint(a.Endpoint)
	}
	if a.Action != "create" {
		return false
	}
	switch a.Type {
	case "local":
		return validEndpoint(a.Endpoint) && (a.APIKey == "" || strings.HasPrefix(a.Endpoint, "https://"))
	case "openai", "nvidia", "anthropic", "nvcf":
		return a.Endpoint == "" && a.APIKey != ""
	default:
		return false
	}
}

// NOCA's protected credential store accepts stdin and returns a reference, never
// the plaintext. Do not send keys via argv, environment, logs or API responses.
func storeProviderKey(ctx context.Context, name, key string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cliPath, "credentials", "put", "--family=provider", "--resource="+name)
	cmd.Stdin = strings.NewReader(key)
	var out limitedBuffer
	out.limit = 8192
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 3 * time.Second
	if cmd.Run() != nil {
		return "", errors.New("protected credential storage failed")
	}
	var result struct {
		Reference string `json:"reference"`
	}
	if json.Unmarshal(out.Bytes(), &result) != nil || !providerRefPattern.MatchString(result.Reference) {
		return "", errors.New("protected credential reference invalid")
	}
	return result.Reference, nil
}
func providerEditHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var a providerEdit
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil || d.Decode(new(any)) != io.EOF || !validProviderEdit(a) {
		fail(w, 400, "Enter a valid provider name and endpoint origin. API keys require HTTPS; hosted providers use their official endpoints and require a key.")
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	if !modelsIdle(r.Context()) {
		fail(w, 409, "Finish or stop active tasks. All tracked sandboxes must be ready, native and idle.")
		return
	}
	p, err := readProviders(r.Context())
	if err != nil {
		fail(w, 502, "Could not read NOCA providers.")
		return
	}
	old := providerByName(p, a.Name)
	args := []string{"router", "provider"}
	endpoint := strings.TrimSuffix(a.Endpoint, "/")
	if a.Action == "edit" {
		if old == nil || old.Type != "local" || old.KeyLabel != "" || old.Endpoint != a.ExpectedEndpoint {
			fail(w, 409, "Provider changed or is credentialed. Refresh; create a replacement provider for credentialed connections.")
			return
		}
		if strings.TrimSuffix(old.Endpoint, "/") == endpoint {
			writeJSON(w, 200, map[string]any{"ok": true, "changed": false})
			return
		}
		args = append(args, "update", a.Name, "--base-url="+endpoint)
	} else {
		if old != nil {
			fail(w, 409, "Provider name already exists. Choose a new name.")
			return
		}
		args = append(args, "create", "--name="+a.Name, "--type="+a.Type)
		if a.Type == "local" {
			args = append(args, "--base-url="+endpoint)
		}
		if a.APIKey != "" {
			ref, e := storeProviderKey(r.Context(), a.Name, a.APIKey)
			a.APIKey = ""
			if e != nil {
				fail(w, 502, "NOCA could not store the API key. Check its protected credential backend; no plaintext fallback is used.")
				return
			}
			args = append(args, "--api-key-ref="+ref)
		}
	}
	if _, err = runArgs(r.Context(), args...); err != nil {
		fail(w, 502, "Provider command failed. Refresh to inspect the actual configuration before retrying. Any saved credential generation is retained in NOCA for recovery.")
		return
	}
	p, err = readProviders(r.Context())
	if err == nil {
		if current := providerByName(p, a.Name); current != nil && current.Type == a.Type && (a.Type != "local" || strings.TrimSuffix(current.Endpoint, "/") == endpoint) {
			writeJSON(w, 200, map[string]any{"ok": true, "changed": true, "provider": publicProviders(providerList{Providers: []providerRecord{*current}})[0]})
			return
		}
	}
	fail(w, 502, "NOCA reported success but provider readback failed. Refresh before retrying.")
}

// This invokes the real router, not just its built-in connectivity probe. No
// tools are exposed and the message contains no user data or secrets.
func modelTestHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 512)
	var a struct {
		Alias string `json:"alias"`
		Mode  string `json:"mode"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil || d.Decode(new(any)) != io.EOF || (a.Alias != "noca/general" && a.Alias != "noca/planning") {
		fail(w, 400, "Choose a native route.")
		return
	}
	if a.Mode == "" {
		a.Mode = "chat"
	}
	if a.Mode != "chat" && a.Mode != "tool" {
		fail(w, 400, "Unknown model test mode.")
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	if !modelsIdle(r.Context()) {
		fail(w, 409, "Model tests require an idle sandbox.")
		return
	}
	payload, _ := json.Marshal(testPayload(a.Alias, a.Mode))
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", "http://127.0.0.1:8090/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		fail(w, 500, "Could not construct test.")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		fail(w, 502, "Inference request failed or exceeded 60 seconds. Check model, endpoint and router status.")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		fail(w, 502, "NOCA inference returned HTTP "+strconv.Itoa(res.StatusCode)+". Check model and credentials.")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil || !validTestResponse(raw, a.Mode) {
		fail(w, 502, "Router returned an unexpected completion or incorrect tool arguments. Check model compatibility.")
		return
	}
	message := "Model returned a chat completion through NOCA. Vision and tool-call compatibility are not tested."
	if a.Mode == "tool" {
		message = "Model returned the expected structured tool call through NOCA. No tool was executed; vision and real agent tasks still require testing."
	}
	writeJSON(w, 200, map[string]any{"ok": true, "latency_ms": time.Since(start).Milliseconds(), "message": message})
}

func testPayload(alias, mode string) map[string]any {
	prompt := "Reply with the single word OK."
	body := map[string]any{"model": alias, "stream": false, "max_tokens": 256}
	if mode == "tool" {
		prompt = "Call the check_connection function exactly once with status set to OK. Do not write a text response."
		body["tools"] = []any{map[string]any{"type": "function", "function": map[string]any{"name": "check_connection", "description": "Return a connection test status; this function is never executed.", "parameters": map[string]any{"type": "object", "properties": map[string]any{"status": map[string]any{"type": "string", "enum": []string{"OK"}}}, "required": []string{"status"}, "additionalProperties": false}}}}
		body["tool_choice"] = map[string]any{"type": "function", "function": map[string]string{"name": "check_connection"}}
	}
	body["messages"] = []map[string]string{{"role": "user", "content": prompt}}
	return body
}

func validTestResponse(raw []byte, mode string) bool {
	var result struct {
		Choices []struct {
			Message *struct {
				Content   json.RawMessage `json:"content"`
				ToolCalls []struct {
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &result) != nil || len(result.Choices) == 0 || result.Choices[0].Message == nil {
		return false
	}
	msg := result.Choices[0].Message
	if mode == "chat" {
		var content string
		return json.Unmarshal(msg.Content, &content) == nil && strings.TrimSpace(content) != ""
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Type != "function" || msg.ToolCalls[0].Function.Name != "check_connection" {
		return false
	}
	var args map[string]string
	return json.Unmarshal([]byte(msg.ToolCalls[0].Function.Arguments), &args) == nil && len(args) == 1 && args["status"] == "OK"
}
