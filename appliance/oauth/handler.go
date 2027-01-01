package oauth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Session is the authenticated identity produced by Exchange.
type Session struct {
	Subject   string
	ExpiresAt time.Time
	Extra     map[string]string
}

// Config configures the optional HTTP handler. Provider-specific work is
// supplied through Exchange; this module never hardcodes a provider or
// credentials.
type Config struct {
	Issuer        string
	ClientID      string
	ClientSecret  string
	AuthURL       string
	TokenURL      string
	RedirectURL   string
	PostLoginURL  string // optional post-callback redirect target; defaults to RedirectURL
	PostLogoutURL string // optional post-logout redirect target; defaults to PostLoginURL or RedirectURL
	Scopes        []string
	StateTTL      time.Duration
	Cookie        CookieOptions
	Exchange      func(ctx context.Context, code, verifier string) (Session, error)
	Now           func() time.Time
}

// Verifier confirms that a session subject is still valid. It is intentionally
// separate from Exchange so a consumer can revoke sessions centrally.
type Verifier interface {
	Verify(ctx context.Context, subject string) (Session, error)
}

// Handler owns the login/callback/logout flow and can wrap any http.Handler.
type Handler struct {
	cfg      Config
	verifier Verifier
	store    Store
	logger   *slog.Logger
}

// New validates configuration and returns a ready Handler.
func New(cfg Config, verifier Verifier, st Store, logger *slog.Logger) (*Handler, error) {
	if verifier == nil {
		return nil, errors.New("oauth: Verifier is required")
	}
	if st == nil {
		return nil, errors.New("oauth: Store is required")
	}
	if cfg.ClientID == "" || cfg.AuthURL == "" || cfg.RedirectURL == "" {
		return nil, errors.New("oauth: ClientID, AuthURL and RedirectURL are required")
	}
	if cfg.Cookie.Name == "" || len(cfg.Cookie.Key) < 16 {
		return nil, errors.New("oauth: Cookie.Name and a 16-byte Cookie.Key are required")
	}
	if cfg.Exchange == nil {
		return nil, errors.New("oauth: Exchange callback is required")
	}
	if cfg.StateTTL <= 0 {
		cfg.StateTTL = defaultTTL
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Handler{cfg: cfg, verifier: verifier, store: st, logger: logger}, nil
}

func (h *Handler) stateCookieName() string {
	return h.cfg.Cookie.Name + "_state"
}

func (h *Handler) clearStateCookie(w http.ResponseWriter) {
	sameSite := h.cfg.Cookie.SameSite
	if sameSite == 0 {
		sameSite = http.SameSiteLaxMode
	}
	http.SetCookie(w, &http.Cookie{
		Name:     h.stateCookieName(),
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   h.cfg.Cookie.Secure,
		SameSite: sameSite,
		MaxAge:   -1,
	})
}

// Login stores a single-use state with its PKCE verifier and redirects to the
// configured authorization endpoint.
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	state, err := NewState(h.cfg.Now)
	if err != nil {
		http.Error(w, "oauth: state error", http.StatusInternalServerError)
		return
	}
	verifier, challenge, err := NewPKCE()
	if err != nil {
		http.Error(w, "oauth: PKCE error", http.StatusInternalServerError)
		return
	}
	if err := h.store.SaveState(ctx, "state:"+state, []byte(verifier), h.cfg.StateTTL); err != nil {
		http.Error(w, "oauth: storage error", http.StatusInternalServerError)
		return
	}
	stateOpts := h.cfg.Cookie
	stateOpts.TTL = h.cfg.StateTTL
	raw, err := SignCookie(h.stateCookieName(), []byte(state), h.cfg.Cookie.Key, stateOpts)
	if err != nil {
		http.Error(w, "oauth: cookie error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, NewSessionCookie(h.stateCookieName(), raw, stateOpts))

	target, err := url.Parse(h.cfg.AuthURL)
	if err != nil {
		http.Error(w, "oauth: invalid AuthURL", http.StatusInternalServerError)
		return
	}
	q := target.Query()
	q.Set("response_type", "code")
	q.Set("client_id", h.cfg.ClientID)
	q.Set("redirect_uri", h.cfg.RedirectURL)
	q.Set("scope", strings.Join(h.cfg.Scopes, " "))
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	target.RawQuery = q.Encode()
	h.logger.Info("auth: login ✓")
	http.Redirect(w, r, target.String(), http.StatusFound)
}

// Callback validates state, exchanges the code through Config.Exchange, and
// sets a signed session cookie. Nothing sensitive is logged.
func (h *Handler) Callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	if oauthErr := r.URL.Query().Get("error"); oauthErr != "" {
		h.clearStateCookie(w)
		http.Error(w, "oauth: authorization failed", http.StatusBadRequest)
		return
	}
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" {
		http.Error(w, "oauth: missing authorization code", http.StatusBadRequest)
		return
	}
	cookie, err := r.Cookie(h.stateCookieName())
	if err != nil {
		http.Error(w, "oauth: missing state cookie", http.StatusBadRequest)
		return
	}
	cookieState, err := VerifyCookie(h.stateCookieName(), cookie.Value, h.cfg.Cookie.Key, h.cfg.StateTTL, h.cfg.Now)
	if err != nil {
		http.Error(w, "oauth: invalid state cookie", http.StatusBadRequest)
		return
	}
	if err := VerifyState(string(cookieState), state, h.cfg.StateTTL, h.cfg.Now); err != nil {
		http.Error(w, "oauth: invalid or expired state", http.StatusBadRequest)
		return
	}
	verifier, ok, err := h.store.ConsumeState(ctx, "state:"+state)
	if err != nil || !ok {
		http.Error(w, "oauth: state already used", http.StatusBadRequest)
		return
	}
	h.clearStateCookie(w)
	session, err := h.cfg.Exchange(ctx, code, string(verifier))
	if err != nil {
		http.Error(w, "oauth: token exchange failed", http.StatusBadGateway)
		return
	}

	value := session.Subject + "|" + strconv.FormatInt(session.ExpiresAt.Unix(), 10)
	raw, err := SignCookie(h.cfg.Cookie.Name, []byte(value), h.cfg.Cookie.Key, h.cfg.Cookie)
	if err != nil {
		http.Error(w, "oauth: cookie error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, NewSessionCookie(h.cfg.Cookie.Name, raw, h.cfg.Cookie))
	h.logger.Info("auth: callback ✓")
	target := h.cfg.RedirectURL
	if h.cfg.PostLoginURL != "" {
		target = h.cfg.PostLoginURL
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// Logout clears the session cookie and redirects back to the application.
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	http.SetCookie(w, &http.Cookie{
		Name:     h.cfg.Cookie.Name,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   h.cfg.Cookie.Secure,
		SameSite: h.cfg.Cookie.SameSite,
		MaxAge:   -1,
	})
	h.logger.Info("auth: logout ✓")
	target := h.cfg.RedirectURL
	if h.cfg.PostLogoutURL != "" {
		target = h.cfg.PostLogoutURL
	} else if h.cfg.PostLoginURL != "" {
		target = h.cfg.PostLoginURL
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// SessionFromRequest returns the signed session carried by the request, if
// any. It never accepts a token from query parameters or headers.
func (h *Handler) SessionFromRequest(r *http.Request) (Session, bool) {
	cookie, err := r.Cookie(h.cfg.Cookie.Name)
	if err != nil {
		return Session{}, false
	}
	value, err := VerifyCookie(h.cfg.Cookie.Name, cookie.Value, h.cfg.Cookie.Key, h.cfg.Cookie.TTL, h.cfg.Now)
	if err != nil {
		return Session{}, false
	}
	rawSession := string(value)
	sep := strings.LastIndexByte(rawSession, '|')
	if sep <= 0 || sep == len(rawSession)-1 {
		return Session{}, false
	}
	subject := rawSession[:sep]
	expiry, err := strconv.ParseInt(rawSession[sep+1:], 10, 64)
	if err != nil || clock(h.cfg.Now)().Unix() >= expiry {
		return Session{}, false
	}
	return Session{Subject: subject, ExpiresAt: time.Unix(expiry, 0)}, true
}

// Middleware rejects requests without a valid session and delegates to the
// Verifier before calling next.
func (h *Handler) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, ok := h.SessionFromRequest(r)
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if _, err := h.verifier.Verify(r.Context(), session.Subject); err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
