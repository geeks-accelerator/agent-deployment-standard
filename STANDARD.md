# Agent Deployment Standard

**What it is:** a common standard for how coding agents set up and run deployments on Railway, GitHub, Cloudflare and Supabase. It's built from one fleet's measured configuration and failures, checked against the providers' own documentation (§13), and scored by `deployment-audit`.
**Scorecard:** `deployment-audit` (see the [README](README.md))
**Version:** 0.2 (draft). Railway is scored; GitHub, Cloudflare and Supabase are drafts.
**Last verified:** 2026-11-19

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
- **The history of six projects** (about 16,000 commits) added lessons the configuration alone couldn't show:
  - **`"/**"`:** the one watch pattern that silently skipped every deploy, twice (RW-B2).
  - **An allow-list that left out the Dockerfile** would have skipped a base-image bump (RW-B3).
  - **A hard-coded `-p` port** returned 502 (RW-R6).
  - **Workers and crons without draining** lost work on every deploy for months (RW-R4).
  - **Runtime versions disagreed** across `engines`, `.nvmrc` and the Dockerfile, and one range missed a security release (RW-B4).
  - **Unpinned build-time fetches** (fonts, a third-party registry) blocked every deploy during an outage (RW-B6).
  - **Uploaded services drifted** from their repos (RW-G3).
  - **Variable changes** waited silently for the next deploy (RW-L6).
  - **Pushes held for approval** came from commit authors who weren't members of the Railway workspace (RW-L2).

## 3. Decide what applies

The scorecard sorts every service into a kind:

| Kind | How it's recognized | Items that apply |
|---|---|---|
| web | has a custom or Railway domain | config, build and git (when built from a repo), RW-G3, RW-R1 to RW-R6, RW-H1 to RW-H3, RW-E1, live state, X-6 |
| worker | built from source or uploaded, no domain, no schedule | config, build and git (when built from a repo), RW-G3, RW-R1 to RW-R4, RW-H2, RW-H4, RW-E2, live state except RW-L4, X-6 |
| cron | has a cron schedule | config, build and git (when built from a repo), RW-G3, RW-R3 (`NEVER` allowed), RW-R4, RW-E2, live state except RW-L4, X-6 |
| database | a database image (Postgres, Redis, MySQL, MongoDB and similar) | RW-I1, RW-V1, RW-R3, live state except RW-L4, X-6 |
| utility-image | any other image, no domain, no schedule | RW-I1, RW-R3, live state except RW-L4, X-6 |

**Only if true:**
- RW-V2 applies to each volume.
- RW-E3 applies to each workspace.
- RW-F1 and RW-F2 apply to projects.
- RW-C1, RW-C3, RW-B4, RW-B5, RW-I2 and RW-F3 need the project's repo, passed with `--repo` or found with `--repos-under`.
- RW-M1 applies to services with a database.
- RW-N1 applies to the services a fleet marks critical.

## 4. Railway

### Config

**RW-C1 Config as code in the repo.** Required, repo-backed services. *Why: a setting changed in the dashboard is invisible to review, to rollback and to the next agent.*
- Keep the service's settings in `.railway/railway.ts` (or `.py` or `.go`, matching the repo's main language), and apply them with `railway config plan`, then `railway config apply`.
- **Done when** the repo has a Railway IaC file.

**RW-C2 Railway reads no `railway.json` or `railway.toml`.** Required, every service. *Why: Railway stops reading those files on 2026-12-01; any setting that lives only there silently stops applying.*
- Move with `railway config migrate --show` (a dry run), then `--apply`.
- **Check the generated file against what the latest deployment actually ran.** That's the deployment's manifest, which `deployment-audit --snapshot` shows. The migration tool has generated the wrong builder and health check, and has missed a file Railway read by convention.
- Run `railway config plan` and expect no unintended change. Stop if it would destroy or replace a service, volume, domain, database or network.
- Then run `railway config migrate cutover` (reversible with `undo`), and `railway config plan` again, which should say up to date.
- **Delete the old file only after cutover has cleared the service's config-file path.** Deleting it while the service still points at it breaks deploys.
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

**RW-B2 No watch pattern of `/**`.** Required, services that set watch patterns. *Why: Railway matched nothing against `/**`, so every push was skipped as "no changes to watched files", code included, with no error.*
- Use `**`. Other leading-slash patterns (`!/docs/**`, `/cmd/api/**`) were measured working, but writing them without the slash avoids the question.
- Patterns are relative to the repo root even when the service has a root directory.

**RW-B3 Watch patterns skip docs and Markdown.** Required, repo-backed services. *Why: every push otherwise builds and deploys, and agents push often.*
- **Prefer an allow-list** of what the service builds from: its source folders, the lockfile, `Dockerfile` and `.dockerignore`, and `railpack.json`. In a repo with several services, each gets its own list. One fleet cut builds by 45% this way.
- **Otherwise, at least** `["**", "!docs/**", "!**/*.md"]`. Also skip what the build never reads: `.github/`, `.railway/`, tests and submodules.
- **Never drop a build input.** A change to the Dockerfile alone must deploy, and so must files another folder's build reads.
- Keep CI's `paths-ignore` the same as these patterns, so CI and Railway skip the same changes.
- **After changing patterns, prove both directions:** a docs-only push is SKIPPED, *and* a push that must deploy still deploys.
- A guard test can follow the entry point's imports and fail when a loaded file isn't watched (§11).
- **Done when** the service's watch patterns skip docs, and an allow-list covers the Dockerfile.

**RW-B4 One runtime version, pinned.** Recommended, repos. *Why: builders follow `.nvmrc` over `engines`, and a Dockerfile `FROM` overrides both. Version files that disagree build a different runtime than the one tested, and a range like `26.x` can miss a security release.*
- Name one Node version, at least major.minor, and use it in `engines`, `.nvmrc` (or `.node-version`) and the Dockerfile `FROM`. A test can keep them equal.

**RW-B5 The build context leaves out docs and data.** Recommended, repos with a `docs/` or `data/` folder. *Why: without an ignore file, every deploy uploads them. That measured 70 to 390 MB per build.*
- Add a `.dockerignore` (or `.railwayignore`). Listing it replaces the builder's defaults, so include `node_modules` too.

**RW-B6 Builds don't depend on unpinned network fetches.** Recommended. Checked by review. *Why: a font host returning 404, or a third-party registry outage, failed every deploy until the fetch was removed.*
- Vendor fonts and assets, pin downloads by version and checksum, and retry with a fallback where a fetch is unavoidable.

### Git

**RW-G1 Production deploys from an allowed branch.** Required, repo-backed services. *Why: a production service following a feature branch ships unreviewed work.*
- **Done when** the latest deployment came from `main` or `master` (a fleet can change the list).

**RW-G2 Deploys wait for CI where the branch requires checks.** Recommended, repo-backed services. Checked by review. *Why: a deploy that doesn't wait can ship a failing build. But waiting couples deploys to CI: a cancelled run, a failed run or exhausted Actions minutes stops deploys, and a change in a cancelled commit can be stranded (§10).*
- Without CI, put the gates in the build itself (`postbuild` checks), so a bad build fails the deploy instead of shipping.

**RW-G3 Services deploy from git.** Recommended, services not built from an image. *Why: a service deployed by upload (`railway up`) changes only when someone remembers to upload. Uploaded services lagged their repos, including a security fix.*
- Connect the service to its repo and branch. A service that must be uploaded says why in the stub.

### Running

**RW-R1 The start command runs the process directly.** Required, web and worker services. Checked by score and test. *Why: `npm run`, `yarn` and `pnpm` don't pass SIGTERM on, so in-flight requests are cut off on every deploy.*
- Start with `node server.js`, the framework's own binary, or the compiled binary. A shell script ends with `exec`. A Dockerfile `CMD` uses exec form (`["node", "server.js"]`).
- A start command replaces the image's `ENTRYPOINT`. If the image relies on an init such as `tini`, name it: `/usr/bin/tini -- node ...`.
- Don't set a start command that silently overrides a correct `CMD`.
- **Done when** the start command doesn't go through a package manager. A shell wrapper warns until reviewed.

**RW-R2 In-flight work finishes on SIGTERM.** Required, web and worker services. Checked by test. *Why: a deploy sends SIGTERM; work that ignores it is killed at the end of the draining window.*
- Test it in the production image with `docker stop`, not on a laptop. One shell passes the signal on and Debian's `sh` doesn't.
- Containers are also restarted without SIGTERM, so a service reclaims a dead predecessor's work at startup.
- Keep schedules and in-progress work in the database, so a restart neither repeats nor loses them.
- Count it as working only when production shows its effect, for example a run marked interrupted and handed back.

**RW-R3 The restart policy recovers.** Required, every service. *Why: a policy that stops retrying leaves a service down after a few transient errors.*
- `ALWAYS`, or `ON_FAILURE` with at least 10 retries. `NEVER` is right only for cron services.

**RW-R4 Services that do work drain for at least 30 seconds.** Recommended, web, worker and cron services. *Why: without draining, requests and jobs in flight during a deploy are cut off. Railway documents no default, and one worker lost every interrupted run for months.*
- Set `drainingSeconds` explicitly on every service that does work, longer than the code's own shutdown deadline. A test can compare the two.

**RW-R5 Draining covers the longest request.** Recommended, web services that stream or accept uploads. Checked by review. *Why: an upload or a streamed response longer than the draining window is cut off by every deploy.*

**RW-R6 The web process listens on `$PORT`.** Required, web services. Checked by score and review. *Why: a start script with a fixed `-p` port returned 502 for every request.*
- Read the port from `PORT`. The scorecard flags a `-p` or `--port` with a number in the start command; review the scripts it calls.

### Health

**RW-H1 Web services have a health check, and it isn't the homepage.** Required, web services. *Why: without one, Railway sends traffic to a deployment that hasn't started; the homepage checks the page, not the service.*
- Serve a cheap endpoint such as `/api/health` or `/healthz`. A fleet can fix the path it expects.
- A static file server (nginx, Caddy) is the exception: there, `/` is the service, so the scorecard warns instead of failing.
- The app must listen on `$PORT`, or the health check never passes (RW-R6).

**RW-H2 The health check reports real state.** Required, web and worker services. Checked by test and review. *Why: an endpoint that always answers ok hides a dead worker loop or a stalled job runner; one stayed "ok" while a bad variable stopped every check.*
- Report whether the process can do its work: the loop is ticking, required variables parsed.
- Whether dependencies such as the database count is a written choice. A deep check can block a deploy during a database outage, so a liveness-only check is a valid, written decline.
- Validate required and numeric variables at startup, so a typo fails the deploy instead of shipping.

**RW-H3 The health check timeout is set, between 10 and 120 seconds.** Recommended, web services. *Why: Railway's default window is long, so a broken deploy takes minutes to be declared failed. Measured startups were all under 3 s.*
- Migrations don't belong at startup; run them in the pre-deploy command (RW-M1). A start that's genuinely slow is declined in writing, with the reason.

**RW-H4 Long-running workers exit when stalled.** Recommended, workers. Checked by test and review. *Why: Railway's health check runs only during a deploy. It never restarts a process that hangs later.*
- A watchdog in the worker exits when its loop stops making progress, and `ALWAYS` brings it back. A dead-man's-switch heartbeat tells you it happened.

### Images

**RW-I1 Images are pinned.** Required, image-backed services. *Why: `latest` changes underneath the service, and the next restart runs code nobody chose.*
- Pin to a full version (`postgres:17.6`) or a digest. A major-only tag (`redis:8`) warns.

**RW-I2 Dockerfile base images are pinned.** Recommended, repos with a Dockerfile. *Why: `FROM node:26-slim` rebuilds on whatever 26 is today.*
- Pin each `FROM` to at least major.minor (`node:26.12-bookworm-slim`), or a digest, and let Dependabot move it.
- Railway builds for amd64. Check native binaries with `docker build --platform linux/amd64`.

### Exposure

**RW-E1 One public entry point.** Recommended, web services. *Why: a `*.up.railway.app` domain beside a custom domain bypasses whatever sits in front of the custom one.*

**RW-E2 Workers and cron services have no public domain.** Recommended. *Why: an internal service on the internet is attack surface with no purpose.*

**RW-E3 The workspace restricts public TCP proxies.** Recommended, each workspace. *Why: a TCP proxy puts a database port on the internet.*

### Data

**RW-V1 Databases have no public TCP proxy.** Required, database services. *Why: a public database port is the most common way a database leaks.*

**RW-V2 Every volume has a backup schedule.** Required, each volume. *Why: a volume without backups is one bad deploy or deletion from permanent loss.*
- **Done when** the volume has at least one backup schedule.

**RW-V3 A restore has been done.** Next level, each volume. Checked by recorded result. *Why: a backup nobody has restored is a hope, not a backup.*

### Schema changes

**RW-M1 Schema changes are ordered around the deploy.** Recommended, services with a database. Checked by review. *Why: a push deploys within minutes. Code that needs a column before it exists, or a migration that drops one the old code still writes, loses data in the window between them.*
- Expand, then contract. Additive migrations go in before the code that needs them; removals go after the code stops using them.
- Run migrations in Railway's pre-deploy command, or by hand, never at startup. A failed migration then stops the deploy before half-migrated code serves traffic. Hold a database advisory lock so two runs can't overlap.
- Write the order down in the change.

### Live state

**RW-L1 The latest deployment didn't fail.** Required, every service. *Why: a failed deploy leaves the previous build serving, so the fix never shipped and nothing says so.*

**RW-L2 No deployment waits for approval longer than an hour.** Required, every service. *Why: a deploy waiting for approval blocks every later push for that service, docs-only pushes included.*
- Railway holds a push whose commit author isn't a member of the workspace (`EXTERNAL_CONTRIBUTOR`). Add that GitHub user to the workspace, or have members author the commits. The scorecard names the reason and the author.

**RW-L3 Nothing is stuck building or deploying longer than 30 minutes.** Recommended, every service.

**RW-L4 Web services have an active deployment.** Required, web services. *Why: a domain with nothing behind it is an outage.*

**RW-L5 Deployed within 180 days.** Recommended, every service. *Why: a service nobody has deployed in half a year is either finished or forgotten, and its base image has aged.*

**RW-L6 No variable change waits for a deploy.** Recommended, every service. *Why: Railway captures variables per deployment, and a cron reuses its latest one. A removed variable and a fixed key went unused until the next deploy.*
- After changing a variable, redeploy the service.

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

- **v2:** the live deployment's commit includes the latest change to the service's watched paths (X-12: catches changes stranded by cancelled CI, lost GitHub links and platform incidents); the branch Railway waits on has required checks (X-7); every service's source repo exists and isn't archived (X-8); Railway's production branch is the one GitHub protects (X-9).
- **v3:** every Railway custom domain is proxied in Cloudflare on a Full (strict) zone (X-1); no Cloudflare record points at a Railway target that's gone (X-2); Cloudflare doesn't cache the health check path (X-3); custom domains are proxied consistently (X-10); origin certificates are valid (X-11).
- **v4:** Railway and Supabase run in the same region (X-4); services reach Postgres through the pooler (X-5).

## 9. Considered and left out

- **Required replicas everywhere.** It doubles cost for services that are fine with a restart. Next level instead (RW-N1).
- **CI on every push.** It costs money and energy and adds little when pull-request checks, path filters and cancellation exist. GH-C1 to GH-C4 shape it instead.
- **Requiring a specific health check path in the public standard.** Paths differ by framework. A fleet can fix one in its own values.
- **Banning every leading slash in watch patterns.** Measured: only `/**` failed; `!/docs/**` and `/cmd/api/**` worked. RW-B2 targets `/**`.

## 10. Gotchas

- **Service settings vs. what ran (2026-11-18).** Railway's service settings can show defaults where a config file or a detected Dockerfile decided otherwise. The scorecard reads the latest deployment's manifest first.
- **Root directory and watch patterns.** `rootDirectory` isn't a config-as-code field, and watch patterns stay relative to the repo root.
- **A deploy waiting for approval** skips every later push until someone approves or removes it.
- **Health check timeout isn't a request timeout.** It only bounds how long a new deployment may take to become healthy. Long requests are what draining is for (RW-R5).
- **Health checks run only during a deploy.** They never restart a process that hangs later (RW-H4).
- **Commit authors who aren't workspace members** have their pushes held as NEEDS_APPROVAL, never SKIPPED, and later pushes wait behind them. After pushing, check `railway deployment list`; don't assume the push is live.
- **Waiting for CI (`checkSuites`) couples deploys to CI.** A cancelled or failed run, or exhausted Actions minutes, stops deploys. With watch patterns, a change in a cancelled commit is never deployed if the next green commit doesn't touch a watched file.
- **Renaming a service only in the IaC file deletes it and creates a new one,** because services are matched by name. Rename in the dashboard first, then in the file. The private DNS name changes too.
- **IaC can't create a custom domain.** Add it with `railway domain`, then `railway config pull`.
- **Writing a default (`restartPolicyType: "ON_FAILURE"`)** shows as a change on every `railway config plan`. Leave defaults out.
- **Private networking.** Some environments resolve `*.railway.internal` to IPv6 only, while a health check reached the app over IPv4. Test the bind address from the health check and from a sibling service (`railway ssh`).
- **A reverse proxy (nginx `proxy_pass`) to a sibling resolves its address once,** and keeps calling the old container after a redeploy. Use a variable and a `resolver`.
- **Railway sets `PORT` on every service,** so "PORT is set" doesn't mean "this is the web process".
- **Shell syntax in a start command** (`${PORT:-8000}`) reached the app literally in one service. Expand variables in the Dockerfile `CMD` or in a script that ends with `exec`.
- **Redeploys and attaching a volume interrupt a running cron.** Deploy crons between runs.
- **Railway's build cache isn't guaranteed,** and once served a stale stylesheet. Check the built output against the source.
- **A project has one build slot,** so a QUEUED deploy can be waiting its turn, not failing.
- **Agents reading variables** use `railway variables --json` for names, never `--kv`, which prints values into transcripts.
- **Before chasing deploy symptoms,** check status.railway.com for an incident.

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
- **Add a deploy guard test** that reads the IaC file and the Dockerfile as text and fails when:
  - a watch pattern is `/**`, or an allow-list misses a file the entry point imports;
  - `npm`, `npx` or a shell appears in the start command or `CMD`;
  - the start command and the `CMD` disagree;
  - `drainingSeconds` is shorter than the code's shutdown deadline.

  Plant a failing case for each check, to prove the test can fail.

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
| RW-B2 | No watch pattern of /** | R | services with watch patterns | score |
| RW-B3 | Watch patterns skip docs and Markdown | R | repo-backed services | score |
| RW-B4 | One runtime version, pinned | Rec | repos | score |
| RW-B5 | The build context leaves out docs and data | Rec | repos with docs/ or data/ | score |
| RW-B6 | Builds don't depend on unpinned network fetches | Rec | repo-backed services | review |
| RW-G1 | Production deploys from an allowed branch | R | repo-backed services | score |
| RW-G2 | Deploys wait for CI where checks are required | Rec | repo-backed services | review |
| RW-G3 | Services deploy from git | Rec | services not built from an image | score |
| RW-R1 | The start command runs the process directly | R | web, worker | score, test |
| RW-R2 | In-flight work finishes on SIGTERM | R | web, worker | test |
| RW-R3 | The restart policy recovers | R | every service | score |
| RW-R4 | Services that do work drain for at least 30 s | Rec | web, worker, cron | score |
| RW-R5 | Draining covers the longest request | Rec | web that streams or uploads | review |
| RW-R6 | The web process listens on $PORT | R | web | score, review |
| RW-H1 | A health check that isn't the homepage | R | web | score |
| RW-H2 | The health check reports real state | R | web, worker | test, review |
| RW-H3 | Health check timeout set, 10 to 120 s | Rec | web | score |
| RW-H4 | Long-running workers exit when stalled | Rec | worker | test, review |
| RW-I1 | Images are pinned | R | image-backed services | score |
| RW-I2 | Dockerfile base images are pinned | Rec | repos with a Dockerfile | score |
| RW-E1 | One public entry point | Rec | web | score |
| RW-E2 | Workers and cron have no public domain | Rec | worker, cron | score |
| RW-E3 | The workspace restricts public TCP proxies | Rec | workspaces | score |
| RW-V1 | Databases have no public TCP proxy | R | database | score |
| RW-V2 | Every volume has a backup schedule | R | volumes | score |
| RW-V3 | A restore has been done | N | volumes | recorded |
| RW-M1 | Schema changes are ordered around the deploy | Rec | services with a database | review |
| RW-L1 | The latest deployment didn't fail | R | every service | score |
| RW-L2 | No deployment waits for approval over an hour | R | every service | score |
| RW-L3 | Nothing stuck building over 30 minutes | Rec | every service | score |
| RW-L4 | Web services have an active deployment | R | web | score |
| RW-L5 | Deployed within 180 days | Rec | every service | score |
| RW-L6 | No variable change waits for a deploy | Rec | every service | score |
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
- Railway deployment records (`deployments` query): `meta.approvalReason` (`EXTERNAL_CONTRIBUTOR`), and SKIPPED deployments under leading-slash and `/**` watch patterns, read through `railway api`. (read 2026-11-19)
- GitHub, plan features for private repositories (branch protection, rulesets, secret scanning, code scanning), read through the REST API's answers for free and Team orgs. (read 2026-11-18)
