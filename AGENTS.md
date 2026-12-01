# Working on agent-deployment-standard

## Working on this project

- The project's existing rules are the owner's decisions. Follow them as written. Don't rewrite, soften or comment on them.
- Do what was asked, at the scope asked. Leave everything else as it is.
- This is a greenfield project: no feature flags or opt-in gates, and keep technical debt low. Extend the existing code and patterns rather than adding parallel ones.
- If a step can be undone (local edits, commits, branches), do it without asking.
- Report plainly: what changed, what's verified, what isn't.
- When a request is unclear, take the most useful reading, do it, and say what you assumed.
- This file holds what every session needs. Everything else a later agent will need goes in `docs/`. Commit both; notes kept on one machine don't reach other devices or agents.

This repo publishes the Agent Deployment Standard (`STANDARD.md`) and its scorecard, the `deployment-audit` CLI. The scorecard reads a fleet's deployments, scores them against the standard, saves the results over time, and writes text, JSON, Markdown and HTML reports. It's modeled on [agent-and-search-readiness](https://github.com/geeks-accelerator/agent-and-search-readiness).

**Status:** v0.15, pre-release and private. Railway, GitHub, Cloudflare and Supabase are scored.

## Layout

- `STANDARD.md`: the standard. §13 is the checklist the code must match.
- `cmd/deployment-audit/`: the CLI. `count.go` wraps each provider's transport to count API requests; the snapshot keeps the counts and the audit saves them as fleet-level measurements. The audit is the default mode; `--snapshot`, `--history` and `--rules` are the others.
- `internal/providers/railway/`: Railway's GraphQL API.
  - `transport.go`: the one request path, either `railway api` with the CLI login, or HTTP with `RAILWAY_API_TOKEN`. Responses are size-capped.
  - `queries.go`: every query. Each one reads; none writes.
  - `collect.go`: builds the `Fleet`. The deploy manifest wins over service settings. Anything unreadable becomes a `Problem`. `health` reads, per project, crashed deployments, 30 days of hourly CPU and memory, estimated usage, and a 1,000-request sample per web service, reduced to counts in the collector.
- `internal/providers/github/`: GitHub's REST API.
  - Reads through `gh api --include` or `GITHUB_TOKEN`, with GET only (a guard test checks this).
  - Reads repo security settings, alert counts (secret alerts with `hide_secret=true`), branch protection, Actions token permissions, org settings, and the compare between each live commit and its branch head.
- `internal/providers/cloudflare/`: Cloudflare's API with a read-only token, GET only.
  - Reads zones, settings, DNSSEC, DNS records and cache rules. Zone IDs are kept out of the snapshot.
  - Also probes each domain from outside: DNS, HTTP-to-HTTPS, HSTS, TLS 1.1.
  - The token comes from `CLOUDFLARE_API_TOKEN` or a chmod-600 file, and is never printed.
- `internal/providers/ratelimit/`: what every transport does on a rate-limit answer: wait once (a minute at most), retry once, never loop.
- `internal/providers/supabase/`: Supabase, GET only.
  - With a personal access token, the Management API: advisors, disk use, read-only mode, compute size, and the Prometheus metrics scrape (`parseMetrics` keeps only the named series). Without one, the `supabase` CLI's `list` and `get` commands under the person's login, and those report "not checked".
  - A guard test fails if the package names a CLI subcommand that writes.
- `internal/repo/`: reads a local clone: Railway config files and IaC variable ownership, the linked Supabase project (`supabase/.temp/project-ref`), the pointer stub and its declines, the GitHub remote. `Discover` powers `--repos-under`.
- `internal/classify/`: service kinds (STANDARD.md §3).
- `internal/snapshot/`: joins providers and links each service to its clone.
- `internal/audit/`:
  - `items.go`: the checklist in code;
  - `railway.go`: the Railway checks;
  - `github.go`: the GitHub checks and X-7, X-8, X-9 and X-12;
  - `cloudflare.go`: the Cloudflare checks and X-1, X-2, X-3 and X-11;
  - `supabase.go`: the Supabase checks and X-4, filed under the Railway project that uses each database;
  - `audit.go`: findings, scores, declines, fleet values and recorded drills.
- `internal/history/`: results files (`--save`, compact JSON), timelines and `Compare`. A run is skipped when its findings match the latest saved run and that run is under a day old.
- `internal/report/`: text, Markdown matrix, and the HTML report (`report.html.tmpl`, embedded). `work.go` counts what a run leaves to do as jobs (`WorkOf`), which every report leads with. `capacity.go` builds the HTML's Capacity section from this run's measurements and the previous saved run's; it's hints only, never pass or fail.
- `internal/guard/`: guard tests that keep the code, the standard and the docs in step.
- `docs/adopting.md`: the steps a project's agent follows. `docs/recipes.md`: snippets per item.

## Rules

- **No dependencies.** Go 1.26 or later, standard library only: `go.mod` has no `require`, and there is no `go.sum`. Dev tools such as `govulncheck` run pinned in CI, never as module dependencies.
- **Read-only.**
  - GraphQL queries only. REST is GET only. Guard tests fail on a write operation in the source.
  - Variables are read by name only. Commit messages never reach the snapshot.
  - Never run a provider command that writes. For example, `supabase db advisors --linked` creates a login role, so it's out.
- **Least access.** Use the provider's CLI login or a read-only token. Never read a CLI's token files.
- **The checklist and the code agree.** Every item in `internal/audit/items.go` has a STANDARD.md §13 row at the same level, with the same "checked by" and "fixed by", and item text (`**ID Title.**`). The guard tests fail otherwise. Write the item in STANDARD.md first.
- **Every item has one kind of work** (`Item.Work`: repo, setting, case or drill), matching the checklist's "Fixed by" column. Drill items are exactly the ones checked by `recorded`. The kind is never saved: reports look it up with `audit.ItemFor`, so every saved run is counted with today's kinds.
- **A pass means it was read.** When a read failed or came back incomplete, the item is "not checked" with the reason, never a pass. Each provider marks unread data its own way, and a check must look: a nil pointer or empty string (GitHub, Supabase), a `...Read` flag beside the data (Cloudflare, `Compare.FilesRead`), or a problem in the snapshot (Railway; `checker.unverified` withdraws the passes of a partial project answer). Known gaps, to close: SB-D4 and SB-P4 read a missing metric as zero.
- **Dated rules get re-read.** A date a STANDARD.md §14 source names, such as `audit.ConfigCutoff`, makes a guard test fail once it has passed, until the source is read again and its "(read ...)" date updated. Finding text takes its tense from the run's time.
- **Every check has table tests:** pass, fail, declined and "not checked".
- **Results stay comparable.**
  - A finding's `Value` never holds anything time-relative, because `--save` compares values.
  - Bump `audit.SchemaVersion` when `Results` changes shape, and keep `history.Load` reading old versions.
  - Numbers that change every run (sizes, usage) go in `Results.Measurements` through `checker.measure`, never in a finding's value. A finding's value holds a band, such as `40 to 50%`.
  - Item text (title, level, fix) is written once per results file, under `items`, and restored on read.
  - No logs and no SQL. A guard test fails if the Supabase package names the logs endpoint, an endpoint that runs SQL, or a query. Slow statements were read from logs until v0.13 and removed: scrubbing statement text reliably takes a SQL parser, and a tool that promises to keep log text out shouldn't hold any.
- **Scrub everything.** No real project, service, domain, org, workspace or person's name appears in this repo: not in code, docs, fixtures, tests or commit messages. Evidence is anonymous aggregates; fixtures are synthetic (`example-org/alpha`).
- **Every restriction names the harm it prevents.**
- **Writing:** plain, direct sentences. No em dashes.

## Testing

```
go vet ./...
go test ./...
go run ./cmd/deployment-audit --version
```

The tests need no network: the CLI tests use `--offline` with a synthetic snapshot, and a fake transport fails any test that tries to reach Railway. CI runs them on Go 1.26 and 1.27, and runs `govulncheck`.

## Releasing

1. Bump `Version` in `internal/version/version.go`, and add a CHANGELOG entry that opens with whether anything can newly fail. A guard test then names the README and AGENTS.md lines that still say the old version.
2. `go vet ./...` and `go test ./...`, then run the scorecard on a real fleet and read the output for false results.
3. Tag `v<version>` and push the tag.
