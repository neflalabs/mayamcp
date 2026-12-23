// Package server is the optional, opt-in server glue for the OAuth appliance.
// The primitives in the parent package stay dependency-free; this package
// exposes discovery endpoints and a Bearer-token guard for an MCP endpoint.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/neflalabs/mayamcp/appliance/oauth"
)

type claimsContextKey struct{}

// ClaimsFromContext returns the verified OAuth JWT claims stored by MCP, if any.
func ClaimsFromContext(ctx context.Context) (*oauth.TokenClaims, bool) {
	claims, ok := ctx.Value(claimsContextKey{}).(*oauth.TokenClaims)
	return claims, ok && claims != nil
}

// Config assembles the discovery server from already-built primitives.
type Config struct {
	Issuer       string
	IssuerFunc   func(r *http.Request) string
	ResourcePath string
	JWKSPath     string

	// Optional RFC 8414 / RFC 9728 metadata fields.
	RegistrationPath                  string
	ScopesSupported                   []string
	TokenEndpointAuthMethodsSupported []string

	Key        *oauth.SigningKey
	Handler    *oauth.Handler
	StaticAuth func(r *http.Request) bool
	Logger     *slog.Logger
	Now        func() time.Time
}

// Server publishes metadata/JWKS and guards an MCP endpoint.
type Server struct {
	cfg Config
}

// New validates the glue configuration. A Handler is required so that the
// discovery document never advertises endpoints the application did not wire.
func New(cfg Config) (*Server, error) {
	if (cfg.Issuer == "" && cfg.IssuerFunc == nil) || cfg.Key == nil || cfg.Handler == nil {
		return nil, errors.New("oauth/server: Issuer (or IssuerFunc), Key and Handler are required")
	}
	if cfg.ResourcePath == "" {
		cfg.ResourcePath = "/mcp"
	}
	if cfg.JWKSPath == "" {
		cfg.JWKSPath = "/.well-known/jwks.json"
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Server{cfg: cfg}, nil
}

func (s *Server) issuer(r *http.Request) string {
	if s.cfg.IssuerFunc != nil {
		if iss := strings.TrimRight(s.cfg.IssuerFunc(r), "/"); iss != "" {
			return iss
		}
	}
	return strings.TrimRight(s.cfg.Issuer, "/")
}

// RegisterRoutes adds discovery, JWKS, and login/callback/logout endpoints to
// a caller-owned mux. It never replaces or closes the mux.
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.metadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.protectedResourceMetadata)
	mux.HandleFunc("GET "+s.cfg.JWKSPath, s.jwks)
	mux.HandleFunc("GET /oauth/login", s.cfg.Handler.Login)
	mux.HandleFunc("GET /oauth/callback", s.cfg.Handler.Callback)
	mux.HandleFunc("POST /oauth/logout", s.cfg.Handler.Logout)
}

func (s *Server) protectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	issuer := s.issuer(r)
	body := map[string]any{
		"resource":                 issuer + s.cfg.ResourcePath,
		"authorization_servers":    []string{issuer},
		"bearer_methods_supported": []string{"header"},
	}
	if len(s.cfg.ScopesSupported) > 0 {
		body["scopes_supported"] = s.cfg.ScopesSupported
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) metadata(w http.ResponseWriter, r *http.Request) {
	issuer := s.issuer(r)
	body := map[string]any{
		"issuer":                           issuer,
		"authorization_endpoint":           issuer + "/oauth/authorize",
		"token_endpoint":                   issuer + "/oauth/token",
		"jwks_uri":                         issuer + s.cfg.JWKSPath,
		"response_types_supported":         []string{"code"},
		"code_challenge_methods_supported": []string{"S256"},
		"grant_types_supported":            []string{"authorization_code", "refresh_token"},
		"authorization_response_iss_parameter_supported": true,
	}
	if s.cfg.RegistrationPath != "" {
		body["registration_endpoint"] = issuer + s.cfg.RegistrationPath
	}
	if len(s.cfg.ScopesSupported) > 0 {
		body["scopes_supported"] = s.cfg.ScopesSupported
	}
	if len(s.cfg.TokenEndpointAuthMethodsSupported) > 0 {
		body["token_endpoint_auth_methods_supported"] = s.cfg.TokenEndpointAuthMethodsSupported
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) jwks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"keys": []any{s.cfg.Key.JWK()},
	})
}

// MCP accepts only machine credentials: a browser session cookie is never
// accepted against the tool endpoint, so a leaked cookie cannot be replayed.
func (s *Server) MCP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.StaticAuth != nil && s.cfg.StaticAuth(r) {
			next.ServeHTTP(w, r)
			return
		}
		header := r.Header.Get("Authorization")
		scheme, token, ok := strings.Cut(header, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") {
			s.unauthorized(w)
			return
		}
		token = strings.TrimSpace(token)
		if token == "" {
			s.unauthorized(w)
			return
		}
		claims, err := oauth.VerifyToken(token, s.cfg.Key.Public(), s.issuer(r), s.cfg.Now)
		if err != nil {
			s.unauthorized(w)
			return
		}
		ctx := context.WithValue(r.Context(), claimsContextKey{}, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

func writeJSON(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
