package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// A durable scheduler for explicit operator-created tasks. It never sets
// --approve-tools, never responds to tool/recovery requests, and never retries
// an occurrence after uncertain dispatch. Missed/busy occurrences are skipped.
type schedule struct {
	ID          string        `json:"id"`
	Pair        workspacePair `json:"pair"`
	Name        string        `json:"name"`
	Query       string        `json:"query"`
	Repeat      string        `json:"repeat"`
	Next        time.Time     `json:"next"`
	Enabled     bool          `json:"enabled"`
	LastID      string        `json:"last_task_id,omitempty"`
	LastOutcome string        `json:"last_outcome,omitempty"`
	LastAt      time.Time     `json:"last_at,omitempty"`
}

const maxSchedules = 50

func schedulePath() string { return filepath.Join(configDir(), "schedules.json") }
func validSchedule(s schedule) bool {
	return idPattern.MatchString(s.ID) && sandboxNamePattern.MatchString(s.Pair.Sandbox) && vmNamePattern.MatchString(s.Pair.VM) && validAgentText(s.Name, 100) && validAgentText(s.Query, 4000) && !s.Next.IsZero() && (s.Repeat == "once" || s.Repeat == "daily" || s.Repeat == "weekly") && (s.LastID == "" || idPattern.MatchString(s.LastID))
}
func loadSchedules() ([]schedule, error) {
	p := schedulePath()
	st, e := os.Lstat(p)
	if os.IsNotExist(e) {
		return []schedule{}, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 1<<20 {
		return nil, errors.New("Invalid schedule store")
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return nil, e
	}
	var d []schedule
	if json.Unmarshal(b, &d) != nil || d == nil || len(d) > maxSchedules {
		return nil, errors.New("Invalid schedule store")
	}
	seen := map[string]bool{}
	for _, s := range d {
		if !validSchedule(s) || seen[s.ID] {
			return nil, errors.New("Invalid schedule entry")
		}
		seen[s.ID] = true
	}
	return d, nil
}
func saveSchedules(d []schedule) error {
	b, e := json.Marshal(d)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(configDir(), ".schedule-*")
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
	if e = os.Rename(f.Name(), schedulePath()); e != nil {
		return e
	}
	dir, e := os.Open(configDir())
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
func advanceSchedule(s *schedule, now time.Time) {
	if s.Repeat == "once" {
		s.Enabled = false
		return
	}
	interval := 24 * time.Hour
	if s.Repeat == "weekly" {
		interval = 7 * interval
	}
	if !s.Next.After(now) {
		s.Next = s.Next.Add((now.Sub(s.Next)/interval + 1) * interval)
	}
}
func scheduleHandler(w http.ResponseWriter, r *http.Request) {
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	pair, e := requestedPair(r)
	if e != nil || !checkPair(r.Context(), pair) {
		fail(w, 409, "Workspace binding unavailable")
		return
	}
	d, e := loadSchedules()
	if e != nil {
		fail(w, 500, "Cannot load schedule store")
		return
	}
	if r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var a struct {
			Action  string    `json:"action"`
			ID      string    `json:"id"`
			Name    string    `json:"name"`
			Query   string    `json:"query"`
			Repeat  string    `json:"repeat"`
			Next    time.Time `json:"next"`
			Confirm bool      `json:"confirm"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF || !a.Confirm {
			fail(w, 400, "Explicit schedule confirmation required")
			return
		}
		now := time.Now().UTC()
		switch a.Action {
		case "create":
			id, err := randomToken()
			if err != nil {
				fail(w, 500, "Cannot allocate schedule ID")
				return
			}
			// A base64url token may start with '-' or '_'. IDs must start with a letter or digit.
			s := schedule{ID: "schedule-" + id, Pair: pair, Name: a.Name, Query: a.Query, Repeat: a.Repeat, Next: a.Next.UTC(), Enabled: true}
			if !validSchedule(s) || len(d) >= maxSchedules || s.Next.Before(now.Add(10*time.Second)) || s.Next.After(now.AddDate(1, 0, 0)) {
				fail(w, 400, "Enter a valid future start time within one year, name, request and repeat interval")
				return
			}
			d = append(d, s)
		case "disable", "enable", "delete":
			idx := -1
			for i, s := range d {
				if s.ID == a.ID && s.Pair == pair {
					idx = i
					break
				}
			}
			if idx < 0 {
				fail(w, 404, "Schedule not found")
				return
			}
			switch a.Action {
			case "delete":
				d = append(d[:idx], d[idx+1:]...)
			case "disable":
				d[idx].Enabled = false
			case "enable":
				if d[idx].LastOutcome == "dispatching" || d[idx].LastOutcome == "dispatch outcome unconfirmed" {
					fail(w, 409, "Inspect last task and create a new schedule instead of retrying an uncertain occurrence")
					return
				}
				if !d[idx].Next.After(now) {
					fail(w, 409, "Schedule date passed; create a new schedule")
					return
				}
				d[idx].Enabled = true
			}
		default:
			fail(w, 400, "Unsupported schedule action")
			return
		}
		if e = saveSchedules(d); e != nil {
			fail(w, 500, "Cannot persist schedule")
			return
		}
	}
	list := []schedule{}
	for _, s := range d {
		if s.Pair == pair {
			list = append(list, s)
		}
	}
	writeJSON(w, 200, map[string]any{"schedules": list})
}
func schedulerTick(ctx context.Context, now time.Time) {
	// Scheduled work must not queue ahead of interactive approvals.
	select {
	case gate <- struct{}{}:
	default:
		return
	}
	defer func() { <-gate }()
	d, e := loadSchedules()
	if e != nil {
		log.Print("Schedule store unavailable; no task dispatched")
		return
	}
	// Reconcile an interrupted service process conservatively. Do not retry.
	dirty := false
	for i := range d {
		if d[i].LastOutcome == "dispatching" {
			d[i].LastOutcome = "dispatch outcome unconfirmed"
			d[i].Enabled = false
			dirty = true
		}
	}
	if dirty && saveSchedules(d) != nil {
		return
	}
	for i := range d {
		s := &d[i]
		if !s.Enabled || s.Next.After(now) {
			continue
		}
		due := s.Next
		s.LastAt = now
		s.LastID = ""
		advanceSchedule(s, now)
		if now.Sub(due) > 5*time.Minute {
			s.LastOutcome = "missed occurrence skipped"
			_ = saveSchedules(d)
			return
		}
		if !checkPair(ctx, s.Pair) {
			s.LastOutcome = "workspace unavailable; disabled"
			s.Enabled = false
			_ = saveSchedules(d)
			return
		}
		raw, err := runFor(ctx, s.Pair.Sandbox, "list")
		if err != nil || !idleTaskList(raw) {
			s.LastOutcome = "workspace busy or inventory unavailable; skipped"
			_ = saveSchedules(d)
			return
		}
		id, err := randomToken()
		if err != nil {
			return
		}
		s.LastID = "scheduled-" + id
		s.LastOutcome = "dispatching"
		if saveSchedules(d) != nil {
			return
		}
		// The intent and unique ID are durable before the side-effect. This is a
		// manually approved task, regardless of other operator preferences.
		_, err = runFor(ctx, s.Pair.Sandbox, "start", "--task-id", s.LastID, "--query", s.Query)
		if err != nil {
			s.LastOutcome = "dispatch outcome unconfirmed"
			s.Enabled = false
		} else {
			s.LastOutcome = "accepted; inspect task for approval and result"
		}
		if saveSchedules(d) != nil {
			log.Print("Could not finalize schedule dispatch record; next tick will disable uncertain occurrence")
		}
		return
	}
}
func runScheduler() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for now := range t.C {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		schedulerTick(ctx, now.UTC())
		cancel()
	}
}
