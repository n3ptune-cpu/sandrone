package main

import (
	"bytes"
	"fmt"
	"html/template"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const brandLimit = 900 << 10 // below the existing Nginx 1 MiB body limit
func brandPath(kind string) (string, bool) {
	switch kind {
	case "wallpaper":
		return filepath.Join(configDir(), "branding-wallpaper.jpg"), true
	case "icon":
		return filepath.Join(configDir(), "branding-icon.png"), true
	}
	return "", false
}
func readBrand(kind string) ([]byte, bool) {
	p, ok := brandPath(kind)
	if !ok {
		return nil, false
	}
	st, e := os.Lstat(p)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 4<<20 {
		return nil, false
	}
	b, e := os.ReadFile(p)
	return b, e == nil && len(b) > 0
}

const defaultIcon = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><rect width="64" height="64" fill="#ededed"/><path fill="#090909" d="M16 19h32v7H24v4h24v15H16v-7h24v-4H16z"/></svg>`

func publicBrand(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimPrefix(r.URL.Path, "/branding/")
	if kind != "icon" && kind != "wallpaper" {
		http.NotFound(w, r)
		return
	}
	b, ok := readBrand(kind)
	if !ok {
		if kind == "wallpaper" {
			w.WriteHeader(204)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, defaultIcon)
		return
	}
	if kind == "icon" {
		w.Header().Set("Content-Type", "image/png")
	} else {
		w.Header().Set("Content-Type", "image/jpeg")
	}
	if r.Method == "GET" {
		_, _ = w.Write(b)
	}
}
func sanitizeBrand(raw []byte, kind string) ([]byte, error) {
	c, format, e := image.DecodeConfig(bytes.NewReader(raw))
	if e != nil || (format != "png" && format != "jpeg") || c.Width < 1 || c.Height < 1 || c.Width > 4096 || c.Height > 4096 || int64(c.Width)*int64(c.Height) > 8_500_000 {
		return nil, fmt.Errorf("Choose a PNG or JPEG up to 4096 pixels per side and 8.5 megapixels")
	}
	if kind == "icon" && (c.Width > 512 || c.Height > 512) {
		return nil, fmt.Errorf("Icon must fit within 512 × 512 pixels")
	}
	im, _, e := image.Decode(bytes.NewReader(raw))
	if e != nil {
		return nil, fmt.Errorf("Cannot decode image")
	}
	var out bytes.Buffer
	if kind == "icon" {
		e = png.Encode(&out, im)
	} else {
		e = jpeg.Encode(&out, im, &jpeg.Options{Quality: 86})
	}
	if e != nil || out.Len() > 4<<20 {
		return nil, fmt.Errorf("Image could not be stored")
	}
	return out.Bytes(), nil
}
func brandingHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		_, a := readBrand("wallpaper")
		_, b := readBrand("icon")
		writeJSON(w, 200, map[string]bool{"wallpaper": a, "icon": b})
		return
	}
	kind := r.URL.Query().Get("kind")
	p, ok := brandPath(kind)
	if !ok {
		fail(w, 400, "Unknown branding asset")
		return
	}
	if r.URL.Query().Get("reset") == "1" {
		if e := os.Remove(p); e != nil && !os.IsNotExist(e) {
			fail(w, 500, "Cannot reset branding")
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, brandLimit)
	raw, e := io.ReadAll(r.Body)
	if e != nil {
		fail(w, 413, "Image exceeds upload limit")
		return
	}
	b, e := sanitizeBrand(raw, kind)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	f, e := os.CreateTemp(configDir(), ".brand-")
	if e != nil {
		fail(w, 500, "Cannot save branding")
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	if e == nil {
		e = f.Close()
	}
	if e == nil {
		e = os.Rename(f.Name(), p)
	}
	if e != nil {
		fail(w, 500, "Cannot save branding")
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

const authStyle = `html,body{margin:0;min-height:100%;font:14px system-ui,-apple-system,"Segoe UI",sans-serif;color:#ededed;background:#000}*{box-sizing:border-box}.login{min-height:100vh;min-height:100dvh;display:flex;flex-direction:column;background:#000 url('/branding/wallpaper') center/cover no-repeat}.login-strip{margin-top:auto;display:grid;grid-template-columns:36px minmax(150px,auto) minmax(0,1fr) minmax(220px,auto);align-items:center;gap:16px;padding:18px max(24px,calc(50vw - 600px)) max(18px,env(safe-area-inset-bottom));border-top:1px solid #ffffff20;background:rgba(0,0,0,.78);backdrop-filter:blur(14px) saturate(1.1)}.logo{width:36px;height:36px;object-fit:contain}h1{font-size:20px;margin:0;font-weight:600}p{margin:4px 0;color:#d6d6d6;line-height:1.5}.note,small,label{color:#aaa;font-size:12px}.actions{display:grid;gap:8px}.btn,input{font:inherit;padding:10px 14px;border:1px solid #333;border-radius:0;color:#ededed;background:#111;width:100%}.btn{display:block;text-align:center;text-decoration:none;cursor:pointer;font-weight:600}.primary{background:#ededed;border-color:#ededed;color:#000}form{display:grid;gap:8px}details summary{cursor:pointer;color:#bbb;text-align:right;font-size:12px}details[open] summary{margin-bottom:8px}.error-code{color:#ff5d6c;font-size:12px;font-weight:600;letter-spacing:.06em}.message{overflow-wrap:anywhere}.btn:focus-visible,input:focus-visible{outline:2px solid #7aa2ff;outline-offset:2px}@media(max-width:760px){.login-strip{grid-template-columns:36px 1fr;padding:16px;gap:12px}.message,.actions{grid-column:1/-1}.actions{width:100%}}`

var brandedPage = template.Must(template.New("auth").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Sandrone{{if .Error}} · {{.Code}}{{end}}</title><link rel="icon" href="/branding/icon"><style>` + authStyle + `</style></head><body><main class="login"><section class="login-strip"><img class="logo" src="/branding/icon" alt=""><h1>Sandrone</h1>{{if .Error}}<div class="message"><div class="error-code">HTTP {{.Code}} · {{.Title}}</div><p>{{.Error}}</p><small>Return to the console or try signing in again.</small></div><div class="actions"><a class="btn primary" href="/">Return to Sandrone</a></div>{{else}}<div class="message"><p>Agent infrastructure</p><small>Sign in to manage your autonomous agents.</small></div><div class="actions">{{if .Pocket}}<a class="btn primary" href="/auth/pocket-id">Sign in with Pocket ID</a><details><summary>Local recovery access</summary>{{end}}<form method="post" action="/login"><label for="password">Console password</label><input id="password" name="password" type="password" autocomplete="current-password" required><button class="btn{{if not .Pocket}} primary{{end}}">Sign in locally</button></form>{{if .Pocket}}</details>{{end}}</div>{{end}}</section></main></body></html>`))

func brandedError(w http.ResponseWriter, r *http.Request, msg string, code int) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/integration/") {
		fail(w, code, msg)
		return
	}
	if r.URL.Path == "/vnc" {
		http.Error(w, msg, code)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(code)
	_ = brandedPage.Execute(w, map[string]any{"Error": msg, "Title": http.StatusText(code), "Code": code})
}
func showBrandedLogin(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = brandedPage.Execute(w, map[string]bool{"Pocket": pocket != nil})
}
