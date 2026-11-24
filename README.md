# Agent Deployment Standard

**A deployment standard your coding agents follow: Railway, GitHub, Cloudflare and Supabase.** It comes with a read-only scorecard, `deployment-audit`, that checks your live deployments against it, tracks findings over time, and writes a report you can open in a browser.

> **Status: pre-release (v0.14).** Railway, GitHub, Cloudflare and Supabase are scored.

## Quick start

```
go install github.com/geeks-accelerator/agent-deployment-standard/cmd/deployment-audit@v0.14.0
deployment-audit --repos-under ~/projects
```

It needs Go 1.26 or later to build and has no dependencies. It reads Railway with your existing `railway` login (or `RAILWAY_API_TOKEN`), and GitHub with your `gh` login (or `GITHUB_TOKEN`).

For Cloudflare, create a **read-only** API token:
- **Permissions:** Zone, Zone Settings, DNS, SSL and Certificates, and Cache Rules, each set to Read.
- **Zone resources:** all zones in the account.

Save it to `~/.config/deployment-audit/cloudflare-token` and `chmod 600` the file, or set `CLOUDFLARE_API_TOKEN`. Without a token, each custom domain is still probed from outside: HTTPS redirect, HSTS, TLS 1.0 and 1.1, and whether it's proxied.

For Supabase, it runs the `supabase` CLI's read-only commands under your existing login: projects, backups, SSL enforcement and network restrictions. To read the advisors, disk, compute size and metrics too, create a scoped access token:
- **Resource access:** Organization, with the organizations to audit.
- **Permissions:** preset "No access", then Read on Projects (account-wide), Project Settings, Advisors, Logs, Backups, Network Restrictions, Read-only Mode, SSL Enforcement, Add-ons and Disk Config. Nothing that reads API keys, secrets or table data.
- **Logs** is the one to think about: it also allows reading project logs, which can hold user data. The scorecard uses it for the metrics scrape only, which Supabase serves under the same permission. It never requests a log line.

Save it to `~/.config/deployment-audit/supabase-token` (`chmod 600`) or set `SUPABASE_ACCESS_TOKEN`. The scorecard only ever sends GET requests with it.

```
Agent Deployment Standard [version]: production, [n] projects, [n] services  (deployment-audit v[version], [time])

Required ([n])
  FAIL     RW-C2  [project]/[service]   Railway read /railway.json for the latest deployment; Railway stops reading it on 2026-12-01
  FAIL     RW-V2  [project]/[db]:/data  the volume at /data (223 MB) has no backup schedule
  FAIL     RW-B3  [project]/[web]       no watch patterns: every push builds and deploys, docs included
  ...
Score: required [n] of [n], recommended [n] of [n], next level [n] of [n]
Work: [n] jobs: [n] cases, [n] settings, [n] repo changes. ([n] findings; [n] next-level findings aren't counted.)
  Cases:         RW-L2 [project]/[service], ...
  Settings:      RW-V2 ×[n], ...
  Repo changes:  [project] ([n] required, [n] recommended), ...
```

To switch a project over, give its coding agent one line:

> Adopt the Agent Deployment Standard in this repo by following https://github.com/geeks-accelerator/agent-deployment-standard/blob/v0.14.0/docs/adopting.md

## What it does

- **Scores every deployment** against [STANDARD.md](STANDARD.md). Each item has an ID, a level, the harm it prevents and a "done when". Required failures exit 1, so it can gate CI or a cron job.
- **Reads what actually ran.** Railway's service settings can show defaults where a config file or a detected Dockerfile decided otherwise, so the scorecard reads each deployment's manifest.
- **Respects written decisions.** A project declines an item in its own repo, with the reason, and the decline counts as met.
- **Counts the work, not the findings.** A finding is one item on one target, so one setting missing on forty zones is forty findings. Every report leads with jobs instead: each case to look into, each setting to change wherever it's missing, and one pull request of repo changes per project.
- **Tracks findings over time.**
  - `--save history/` keeps one results file per run, and skips the write when nothing changed.
  - `--history history/` shows when each finding first failed, when it was fixed, and whether it came back.
- **Writes reports:**
  - `--html report.html` is one self-contained page. Its Capacity section shows storage use and growth, each Railway service's CPU, memory and latency, each Supabase database's readings and what changed since the previous saved run, and Railway's usage estimates, with hints such as idle services or memory that's climbing. The Markdown status page leaves capacity out, since it's usually committed;
  - `--matrix` is a Markdown status page for agents;
  - `--json` is for scripts.

## Commands

```
deployment-audit [read options] [audit options]          audit (the default)
deployment-audit --snapshot [read options] > snap.json   record what was read
deployment-audit --history DIR [--project P] [--html F]  findings over time
deployment-audit --rules                                 every item, level and how it's checked
```

| Option | What it does |
|---|---|
| `--providers` | `railway,github,cloudflare,supabase` (the default), or any subset including `railway` |
| `--cloudflare-token-file` | where the read-only Cloudflare token is (default `~/.config/deployment-audit/cloudflare-token`) |
| `--supabase-token-file` | where a Supabase personal access token is (default `~/.config/deployment-audit/supabase-token`); without one, the `supabase` CLI is used |
| `--workspace`, `--project` | narrow the read to one Railway workspace or project |
| `--env NAME` | the environment to score (default `production`) |
| `--repo PATH`, `--repos-under DIR` | read local clones for config files and the pointer stub |
| `--offline FILE` | score a saved snapshot instead of reading Railway |
| `--values FILE` | your fleet's own values (health check paths, timeouts, critical services) and central declines |
| `--recorded FILE` | drills recorded by hand: restores, rollbacks |
| `--save DIR`, `--always` | save the results; `--always` writes even when nothing changed |
| `--compare FILE` | list what changed since a saved results file |
| `--html FILE`, `--matrix`, `--json` | reports |
| `--status` | only the live-state items: is everything up? |

Exit codes:
- **0:** no required failures.
- **1:** a required item failed.
- **2:** the scorecard couldn't run.

## Safe to run

- **It only reads.** Every Railway call is a GraphQL query, and every GitHub, Cloudflare and Supabase call is a GET. The `supabase` CLI runs only `list` and `get` commands, never `db advisors --linked`, which creates a login role. Guard tests fail the build if a write appears in the source.
- **It never reads a secret.** Secret-scanning alerts are counted with `hide_secret=true`, so their values are never read. The Cloudflare and Supabase tokens are read from their files or the environment, never printed, and refused if the file is readable by others.
- **It reads no logs and sends no SQL.** From Supabase it reads settings, advisor titles and the metrics scrape, and keeps only the named series.
- **What it writes can name things.** A finding's text can hold a domain, a DNS target, a cache rule, a commit author, a start command or a variable name. The snapshot (`--snapshot`) holds more: every DNS record of each zone the Cloudflare token can read. Treat saved results, the status page and snapshots as internal, and think before committing them to a shared repo.
- **Request samples keep counts only.** For each web service it reads up to 1,000 recent requests' status, duration and upstream-error flag, and keeps counts and a 95th-percentile duration. It never requests a path, an IP address or a user agent.
- **Outside-in probes are light:** for each name, one DNS lookup and three connections (HTTP, HTTPS, and a handshake offering only TLS 1.0 and 1.1), with no redirects followed and at most 4 KB of each answer read. The names are your Railway custom domains and, with a Cloudflare token, DNS records in your zones that point at Railway.
- **It never reads secrets.** Variables are read by name only, and the API answer it uses has no value field. Commit messages are dropped.
- **It uses your existing login.** It never handles or reads the `railway` CLI's token file.
- **It says how many requests it sent.** Every run ends its read with a line such as `Sent 900 API requests: cloudflare 380, github 290, railway 255, supabase 165.`, and saved runs keep the counts, so heavy use shows next to each provider's rate limit.
- **It backs off when a provider says it's busy.** On a rate-limit answer it waits once, if the wait is a minute or less, and retries once; otherwise the read fails and its items report "not checked". It never retries in a loop, because a provider's limit is shared with your other tools, such as deploy agents.
- **Responses are size-capped,** and the HTML report loads nothing from the network.

See [SECURITY.md](SECURITY.md).

## Covers

Railway, GitHub, Cloudflare and Supabase, and nothing else. It isn't tested against other platforms.

## How it fits with other tools

| Tool | Use it with this |
|---|---|
| `railway config plan` | compares your repo's IaC with live config; this scores what's live against a standard, fleet-wide |
| Supabase Advisors | SB-A1 and SB-A2 report their findings rather than reimplementing them |
| OpenSSF Scorecard | deeper supply-chain checks per repo; the GitHub section covers what deployments depend on |

## Where it comes from

One fleet of 28 Railway projects measured its own configuration, failures and CI costs, and turned each lesson into an item. [STANDARD.md §2](STANDARD.md#2-what-the-fleet-says) has the numbers.

## License

MIT
