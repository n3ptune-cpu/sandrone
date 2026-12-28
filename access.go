package main

import (
	"context"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Optional observer groups are distinct from the existing admin group. A user
// matching multiple different observer groups is denied, not granted their union.
type observerRule struct {
	Group string        `json:"group"`
	Pair  workspacePair `json:"workspace"`
}
type observerSettings struct {
	Observers []observerRule `json:"observers"`
}

func loadObserverSettings() (observerSettings, error) {
	var c observerSettings
	p := filepath.Join(configDir(), "access.json")
	st, e := os.Lstat(p)
	if os.IsNotExist(e) {
		return c, nil
	}
	if e != nil {
		return c, e
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 32768 {
		return c, os.ErrPermission
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return c, e
	}
	if json.Unmarshal(b, &c) != nil || len(c.Observers) > 32 {
		return c, os.ErrInvalid
	}
	seen := map[string]bool{}
	for _, rule := range c.Observers {
		if !cleanAuthText(rule.Group, 256) || seen[rule.Group] || !sandboxNamePattern.MatchString(rule.Pair.Sandbox) || !vmNamePattern.MatchString(rule.Pair.VM) {
			return observerSettings{}, os.ErrInvalid
		}
		seen[rule.Group] = true
	}
	return c, nil
}
func chooseAccess(groups []string, admin string, c observerSettings) (string, workspacePair) {
	if groupAllowed(groups, admin) {
		return "admin", workspacePair{}
	}
	var chosen workspacePair
	for _, rule := range c.Observers {
		if groupAllowed(groups, rule.Group) {
			if chosen.Sandbox != "" && chosen != rule.Pair {
				return "", workspacePair{}
			}
			chosen = rule.Pair
		}
	}
	if chosen.Sandbox != "" {
		return "observer", chosen
	}
	return "", workspacePair{}
}
func observerPermitted(s loginSession, r *http.Request) bool {
	if s.Role != "observer" {
		return false
	}
	if r.Method == "POST" && r.URL.Path == "/observer/logout" {
		return true
	}
	return r.Method == "GET" && (r.URL.Path == "/" || r.URL.Path == "/observer/report")
}

var observerTemplate = template.Must(template.New("observer").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Sandrone · Observer</title><link rel="icon" href="/branding/icon"><style>body{background:#000;color:#ededed;font:14px system-ui,sans-serif;margin:0}header{display:flex;align-items:center;gap:12px;padding:20px;border-bottom:1px solid #252525}header img{width:36px;height:36px}header form{margin-left:auto}button,a{color:#ededed;background:#111;border:1px solid #444;padding:8px 12px;text-decoration:none;cursor:pointer}main{max-width:1000px;margin:0 auto;padding:24px}article{padding:16px;border:1px solid #252525;margin:8px 0;overflow-wrap:anywhere}p{color:#aaa}small{color:#aaa}h1{font-size:20px}article h3{margin:0 0 8px}article a{display:inline-block;margin-top:8px}</style></head><body><header><img src="/branding/icon" alt=""><strong>Sandrone</strong><small>Observer</small><form method="post" action="/observer/logout"><button>Sign out</button></form></header><main><h1>{{.Pair.Sandbox}} · {{.Pair.VM}}</h1><p>Read-only task reports for this workspace. No desktop control, approvals, schedules or administration.</p><a href="/">Refresh</a>{{range .Tasks}}<article><h3>{{.OriginalQuery}}</h3><small>{{.TaskID}} · {{.State}}</small><br><a href="/observer/report?id={{.TaskID}}">Download report</a></article>{{else}}<p>No tasks reported.</p>{{end}}</main></body></html>`))

func observerHandler(w http.ResponseWriter, r *http.Request, s loginSession) {
	if !observerPermitted(s, r) {
		brandedError(w, r, "Observer access is read-only and restricted to the assigned workspace.", 403)
		return
	}
	if r.URL.Path == "/observer/logout" {
		removeSession(sessionID(r))
		authCookie(w, sessionCookie, "", -1, true)
		http.Redirect(w, r, "/", 303)
		return
	}
	// Verify the grant still exists for every new request. An edited rule cannot
	// expand an existing session into another workspace; sign in again instead.
	config, e := loadObserverSettings()
	if e != nil || pocket == nil {
		brandedError(w, r, "Observer access revoked", 403)
		return
	}
	role, pair := chooseAccess(s.Groups, pocket.Group, config)
	if role != "observer" || pair != s.Pair {
		removeSession(sessionID(r))
		brandedError(w, r, "Observer access changed. Sign in again.", 403)
		return
	}
	// Ignore any caller-supplied workspace and restrict requests to the signed-in
	// session's fixed pair. All task reads still validate the current native link.
	if r.URL.Path == "/observer/report" {
		if len(r.URL.Query()["id"]) != 1 || !idPattern.MatchString(r.URL.Query().Get("id")) {
			fail(w, 400, "Invalid task ID")
			return
		}
		clone := r.Clone(r.Context())
		q := clone.URL.Query()
		q.Set("sandbox", s.Pair.Sandbox)
		q.Set("vm", s.Pair.VM)
		clone.URL.RawQuery = q.Encode()
		reportHandler(w, clone)
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if !checkPair(ctx, s.Pair) {
		brandedError(w, r, "Assigned workspace unavailable", 409)
		return
	}
	raw, e := runFor(ctx, s.Pair.Sandbox, "list")
	var list struct {
		Tasks []delegatedSummary `json:"tasks"`
	}
	if e != nil || json.Unmarshal(raw, &list) != nil || list.Tasks == nil {
		brandedError(w, r, "Task inventory unavailable", 502)
		return
	}
	tasks := []delegatedSummary{}
	for _, t := range list.Tasks {
		if !idPattern.MatchString(t.TaskID) {
			continue
		}
		if t.OriginalQuery == "" {
			t.OriginalQuery = t.Query
		}
		t.OriginalQuery = clipped(strings.TrimSpace(t.OriginalQuery), 500)
		tasks = append(tasks, t)
		if len(tasks) >= 100 {
			break
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = observerTemplate.Execute(w, struct {
		Pair  workspacePair
		Tasks []delegatedSummary
	}{s.Pair, tasks})
}

func accessHandler(w http.ResponseWriter, r *http.Request) {
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	config, e := loadObserverSettings()
	if e != nil {
		fail(w, 409, "Invalid access configuration. Review access.json locally.")
		return
	}
	admin := ""
	if pocket != nil {
		admin = pocket.Group
	}
	if r.Method == "POST" {
		if pocket == nil {
			fail(w, 409, "Configure Pocket ID first")
			return
		}
		var req struct {
			Action  string        `json:"action"`
			Group   string        `json:"group"`
			Pair    workspacePair `json:"workspace"`
			Confirm bool          `json:"confirm"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || !req.Confirm || !cleanAuthText(req.Group, 256) || req.Group == admin || !sandboxNamePattern.MatchString(req.Pair.Sandbox) || !vmNamePattern.MatchString(req.Pair.VM) {
			fail(w, 400, "Enter a distinct Pocket ID group, a workspace, and confirmation")
			return
		}
		i := -1
		for j, rule := range config.Observers {
			if rule.Group == req.Group {
				i = j
				break
			}
		}
		switch req.Action {
		case "add":
			if i >= 0 || len(config.Observers) >= 32 {
				fail(w, 409, "Group already assigned or limit reached. Remove the old rule first.")
				return
			}
			if !checkPair(r.Context(), req.Pair) {
				fail(w, 409, "Choose an existing ready linked native workspace")
				return
			}
			config.Observers = append(config.Observers, observerRule{Group: req.Group, Pair: req.Pair})
		case "remove":
			if i < 0 || config.Observers[i].Pair != req.Pair {
				fail(w, 409, "Grant changed. Refresh first.")
				return
			}
			config.Observers = append(config.Observers[:i], config.Observers[i+1:]...)
		default:
			fail(w, 400, "Invalid operation")
			return
		}
		b, e := json.MarshalIndent(config, "", "  ")
		if e != nil || writePrivateAtomic(filepath.Join(configDir(), "access.json"), b) != nil {
			fail(w, 500, "Cannot save observer grants")
			return
		}
	}
	writeJSON(w, 200, map[string]any{"admin_group": admin, "observers": config.Observers, "vnc_encrypted": encryptedExists(filepath.Join(configDir(), "vnc-password"))})
}
