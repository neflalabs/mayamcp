# Changelog — MayaMCP

Release notes for published module versions (`v0.MINOR.PATCH`) and binary
artifacts. Earlier `v2026.11.x` labels were CalVer **dates**; those tags were
removed from the remote because Go reads `v2026` as a major version. Module
versions are semver only.

Artifacts and GitHub Releases: <https://github.com/neflalabs/mayamcp/releases>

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
