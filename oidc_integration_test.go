package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// A real TLS discovery/token/JWKS server exercises the installed OIDC library,
// without connecting to Pocket ID or using any production credentials.
func TestOIDCIntegration(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	sign := func(claims map[string]any) string {
		h := enc([]byte(`{"alg":"RS256","kid":"test-key"}`))
		b, _ := json.Marshal(claims)
		msg := h + "." + enc(b)
		digest := sha256.Sum256([]byte(msg))
		sig, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if e != nil {
			t.Fatal(e)
		}
		return msg + "." + enc(sig)
	}
	var issuer, nonce, challenge string
	var groups []string
	var badNonce, badSignature bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"}, "token_endpoint_auth_methods_supported": []string{"client_secret_basic"}, "response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}})
		case "/jwks":
			json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "test-key", "alg": "RS256", "use": "sig", "n": enc(key.N.Bytes()), "e": enc(big.NewInt(int64(key.E)).Bytes())}}})
		case "/token":
			user, pass, ok := r.BasicAuth()
			if r.ParseForm() != nil || !ok || user != "client" || pass != "test-secret" || r.Form.Get("code") != "test-code" || r.Form.Get("redirect_uri") != callbackURL {
				http.Error(w, "bad token exchange", 400)
				return
			}
			digest := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if enc(digest[:]) != challenge {
				http.Error(w, "bad PKCE", 400)
				return
			}
			n := nonce
			if badNonce {
				n = "different"
			}
			token := sign(map[string]any{"iss": issuer, "sub": "test-user", "aud": "client", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": n, "groups": groups, "preferred_username": "test-operator"})
			if badSignature {
				token += "A"
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "test-access-token", "token_type": "Bearer", "id_token": token, "expires_in": 3600})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	issuer = srv.URL
	oldHTTP, oldPocket := oidcHTTP, pocket
	defer func() { oidcHTTP, pocket = oldHTTP, oldPocket }()
	oidcHTTP = srv.Client()
	oidcHTTP.Timeout = 5 * time.Second
	pocket = &oidcSettings{issuer, "client", "test-secret", "operators"}
	for _, tt := range []struct {
		name                   string
		groups                 []string
		badNonce, badSignature bool
		want                   int
	}{{"authorized", []string{"operators"}, false, false, 303}, {"wrong group", []string{"other"}, false, false, 403}, {"missing groups", nil, false, false, 403}, {"wrong nonce", []string{"operators"}, true, false, 401}, {"bad signature", []string{"operators"}, false, true, 401}} {
		t.Run(tt.name, func(t *testing.T) {
			groups, badNonce, badSignature = tt.groups, tt.badNonce, tt.badSignature
			start := httptest.NewRequest("GET", "https://"+publicHost+"/auth/pocket-id", nil)
			start.RemoteAddr = trustedProxy + ":1234"
			start.Header.Set("Origin", "https://"+publicHost)
			start.Header.Set("X-Forwarded-Proto", "https")
			w := httptest.NewRecorder()
			serve(w, start)
			if w.Code != 303 {
				t.Fatal("start", w.Code, w.Body.String())
			}
			u, e := url.Parse(w.Header().Get("Location"))
			if e != nil {
				t.Fatal(e)
			}
			q := u.Query()
			nonce = q.Get("nonce")
			challenge = q.Get("code_challenge")
			state := q.Get("state")
			if q.Get("code_challenge_method") != "S256" || nonce == "" || challenge == "" || state == "" {
				t.Fatal("missing security parameters")
			}
			cb := httptest.NewRequest("GET", "https://"+publicHost+"/auth/callback?state="+url.QueryEscape(state)+"&code=test-code", nil)
			cb.RemoteAddr = trustedProxy + ":1234"
			cb.Header.Set("X-Forwarded-Proto", "https")
			for _, c := range w.Result().Cookies() {
				cb.AddCookie(c)
			}
			w = httptest.NewRecorder()
			serve(w, cb)
			if w.Code != tt.want {
				t.Fatal("callback", w.Code, w.Body.String())
			}
			for _, c := range w.Result().Cookies() {
				if c.Name == sessionCookie && c.Value != "" {
					defer removeSession(c.Value)
					s, ok := validSession(c.Value)
					if tt.want != 303 || !ok || s.User != "test-operator" || !c.Secure || !c.HttpOnly {
						t.Fatal("invalid authenticated session")
					}
				}
			}
			w = httptest.NewRecorder()
			serve(w, cb)
			if w.Code != 401 {
				t.Fatal("callback replay accepted", w.Code)
			}
		})
	}
}
