package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Only display recognized failure codes; arbitrary stderr may include sensitive input.
func safeCLIError(s string) string {
	for _, code := range []string{"task_not_found", "state_expired", "task_already_active", "task_not_resumable", "approval_required", "request_not_found", "invalid_task_id", "timeout", "connection refused", "active task"} {
		if strings.Contains(strings.ToLower(s), code) {
			return " (" + code + ")"
		}
	}
	return ""
}
func readInt(path string) uint64 {
	b, e := os.ReadFile(path)
	if e != nil {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n
}
func management(w http.ResponseWriter, r *http.Request) {
	pair, err := requestedPair(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}

	checks := []struct {
		Name      string `json:"name"`
		Address   string `json:"address"`
		Reachable bool   `json:"reachable"`
	}{
		{Name: "Primary desktop tunnel", Address: "127.0.0.1:15941"}, {Name: "Router listener", Address: "127.0.0.1:8090"}, {Name: "Primary computer controller", Address: net.JoinHostPort(controllerHost, "8000")}, {Name: "Primary browser controller", Address: net.JoinHostPort(controllerHost, "8001")}, {Name: "Primary terminal controller", Address: net.JoinHostPort(controllerHost, "8002")},
	}
	var wg sync.WaitGroup
	for i := range checks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c, e := net.DialTimeout("tcp", checks[i].Address, 1200*time.Millisecond)
			if e == nil {
				checks[i].Reachable = true
				c.Close()
			}
		}(i)
	}
	wg.Wait()
	home, _ := os.UserHomeDir()
	var disk syscall.Statfs_t
	diskOK := syscall.Statfs(home, &disk) == nil
	stats := map[string]any{"logical_cpus": runtime.NumCPU(), "memory_current": readInt("/sys/fs/cgroup/memory.current"), "memory_max": readInt("/sys/fs/cgroup/memory.max")}
	if diskOK {
		stats["disk_total"] = disk.Blocks * uint64(disk.Bsize)
		stats["disk_available"] = disk.Bavail * uint64(disk.Bsize)
	}
	out := map[string]any{"version": strings.TrimSpace(buildVersion), "target": pair.Sandbox, "checks": checks, "resources": stats, "sampled_at": time.Now().UTC(), "vnc_credential_configured": false}
	if m, e := loadMapping(pair.VM); e == nil {
		out["vnc_credential_configured"] = m.Password != ""
	}
	// These are fixed user service status reads, not arbitrary systemctl commands.
	services := map[string]string{}
	for _, name := range []string{"nsx-agent-console.service", "noca-desktop-tunnel.service"} {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		b, _ := exec.CommandContext(ctx, "/usr/bin/systemctl", "--user", "is-active", name).Output()
		cancel()
		services[name] = compactServiceState(string(b))
	}
	out["services"] = services
	// The CLI calls are fixed, read-only and use the existing protected operator context.
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	for _, item := range []struct {
		key  string
		args []string
	}{{"router", []string{"-o", "json", "router", "status"}}, {"routes", []string{"-o", "json", "router", "route", "list"}}} {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		b, e := runArgs(ctx, item.args...)
		cancel()
		if e != nil || !json.Valid(b) {
			out[item.key+"_error"] = "Could not read " + item.key
			continue
		}
		out[item.key] = json.RawMessage(b)
	}
	providerCtx, providerCancel := context.WithTimeout(r.Context(), 8*time.Second)
	providers, providerErr := readProviders(providerCtx)
	providerCancel()
	if providerErr != nil {
		out["providers_error"] = "Could not read NOCA providers"
	} else {
		out["providers"] = publicProviders(providers)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	raw, err := runArgs(ctx, "-o", "json", "sandbox", "list")
	cancel()
	var sandboxes sandboxSummaries
	if err == nil && json.Unmarshal(raw, &sandboxes) == nil {
		out["sandboxes"] = sandboxes.Sandboxes
		idleCtx, stopIdle := context.WithTimeout(r.Context(), 20*time.Second)
		out["configuration_idle"] = allIdle(idleCtx, sandboxes)
		stopIdle()
	} else {
		out["sandbox_error"] = "Could not read sandbox inventory"
	}
	writeJSON(w, 200, out)
}

type auditEvent struct {
	Seq  int64           `json:"seq"`
	Kind string          `json:"kind"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}
type activityRow struct {
	Input  int    `json:"input_tokens,omitempty"`
	Output int    `json:"output_tokens,omitempty"`
	Seq    int64  `json:"seq"`
	Time   string `json:"time,omitempty"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Level  string `json:"level"`
}

// Only classify correction messages. Never return prompts, arguments or rejected text.
func correctionLabel(raw json.RawMessage) string {
	var messages []struct {
		Parts []struct {
			Kind    string          `json:"part_kind"`
			Content json.RawMessage `json:"content"`
		} `json:"parts"`
	}
	if json.Unmarshal(raw, &messages) != nil {
		return ""
	}
	for _, message := range messages {
		for _, part := range message.Parts {
			if part.Kind != "retry-prompt" {
				continue
			}
			var reason string
			if json.Unmarshal(part.Content, &reason) != nil {
				continue
			}
			switch {
			case strings.HasPrefix(reason, "Computer Interaction rejected the request: state_expired"):
				return "Desktop observation expired"
			case strings.HasPrefix(reason, "Computer Interaction rejected the request: invalid_target"):
				return "Invalid desktop target or key"
			case strings.HasPrefix(reason, "Plan rejected (invalid_result_reuse)"):
				return "Planner retried an incomplete step as completed"
			}
		}
	}
	return ""
}

func summarizeActivity(events []auditEvent) []activityRow {
	rows := make([]activityRow, 0, len(events))
	started := make(map[string]time.Time)
	for _, e := range events {
		// Decode only the metadata needed for the timeline, never model prompts or private reasoning.
		var d struct {
			Event     string          `json:"event"`
			RequestID string          `json:"request_id"`
			CallID    string          `json:"call_id"`
			Timestamp string          `json:"timestamp"`
			Step      string          `json:"step_id"`
			Tool      string          `json:"tool"`
			Reason    string          `json:"reason"`
			Status    string          `json:"status"`
			Error     json.RawMessage `json:"error"`
			Result    json.RawMessage `json:"result"`
			Messages  json.RawMessage `json:"messages"`
			Usage     struct {
				Input  int `json:"input_tokens"`
				Output int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(e.Data, &d) != nil {
			continue
		}
		row := activityRow{Seq: e.Seq, Time: d.Timestamp, Level: "neutral"}
		event := d.Event
		if event == "" {
			event = e.Kind
		}
		if event == "" {
			event = e.Type
		}
		// Match only events present in this window. A queued request is not a start.
		key := ""
		switch event {
		case "model_request", "model_response", "model_error":
			if d.RequestID != "" {
				key = "model/" + d.RequestID
			}
		case "tool_started", "tool_finished", "tool_error":
			if d.CallID != "" {
				key = "tool/" + d.CallID
			}
		}
		switch event {
		case "model_request_started", "model_request":
			row.Title = "Model request"
			row.Detail = d.Step
		case "model_response":
			row.Title = "Model response"
			row.Input, row.Output = d.Usage.Input, d.Usage.Output
			row.Detail = fmt.Sprintf("%d input · %d output tokens", d.Usage.Input, d.Usage.Output)
		case "tool_started":
			row.Title = "Running " + d.Tool
			row.Detail = d.Step
		case "tool_finished":
			row.Title = "Finished " + d.Tool
			row.Detail = d.Step
			var result struct {
				OK         *bool           `json:"ok"`
				Success    *bool           `json:"success"`
				Error      json.RawMessage `json:"error"`
				ReturnCode *int            `json:"return_code"`
			}
			if json.Unmarshal(d.Result, &result) == nil {
				if (result.OK != nil && !*result.OK) || (result.Success != nil && !*result.Success) || (result.ReturnCode != nil && *result.ReturnCode != 0) || (len(result.Error) > 0 && string(result.Error) != "null" && string(result.Error) != "\"\"") {
					row.Level = "error"
					row.Title = "Tool reported an error · " + d.Tool
				} else if (result.OK != nil && *result.OK) || (result.Success != nil && *result.Success) {
					row.Level = "ok"
				}
			}
		case "tool_validation_error", "tool_error":
			row.Level = "error"
			row.Title = "Tool validation failed · " + d.Tool
			row.Detail = "Check the action fields and argument types"
			if event == "tool_error" {
				row.Title = "Tool failed · " + d.Tool
				row.Detail = "Check the last observation before retrying"
			}
		case "model_error":
			row.Title = "Model request failed"
			row.Level = "error"
		case "request_queued":
			row.Title = "Waiting for operator input"
			row.Level = "warn"
		case "request_consumed":
			row.Title = "Operator response accepted"
			row.Level = "ok"
		case "progress":
			row.Title = "Task state: " + d.Status
			row.Detail = strings.ReplaceAll(d.Reason, "_", " ")
		case "executor_finished":
			row.Title = "Step: " + d.Status
			row.Detail = d.Step
		default:
			continue
		}
		if event == "model_request" {
			if label := correctionLabel(d.Messages); label != "" {
				row.Detail = label
				row.Level = "warn"
			}
		}
		if stamp, err := time.Parse(time.RFC3339Nano, d.Timestamp); err == nil && key != "" {
			if event == "model_request" || event == "tool_started" {
				started[key] = stamp
			} else if start, ok := started[key]; ok && !stamp.Before(start) {
				row.Detail = strings.TrimSpace(fmt.Sprintf("%s  %.1fs", row.Detail, stamp.Sub(start).Seconds()))
				delete(started, key)
			}
		}
		rows = append(rows, row)
	}
	return rows
}
func activity(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if !idPattern.MatchString(id) {
		fail(w, 400, "Invalid task ID")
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
	if !checkPair(r.Context(), pair) {
		fail(w, 409, "Workspace binding changed or unavailable")
		return
	}
	raw, err := runFor(r.Context(), pair.Sandbox, "events", "--task-id", id, "--limit", "20")
	if err != nil {
		fail(w, 502, err.Error())
		return
	}
	var data struct {
		Events []auditEvent `json:"events"`
	}
	if json.Unmarshal(raw, &data) != nil {
		fail(w, 502, "Unexpected event format")
		return
	}
	writeJSON(w, 200, map[string]any{"events": summarizeActivity(data.Events), "server_ms": time.Now().UnixMilli()})
}
