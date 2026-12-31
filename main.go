package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed web
var assets embed.FS

//go:embed VERSION
var buildVersion string

func consolePage() string {
	page, err := assets.ReadFile("web/index.html")
	if err != nil {
		panic(err)
	}
	return strings.ReplaceAll(string(page), "{{SANDRONE_VERSION}}", html.EscapeString(strings.TrimSpace(buildVersion)))
}

var consoleHTML = consolePage()

var target = "desktop"
var address = "127.0.0.1:17890"
var publicHost = "sandrone.example.com"
var trustedProxy = "127.0.0.1"

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
var gate = make(chan struct{}, 1)
var viewers = make(chan struct{}, 2)
var cliPath, secret string
var files http.Handler

func main() {
	if err := configureDeployment(); err != nil {
		log.Fatal(err)
	}
	if len(os.Args) == 3 && os.Args[1] == "--check-oidc" {
		if err := checkOIDCFile(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--check-vnc" {
		c, err := dialDesktop()
		if err != nil {
			log.Fatal(err)
		}
		c.Close()
		fmt.Println("Upstream VNC authentication verified")
		return
	}

	if os.Geteuid() == 0 {
		log.Fatal("do not run as root")
	}
	var err error
	cliPath, err = exec.LookPath("noca")
	if err != nil {
		log.Fatal("noca is not on PATH")
	}
	if os.Getenv("CONSOLE_SECRET_FILE") == "" {
		log.Fatal("CONSOLE_SECRET_FILE must be set")
	}
	raw, err := os.ReadFile(os.Getenv("CONSOLE_SECRET_FILE"))
	if err != nil {
		log.Fatal("cannot read console secret")
	}
	secret = strings.TrimSpace(string(raw))
	decoded, err := hex.DecodeString(secret)
	if err != nil || len(decoded) != 32 {
		log.Fatal("invalid console secret")
	}
	pocket, err = loadOIDC(oidcPath())
	if err != nil {
		log.Print("Pocket ID configuration invalid; local recovery remains available")
		pocket = nil
	}
	sub, err := fs.Sub(assets, "web")
	if err != nil {
		log.Fatal(err)
	}
	files = http.FileServer(http.FS(sub))
	srv := &http.Server{Addr: address, Handler: http.HandlerFunc(serve), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	go runScheduler()
	log.Print("Sandrone listening on ", address)
	log.Fatal(srv.ListenAndServe())
}
func same(a, b string) bool         { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
func originOK(r *http.Request) bool { return r.Header.Get("Origin") == "https://"+publicHost }
func serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self' wss://"+publicHost+"; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || peer != trustedProxy || r.Host != publicHost || r.Header.Get("X-Forwarded-Proto") != "https" {
		http.Error(w, "Invalid host", 403)
		return
	}
	if r.URL.Path == "/integration/v1/review" {
		reviewHandler(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/integration/") {
		integrationHandler(w, r)
		return
	}
	if r.Method == "POST" && !originOK(r) {
		brandedError(w, r, "Invalid request origin. Return to Sandrone and retry.", 403)
		return
	}
	if (r.URL.Path == "/branding/icon" || r.URL.Path == "/branding/wallpaper") && (r.Method == "GET" || r.Method == "HEAD") {
		publicBrand(w, r)
		return
	}
	if r.URL.Path == "/login" && r.Method == "POST" {
		loginLocal(w, r)
		return
	}
	if r.URL.Path == "/auth/pocket-id" && r.Method == "GET" {
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			brandedError(w, r, "Invalid login initiation", 403)
			return
		}
		startOIDC(w, r)
		return
	}
	if r.URL.Path == "/auth/callback" && r.Method == "GET" {
		w.Header().Set("Referrer-Policy", "no-referrer")
		finishOIDC(w, r)
		return
	}
	session, ok := requestSession(r)
	if !ok {
		if r.URL.Path == "/" && r.Method == "GET" {
			showLogin(w)
			return
		}
		brandedError(w, r, "Sign in required", 401)
		return
	}
	if session.Role == "observer" {
		observerHandler(w, r, session)
		return
	}
	if session.Role != "admin" {
		brandedError(w, r, "Invalid session role", 403)
		return
	}
	switch r.URL.Path {
	case "/api/input-upload":
		if r.Method == "POST" {
			uploadInput(w, r)
			return
		}
	case "/api/transfers":
		if r.Method == "GET" {
			transferHistory(w, r)
			return
		}
	case "/api/access":
		if r.Method == "GET" || r.Method == "POST" {
			accessHandler(w, r)
			return
		}
	case "/api/target-health":
		if r.Method == "GET" {
			targetHealth(w, r)
			return
		}
	case "/deployment.js":
		if r.Method == "GET" {
			deploymentJS(w)
			return
		}
	case "/branding-preview":
		if r.Method == "GET" {
			showLogin(w)
			return
		}
	case "/branding-error-preview":
		if r.Method == "GET" {
			brandedError(w, r, "Example error: the requested resource could not be found.", 404)
			return
		}
	case "/api/logout":
		if r.Method == "POST" {
			logoutSession(w, r)
			return
		}
	case "/api/auth-status":
		if r.Method == "GET" {
			authStatus(w, r)
			return
		}
	case "/api/branding":
		if r.Method == "GET" || r.Method == "POST" {
			brandingHandler(w, r)
			return
		}
	case "/api/integration-status":
		if r.Method == "GET" {
			integrationStatus(w)
			return
		}
	case "/api/schedules":
		if r.Method == "GET" || r.Method == "POST" {
			scheduleHandler(w, r)
			return
		}
	case "/api/history-cleanup":
		if r.Method == "GET" || r.Method == "POST" {
			historyHandler(w, r)
			return
		}
	case "/api/task-report":
		if r.Method == "GET" {
			reportHandler(w, r)
			return
		}
	case "/api/agent-records":
		if r.Method == "GET" || r.Method == "POST" {
			agentRecordsHandler(w, r)
			return
		}
	case "/api/targets":
		if r.Method == "GET" {
			targetsHandler(w, r)
			return
		}
	case "/api/sandbox-edit":
		if r.Method == "POST" {
			sandboxEditHandler(w, r)
			return
		}
	case "/api/desktop-edit":
		if r.Method == "POST" {
			desktopEditHandler(w, r)
			return
		}
	case "/api/provider-edit":
		if r.Method == "POST" {
			providerEditHandler(w, r)
			return
		}
	case "/api/model-test":
		if r.Method == "POST" {
			modelTestHandler(w, r)
			return
		}
	case "/api/route-edit":
		if r.Method == "POST" {
			routeEditHandler(w, r)
			return
		}
	case "/api/router-probe":
		if r.Method == "POST" {
			routerProbeHandler(w, r)
			return
		}
	case "/api/management":
		if r.Method == "GET" {
			management(w, r)
			return
		}
	case "/api/activity":
		if r.Method == "GET" {
			activity(w, r)
			return
		}
	case "/api/tasks":
		if r.Method == "GET" {
			readCLI(w, r, "list")
			return
		}
	case "/api/result", "/api/events":
		if r.Method == "GET" {
			id := r.URL.Query().Get("id")
			if !idPattern.MatchString(id) {
				http.Error(w, "Invalid task ID", 400)
				return
			}
			if r.URL.Path == "/api/events" {
				readCLI(w, r, "events", "--task-id", id, "--limit", "30")
			} else {
				readCLI(w, r, "result", "--task-id", id)
			}
			return
		}
	case "/api/action":
		if r.Method == "POST" {
			action(w, r)
			return
		}
	case "/vnc":
		if r.Method == "GET" && originOK(r) {
			vnc(w, r)
			return
		}
	default:
		if r.Method == "GET" || r.Method == "HEAD" {
			name := "web" + r.URL.Path
			if r.URL.Path == "/" {
				http.ServeContent(w, r, "index.html", time.Time{}, strings.NewReader(consoleHTML))
				return
			}
			st, e := fs.Stat(assets, name)
			if e != nil || st.IsDir() {
				brandedError(w, r, "The requested page was not found.", 404)
				return
			}
			files.ServeHTTP(w, r)
			return
		}
	}
	brandedError(w, r, "Method not allowed", 405)
}
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, fmt.Errorf("CLI output limit exceeded")
	}
	return b.Buffer.Write(p)
}
func run(ctx context.Context, verb string, args ...string) ([]byte, error) {
	return runArgs(ctx, append([]string{"task", verb, target}, args...)...)
}
func runArgs(ctx context.Context, args ...string) ([]byte, error) {
	return runArgsTimeout(ctx, 90*time.Second, args...)
}
func runArgsTimeout(ctx context.Context, timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cliPath, args...)
	var out, stderr limitedBuffer
	out.limit = 8 << 20
	stderr.limit = 64 << 10
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("NOCA command failed: %v%s", err, safeCLIError(stderr.String()))
	}
	return out.Bytes(), nil
}
func lock(ctx context.Context) bool {
	select {
	case gate <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}
func readCLI(w http.ResponseWriter, r *http.Request, verb string, args ...string) {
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
		fail(w, 409, "Workspace binding is unavailable or changed. Select a current pair in Sandboxes.")
		return
	}
	raw, err := runFor(r.Context(), pair.Sandbox, verb, args...)
	if err != nil {
		fail(w, 502, err.Error())
		return
	}
	if !json.Valid(raw) {
		fail(w, 502, "NOCA returned unexpected output")
		return
	}
	if verb == "list" {
		if decorated, archiveErr := annotateArchive(raw, pair); archiveErr == nil {
			raw = decorated
		}
		// If archive storage fails, keep all tasks visible and accessible.
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}
func action(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	var a struct {
		Action       string `json:"action"`
		ID           string `json:"id"`
		Query        string `json:"query"`
		Request      string `json:"request"`
		Decision     string `json:"decision"`
		Message      string `json:"message"`
		AutoApprove  bool   `json:"autoApprove"`
		Profile      string `json:"profile"`
		Conversation string `json:"conversation"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil || !idPattern.MatchString(a.ID) {
		fail(w, 400, "Invalid action or task ID")
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 180*time.Second)
	defer cancel()
	pair, err := requestedPair(r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	if !checkPair(ctx, pair) {
		fail(w, 409, "Workspace binding changed or is unavailable. Select a current pair in Sandboxes.")
		return
	}
	base := []string{"--task-id", a.ID}
	switch a.Action {
	case "start":
		if strings.TrimSpace(a.Query) == "" || len(a.Query) > 16000 {
			fail(w, 400, "Enter a task of at most 16000 bytes")
			return
		}
		query, prepErr := prepareAgentTask(ctx, pair, a.ID, a.Query, a.Profile, a.Conversation)
		if prepErr != nil {
			fail(w, 409, prepErr.Error())
			return
		}
		args := append(base, "--query", query)
		if a.AutoApprove {
			args = append(args, "--approve-tools")
		}
		_, err = runFor(ctx, pair.Sandbox, "start", args...)
	case "guide":
		if strings.TrimSpace(a.Message) == "" || len(a.Message) > 16000 {
			fail(w, 400, "Enter guidance of at most 16000 bytes")
			return
		}
		_, err = runFor(ctx, pair.Sandbox, "inject", append(base, "--message", a.Message)...)
	case "resume":
		_, err = runFor(ctx, pair.Sandbox, "start", base...)
	case "pause", "stop":
		_, err = runFor(ctx, pair.Sandbox, a.Action, base...)
	case "respond":
		if !idPattern.MatchString(a.Request) {
			fail(w, 400, "Invalid request ID")
			return
		}
		args := append(base, "--request-id", a.Request)
		if a.Decision == "approve" || a.Decision == "deny" {
			args = append(args, "--decision", a.Decision)
		} else if a.Decision == "" && strings.TrimSpace(a.Message) != "" && len(a.Message) <= 16000 {
			args = append(args, "--message", a.Message)
		} else {
			fail(w, 400, "Invalid response")
			return
		}
		_, err = runFor(ctx, pair.Sandbox, "respond", args...)
		if err == nil {
			_, err = runFor(ctx, pair.Sandbox, "start", base...)
			if err != nil {
				fail(w, 502, "Response recorded; resume failed. Inspect task and click Resume if needed.")
				return
			}
		}
	default:
		fail(w, 400, "Unsupported action")
		return
	}
	if err != nil {
		fail(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func vnc(w http.ResponseWriter, r *http.Request) {
	select {
	case viewers <- struct{}{}:
		defer func() { <-viewers }()
	default:
		http.Error(w, "Viewer limit reached", 429)
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "WebSocket required", 400)
		return
	}
	pair, err := requestedPair(r)
	if err != nil {
		http.Error(w, "Invalid workspace", 400)
		return
	}
	if !lock(r.Context()) {
		return
	}
	if !checkPair(r.Context(), pair) {
		<-gate
		http.Error(w, "Workspace binding unavailable", 409)
		return
	}
	mapping, err := loadMapping(pair.VM)
	if err != nil {
		<-gate
		http.Error(w, "Desktop viewer not configured", 409)
		return
	}
	release := reserveViewer(pair.VM)
	<-gate
	defer release()
	conn, err := dialMapping(mapping)
	if err != nil {
		log.Printf("Desktop connection: %v", err)
		http.Error(w, "Desktop connection unavailable", 502)
		return
	}
	defer conn.Close()
	if _, ok := requestSession(r); !ok {
		brandedError(w, r, "Sign in required", 401)
		return
	}
	u := websocket.Upgrader{HandshakeTimeout: 5 * time.Second, CheckOrigin: originOK, Subprotocols: []string{"binary"}}
	ws, err := u.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(1 << 20)
	reader := &wsStreamReader{ws: ws}
	writer := &wsStreamWriter{ws: ws}
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err = browserHandshake(reader, writer); err != nil {
		return
	}
	_ = ws.SetReadDeadline(time.Time{})
	_ = ws.SetWriteDeadline(time.Time{})
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		buf := make([]byte, 32768)
		for {
			n, e := reader.Read(buf)
			if n > 0 {
				_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
				if writeFull(conn, buf[:n]) != nil {
					return
				}
			}
			if e != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		buf := make([]byte, 32768)
		for {
			n, e := conn.Read(buf)
			if n > 0 {
				_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
				if writeFull(writer, buf[:n]) != nil {
					return
				}
			}
			if e != nil {
				return
			}
		}
	}()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			if _, ok := requestSession(r); !ok {
				return
			}
		}
	}
}

type wsStreamReader struct {
	ws      *websocket.Conn
	current io.Reader
}

func (r *wsStreamReader) Read(p []byte) (int, error) {
	for {
		if r.current == nil {
			kind, reader, err := r.ws.NextReader()
			if err != nil {
				return 0, err
			}
			if kind != websocket.BinaryMessage {
				return 0, fmt.Errorf("binary WebSocket required")
			}
			r.current = reader
		}
		n, err := r.current.Read(p)
		if err == io.EOF {
			r.current = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

type wsStreamWriter struct{ ws *websocket.Conn }

func (w *wsStreamWriter) Write(p []byte) (int, error) {
	if err := w.ws.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}
