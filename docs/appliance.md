# Appliance Module (opt-in)

MayaMCP core stays small: it has no auth, terminal UI, web UI, or config store.
Those belong to the **appliance ring** — an application that imports the core.
`appliance/` is a separate Go module in this repository for the parts that are
genuinely hard to write correctly and safe to reuse.

Nothing here is imported by `api`, `internal/`, or `cmd/mayamcp`. If you only
want tools over stdio, you never see this module.

## Install

```sh
go get github.com/neflalabs/mayamcp/appliance/oauth@appliance/v0.2.0
```

The `appliance/v0.x.y` tag versions this module independently from the core
`v0.x.y` tag. Both can evolve at their own pace.

## What is in it today

| Package | Purpose | Depends on |
|---|---|---|
| `appliance/oauth` | State/PKCE, signed cookies, ES256 JWT/JWKS, host guard, handler, Store, refresh rotation | Standard library only |
| `appliance/oauth/server` | Discovery endpoints, JWKS, Bearer-token MCP guard | `appliance/oauth` |

### OAuth primitives

```go
import "github.com/neflalabs/mayamcp/appliance/oauth"

state, _ := oauth.NewState(nil)          // CSRF state with issue time
verifier, challenge, _ := oauth.NewPKCE() // RFC 7636 S256
key, _ := oauth.GenerateSigningKey()      // ES256 / P-256
```

- State is single-use via a `Store`; `VerifyState` enforces TTL in constant time.
- Cookies are HMAC-SHA256 signed and bound to the cookie name.
- JWTs are `at+jwt` / ES256 with issuer and audience checks.
- Refresh rotation revokes the whole token family on replay.
- Auth log records use the `auth: ` prefix — never `tool: `.

### Handler and server glue

```go
handler, _ := oauth.New(oauth.Config{
	ClientID:    "client-1",
	AuthURL:     "https://provider.example/authorize",
	RedirectURL: "https://app.example/oauth/callback",
	Cookie: oauth.CookieOptions{
		Name:   "app_session",
		Key:    keyFromConfig,      // supplied by the application
		Secure: true,
	},
	Exchange: exchangeWithProvider, // provider-specific, supplied by you
}, verifier, store, logger)

srv, _ := server.New(server.Config{
	Issuer:  "https://mcp.example",
	Key:     signingKey,
	Handler: handler,
})

mux := http.NewServeMux()
srv.RegisterRoutes(mux)
mux.Handle("/mcp", srv.MCP(mcpHandler))
```

The MCP guard accepts **Bearer tokens only**. A browser session cookie is
never accepted against `/mcp`, so a leaked cookie cannot be replayed as a
machine credential.

Optional fields on `server.Config` let multi-host or DCR-enabled servers plug
in without forking discovery:

- `IssuerFunc`: resolve the issuer dynamically per request (falls back to `Issuer`).
- `JWKSPath`: override the JWKS route (default `/.well-known/jwks.json`).
- `RegistrationPath`: advertise `registration_endpoint` in RFC 8414 metadata.
- `ScopesSupported`: advertise `scopes_supported` in RFC 8414 and RFC 9728 metadata.
- `TokenEndpointAuthMethodsSupported`: advertise `token_endpoint_auth_methods_supported`.

`oauth.NewMemoryStore()` provides a concurrency-safe in-memory `Store` for
tests and single-process deployments. Applications that need durable refresh
tokens implement `oauth.Store` against their own database or JSON file.

## Integration boundary (Source of Truth)

| Layer | Owned by `MayaMCP` | Owned by consuming app |
|---|---|---|
| Core & logging | `api.NewCore`, `NewLogger`, `ResolveIdentity`, `ActivityLine`, `SanitizeTarget` | Tool implementations, prompts, business logic |
| OAuth primitives | `SigningKey`, `IssueToken`/`VerifyToken` (ES256, `at+jwt`, `sid`), `PKCE`, `State`, `Cookie`, `Refresh` rotation, `MemoryStore`, `GuardHost` | Persistent token/state storage (`oauth.json`, DB), DCR policy, consent UI |
| Discovery & guard | `oauth/server`: RFC 8414, RFC 9728, JWKS, Bearer-only `MCP` middleware, `ClaimsFromContext` | Static API-key auth callback (`StaticAuth`), per-client session revocation |

## Versioning with consumers

When a consumer uses a local `go.work` file alongside `MayaMCP`, API changes
show up immediately in local tests but will fail consumer CI until tagged:

1. Run `make appliance-test` and `make check` in `MayaMCP`.
2. Tag `v0.x.y` (core) and/or `appliance/v0.x.y` (appliance) and push tags.
3. Bump `go.mod` and run `go mod tidy` in the consuming repo before pushing.

## What is deliberately NOT here

- Provider-specific client IDs, secrets, scopes, or consent screens.
- A default signing key, issuer, redirect URI, or storage path.
- Any change to the tool contract, golden file, token budget, or `ActivityPrefix`.
- Web UI and TUI packages — extracted only when a second consumer needs them.

## Development

```sh
make appliance-test   # tests for the appliance module
make check            # core unchanged
```

Tag `appliance/v0.x.y` to version the module for `go get`. CI verifies the
module on every push; **no separate GitHub Release is published** for appliance.

See [`GLOSSARY.md`](GLOSSARY.md) for terms such as *appliance ring*, *PKCE*,
*state*, and *session cookie*.
