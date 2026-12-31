# AGENTS.md

Guidelines for AI coding agents working in `xteink-cli`:

- **Language:** Go (`cmd/xteink`, `internal/...`). Keep dependencies minimal.
- **Security:** Never log or echo bearer tokens, refresh tokens, relay tokens, or passwords. Never accept passwords or raw tokens as CLI flags; never add a `login` tool to `internal/mcp` or `internal/relay`. Credential storage must fail closed (OS keyring or managed secret store only — never fall back to plaintext files).
- **Agent ergonomics:** Every CLI command must support `--json` with the `{ok, data, error}` envelope and semantic exit codes from `internal/output`. Keep stdout clean for structured output and write diagnostics/logs to stderr.
- **Tests:** Run `go test -race ./...` and `go vet ./...` before committing. Keep HTTP fixture tests in `internal/api/client_test.go`, MCP tests in `internal/mcp/server_test.go`, and CLI integration tests in `internal/cli/cli_test.go`.
