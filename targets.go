package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var primaryVM = "desktop-target"

var sandboxNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,18}$`)
var vmNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type workspacePair struct {
	Sandbox string `json:"sandbox"`
	VM      string `json:"vm"`
}

func requestedPair(r *http.Request) (workspacePair, error) {
	q := r.URL.Query()
	s, v := q.Get("sandbox"), q.Get("vm")
	if !q.Has("sandbox") && !q.Has("vm") {
		return workspacePair{target, primaryVM}, nil
	}
	if !sandboxNamePattern.MatchString(s) || !vmNamePattern.MatchString(v) || len(q["sandbox"]) != 1 || len(q["vm"]) != 1 {
		return workspacePair{}, errors.New("Invalid workspace selection")
	}
	return workspacePair{s, v}, nil
}
func runFor(ctx context.Context, sandbox, verb string, args ...string) ([]byte, error) {
	if !sandboxNamePattern.MatchString(sandbox) {
		return nil, errors.New("invalid sandbox")
	}
	return runArgs(ctx, append([]string{"task", verb, sandbox}, args...)...)
}

type vmSummary struct {
	ID            string `json:"id"`
	DisplayName   string `json:"display_name"`
	Kind          string `json:"kind"`
	Address       string `json:"address"`
	Username      string `json:"username"`
	OS            string `json:"os"`
	Status        string `json:"status"`
	LinkedSandbox string `json:"linked_sandbox"`
}
type vmSummaries struct {
	VMs []vmSummary `json:"vms"`
}

func readSandboxes(ctx context.Context) (sandboxSummaries, error) {
	var out sandboxSummaries
	b, e := runArgs(ctx, "-o", "json", "sandbox", "list")
	if e == nil {
		e = json.Unmarshal(b, &out)
	}
	if e == nil && out.Sandboxes == nil {
		e = errors.New("invalid sandbox list")
	}
	return out, e
}
func readVMs(ctx context.Context) (vmSummaries, error) {
	var out vmSummaries
	b, e := runArgs(ctx, "-o", "json", "vm", "list")
	if e == nil {
		e = json.Unmarshal(b, &out)
	}
	if e == nil && out.VMs == nil {
		e = errors.New("invalid VM list")
	}
	return out, e
}
func findSandbox(list sandboxSummaries, id string) *sandboxSummary {
	for i := range list.Sandboxes {
		if list.Sandboxes[i].ID == id {
			return &list.Sandboxes[i]
		}
	}
	return nil
}
func findVM(list vmSummaries, id string) *vmSummary {
	for i := range list.VMs {
		if list.VMs[i].ID == id {
			return &list.VMs[i]
		}
	}
	return nil
}
func supportedSandbox(s *sandboxSummary) bool {
	return s != nil && s.State == "ready" && s.Interface == "regular" && s.AgentRuntime == "native" && !s.ImageVerificationSkipped
}
func pairMatches(p workspacePair, ss sandboxSummaries) bool {
	s := findSandbox(ss, p.Sandbox)
	if !supportedSandbox(s) || s.LinkedVM != p.VM {
		return false
	}
	if p.Sandbox == target && p.VM != primaryVM {
		return false
	}
	if p.VM == primaryVM && p.Sandbox != target {
		return false
	}
	for _, other := range ss.Sandboxes {
		if other.ID != p.Sandbox && other.LinkedVM == p.VM {
			return false
		}
	}
	return true
}
func checkPair(ctx context.Context, p workspacePair) bool {
	ss, e := readSandboxes(ctx)
	return e == nil && pairMatches(p, ss)
}
func sandboxIdle(ctx context.Context, id string) bool {
	b, e := runFor(ctx, id, "list")
	return e == nil && idleTaskList(b)
}
func allIdle(ctx context.Context, ss sandboxSummaries) bool {
	if len(ss.Sandboxes) == 0 {
		return false
	}
	for _, s := range ss.Sandboxes {
		if !supportedSandbox(&s) || !sandboxIdle(ctx, s.ID) {
			return false
		}
	}
	return true
}

// Mapping changes and new connections are serialized by the existing operation gate.
// A live viewer reserves its VM so a binding or credential cannot change underneath it.
var viewerMu sync.Mutex
var viewerByVM = map[string]int{}

func viewerActive(id string) bool {
	viewerMu.Lock()
	defer viewerMu.Unlock()
	return viewerByVM[id] > 0
}
func reserveViewer(id string) func() {
	viewerMu.Lock()
	viewerByVM[id]++
	viewerMu.Unlock()
	return func() {
		viewerMu.Lock()
		defer viewerMu.Unlock()
		viewerByVM[id]--
		if viewerByVM[id] <= 0 {
			delete(viewerByVM, id)
		}
	}
}

type desktopMapping struct {
	Port     int    `json:"port"`
	Password string `json:"password"`
}

func configDir() string { return filepath.Dir(os.Getenv("CONSOLE_SECRET_FILE")) }
func mappingPath(vm string) (string, error) {
	if !vmNamePattern.MatchString(vm) || vm == primaryVM {
		return "", errors.New("invalid secondary target")
	}
	return filepath.Join(configDir(), "desktop-"+vm+".json"), nil
}
func validMapping(m desktopMapping) bool {
	return m.Port >= 15942 && m.Port <= 15999 && len(m.Password) > 0 && len(m.Password) <= 1024 && !strings.ContainsAny(m.Password, "\x00\r\n")
}
func loadMapping(vm string) (desktopMapping, error) {
	if vm == primaryVM {
		p, e := desktopPassword()
		defer clear(p)
		return desktopMapping{15941, string(p)}, e
	}
	var m desktopMapping
	path, e := mappingPath(vm)
	if e != nil {
		return m, e
	}
	b, e := readPrivateCredential(path, 4096)
	if e != nil {
		return m, errors.New("desktop credential unavailable")
	}
	defer clear(b)
	if json.Unmarshal(b, &m) != nil || !validMapping(m) {
		return desktopMapping{}, errors.New("invalid desktop mapping")
	}
	return m, nil
}
func dialMapping(m desktopMapping) (net.Conn, error) {
	c, e := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(m.Port)), 5*time.Second)
	if e != nil {
		return nil, errors.New("desktop tunnel unavailable")
	}
	_ = c.SetDeadline(time.Now().Add(8 * time.Second))
	p := []byte(m.Password)
	defer clear(p)
	if e = authenticateVNC(c, p); e != nil {
		c.Close()
		return nil, errors.New("desktop VNC authentication failed")
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}
func saveMapping(vm string, m desktopMapping) error {
	path, e := mappingPath(vm)
	if e != nil {
		return e
	}
	if !validMapping(m) {
		return errors.New("invalid mapping")
	}
	raw, e := json.Marshal(m)
	if e != nil {
		return e
	}
	defer clear(raw)
	return writePrivateCredential(path, raw, encryptedExists(path) || encryptedExists(filepath.Join(configDir(), "vnc-password")))
}

type publicDesktop struct {
	vmSummary
	Port       int  `json:"viewer_port,omitempty"`
	Configured bool `json:"viewer_configured"`
	Viewing    bool `json:"viewing"`
}

func targetsHandler(w http.ResponseWriter, r *http.Request) {
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	ss, e := readSandboxes(r.Context())
	if e != nil {
		fail(w, 502, "Cannot read NOCA sandboxes")
		return
	}
	vs, e := readVMs(r.Context())
	if e != nil {
		fail(w, 502, "Cannot read NOCA target registrations")
		return
	}
	public := make([]publicDesktop, 0, len(vs.VMs))
	for _, v := range vs.VMs {
		m, e := loadMapping(v.ID)
		public = append(public, publicDesktop{v, m.Port, e == nil && m.Password != "", viewerActive(v.ID)})
	}
	writeJSON(w, 200, map[string]any{"sandboxes": ss.Sandboxes, "desktops": public, "primary": workspacePair{target, primaryVM}})
}

type sandboxEdit struct {
	Action       string `json:"action"`
	Sandbox      string `json:"sandbox"`
	VM           string `json:"vm"`
	ExpectedVM   string `json:"expectedVM"`
	Confirm      bool   `json:"confirm"`
	Confirmation string `json:"confirmation,omitempty"`
}

func validSandboxEdit(a sandboxEdit) bool {
	if !a.Confirm || !sandboxNamePattern.MatchString(a.Sandbox) || a.Sandbox == target {
		return false
	}
	switch a.Action {
	case "create":
		return a.VM == "" && a.ExpectedVM == ""
	case "destroy":
		return a.VM == "" && a.ExpectedVM == "" && a.Confirmation == a.Sandbox
	case "link":
		return vmNamePattern.MatchString(a.VM) && a.VM != primaryVM && a.ExpectedVM == ""
	case "unlink":
		return a.VM == "" && vmNamePattern.MatchString(a.ExpectedVM) && a.ExpectedVM != primaryVM
	}
	return false
}
func decodeSmall(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}
func sandboxEditHandler(w http.ResponseWriter, r *http.Request) {
	var a sandboxEdit
	if !decodeSmall(w, r, &a) || !validSandboxEdit(a) {
		fail(w, 400, "Choose a valid secondary sandbox and confirm the operation. The original workspace is protected.")
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 240*time.Second)
	defer cancel()
	ss, e := readSandboxes(ctx)
	if e != nil {
		fail(w, 502, "Sandbox inventory unavailable")
		return
	}
	s := findSandbox(ss, a.Sandbox)
	if !allIdle(ctx, ss) {
		fail(w, 409, "Finish active tasks in all sandboxes before changing sandbox topology.")
		return
	}
	switch a.Action {
	case "create":
		if s != nil {
			fail(w, 409, "Sandbox already exists")
			return
		}
		if len(ss.Sandboxes) >= 4 {
			fail(w, 409, "This release limits the operator to four tracked sandboxes.")
			return
		}
		_, e = runArgsTimeout(ctx, 210*time.Second, "sandbox", "create", "--name="+a.Sandbox, "--base-tag=v0.0.2", "--pull-policy=missing")
	case "link":
		if !supportedSandbox(s) || s.LinkedVM != "" {
			fail(w, 409, "Choose an unlinked, ready native sandbox")
			return
		}
		vs, err := readVMs(ctx)
		if err != nil {
			fail(w, 502, "VM inventory unavailable")
			return
		}
		v := findVM(vs, a.VM)
		if v == nil || v.Status != "ready" || v.LinkedSandbox != "" || viewerActive(a.VM) {
			fail(w, 409, "Choose a ready, unused registered desktop")
			return
		}
		for _, other := range ss.Sandboxes {
			if other.LinkedVM == a.VM {
				fail(w, 409, "Desktop is already linked")
				return
			}
		}
		_, e = runArgs(ctx, "sandbox", "link", a.Sandbox, a.VM)
	case "destroy":
		if !supportedSandbox(s) || s.LinkedVM != "" {
			fail(w, 409, "Unlink the secondary sandbox first; only ready unlinked sandboxes can be deleted.")
			return
		}
		_, e = runArgsTimeout(ctx, 210*time.Second, "sandbox", "destroy", a.Sandbox)
	case "unlink":
		if !supportedSandbox(s) || s.LinkedVM != a.ExpectedVM || viewerActive(a.ExpectedVM) {
			fail(w, 409, "Binding changed or a viewer is connected. Disconnect the desktop and refresh.")
			return
		}
		// Retain completed history; NOCA handles the actual unlink policy and credentials.
		_, e = runArgs(ctx, "sandbox", "unlink", a.Sandbox)
	}
	if e != nil {
		fail(w, 502, "NOCA operation did not confirm success. Refresh inventory before retrying."+safeCLIError(e.Error()))
		return
	}
	ss, e = readSandboxes(ctx)
	if e != nil {
		fail(w, 502, "Operation returned success but inventory could not be verified. Refresh before retrying.")
		return
	}
	s = findSandbox(ss, a.Sandbox)
	if a.Action == "destroy" {
		if s != nil {
			fail(w, 502, "Sandbox still exists; refresh before retrying.")
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "deleted": a.Sandbox})
		return
	}
	if !supportedSandbox(s) || (a.Action == "link" && s.LinkedVM != a.VM) || (a.Action != "link" && s.LinkedVM != "") {
		fail(w, 502, "Resulting sandbox state was not verified. Refresh before retrying.")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "sandbox": s})
}
func desktopEditHandler(w http.ResponseWriter, r *http.Request) {
	var a struct {
		VM       string `json:"vm"`
		Port     int    `json:"port"`
		Password string `json:"password"`
		Confirm  bool   `json:"confirm"`
	}
	if !decodeSmall(w, r, &a) || !a.Confirm || !vmNamePattern.MatchString(a.VM) || a.VM == primaryVM || !validMapping(desktopMapping{a.Port, a.Password}) {
		fail(w, 400, "Select a secondary registered target and enter a VNC password and local port 15942–15999.")
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	vs, e := readVMs(r.Context())
	if e != nil || findVM(vs, a.VM) == nil {
		fail(w, 409, "Registered target unavailable")
		return
	}
	ss, e := readSandboxes(r.Context())
	if e != nil || !allIdle(r.Context(), ss) || viewerActive(a.VM) {
		fail(w, 409, "Finish tasks and disconnect this desktop before changing its viewer")
		return
	}
	for _, v := range vs.VMs {
		if v.ID != a.VM {
			if m, e := loadMapping(v.ID); e == nil && m.Port == a.Port {
				fail(w, 409, "Local tunnel port is already mapped to another desktop")
				return
			}
		}
	}
	m := desktopMapping{a.Port, a.Password}
	c, e := dialMapping(m)
	if e != nil {
		fail(w, 502, "VNC handshake failed. Verify the trusted local tunnel and password; nothing saved.")
		return
	}
	c.Close()
	if e = saveMapping(a.VM, m); e != nil {
		fail(w, 502, "Could not save private viewer configuration")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": fmt.Sprintf("VNC authentication verified on local port %d. Desktop mapping saved.", m.Port)})
}
