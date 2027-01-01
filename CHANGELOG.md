# Changelog — MayaMCP

Release notes for published module versions (`v0.MINOR.PATCH`) and binary
artifacts. Earlier `v2026.11.x` labels were CalVer **dates**; those tags were
removed from the remote because Go reads `v2026` as a major version. Module
versions are semver only.

Artifacts and GitHub Releases: <https://github.com/neflalabs/mayamcp/releases>

## v0.2.2 — 2027-01-01

- **`appliance/oauth` security & reliability hardening** (`MAYA-01`–`MAYA-12`):
  - Require non-nil `Config.Exchange` in `oauth.New` and reject provider `?error=` or empty `code` in `Callback` before consuming state (`MAYA-01`).
  - Parse session cookies with `strings.LastIndexByte(raw, '|')` so subjects containing `|` (e.g. `auth0|user-42`) round-trip safely (`MAYA-02`).
  - Separate the CSRF state cookie (`<cookie>_state`), clear it on callback/error, and compare state using constant-time `VerifyState(cookieState, state, ...)` (`MAYA-03`).
  - Reject `pub == nil`, empty `sub`, and `exp <= iat` in `VerifyToken` (`MAYA-04`).
  - Add bounded capacities (`10_000`, returning `ErrStoreFull`) and interval-throttled pruning (`30s`) in `MemoryStore`, and store SHA-256 digests (`refreshKey`) instead of raw refresh tokens (`MAYA-05`, `MAYA-06`).
  - Default `SameSite` to `http.SameSiteLaxMode`, clamp `MaxAge >= 1` for positive TTLs, and send `Cache-Control: no-store` on `Login`/`Callback`/`Logout` (`MAYA-07`, `MAYA-11`).
  - Reject leading zeros in port validation (`:080`) in `ValidRequestHost` (`MAYA-08`).
  - Run `appliance-test` with `-race` and add negative unit tests for the hardened paths (`MAYA-12`).
- **Core observability & docs** (`MAYA-09`, `MAYA-10`):
  - Clarify `safeTargetValue` logging contract (never pass raw secrets under allowlisted keys).
  - Log unparseable listen addresses at debug level in `warnIfNonLoopback` and remove stale `fallbackHost` comment in `internal/mcpserver/server.go`.

## v0.2.1 — 2026-12-24

- **`appliance/oauth` audit hardening** (`AO-01`–`AO-07`):
  - Prune expired `states`, `refreshes`, and `revoked` entries in `MemoryStore`.
  - Add optional `PostLoginURL` and `PostLogoutURL` to `Handler` config to avoid
    redirecting back to `/oauth/callback`.
  - Verify ES256 signature before decoding/unmarshaling JWT claims, reject
    future `iat`, and hash the full uncompressed P-256 public key in `keyID()`.
  - Document atomic `LoadRefresh → IsRevoked → ConsumeRefresh` contract on
    `Store` for multi-instance implementations.
  - Document underscore allowance in `ValidRequestHost` and enforce the 63-byte
    DNS label limit.
- **`appliance/oauth/server`**: accept case-insensitive `Bearer` scheme per RFC
  9110 and reject empty tokens early.

## v0.2.0

- **Optional `appliance/oauth` module** — extracted transport-agnostic OAuth
  2.1 primitives (state/PKCE, HMAC cookies, ES256 JWT/JWK, refresh-token family
  rotation, host validation) and opt-in `oauth/server` glue as a separate Go
  module (`github.com/neflalabs/mayamcp/appliance`).

## v0.1.0 — 2026.11 baseline

- **Framework readiness** — reusable toolkit, lifecycle hooks, external consumer
  acceptance test, and adoption by the reference consumer.
- **Crosscheck suggestions** — audit findings and recommended fixes for the
  framework roadmap.
- **Codebase suggestions** — broader audit and quality improvements.
- **Improvement batch** — hardening work.
- **Architecture guideline** — architecture decisions and initial roadmap.
