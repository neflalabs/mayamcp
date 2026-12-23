# Quickstart

From zero to a running MCP server in a few minutes. Requires Go 1.26+.

## Which path should I pick?

```mermaid
flowchart TD
    q1["Long-lived project?"]
    q1 -- "Yes" --> q2["Need custom resources or middleware?"]
    q1 -- "No (quick prototype)" --> fork["Path 3: Fork Template (make rename)"]
    q2 -- "No (just tools)" --> lib["Path 1: api.NewWithOptions"]
    q2 -- "Yes" --> core["Path 2: api.NewCore"]
    lib --> q3["Exposing over HTTP with OAuth?"]
    core --> q3
    q3 -- "Yes" --> oauth["Path 4: Add appliance/oauth"]
    q3 -- "No (stdio or proxy auth)" --> done["Ship & run make check"]
```

## Path 1 — Import the library (recommended)

Canonical module: `github.com/neflalabs/mayamcp`. The published module version is
`v0.2.1` (and `appliance/v0.2.1` for the optional OAuth module). Older
`v2026.11.x` CalVer labels were removed from the remote because Go reads
`v2026` as a major version.

```sh
mkdir my-mcp && cd my-mcp
go mod init example.com/my-mcp
go get github.com/neflalabs/mayamcp@v0.2.1
go mod tidy
```

For the latest code instead of a pinned release, use `@main` or a commit hash.

A minimal server with one tool of your own (starter tools are not included):

```go
package main

import (
	"context"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/neflalabs/mayamcp/api"
)

type host struct{}

func (host) Name() string    { return "my-server" }
func (host) Version() string { return "v1" }

type echoArgs struct {
	Label string `json:"label" jsonschema:"Label to echo"`
}

func echo(_ context.Context, _ *mcp.CallToolRequest, in echoArgs) (*mcp.CallToolResult, string, error) {
	if in.Label == "" {
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: "label is required"}},
		}, "", nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: in.Label}}}, in.Label, nil
}

func main() {
	srv := api.NewWithOptions(host{}, api.Options{
		Register: func(s *mcp.Server) {
			api.AddTextTool(s, &mcp.Tool{Name: "echo", Description: "Echo a label."}, echo)
		},
	})
	if err := srv.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
```

A non-nil `Register` replaces `ping`/`describe_server`. Pass plain
`api.Options{}` to keep the starter tools. More examples live in
`api/example_test.go`.

## Path 2 — Framework lifecycle with `NewCore`

Use this when identity, resources, and middleware should be assembled once:

```go
core := api.NewCore(api.Config{
	Name:    "my-server",
	Version: "v1",
	Register:          registerDomainTools,
	RegisterResources: registerResources,
	Middleware:        []mcp.Middleware{safeErrorMiddleware},
})

// core.Server is ready for stdio, Streamable HTTP, or an in-memory transport.
```

`core.Logger` uses `slog` (text or JSON depending on `LogJSON`). The activity
middleware is installed automatically; set `DisableActivityMiddleware: true`
when you provide your own domain-aware middleware.

## Path 3 — Fork a prototype

```sh
make rename MODULE=github.com/acme/custom-mcp
```

This updates `go.mod`, imports in `*.go`/`*.md`, the binary name, `cmd/`, CI,
`.gitignore`, **and** `consumer/go.mod`. Core fixes do not reach a fork
automatically — choose Path 1 for long-lived consumers.

## Path 4 — Expose over Streamable HTTP with optional OAuth 2.1

When your MCP server runs behind HTTP and needs RFC-compliant OAuth 2.1
(`/.well-known/oauth-authorization-server`, `/.well-known/jwks.json`, and a
Bearer-only `/mcp` guard), add the optional `appliance/` module:

```sh
go get github.com/neflalabs/mayamcp/appliance@v0.2.1
```

Then wrap `mcp.NewStreamableHTTPHandler` with `server.MCP(...)` — see the full
setup and sequence diagram in [`appliance.md`](appliance.md).

## Running this template directly

```sh
make build
./mayamcp                                    # stdio (default)
./mayamcp -transport=http -addr=127.0.0.1:8080
./mayamcp -log-level=debug -log-json         # JSON logs for containers/systemd
./mayamcp -transport=http -addr=:8080        # ⚠️ warns: non-loopback bind without auth/TLS
```

`-log-level` accepts `debug`, `info` (default), `warn`/`warning`, and `error`.
Anything else exits with code `2`.

## Developing alongside another module

When MayaMCP and a consuming application live side by side, create a Go
workspace file in their shared parent directory (keep it out of version
control):

```go
// ../go.work (local only)
go 1.26.10

use (
	./mayamcp
	./my-application
)
```

Or add `replace github.com/neflalabs/mayamcp => ../mayamcp` to the consumer's
`go.mod`.

## Verification

```sh
make check          # gofmt + vet + staticcheck + go test -race
make consumer-test  # external module, imports only api
```

## Troubleshooting

| Symptom | Cause / fix |
|---|---|
| `invalid version: module path must match major version (".../v2026")` | Legacy CalVer labels were removed; use `@v0.x.y`, `@main`, or a commit hash |
| `package ... is not in std` / module not found | Missing `go get` or `replace`; run `go mod tidy` |
| `AddTool "x": missing input schema` | Use generic `mcp.AddTool`, not manual `s.AddTool`; or `api.AddTextTool` |
| `tools/list` suddenly grows | The new tool carries an `outputSchema`; prefer `api.AddTextTool`/`api.AddUntypedTool` |
| `TestToolContract` fails | The golden file needs an intentional update: `go test ./internal/mcpserver -run TestToolContract -args -update`, then review the diff |
| No activity lines | Default level is `info`; set `-log-level=debug` or `LogLevel` in Config, or you enabled `DisableActivityMiddleware` |
| Activity log shows `? → ?` | `from`/`to` arguments are not URLs; `hostOrSafeValue` should keep local values — report a regression |
| `make rename` says "module path unchanged" | `MODULE` equals the current path; choose another |
| Consumer test breaks after rename | Re-run the latest `make rename`; it now updates `consumer/go.mod` |
