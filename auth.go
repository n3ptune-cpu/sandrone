package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const sessionCookie = "__Host-sandrone_session"
const flowCookie = "__Host-sandrone_oidc"

var callbackURL = "https://" + publicHost + "/auth/callback"

type oidcSettings struct {
	Issuer       string `json:"issuer"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Group        string `json:"allowed_group"`
}

var pocket *oidcSettings
var authMu sync.Mutex
var loginSessions = map[string]loginSession{}
var loginFlows = map[string]loginFlow{}

type loginSession struct {
	Method, User string
	Until        time.Time
	Role         string
	Pair         workspacePair
	Groups       []string
}
type loginFlow struct {
	Nonce, Verifier string
	Until           time.Time
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func authCookie(w http.ResponseWriter, name, value string, ttl int, lax bool) {
	mode := http.SameSiteStrictMode
	if lax {
		mode = http.SameSiteLaxMode
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: mode, MaxAge: ttl})
}
func sessionID(r *http.Request) string {
	c, e := r.Cookie(sessionCookie)
	if e != nil {
		return ""
	}
	return c.Value
}
func validSession(id string) (loginSession, bool) {
	authMu.Lock()
	defer authMu.Unlock()
	s, ok := loginSessions[id]
	if !ok || !time.Now().Before(s.Until) {
		delete(loginSessions, id)
		return loginSession{}, false
	}
	return s, true
}
func requestSession(r *http.Request) (loginSession, bool) { return validSession(sessionID(r)) }
func removeSession(id string)                             { authMu.Lock(); defer authMu.Unlock(); delete(loginSessions, id) }
func issueSession(w http.ResponseWriter, r *http.Request, s loginSession) error {
	if !time.Now().Before(s.Until) {
		return errors.New("expired login")
	}
	id, e := randomToken()
	if e != nil {
		return e
	}
	authMu.Lock()
	defer authMu.Unlock()
	for k, v := range loginSessions {
		if !time.Now().Before(v.Until) {
			delete(loginSessions, k)
		}
	}
	delete(loginSessions, sessionID(r))
	if len(loginSessions) >= 256 {
		return errors.New("session limit")
	}
	loginSessions[id] = s
	authCookie(w, sessionCookie, id, int(time.Until(s.Until).Seconds()), true)
	return nil
}
func httpsURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" && u.RawQuery == "" && !strings.ContainsAny(raw, "\r\n\t ")
}
func validOIDC(c oidcSettings) bool {
	return httpsURL(c.Issuer) && !strings.HasSuffix(c.Issuer, "/") && len(c.Issuer) <= 512 && cleanAuthText(c.ClientID, 512) && cleanAuthText(c.ClientSecret, 4096) && cleanAuthText(c.Group, 256)
}
func cleanAuthText(v string, n int) bool {
	return len(v) > 0 && len(v) <= n && strings.TrimSpace(v) == v && !strings.ContainsAny(v, "\x00\r\n")
}
func loadOIDC(path string) (*oidcSettings, error) {
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 8192 {
		return nil, errors.New("invalid private OIDC configuration")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, errors.New("cannot read OIDC configuration")
	}
	defer clear(b)
	var c oidcSettings
	if json.Unmarshal(b, &c) != nil || !validOIDC(c) {
		return nil, errors.New("invalid OIDC configuration")
	}
	return &c, nil
}
func oidcPath() string { return filepath.Join(configDir(), "pocket-id.json") }

var oidcHTTP = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func discoverOIDC(ctx context.Context, c *oidcSettings) (*oidc.Provider, *oauth2.Config, error) {
	p, e := oidc.NewProvider(oidc.ClientContext(ctx, oidcHTTP), c.Issuer)
	if e != nil {
		return nil, nil, errors.New("Pocket ID discovery failed")
	}
	ep := p.Endpoint()
	var metadata struct {
		JWKS string `json:"jwks_uri"`
	}
	if p.Claims(&metadata) != nil || !httpsURL(ep.AuthURL) || !httpsURL(ep.TokenURL) || !httpsURL(metadata.JWKS) {
		return nil, nil, errors.New("OIDC endpoints must use HTTPS")
	}
	ep.AuthStyle = oauth2.AuthStyleInHeader
	return p, &oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, Endpoint: ep, RedirectURL: callbackURL, Scopes: []string{oidc.ScopeOpenID, "profile", "groups"}}, nil
}
func groupAllowed(groups []string, want string) bool {
	if want == "" {
		return false
	}
	for _, g := range groups {
		if g == want {
			return true
		}
	}
	return false
}
func startOIDC(w http.ResponseWriter, r *http.Request) {
	if pocket == nil {
		brandedError(w, r, "Pocket ID not configured", 404)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	_, cfg, e := discoverOIDC(ctx, pocket)
	if e != nil {
		brandedError(w, r, e.Error(), 502)
		return
	}
	state, e := randomToken()
	if e != nil {
		brandedError(w, r, "Cannot start login", 500)
		return
	}
	nonce, e := randomToken()
	if e != nil {
		brandedError(w, r, "Cannot start login", 500)
		return
	}
	verifier, e := randomToken()
	if e != nil {
		brandedError(w, r, "Cannot start login", 500)
		return
	}
	authMu.Lock()
	for k, v := range loginFlows {
		if !time.Now().Before(v.Until) {
			delete(loginFlows, k)
		}
	}
	if c, e := r.Cookie(flowCookie); e == nil {
		delete(loginFlows, c.Value)
	}
	if len(loginFlows) >= 128 {
		authMu.Unlock()
		brandedError(w, r, "Too many pending logins", 429)
		return
	}
	loginFlows[state] = loginFlow{nonce, verifier, time.Now().Add(5 * time.Minute)}
	authMu.Unlock()
	authCookie(w, flowCookie, state, 300, true)
	http.Redirect(w, r, cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce)), 303)
}
func consumeFlow(r *http.Request) (loginFlow, bool) {
	q := r.URL.Query()
	c, e := r.Cookie(flowCookie)
	if e != nil || len(q["state"]) != 1 || !same(c.Value, q.Get("state")) || c.Value == "" {
		return loginFlow{}, false
	}
	authMu.Lock()
	defer authMu.Unlock()
	f, ok := loginFlows[c.Value]
	delete(loginFlows, c.Value)
	return f, ok && time.Now().Before(f.Until)
}
func finishOIDC(w http.ResponseWriter, r *http.Request) {
	f, ok := consumeFlow(r)
	authCookie(w, flowCookie, "", -1, true)
	q := r.URL.Query()
	if pocket == nil || !ok || q.Get("error") != "" || len(q["code"]) != 1 || q.Get("code") == "" {
		brandedError(w, r, "Pocket ID login expired or denied. Return to Sandrone and retry.", 401)
		return
	}
	if len(q["iss"]) > 1 || (q.Get("iss") != "" && q.Get("iss") != pocket.Issuer) {
		brandedError(w, r, "Invalid issuer", 401)
		return
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(r.Context(), oidcHTTP), 35*time.Second)
	defer cancel()
	p, cfg, e := discoverOIDC(ctx, pocket)
	if e != nil {
		brandedError(w, r, "Pocket ID unavailable", 502)
		return
	}
	tok, e := cfg.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(f.Verifier))
	if e != nil {
		brandedError(w, r, "Pocket ID code exchange failed", 401)
		return
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		brandedError(w, r, "Missing ID token", 401)
		return
	}
	id, e := p.Verifier(&oidc.Config{ClientID: pocket.ClientID}).Verify(ctx, raw)
	if e != nil || id == nil || id.Subject == "" || !same(id.Nonce, f.Nonce) {
		brandedError(w, r, "Invalid ID token", 401)
		return
	}
	var claims struct {
		Groups   []string `json:"groups"`
		Username string   `json:"preferred_username"`
		AZP      string   `json:"azp"`
	}
	if id.Claims(&claims) != nil || (claims.AZP != "" && claims.AZP != pocket.ClientID) || (len(id.Audience) > 1 && claims.AZP != pocket.ClientID) {
		brandedError(w, r, "This account is not authorized for Sandrone. Verify the allowed group and groups scope.", 403)
		return
	}
	settings, accessErr := loadObserverSettings()
	// Keep the existing administrator group working even if optional observer configuration is invalid.
	if accessErr != nil {
		settings = observerSettings{}
	}
	role, pair := chooseAccess(claims.Groups, pocket.Group, settings)
	if role == "" {
		brandedError(w, r, "This account is not authorized for Sandrone. Verify the allowed group and groups scope.", 403)
		return
	}
	if id.AccessTokenHash != "" && id.VerifyAccessToken(tok.AccessToken) != nil {
		brandedError(w, r, "Invalid access token binding", 401)
		return
	}
	user := claims.Username
	if !cleanAuthText(user, 256) {
		user = id.Subject
	}
	until := time.Now().Add(time.Hour)
	if id.Expiry.Before(until) {
		until = id.Expiry
	}
	if issueSession(w, r, loginSession{Method: "Pocket ID", User: user, Until: until, Role: role, Pair: pair, Groups: claims.Groups}) != nil {
		brandedError(w, r, "Cannot create session", 503)
		return
	}
	http.Redirect(w, r, "/", 303)
}

func showLogin(w http.ResponseWriter) { showBrandedLogin(w) }
func loginLocal(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil || secret == "" || !same(r.PostForm.Get("password"), secret) {
		brandedError(w, r, "Invalid console password", 401)
		return
	}
	if issueSession(w, r, loginSession{Method: "Local password", User: "Local operator", Until: time.Now().Add(12 * time.Hour), Role: "admin"}) != nil {
		brandedError(w, r, "Cannot create session", 503)
		return
	}
	http.Redirect(w, r, "/", 303)
}
func authStatus(w http.ResponseWriter, r *http.Request) {
	s, _ := requestSession(r)
	out := map[string]any{"role": s.Role, "method": s.Method, "user": s.User, "expires_at": s.Until, "pocket_id": pocket != nil, "callback": callbackURL}
	if pocket != nil {
		out["issuer"] = pocket.Issuer
		out["allowed_group"] = pocket.Group
	}
	writeJSON(w, 200, out)
}
func logoutSession(w http.ResponseWriter, r *http.Request) {
	removeSession(sessionID(r))
	authCookie(w, sessionCookie, "", -1, true)
	authCookie(w, "nsx_console", "", -1, false)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func checkOIDCFile(path string) error {
	c, e := loadOIDC(path)
	if e != nil {
		return e
	}
	if c == nil {
		return errors.New("missing OIDC configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, _, e = discoverOIDC(ctx, c)
	if e != nil {
		return e
	}
	_, _ = fmt.Fprintln(os.Stdout, "Pocket ID discovery verified (client authorization is checked at sign-in)")
	return nil
}
