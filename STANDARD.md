# Agent Deployment Standard

**What it is:** a common standard for how coding agents set up and run deployments on Railway, GitHub, Cloudflare and Supabase. It's built from one fleet's measured configuration and failures, checked against the providers' own documentation (§13), and scored by `deployment-audit`.
**Scorecard:** `deployment-audit` (see the [README](README.md))
**Version:** 0.1 (draft). Railway is scored; GitHub, Cloudflare and Supabase are drafts.
**Last verified:** 2026-11-18

> **Start here**
> 1. Score your fleet: `deployment-audit --repos-under ~/projects`. It only reads.
> 2. Check §3 for the items that apply to each service.
> 3. Fix required failures first. Each line names an item ID and the reason.
> 4. Decline in writing what doesn't fit your project (principle 6), then fix the recommended items.
> 5. Save each run (`--save history/`) so you can see what was fixed and what came back.
> 6. Re-score after every deployment change, and at least monthly.

**How the standard works**

- **Every item has an ID:** a provider prefix (`RW-` Railway, `GH-` GitHub, `CF-` Cloudflare, `SB-` Supabase, `X-` cross-provider), a group letter and a number. Once published, an ID never changes meaning.
- **Every item has a level:**
  - **Required**, when it prevents an outage, data loss, a security exposure, a silent deploy failure or runaway cost, or keeps configuration honest. A required failure makes the scorecard exit 1.
  - **Recommended**, when it fits most services of its kind.
  - **Next level**, when it's worth it at higher scale or risk. It's shown, and never fails.
- **Items apply by kind.** A database item doesn't apply to a website. §3 says which items apply to which services.
- **Checked by** says how an item is verified: **score** (the scorecard reads it), **test** (a guard test in the project's own CI) or **review** (someone reads the code). The scorecard lists the test and review items on every run, because a high score is not full coverage.

---

## 1. Principles

1. **One source per setting.** A service's configuration lives in its repo as code wherever the provider allows it: Railway's `.railway/railway.ts` (or `.py`, `.go`), `supabase/config.toml` and migrations, `.github/dependabot.yml`, the workflow files. A dashboard edit is drift.
2. **Every item names the harm it prevents.** "Requests are cut off on every deploy" is a reason. "Best practice" isn't.
3. **Caution has a cost, so count it.** Extra replicas, regions, paid plans, approval gates and CI runs cost money, energy and time. An item that adds cost says what it buys. Items like that are Next level unless the harm is common.
4. **Lessons raise the floor.** When one project learns something the hard way, it becomes an item, and every project adopts it.
5. **Fit the service.** Items apply by kind (§3), not to everything.
6. **A project's decisions come first.** A project may decline an item by writing it, with the reason, in its pointer stub (§11). A written decline counts as met. Silence doesn't.
7. **What the scorecard can't see matters most.** Graceful shutdown, honest health checks, and restores and rollbacks that actually work need tests and drills.
8. **Read-only, with the least access.** The scorecard never deploys, applies, approves, migrates or changes a setting. It reads variable names, never values.

## 2. What the fleet says

Measured on 2026-11-18 across one fleet of 28 Railway projects, 45 production services, 31 GitHub repos, 62 custom domains and 15 Supabase projects:

- **Old config files were about to stop working.** Railway stops reading `railway.json` and `railway.toml` on 2026-12-01, a hard cutoff, and 6 live services still read them (RW-C2).
- **Volumes without backups.** 8 of 9 Railway volumes had no backup schedule, including a database's (RW-V2).
- **Every push built.** 27 of 37 repo-backed services had no watch patterns. They ran 1,455 builds in 30 days, docs-only pushes included. Where watch patterns were set, about 44% of pushes were skipped (RW-B3).
- **CI ran on every push.** 3,112 workflow runs in 30 days, 1,800 of them from pushes. 17 push-triggered workflows had no path filter, and 24 had no `cancel-in-progress`. Agents that push after every change multiply both (GH-C1, GH-C2).
- **Health checks and timeouts were inconsistent.** Some services had no health check, and others pointed it at the homepage. Timeouts were set anywhere from 30 s to 300 s, while every measured service was healthy within 2.3 s (RW-H1, RW-H3).
- **Retries that run out.** Services restarted `ON_FAILURE` with 3 retries. In one, three transient errors left a worker permanently dead (RW-R3).
- **npm swallowed shutdown signals.** A service started with `npm run start` lost in-flight requests on every deploy, because npm doesn't pass SIGTERM on to the app (RW-R1, RW-R2).
- **Settings aren't always what ran.** Railway's service settings showed defaults for 26 of 45 services where the deployment had actually used a config file or a detected Dockerfile. The scorecard reads each deployment's manifest (§10).

## 3. Decide what applies

The scorecard sorts every service into a kind:

| Kind | How it's recognized | Items that apply |
|---|---|---|
| web | has a custom or Railway domain | config, build and git (when built from a repo), RW-R1 to RW-R5, health, RW-E1, live state, X-6 |
| worker | built from source or uploaded, no domain, no schedule | config, build and git (when built from a repo), RW-R1 to RW-R3, RW-H2, RW-E2, live state except RW-L4, X-6 |
| cron | has a cron schedule | config, build and git (when built from a repo), RW-R3 (`NEVER` allowed), RW-E2, live state except RW-L4, X-6 |
| database | a database image (Postgres, Redis, MySQL, MongoDB and similar) | RW-I1, RW-V1, RW-R3, live state except RW-L4, X-6 |
| utility-image | any other image, no domain, no schedule | RW-I1, RW-R3, live state except RW-L4, X-6 |

**Only if true:**
- RW-V2 applies to each volume.
- RW-E3 applies to each workspace.
- RW-F1 and RW-F2 apply to projects.
- RW-C1, RW-C3 and RW-F3 need the project's repo, passed with `--repo` or found with `--repos-under`.
- RW-N1 applies to the services a fleet marks critical.

## 4. Railway

### Config

**RW-C1 Config as code in the repo.** Required, repo-backed services. *Why: a setting changed in the dashboard is invisible to review, to rollback and to the next agent.*
- Keep the service's settings in `.railway/railway.ts` (or `.py` or `.go`, matching the repo's main language), and apply them with `railway config plan`, then `railway config apply`.
- **Done when** the repo has a Railway IaC file.

**RW-C2 Railway reads no `railway.json` or `railway.toml`.** Required, every service. *Why: Railway stops reading those files on 2026-12-01; any setting that lives only there silently stops applying.*
- Move with `railway config migrate --show` (a dry run), then `--apply`, then `railway config migrate cutover` (reversible with `undo`). Delete the old file in the same commit as the new one.
- **Done when** the latest deployment read no json or toml config file.

**RW-C3 Variables stay out of the config file.** Required, repos with an IaC file. *Why: a variable in a committed file is a secret in git history.*
- Declare `variables: { managed: false }` (or the language's equivalent), and keep values in Railway.
- **Done when** the IaC file says variables are unmanaged.

**RW-C4 Live config matches the repo.** Recommended. Checked by test. *Why: drift means the repo no longer describes production.*
- Run `railway config plan` in CI, or before each change, and expect no changes.

### Build

**RW-B1 A current builder.** Required, repo-backed services. *Why: Nixpacks is Railway's legacy builder; new fixes land in Railpack.*
- Build with `RAILPACK`, or `DOCKERFILE` when the repo has one.
- **Done when** the latest deployment didn't build with Nixpacks.

**RW-B2 Watch patterns are relative to the repo root, with no leading slash.** Recommended, services that set watch patterns. *Why: a leading slash can match nothing, so pushes are skipped without an error.*
- Write `docs/**`, not `/docs/**`. Patterns are relative to the repo root even when the service has a root directory.

**RW-B3 Watch patterns skip docs and Markdown.** Required, repo-backed services. *Why: every push otherwise builds and deploys, and agents push often.*
- At minimum: `["**", "!docs/**", "!**/*.md"]`. Narrower lists are better for a service that uses only part of the repo.
- **Done when** the service has watch patterns that exclude Markdown or a docs folder.

### Git

**RW-G1 Production deploys from an allowed branch.** Required, repo-backed services. *Why: a production service following a feature branch ships unreviewed work.*
- **Done when** the latest deployment came from `main` or `master` (a fleet can change the list).

**RW-G2 Deploys wait for CI where the branch requires checks.** Recommended, repo-backed services. Checked by review. *Why: a deploy that doesn't wait can ship a failing build; waiting when nothing is required only adds delay.*

### Running

**RW-R1 The start command runs the process directly.** Required, web and worker services. Checked by score and test. *Why: `npm run`, `yarn` and `pnpm` don't pass SIGTERM on, so in-flight requests are cut off on every deploy.*
- Start with `node server.js`, the framework's own binary, or the compiled binary. A shell script ends with `exec`.
- **Done when** the start command doesn't go through a package manager. A shell wrapper warns until reviewed.

**RW-R2 In-flight work finishes on SIGTERM.** Required, web and worker services. Checked by test. *Why: a deploy sends SIGTERM; work that ignores it is killed at the end of the draining window.*

**RW-R3 The restart policy recovers.** Required, every service. *Why: a policy that stops retrying leaves a service down after a few transient errors.*
- `ALWAYS`, or `ON_FAILURE` with at least 10 retries. `NEVER` is right only for cron services.

**RW-R4 Web services drain for at least 30 seconds.** Recommended, web services. *Why: without draining, requests in flight during a deploy fail.*

**RW-R5 Draining covers the longest request.** Recommended, web services that stream or accept uploads. Checked by review. *Why: an upload or a streamed response longer than the draining window is cut off by every deploy.*

### Health

**RW-H1 Web services have a health check, and it isn't the homepage.** Required, web services. *Why: without one, Railway sends traffic to a deployment that hasn't started; the homepage checks the page, not the service.*
- Serve a cheap endpoint such as `/api/health` or `/healthz`. A fleet can fix the path it expects.

**RW-H2 The health check reports real state.** Required, web and worker services. Checked by test and review. *Why: an endpoint that always answers ok hides a dead worker loop or a lost database.*

**RW-H3 The health check timeout is set, between 10 and 120 seconds.** Recommended, web services. *Why: Railway's default window is long, so a broken deploy takes minutes to be declared failed. Measured startups were all under 3 s.*
- A slower start, such as migrations run at startup, is declined in writing with the reason.

### Images

**RW-I1 Images are pinned.** Required, image-backed services. *Why: `latest` changes underneath the service, and the next restart runs code nobody chose.*
- Pin to a full version (`postgres:17.6`) or a digest. A major-only tag (`redis:8`) warns.

### Exposure

**RW-E1 One public entry point.** Recommended, web services. *Why: a `*.up.railway.app` domain beside a custom domain bypasses whatever sits in front of the custom one.*

**RW-E2 Workers and cron services have no public domain.** Recommended. *Why: an internal service on the internet is attack surface with no purpose.*

**RW-E3 The workspace restricts public TCP proxies.** Recommended, each workspace. *Why: a TCP proxy puts a database port on the internet.*

### Data

**RW-V1 Databases have no public TCP proxy.** Required, database services. *Why: a public database port is the most common way a database leaks.*

**RW-V2 Every volume has a backup schedule.** Required, each volume. *Why: a volume without backups is one bad deploy or deletion from permanent loss.*
- **Done when** the volume has at least one backup schedule.

**RW-V3 A restore has been done.** Next level, each volume. Checked by recorded result. *Why: a backup nobody has restored is a hope, not a backup.*

### Live state

**RW-L1 The latest deployment didn't fail.** Required, every service. *Why: a failed deploy leaves the previous build serving, so the fix never shipped and nothing says so.*

**RW-L2 No deployment waits for approval longer than an hour.** Required, every service. *Why: a deploy waiting for approval blocks every later push; they're skipped.*

**RW-L3 Nothing is stuck building or deploying longer than 30 minutes.** Recommended, every service.

**RW-L4 Web services have an active deployment.** Required, web services. *Why: a domain with nothing behind it is an outage.*

**RW-L5 Deployed within 180 days.** Recommended, every service. *Why: a service nobody has deployed in half a year is either finished or forgotten, and its base image has aged.*

### Fleet

**RW-F1 Every project has a service.** Recommended, each project.

**RW-F2 Project names are unique across workspaces.** Recommended, each project. *Why: two projects with one name invite changes to the wrong one.*

**RW-F3 The repo carries the pointer stub, pinned to a release tag.** Recommended, each repo. *Why: agents read the stub every session; a link to `main` gives them unreviewed text.*

### Next level

**RW-N1 Critical services run more than one replica or region.** Next level, services a fleet marks critical. *Why: one replica means a restart is an outage.* A service that must stay at one replica (an in-memory rate limiter, say) declines it with the reason.

**RW-T1 A rollback has been done.** Next level, every web service. Checked by recorded result.

## 5. GitHub (draft, scored in v2)

Planned items:

- **Dependabot:**
  - alerts on (GH-D1);
  - security updates on (GH-D2);
  - `dependabot.yml` covering every ecosystem and `github-actions` (GH-D3);
  - no critical alert open longer than 7 days, and no high alert longer than 30 (GH-D4).
- **Org:** 2FA required (GH-O1); Dependabot on for new repos (GH-O2).
- **Secret and code scanning:** secret scanning and push protection, where the plan supports them (GH-S1 to GH-S3); CodeQL on public repos (GH-S4).
- **Deploy branch protection,** where the plan supports it (GH-B1, GH-B2).
- **Actions:**
  - workflow `permissions:` declared, with a read-only default token (GH-A1);
  - first-party actions pinned at least to a major version, third-party actions to a full SHA (GH-A2);
  - `id-token: write` only on release jobs (GH-A3).
- **CI cost:**
  - push workflows skip docs (GH-C1);
  - `cancel-in-progress` (GH-C2);
  - `timeout-minutes` (GH-C3);
  - heavy suites off the push path (GH-C4);
  - schedules at most daily (GH-C5);
  - Linux runners (GH-C6).

On GitHub's free plan, private repos can't use branch protection, rulesets, secret scanning or CodeQL. Those items will report "not available on this plan" rather than fail.

## 6. Cloudflare (draft, scored in v3)

Planned:
- SSL mode Full (strict) (CF-S1);
- Always Use HTTPS and minimum TLS 1.2 (CF-S2);
- HSTS (CF-S3);
- DNSSEC (CF-D1);
- no caching of API, health or authenticated paths (CF-K1);
- robots.txt purged after changes (CF-K2);
- Development Mode off (CF-E1);
- scoped API tokens (CF-T1).

## 7. Supabase (draft, scored in v4)

Planned:
- the Security Advisor reports no errors, read through the Management API (SB-A1);
- Performance Advisor (SB-A2);
- `config.toml` validated in CI (SB-C1);
- migrations match production (SB-C2);
- daily backups (SB-B1);
- point-in-time recovery where loss is costly (SB-B2);
- not paused, on supported Postgres (SB-P1);
- SSL enforcement (SB-N1);
- a recorded restore (SB-T1).

## 8. Cross-provider

**X-6 No secret-looking variable reaches a client build.** Required, every service. *Why: a variable with a public prefix (`NEXT_PUBLIC_`, `VITE_`, `PUBLIC_`, `EXPO_PUBLIC_`) is compiled into code anyone can download.*
- The scorecard checks variable **names** only: a public prefix together with `SERVICE_ROLE`, `SECRET`, `PRIVATE` or `PASSWORD`.

Planned:

- **v2:** the branch Railway waits on has required checks (X-7); every service's source repo exists and isn't archived (X-8); Railway's production branch is the one GitHub protects (X-9).
- **v3:** every Railway custom domain is proxied in Cloudflare on a Full (strict) zone (X-1); no Cloudflare record points at a Railway target that's gone (X-2); Cloudflare doesn't cache the health check path (X-3); custom domains are proxied consistently (X-10); origin certificates are valid (X-11).
- **v4:** Railway and Supabase run in the same region (X-4); services reach Postgres through the pooler (X-5).

## 9. Considered and left out

- **Required replicas everywhere.** It doubles cost for services that are fine with a restart. Next level instead (RW-N1).
- **CI on every push.** It costs money and energy and adds little when pull-request checks, path filters and cancellation exist. GH-C1 to GH-C4 shape it instead.
- **Requiring a specific health check path in the public standard.** Paths differ by framework. A fleet can fix one in its own values.

## 10. Gotchas

- **Service settings vs. what ran (2026-11-18).** Railway's service settings can show defaults where a config file or a detected Dockerfile decided otherwise. The scorecard reads the latest deployment's manifest first.
- **Root directory and watch patterns.** `rootDirectory` isn't a config-as-code field, and watch patterns stay relative to the repo root.
- **A deploy waiting for approval** skips every later push until someone approves or removes it.
- **Health check timeout isn't a request timeout.** It only bounds how long a new deployment may take to become healthy. Long requests are what draining is for (RW-R5).

## 11. Adopting the standard in a repo

Step-by-step instructions for a project's agent: [docs/adopting.md](docs/adopting.md). The pointer stub goes in the repo's `CLAUDE.md` or `AGENTS.md`:

```markdown
# Deployment

This project follows the Agent Deployment Standard:
https://github.com/geeks-accelerator/agent-deployment-standard/blob/v[version]/STANDARD.md

Score it: `deployment-audit --project [project] --repo .`

Declined items, with reasons:
- (none yet)

Project-specific notes:
- (anything the standard doesn't cover)
```

- **Pin the link to a release tag.** Agents read the stub every session and act on it.
- **Declines take the form `- RW-N1: reason`, or `- RW-H3 (worker): reason` for one service.** The scorecard reads them.

## 12. Tracking status

- `--save history/` writes one results file per run, and skips the write when nothing changed.
- `--history history/` shows each finding's timeline: first seen, fixed, regressed, days open.
- `--compare FILE` lists what changed since a previous run, item by item. Compare items, not totals: the number of items that apply grows as a fleet adds services.
- `--matrix` writes a Markdown status page for agents; `--html FILE` writes one self-contained report for people.

## 13. The standard checklist

Level: **R** required, **Rec** recommended, **N** next level. Checked by: **score**, **test**, **review**, **recorded**.

| ID | Item | Level | Applies to | Checked by |
|---|---|---|---|---|
| RW-C1 | Config as code in the repo | R | repo-backed services | score |
| RW-C2 | Railway reads no railway.json or railway.toml | R | every service | score |
| RW-C3 | Variables stay out of the config file | R | repos with an IaC file | score, review |
| RW-C4 | Live config matches the repo | Rec | repo-backed services | test |
| RW-B1 | A current builder | R | repo-backed services | score |
| RW-B2 | Watch patterns relative to the repo root | Rec | services with watch patterns | score |
| RW-B3 | Watch patterns skip docs and Markdown | R | repo-backed services | score |
| RW-G1 | Production deploys from an allowed branch | R | repo-backed services | score |
| RW-G2 | Deploys wait for CI where checks are required | Rec | repo-backed services | review |
| RW-R1 | The start command runs the process directly | R | web, worker | score, test |
| RW-R2 | In-flight work finishes on SIGTERM | R | web, worker | test |
| RW-R3 | The restart policy recovers | R | every service | score |
| RW-R4 | Web services drain for at least 30 s | Rec | web | score |
| RW-R5 | Draining covers the longest request | Rec | web that streams or uploads | review |
| RW-H1 | A health check that isn't the homepage | R | web | score |
| RW-H2 | The health check reports real state | R | web, worker | test, review |
| RW-H3 | Health check timeout set, 10 to 120 s | Rec | web | score |
| RW-I1 | Images are pinned | R | image-backed services | score |
| RW-E1 | One public entry point | Rec | web | score |
| RW-E2 | Workers and cron have no public domain | Rec | worker, cron | score |
| RW-E3 | The workspace restricts public TCP proxies | Rec | workspaces | score |
| RW-V1 | Databases have no public TCP proxy | R | database | score |
| RW-V2 | Every volume has a backup schedule | R | volumes | score |
| RW-V3 | A restore has been done | N | volumes | recorded |
| RW-L1 | The latest deployment didn't fail | R | every service | score |
| RW-L2 | No deployment waits for approval over an hour | R | every service | score |
| RW-L3 | Nothing stuck building over 30 minutes | Rec | every service | score |
| RW-L4 | Web services have an active deployment | R | web | score |
| RW-L5 | Deployed within 180 days | Rec | every service | score |
| RW-F1 | Every project has a service | Rec | projects | score |
| RW-F2 | Project names are unique across workspaces | Rec | projects | score |
| RW-F3 | The repo carries the pointer stub, pinned | Rec | repos | score |
| RW-N1 | Critical services run more than one replica | N | critical services | score |
| RW-T1 | A rollback has been done | N | web | recorded |
| X-6 | No secret-looking variable reaches a client build | R | every service | score |

## 14. Specs and sources

- Railway, Config as Code: deprecation of `railway.json` and `railway.toml` with a 2026-12-01 hard cutoff. https://docs.railway.com/config-as-code (read 2026-11-18)
- Railway, Infrastructure as Code and `railway config` (plan, apply, migrate, cutover). https://docs.railway.com/infrastructure-as-code (read 2026-11-18)
- Railway public GraphQL API: `ServiceInstance`, `Deployment.meta.serviceManifest`, `tcpProxies`, `volumeInstanceBackupScheduleList`, `Environment.variables` (names only), read through `railway api describe`. (read 2026-11-18)
- GitHub, plan features for private repositories (branch protection, rulesets, secret scanning, code scanning), read through the REST API's answers for free and Team orgs. (read 2026-11-18)
