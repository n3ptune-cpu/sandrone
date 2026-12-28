package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// A separate, optional machine credential permits task submission and reading
// its own delegated task results only. It never authenticates the web UI,
// changes model routes, responds to approvals, or opens a desktop.
var delegatedID = regexp.MustCompile(`^delegate-[a-f0-9]{32}$`)
var delegationRequestID = regexp.MustCompile(`^[a-f0-9]{32}$`)

type delegationSettings struct {
	SHA256  string `json:"sha256"`
	Sandbox string `json:"sandbox"`
	VM      string `json:"vm"`
}

func delegationConfig() (*delegationSettings, error) {
	p := filepath.Join(configDir(), "delegation.json")
	st, e := os.Lstat(p)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 2048 {
		return nil, os.ErrPermission
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return nil, e
	}
	var d delegationSettings
	if json.Unmarshal(b, &d) != nil || len(d.SHA256) != 64 || !sandboxNamePattern.MatchString(d.Sandbox) || !vmNamePattern.MatchString(d.VM) {
		return nil, os.ErrInvalid
	}
	if _, e = hex.DecodeString(d.SHA256); e != nil {
		return nil, os.ErrInvalid
	}
	return &d, nil
}
func delegationAuthorized(r *http.Request, d *delegationSettings) bool {
	if d == nil || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || len(r.Header.Values("Authorization")) != 1 {
		return false
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) != 64 {
		return false
	}
	if _, e := hex.DecodeString(token); e != nil {
		return false
	}
	h := sha256.Sum256([]byte(token))
	return same(hex.EncodeToString(h[:]), d.SHA256)
}
func integrationStatus(w http.ResponseWriter) {
	d, e := delegationConfig()
	out := map[string]any{"enabled": e == nil, "autonomous": false}
	if e == nil {
		out["sandbox"] = d.Sandbox
		out["vm"] = d.VM
	}
	writeJSON(w, 200, out)
}

type delegatedSummary struct {
	TaskID        string `json:"task_id"`
	State         string `json:"state"`
	Status        string `json:"status"`
	OriginalQuery string `json:"original_query"`
	Query         string `json:"query"`
}

func delegatedLink(p workspacePair, id string) string {
	return "https://" + publicHost + "/?" + url.Values{"sandbox": {p.Sandbox}, "vm": {p.VM}, "task": {id}}.Encode()
}
func integrationHandler(w http.ResponseWriter, r *http.Request) {
	d, e := delegationConfig()
	if e != nil || !delegationAuthorized(r, d) {
		fail(w, 401, "Integration disabled or invalid credential")
		return
	}
	pair := workspacePair{d.Sandbox, d.VM}
	if r.URL.Path != "/integration/v1/tasks" {
		fail(w, 404, "Unknown integration endpoint")
		return
	}
	if r.Method != "POST" && r.Method != "GET" {
		fail(w, 405, "Method not allowed")
		return
	}
	var id, query string
	if r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var a struct {
			RequestID string `json:"request_id"`
			Query     string `json:"query"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF || !delegationRequestID.MatchString(a.RequestID) || !validAgentText(a.Query, 4000) {
			fail(w, 400, "Expected request_id (32 lowercase hex characters) and query (up to 4000 bytes)")
			return
		}
		id = "delegate-" + a.RequestID
		query = a.Query
	} else {
		id = r.URL.Query().Get("id")
		if !delegatedID.MatchString(id) {
			fail(w, 400, "Invalid delegated task ID")
			return
		}
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 180*time.Second)
	defer cancel()
	latest, e := delegationConfig()
	if e != nil || *latest != *d || !delegationAuthorized(r, latest) {
		fail(w, 401, "Integration credential changed")
		return
	}
	if !checkPair(ctx, pair) {
		fail(w, 409, "Delegated workspace binding unavailable")
		return
	}
	raw, e := runFor(ctx, pair.Sandbox, "list")
	var list struct {
		Tasks []delegatedSummary `json:"tasks"`
	}
	if e != nil || json.Unmarshal(raw, &list) != nil || list.Tasks == nil {
		fail(w, 502, "Cannot verify task inventory")
		return
	}
	var found *delegatedSummary
	for i := range list.Tasks {
		if list.Tasks[i].TaskID == id {
			found = &list.Tasks[i]
			break
		}
	}
	if r.Method == "POST" {
		if found != nil {
			existing := found.OriginalQuery
			if existing == "" {
				existing = found.Query
			}
			if existing != query {
				fail(w, 409, "Request ID already used for a different task")
				return
			}
			writeJSON(w, 200, map[string]any{"task_id": id, "task_url": delegatedLink(pair, id), "state": found.State, "status": found.Status, "manual_approval": true, "existing": true})
			return
		}
		if !idleTaskList(raw) {
			fail(w, 409, "Workspace already has an active task")
			return
		}
		_, e = runFor(ctx, pair.Sandbox, "start", "--task-id", id, "--query", query)
		if e != nil {
			writeJSON(w, 502, map[string]any{"task_id": id, "task_url": delegatedLink(pair, id), "error": "Task start outcome unconfirmed. Check this ID before retrying."})
			return
		}
		writeJSON(w, 202, map[string]any{"task_id": id, "task_url": delegatedLink(pair, id), "state": "accepted", "manual_approval": true})
		return
	}
	if found == nil {
		fail(w, 404, "Delegated task not found")
		return
	}
	out := map[string]any{"task_id": id, "task_url": delegatedLink(pair, id), "state": found.State, "status": found.Status}
	if found.State == "completed" || found.State == "failed" || found.Status == "succeeded" || found.Status == "failed" {
		raw, e = runFor(ctx, pair.Sandbox, "result", "--task-id", id)
		var result struct {
			Final struct {
				Conclusion string `json:"conclusion"`
			} `json:"final"`
		}
		if e == nil && json.Unmarshal(raw, &result) == nil {
			out["conclusion"] = clipped(result.Final.Conclusion, 12000)
		}
	}
	if found.State == "awaiting_feedback" || found.Status == "awaiting_input" {
		out["message"] = "Review the pending request in Sandrone; this integration cannot approve or resume it."
	}
	writeJSON(w, 200, out)
}
