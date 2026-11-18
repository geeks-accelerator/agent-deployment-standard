# Working on agent-deployment-standard

This repo will publish the Agent Deployment Standard (`STANDARD.md`) and its scorecard, the `deployment-audit` CLI. The scorecard reads a fleet's deployments on Railway, GitHub, Cloudflare and Supabase, and scores them against the standard. It's modeled on [agent-and-search-readiness](https://github.com/geeks-accelerator/agent-and-search-readiness).

**Status:** pre-release and private. Railway ships first (v1). GitHub, Cloudflare and Supabase follow, one provider per major version.

## Layout

- `cmd/deployment-audit/`: the command-line tool.
- `internal/version/`: `Version`. The release workflow checks the tag against it.
- `internal/guard/`: guard tests that keep the code, the standard and the docs in step. It has no code of its own.
- `internal/providers/railway/`: Railway's GraphQL API.
  - `transport.go`: the one request path, either `railway api` with the CLI login, or HTTP with `RAILWAY_API_TOKEN`. Responses are size-capped.
  - `queries.go`: every query. Each one reads; none writes.
  - `collect.go`: builds the `Fleet`. Anything that can't be read becomes a `Problem`, and the items that need it are reported as "not checked".
  - Tests use the synthetic fixtures in `testdata/`.
- `internal/repo/`: reads a local clone for its config files and GitHub remote, plus `Discover` for `--repos-under`.
- `internal/classify/`: service kinds (database, cron, web, worker, utility-image) for STANDARD.md §3.
- `internal/snapshot/`: joins the providers' data and links each service to its clone. `deployment-audit --snapshot` prints it.
- Coming later: `internal/rules/`, `internal/report/`, `STANDARD.md`, `docs/adopting.md`.

## Rules

- **No dependencies.** Go 1.26 or later, standard library only. `go.mod` has no `require`, and there is no `go.sum`. A guard test fails otherwise. Dev tools such as `govulncheck` run pinned in CI, never as module dependencies.
- **Read-only.** The scorecard never deploys, applies config, approves, migrates or changes a provider's settings.
  - GraphQL queries only, never a `mutation` (a guard test checks this). REST calls are GET only.
  - It never fetches secret values: Railway variables by name only, and secret-scanning alerts with `hide_secret=true`.
  - It never runs a provider command that writes. For example, `supabase db advisors --linked` creates a login role, so it's out.
- **Least access.** Use the provider's existing CLI login, or a read-only token. Never read a CLI's token files.
- **Every check has an ID in the STANDARD.md checklist, at the same level.** A new check needs its item written in STANDARD.md first. The guard test for this arrives with STANDARD.md.
- **An item belongs in the standard when most projects should do it.** Its level gives the harm it prevents. A practice that suits one project goes under "Considered and left out", with the reason.
- **Examples get copied.** An example is generic or a `[placeholder]`. A real project's name appears only next to its evidence. IDs, account names, failure timelines and real snapshots never appear here; test fixtures are synthetic.
- **Writing:** plain, direct sentences. No em dashes.

## Testing

```
go vet ./...
go test ./...
go run ./cmd/deployment-audit --version
```

The tests need no network. CI runs them on Go 1.26 and 1.27, and runs `govulncheck`.
