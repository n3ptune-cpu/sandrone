package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type cleanupTask struct {
	ID            string `json:"task_id"`
	State         string `json:"state"`
	Status        string `json:"status"`
	Revision      int64  `json:"revision"`
	OriginalQuery string `json:"original_query"`
	Query         string `json:"query"`
	Eligible      bool   `json:"eligible"`
	Reason        string `json:"reason,omitempty"`
	Archived      bool   `json:"archived"`
}

func readCleanupTasks(ctx context.Context, sandbox string) ([]cleanupTask, error) {
	raw, e := runFor(ctx, sandbox, "list")
	if e != nil {
		return nil, e
	}
	var list struct {
		Tasks []cleanupTask `json:"tasks"`
	}
	if json.Unmarshal(raw, &list) != nil || list.Tasks == nil {
		return nil, errors.New("Cannot verify task inventory")
	}
	seen := map[string]bool{}
	for _, t := range list.Tasks {
		if !idPattern.MatchString(t.ID) || seen[t.ID] {
			return nil, errors.New("Unexpected task inventory")
		}
		seen[t.ID] = true
	}
	return list.Tasks, nil
}
func isFinished(s string) bool {
	switch s {
	case "completed", "succeeded", "failed", "stopped":
		return true
	}
	return false
}
func isFinishedTask(t cleanupTask) bool {
	if t.State != "" && !isFinished(t.State) {
		return false
	}
	if t.Status != "" && !isFinished(t.Status) {
		return false
	}
	return isFinished(t.State) || isFinished(t.Status)
}

// Archive metadata is bound to the exact workspace and task revision.
// A reused task ID or changed task revision will not disappear from the list.
// NOCA native v0.0.2 explicitly rejects task destroy; never edit its SQLite
// database or delete its run directories behind the runtime's back.
type archiveRecord struct {
	Revision int64     `json:"revision"`
	At       time.Time `json:"archived_at"`
}
type archiveData struct {
	Pair  workspacePair            `json:"pair"`
	Tasks map[string]archiveRecord `json:"tasks"`
}

func archivePath(pair workspacePair) string {
	h := sha256.Sum256([]byte(pair.Sandbox + "\x00" + pair.VM))
	return filepath.Join(configDir(), "archive-"+hex.EncodeToString(h[:])+".json")
}
func loadArchive(pair workspacePair) (archiveData, error) {
	d := archiveData{pair, map[string]archiveRecord{}}
	p := archivePath(pair)
	st, e := os.Lstat(p)
	if os.IsNotExist(e) {
		return d, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 2<<20 {
		return d, errors.New("Unsafe archive index")
	}
	raw, e := os.ReadFile(p)
	if e != nil {
		return d, e
	}
	if json.Unmarshal(raw, &d) != nil || d.Pair != pair || d.Tasks == nil || len(d.Tasks) > 5000 {
		return d, errors.New("Invalid archive index")
	}
	for id, t := range d.Tasks {
		if !idPattern.MatchString(id) || t.Revision <= 0 || t.At.IsZero() {
			return d, errors.New("Invalid archive entry")
		}
	}
	return d, nil
}
func saveArchive(d archiveData) error {
	if len(d.Tasks) > 5000 {
		return errors.New("Archive limit reached")
	}
	b, e := json.Marshal(d)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(configDir(), ".archive-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, e = f.Write(b); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), archivePath(d.Pair))
}
func archivedTask(t cleanupTask, d archiveData) bool {
	a, ok := d.Tasks[t.ID]
	return ok && isFinishedTask(t) && t.Revision > 0 && a.Revision == t.Revision
}
func historyHandler(w http.ResponseWriter, r *http.Request) {
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 90*time.Second)
	defer cancel()
	pair, e := requestedPair(r)
	if e != nil || !checkPair(ctx, pair) {
		fail(w, 409, "Workspace binding unavailable")
		return
	}
	tasks, e := readCleanupTasks(ctx, pair.Sandbox)
	if e != nil {
		fail(w, 502, "Cannot read task inventory")
		return
	}
	d, e := loadArchive(pair)
	if e != nil {
		fail(w, 409, "Cannot read archive index")
		return
	}
	for i := range tasks {
		t := &tasks[i]
		t.Eligible = isFinishedTask(*t) && t.Revision > 0
		t.Archived = archivedTask(*t, d)
		if !t.Eligible {
			t.Reason = "Active, paused, unknown state, or revision unavailable"
		}
	}
	if r.Method == "GET" {
		writeJSON(w, 200, map[string]any{"tasks": tasks})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	var a struct {
		Action string `json:"action"`
		Tasks  []struct {
			ID       string `json:"task_id"`
			Revision int64  `json:"revision"`
		} `json:"tasks"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF || (a.Action != "archive" && a.Action != "restore") || len(a.Tasks) < 1 || len(a.Tasks) > 100 {
		fail(w, 400, "Select 1–100 tasks and a valid archive action")
		return
	}
	byID := map[string]cleanupTask{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	seen := map[string]bool{}
	for _, t := range a.Tasks {
		found, ok := byID[t.ID]
		if !ok || seen[t.ID] || !found.Eligible || found.Revision != t.Revision {
			fail(w, 409, "Task list changed or contains unfinished tasks. Refresh and retry.")
			return
		}
		seen[t.ID] = true
	}
	// Drop obsolete archive entries; there is no runtime deletion here.
	for id, rec := range d.Tasks {
		t, ok := byID[id]
		if !ok || !isFinishedTask(t) || rec.Revision != t.Revision {
			delete(d.Tasks, id)
		}
	}
	changed := []string{}
	for _, t := range a.Tasks {
		if a.Action == "archive" {
			d.Tasks[t.ID] = archiveRecord{t.Revision, time.Now().UTC()}
		} else {
			delete(d.Tasks, t.ID)
		}
		changed = append(changed, t.ID)
	}
	if e = saveArchive(d); e != nil {
		fail(w, 500, "Cannot save archive index")
		return
	}
	writeJSON(w, 200, map[string]any{"changed": changed})
}

// Preserve all NOCA inventory fields and attach archive flags only to terminal,
// matching-revision runs. Task state and idempotency remain authoritative.
func annotateArchive(raw []byte, pair workspacePair) ([]byte, error) {
	var root map[string]json.RawMessage
	if json.Unmarshal(raw, &root) != nil {
		return nil, errors.New("Invalid task inventory")
	}
	var tasks []map[string]json.RawMessage
	if json.Unmarshal(root["tasks"], &tasks) != nil || tasks == nil {
		return nil, errors.New("Invalid task inventory")
	}
	d, e := loadArchive(pair)
	if e != nil {
		return nil, e
	}
	for _, t := range tasks {
		b, _ := json.Marshal(t)
		var c cleanupTask
		if json.Unmarshal(b, &c) != nil {
			return nil, errors.New("Invalid task summary")
		}
		t["archived"], _ = json.Marshal(archivedTask(c, d))
	}
	root["tasks"], _ = json.Marshal(tasks)
	return json.Marshal(root)
}

// Export only the selected task's public report, not raw events, private model
// traces, or controller credentials. No arbitrary filesystem path is accepted.
func reportHandler(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if !idPattern.MatchString(id) {
		fail(w, 400, "Invalid task ID")
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	pair, e := requestedPair(r)
	if e != nil || !checkPair(r.Context(), pair) {
		fail(w, 409, "Workspace binding unavailable")
		return
	}
	raw, e := runFor(r.Context(), pair.Sandbox, "result", "--task-id", id)
	var result struct {
		TaskID        string `json:"task_id"`
		State         string `json:"state"`
		Status        string `json:"status"`
		OriginalQuery string `json:"original_query"`
		Query         string `json:"query"`
		Final         struct {
			Conclusion string `json:"conclusion"`
		} `json:"final"`
	}
	if e != nil || json.Unmarshal(raw, &result) != nil || result.TaskID != id {
		fail(w, 502, "Cannot read selected task report")
		return
	}
	q := result.OriginalQuery
	if q == "" {
		q = result.Query
	}
	s := result.State
	if s == "" {
		s = result.Status
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+id+`-report.txt"`)
	io.WriteString(w, "Sandrone task report\nWorkspace: "+pair.Sandbox+"\nTask: "+id+"\nState: "+s+"\n\nRequest\n"+q+"\n\nConclusion\n"+result.Final.Conclusion+"\n")
}
