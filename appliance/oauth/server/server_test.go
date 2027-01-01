package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/neflalabs/mayamcp/appliance/oauth"
)

const testIssuer = "https://mcp.example"

type testVerifier struct{}

func (testVerifier) Verify(context.Context, string) (oauth.Session, error) {
	return oauth.Session{}, nil
}

func testServer(t *testing.T) (*Server, *oauth.SigningKey) {
	t.Helper()
	key, err := oauth.GenerateSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	handler, err := oauth.New(oauth.Config{
		ClientID:    "client-1",
		AuthURL:     "https://provider.example/authorize",
		RedirectURL: testIssuer + "/oauth/callback",
		Cookie: oauth.CookieOptions{
			Name: "app_session",
			Key:  bytes.Repeat([]byte("k"), 32),
		},
		Exchange: func(context.Context, string, string) (oauth.Session, error) {
			return oauth.Session{Subject: "test-user", ExpiresAt: time.Now().Add(time.Hour)}, nil
		},
	}, testVerifier{}, oauth.NewMemoryStore(), nil)
	if err != nil {
		t.Fatalf("oauth.New: %v", err)
	}
	cfg := Config{
		Issuer:  testIssuer,
		Key:     key,
		Handler: handler,
		Logger:  slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		Now:     func() time.Time { return time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) },
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s, key
}

func TestNewRejectsIncompleteConfig(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Error("empty config was accepted")
	}
	key, _ := oauth.GenerateSigningKey()
	if _, err := New(Config{Issuer: testIssuer, Key: key}); err == nil {
		t.Error("config without Handler was accepted")
	}
}

func TestWellKnownMetadataAndJWKS(t *testing.T) {
	s, key := testServer(t)
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("metadata code = %d", rec.Code)
	}
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta["issuer"] != testIssuer || meta["jwks_uri"] == "" {
		t.Errorf("metadata = %+v", meta)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("protected resource metadata code = %d", rec.Code)
	}
	var prm map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &prm); err != nil {
		t.Fatal(err)
	}
	if prm["resource"] != testIssuer+"/mcp" {
		t.Errorf("protected resource = %+v", prm)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/jwks.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("jwks code = %d", rec.Code)
	}
	var jwks struct {
		Keys []struct {
			KID string `json:"kid"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &jwks); err != nil {
		t.Fatal(err)
	}
	if len(jwks.Keys) != 1 || jwks.Keys[0].KID != key.KeyID() {
		t.Errorf("jwks = %+v, want kid %q", jwks, key.KeyID())
	}
}

func TestMCPAcceptsBearerRejectsSessionCookie(t *testing.T) {
	s, key := testServer(t)
	called := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { called++; w.WriteHeader(http.StatusOK) })
	handler := s.MCP(next)

	token, err := key.IssueToken(oauth.TokenClaims{
		Issuer:   testIssuer,
		Subject:  "user-1",
		Audience: testIssuer + "/mcp",
		Now:      func() time.Time { return time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || called != 1 {
		t.Errorf("bearer request: code=%d called=%d", rec.Code, called)
	}

	// A browser session cookie must never authenticate /mcp.
	req = httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.AddCookie(&http.Cookie{Name: "app_session", Value: "anything"})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || called != 1 {
		t.Errorf("session cookie: code=%d called=%d", rec.Code, called)
	}

	req = httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer bad.token.value")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || called != 1 {
		t.Errorf("bad bearer: code=%d called=%d", rec.Code, called)
	}
}

func TestMCPStaticAuthAndClaimsFromContext(t *testing.T) {
	s, key := testServer(t)
	s.cfg.StaticAuth = func(r *http.Request) bool {
		return r.Header.Get("X-API-Key") == "static-secret"
	}
	var gotSID string
	handler := s.MCP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if claims, ok := ClaimsFromContext(r.Context()); ok {
			gotSID = claims.SessionID
		}
		w.WriteHeader(http.StatusOK)
	}))

	// Static API key bypasses JWT check.
	req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Header.Set("X-API-Key", "static-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("static key code = %d, want 200", rec.Code)
	}

	// JWT attaches claims (including sid) to context.
	token, err := key.IssueToken(oauth.TokenClaims{
		Issuer:    testIssuer,
		Subject:   "user-1",
		Audience:  testIssuer + "/mcp",
		SessionID: "tok-9999",
		Now:       func() time.Time { return time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || gotSID != "tok-9999" {
		t.Errorf("jwt context: code=%d sid=%q", rec.Code, gotSID)
	}
}

func TestDynamicIssuerAndOptionalMetadata(t *testing.T) {
	key, err := oauth.GenerateSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	handler, err := oauth.New(oauth.Config{
		ClientID:    "client-1",
		AuthURL:     "https://provider.example/authorize",
		RedirectURL: testIssuer + "/oauth/callback",
		Cookie: oauth.CookieOptions{
			Name: "app_session",
			Key:  bytes.Repeat([]byte("k"), 32),
		},
		Exchange: func(context.Context, string, string) (oauth.Session, error) {
			return oauth.Session{Subject: "test-user", ExpiresAt: time.Now().Add(time.Hour)}, nil
		},
	}, testVerifier{}, oauth.NewMemoryStore(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fixedNow := func() time.Time { return time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) }
	s, err := New(Config{
		IssuerFunc: func(r *http.Request) string {
			return "https://" + r.Host
		},
		JWKSPath:                          "/oauth/jwks.json",
		RegistrationPath:                  "/oauth/register",
		ScopesSupported:                   []string{"mcp"},
		TokenEndpointAuthMethodsSupported: []string{"none"},
		Key:                               key,
		Handler:                           handler,
		Now:                               fixedNow,
	})
	if err != nil {
		t.Fatalf("New with IssuerFunc: %v", err)
	}
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	req.Host = "dyn.example"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("metadata code = %d", rec.Code)
	}
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta["issuer"] != "https://dyn.example" {
		t.Errorf("issuer = %v, want https://dyn.example", meta["issuer"])
	}
	if meta["jwks_uri"] != "https://dyn.example/oauth/jwks.json" {
		t.Errorf("jwks_uri = %v", meta["jwks_uri"])
	}
	if meta["registration_endpoint"] != "https://dyn.example/oauth/register" {
		t.Errorf("registration_endpoint = %v", meta["registration_endpoint"])
	}
	scopes, ok := meta["scopes_supported"].([]any)
	if !ok || len(scopes) != 1 || scopes[0] != "mcp" {
		t.Errorf("scopes_supported = %v", meta["scopes_supported"])
	}
	authMethods, ok := meta["token_endpoint_auth_methods_supported"].([]any)
	if !ok || len(authMethods) != 1 || authMethods[0] != "none" {
		t.Errorf("token_endpoint_auth_methods_supported = %v", meta["token_endpoint_auth_methods_supported"])
	}

	// Protected resource metadata also uses dynamic issuer and scopes_supported.
	req = httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil)
	req.Host = "dyn.example"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var prm map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &prm); err != nil {
		t.Fatal(err)
	}
	if prm["resource"] != "https://dyn.example/mcp" {
		t.Errorf("resource = %v", prm["resource"])
	}
	prmScopes, ok := prm["scopes_supported"].([]any)
	if !ok || len(prmScopes) != 1 || prmScopes[0] != "mcp" {
		t.Errorf("prm scopes_supported = %v", prm["scopes_supported"])
	}

	// Custom JWKS path is mounted and serves the key.
	req = httptest.NewRequest(http.MethodGet, "/oauth/jwks.json", nil)
	req.Host = "dyn.example"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("custom jwks code = %d", rec.Code)
	}

	// MCP middleware verifies against IssuerFunc.
	tok, err := key.IssueToken(oauth.TokenClaims{
		Issuer:   "https://dyn.example",
		Subject:  "user-1",
		Audience: "https://dyn.example/mcp",
		Now:      fixedNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	mcpHandler := s.MCP(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req = httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Host = "dyn.example"
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	mcpHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("mcp dynamic issuer code = %d, want 200", rec.Code)
	}
}
