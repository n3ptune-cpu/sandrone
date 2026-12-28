package main

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Only the two native aliases and their model identifiers/timeouts are editable.
// This endpoint is served behind the existing proxy, origin and session checks.
var modelIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*(?:[/:][A-Za-z0-9][A-Za-z0-9._+-]*)*$`)
var secretModelPattern = regexp.MustCompile(`(?i)(?:^|[/:])(?:sk-|nvapi-|hf_|ghp_|github_pat_|AIza[\w-]{35})`)

type modelRoute struct {
	Alias      string `json:"alias"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Timeout    int    `json:"timeout"`
	Capability string `json:"capability"`
}
type modelRoutes struct {
	Routes []modelRoute `json:"routes"`
}
type routeEdit struct {
	Alias            string `json:"alias"`
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	Timeout          int    `json:"timeout"`
	ExpectedModel    string `json:"expectedModel"`
	ExpectedTimeout  int    `json:"expectedTimeout"`
	ExpectedProvider string `json:"expectedProvider"`
}

func validRouteEdit(a routeEdit) bool {
	return (a.Alias == "noca/general" || a.Alias == "noca/planning") && len(a.Model) <= 1024 && modelIDPattern.MatchString(a.Model) && !secretModelPattern.MatchString(a.Model) && a.Timeout >= 15 && a.Timeout <= 1800 && a.ExpectedModel != "" && a.ExpectedProvider != "" && (a.Provider == "" || providerNamePattern.MatchString(a.Provider))
}
func idleTaskList(raw []byte) bool {
	// Fail closed on unknown output or task states. One native task per sandbox.
	var list struct {
		Tasks *[]struct {
			State  string `json:"state"`
			Status string `json:"status"`
		} `json:"tasks"`
	}
	if json.Unmarshal(raw, &list) != nil || list.Tasks == nil {
		return false
	}
	for _, t := range *list.Tasks {
		s := t.State
		if s == "" {
			s = t.Status
		}
		switch s {
		case "completed", "succeeded", "failed", "stopped":
		default:
			return false
		}
	}
	return true
}
func readRoutes(r *http.Request) (modelRoutes, error) {
	var out modelRoutes
	raw, err := runArgs(r.Context(), "-o", "json", "router", "route", "list")
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

type sandboxSummary struct {
	ID                       string `json:"id"`
	State                    string `json:"state"`
	Interface                string `json:"interface"`
	LinkedVM                 string `json:"linked_vm"`
	AgentRuntime             string `json:"agent_runtime"`
	Agent                    string `json:"agent"`
	OpenShellVersion         string `json:"openshell_version"`
	Workspace                string `json:"workspace"`
	ImageVerificationSkipped bool   `json:"image_verification_skipped"`
}
type sandboxSummaries struct {
	Sandboxes []sandboxSummary `json:"sandboxes"`
}

func singleSandbox(raw []byte) bool {
	var list sandboxSummaries
	return json.Unmarshal(raw, &list) == nil && len(list.Sandboxes) == 1 && list.Sandboxes[0].ID == target
}
func routeEditHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	var a routeEdit
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil || d.Decode(new(any)) != io.EOF || !validRouteEdit(a) {
		fail(w, 400, "Choose a native route, a valid model ID and a timeout from 15 to 1800 seconds.")
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	if !modelsIdle(r.Context()) {
		fail(w, 409, "Route edits affect every sandbox. All tracked sandboxes must be ready, native and idle.")
		return
	}
	routes, err := readRoutes(r)
	if err != nil {
		fail(w, 502, "Could not read configured routes.")
		return
	}
	var old *modelRoute
	for i := range routes.Routes {
		if routes.Routes[i].Alias == a.Alias {
			old = &routes.Routes[i]
			break
		}
	}
	if old == nil || old.Model != a.ExpectedModel || old.Timeout != a.ExpectedTimeout || old.Provider != a.ExpectedProvider {
		fail(w, 409, "Route changed since you opened it. Refresh infrastructure and try again.")
		return
	}
	if a.Provider == "" {
		a.Provider = old.Provider
	}
	providers, err := readProviders(r.Context())
	if err != nil {
		fail(w, 502, "Could not read configured providers.")
		return
	}
	chosen := providerByName(providers, a.Provider)
	if chosen == nil || chosen.Status != "ok" {
		fail(w, 409, "Choose a configured provider with available credentials.")
		return
	}
	if old.Model == a.Model && old.Timeout == a.Timeout && old.Provider == a.Provider {
		writeJSON(w, 200, map[string]any{"ok": true, "route": old, "changed": false})
		return
	}
	_, err = runArgs(r.Context(), "router", "route", "update", a.Alias, "--provider="+a.Provider, "--model="+a.Model, "--timeout="+strconv.Itoa(a.Timeout))
	if err != nil {
		fail(w, 502, "Route update failed. Refresh the configuration before retrying."+safeCLIError(err.Error()))
		return
	}
	routes, err = readRoutes(r)
	if err == nil {
		for _, route := range routes.Routes {
			if route.Alias == a.Alias && route.Model == a.Model && route.Timeout == a.Timeout && route.Provider == a.Provider {
				writeJSON(w, 200, map[string]any{"ok": true, "route": route, "changed": true})
				return
			}
		}
	}
	fail(w, 502, "Update command returned success, but configuration verification failed. Refresh before retrying.")
}
func routerProbeHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256)
	var a struct {
		Confirm bool `json:"confirm"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil || d.Decode(new(any)) != io.EOF || !a.Confirm {
		fail(w, 400, "Explicit probe confirmation required.")
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	pair, err := requestedPair(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	if !checkPair(r.Context(), pair) || !sandboxIdle(r.Context(), pair.Sandbox) {
		fail(w, 409, "Run the router probe only while the sandbox is idle.")
		return
	}
	result, err := runArgs(r.Context(), "router", "probe", pair.Sandbox)
	if err != nil {
		fail(w, 502, "Sandbox router probe failed."+safeCLIError(err.Error()))
		return
	}
	// Do not return CLI environment details or arbitrary output to the page.
	_ = result
	writeJSON(w, 200, map[string]string{"message": "NOCA router probe succeeded. Sandbox-to-router path verified; upstream inference is not tested."})
}

// Basic operator diagnostics are intentionally read-only; no generic command runner.
func compactServiceState(s string) string {
	switch strings.TrimSpace(s) {
	case "active":
		return "active"
	case "inactive":
		return "inactive"
	case "failed":
		return "failed"
	default:
		return "unknown"
	}
}
