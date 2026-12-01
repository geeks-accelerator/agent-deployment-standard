# Agent Deployment Standard

**What it is:** a common standard for how coding agents set up and run deployments on Railway, GitHub, Cloudflare and Supabase. It's built from one fleet's measured configuration and failures, checked against the providers' own documentation (§14), and scored by `deployment-audit`.
**Scorecard:** `deployment-audit` (see the [README](README.md))
**Version:** 0.11 (draft). Railway, GitHub, Cloudflare and Supabase are scored.
**Last verified:** 2026-11-30

> **Start here**
> 1. Score your fleet: `deployment-audit --repos-under ~/projects`. It only reads.
> 2. Check §3 for the items that apply to each service.
> 3. Fix required failures first. Each line names an item ID and the reason, and the "Work" summary says how many jobs they come to.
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
- **Fixed by** says what kind of work the fix is: **repo** (a change in the project's repo, which its agent makes), **setting** (a provider setting, which the owner changes or approves), **case** (something to look into on its own) or **drill** (practised and recorded). The scorecard counts what's left in jobs, not findings: one project's repo changes are one job, and one setting missing in forty places is one job.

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

- **Old config files were about to stop working.** Railway reads `railway.json` and `railway.toml` only until 2027-01-01, a hard cutoff, and 6 live services still read them (RW-C2).
- **Volumes without backups.** 8 of 9 Railway volumes had no backup schedule, including a database's (RW-V2).
- **Every push built.** 27 of 37 repo-backed services had no watch patterns. They ran 1,455 builds in 30 days, docs-only pushes included. Where watch patterns were set, about 44% of pushes were skipped (RW-B3).
- **CI ran on every push.** 3,112 workflow runs in 30 days, 1,800 of them from pushes. 17 push-triggered workflows had no path filter, and 24 had no `cancel-in-progress`. Agents that push after every change multiply both (GH-C1, GH-C2).
- **Dependabot was off on half the repos.** Of 31 repos that deploy:
  - Dependabot alerts were off on 15 (GH-D1);
  - security updates were off on 18 (GH-D2);
  - 18 had no `dependabot.yml`, or one that missed an ecosystem or Actions (GH-D3).
- **Cloudflare fronted 61 of 62 custom domains,** but 61 still accepted TLS 1.1, and only 23 sent HSTS (CF-S2, CF-S3).
- **Railway reported 38 of 62 origin certificates as "issuing".** Behind Cloudflare's proxy on SSL mode Full, that's expected rather than a fault (CF-S1, X-11).
- **Most orgs were on GitHub's free plan,** where private repos get no branch protection and no secret scanning. Those items report "not available on this plan" rather than failing (GH-B1, GH-S1).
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
- **Supabase databases had backups, but no SSL enforcement.** All 15 projects were healthy on Postgres 17 with a daily backup. None had point-in-time recovery, none enforced SSL, and all accepted connections from any address (SB-B1, SB-B2, SB-N1).
- **One app crossed the continent for every query:** its Railway service ran in California and its database in Ohio (X-4).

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
- RW-V2, RW-V3 and RW-V4 apply to each volume.
- Of the live state items, RW-L4 and RW-L9 apply to web services only, and RW-L8 to crons only.
- RW-E3 applies to each workspace.
- RW-F1 and RW-F2 apply to projects.
- RW-C1, RW-C3, RW-B4, RW-B5, RW-I2 and RW-F3 need the project's repo, passed with `--repo` or found with `--repos-under`.
- RW-M1 applies to services with a database.
- GitHub items (§5) apply to every repo a Railway service deploys from. X-7 to X-12 apply to each service built from a repo.
- Cloudflare items (§6) apply to zones that serve Railway custom domains. X-1 and X-11 apply to each custom domain, and X-3 to each web service behind Cloudflare.
- Supabase items (§7) apply to every Supabase project the CLI login or token can see. Findings are filed under the Railway project that uses the database, found through a clone's `supabase/.temp/project-ref`, the fleet's `supabaseLinks`, or a matching name. X-4 applies to each linked pair.
- RW-N1 applies to the services a fleet marks critical.

## 4. Railway

### Config

**RW-C1 Config as code in the repo.** Required, repo-backed services. *Why: a setting changed in the dashboard is invisible to review, to rollback and to the next agent.*
- Keep the service's settings in `.railway/railway.ts` (or `.py` or `.go`, matching the repo's main language), and apply them with `railway config plan`, then `railway config apply`.
- **Done when** the repo has a Railway IaC file.

**RW-C2 Railway reads no `railway.json` or `railway.toml`.** Required, every service. *Why: Railway reads those files only until 2027-01-01, a hard cutoff. Its docs don't say what a service does afterwards, so treat any setting that lives only there as one that stops applying.*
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
- Use the setting, not the `RAILWAY_DEPLOYMENT_DRAINING_SECONDS` variable. Railway reads both, but the variable doesn't show in the service's settings and the scorecard never reads variable values, so a service drained only by the variable warns. With both set, the setting is scored and the reason notes the second source (principle 1).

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

**RW-V4 Volumes have headroom.** Required, each volume. *Why: a full volume stops the database or app writing, which takes it down.*
- It warns at 80% of the volume's size and fails at 90%. A fleet can set its own levels (`diskWarnPercent`, `diskFailPercent`).
- The finding's value is a 10% band, such as `40 to 50%`, so saved history changes only when a volume crosses one. Each saved run also keeps the exact sizes, for growth over time.

### Schema changes

**RW-M1 Schema changes are ordered around the deploy.** Recommended, services with a database. Checked by review. *Why: a push deploys within minutes. Code that needs a column before it exists, or a migration that drops one the old code still writes, loses data in the window between them.*
- Expand, then contract. Additive migrations go in before the code that needs them; removals go after the code stops using them.
- Run migrations in Railway's pre-deploy command, or by hand, never at startup. A failed migration then stops the deploy before half-migrated code serves traffic. Hold a database advisory lock so two runs can't overlap.
- Write the order down in the change.

### Live state

**RW-L1 The latest deployment didn't fail.** Required, every service. *Why: a failed deploy leaves the previous build serving, so the fix never shipped and nothing says so.*

**RW-L2 No deployment waits for approval longer than an hour.** Required, every service. *Why: a deploy waiting for approval blocks every later push for that service, docs-only pushes included.*
- Railway holds a push whose commit author isn't a member of the workspace (`EXTERNAL_CONTRIBUTOR`). The scorecard names the reason and the author.
- Have agents author commits as the GitHub account linked to a workspace member's Railway login. Adding a bot's GitHub account to the workspace also works, but each one is another Railway account to manage.

**RW-L3 Nothing is stuck building or deploying longer than 30 minutes.** Recommended, every service.

**RW-L4 Web services have an active deployment.** Required, web services. *Why: a domain with nothing behind it is an outage.*

**RW-L6 No variable change waits for a deploy.** Recommended, every service. *Why: Railway captures variables per deployment, and a cron reuses its latest one. A removed variable and a fixed key went unused until the next deploy.*
- After changing a variable, redeploy the service.

**RW-L7 No crash loops.** Required, every service. *Why: a service that keeps crashing drops requests and work every time, and restarts hide it.*
- It fails when 3 or more deployments ended `CRASHED` in the last 7 days, or when an instance of the live deployment has crashed. An instance restarting right now warns.
- Railway reports crashes per deployment, not restarts within one, so this sees a loop that ends deployments, not one the restart policy absorbs. RW-R3 keeps those restarts recovering.

**RW-L8 Crons keep running.** Required, cron services. *Why: a cron that stops fails silently, like X-12's lost deploys.* It fails when Railway's next run time is over an hour in the past. Individual runs aren't deployments, so a failed run shows in RW-L7 when its instance crashes.

**RW-L9 Few failed requests.** Recommended, web services. *Why: a steady trickle of 5xx answers is a bug users hit and nobody sees.*
- The scorecard samples up to 1,000 requests from the last day of the live deployment and warns when 1% or more were 5xx.
- It reads only each request's status, duration and whether the proxy hit an upstream error: never a path, an IP address or a user agent.
- On a busy service the sample covers minutes, not the whole day; the reason says when it starts.

**RW-L10 Memory stays under its limit.** Recommended, every service. *Why: at the limit the process is killed, which shows up as a crash.* It warns when the hourly peak over 30 days reached 80% of the limit. Railway reports the plan's maximum as the limit unless one is set, so this mostly fires for services given a smaller one.

Every run records each service's CPU and memory (peak and 95th percentile), its request sample (error rates and p95 latency), its crash count, and each project's estimated monthly usage, as measurements.

### Fleet

**RW-F1 Every project has a service.** Recommended, each project.

**RW-F2 Project names are unique across workspaces.** Recommended, each project. *Why: two projects with one name invite changes to the wrong one.*

**RW-F3 The repo carries the pointer stub, pinned to a release tag.** Recommended, each repo. *Why: agents read the stub every session; a link to `main` gives them unreviewed text.*

### Next level

**RW-N1 Critical services run more than one replica or region.** Next level, services a fleet marks critical. *Why: one replica means a restart is an outage.* A service that must stay at one replica (an in-memory rate limiter, say) declines it with the reason.

**RW-T1 A rollback has been done.** Next level, every web service. Checked by recorded result.

## 5. GitHub

These items apply to every repo a Railway service deploys from, plus any repo passed with `--repo`. Org items apply once per org. On GitHub's free plan, private repos can't use branch protection, rulesets, secret scanning or push protection. Those items report **not checked: not available on this plan** rather than failing, and stay listed so the cost of upgrading is visible.

### Dependabot

**GH-D1 Dependabot alerts are on.** Required, repos that deploy. *Why: without alerts, a known vulnerability in a dependency goes unreported.* **Done when** the repo's Dependabot alerts are on.

**GH-D2 Dependabot security updates are on.** Required, repos that deploy. *Why: an alert nobody turns into a fix is just a list; security updates open the fix as a pull request.*

**GH-D3 `dependabot.yml` covers every ecosystem and Actions.** Required, repos that deploy. *Why: GitHub Actions are code that runs with your token, and they drift unseen without an entry.*
- Add one entry per ecosystem the repo uses (npm, gomod, pip, docker), plus `github-actions`.
- Add `.railway` (npm) when the repo has `.railway/railway.ts`. A missing `.railway` entry warns.

**GH-D4 No critical alert is open more than 7 days, and no high alert more than 30.** Required, repos that deploy. *Why: an alert's risk grows with the time it's public.* A fleet can change the windows in its values.

### Org

**GH-O1 The org requires 2FA.** Required, orgs. *Why: one member's stolen password can push to production.* It's available on every plan. Reading the setting needs an org owner; otherwise it's "not checked".

**GH-O2 New repos get Dependabot by default.** Recommended, orgs. *Why: a new repo should start protected, not wait for someone to remember.*

### Secret and code scanning

**GH-S1 Secret scanning is on.** Required, repos whose plan offers it (public repos, or a paid plan with secret protection).

**GH-S2 Push protection is on.** Required, the same repos. *Why: it blocks a secret before it lands, instead of reporting it after.*

**GH-S3 No open secret-scanning alerts.** Required, the same repos. *Why: an open alert is a leaked secret that still works.* Rotate the secret first, then close the alert. The scorecard counts alerts with `hide_secret=true`, so it never reads a secret.

**GH-S4 CodeQL on public repos.** Recommended, public repos, where it's free.

### Deploy branch

**GH-B1 The deploy branch blocks force pushes and deletion.** Required, the branches Railway deploys from, where the plan offers protection. *Why: a force push to the deploy branch rewrites production.* A ruleset or classic branch protection both count.

**GH-B2 The deploy branch requires status checks.** Recommended, deploy branches in repos with CI, where the plan offers protection. *Why: it's what makes Railway's "wait for CI" mean something (X-7).*

### Actions

**GH-A1 Workflows declare permissions, and the default token is read-only.** Required, repos with workflows. *Why: a write-capable default token gives every workflow, and every action it runs, push access.*

**GH-A2 Actions are pinned.** Recommended, repos with workflows.
- First-party actions (`actions/*`, `github/*`) are pinned at least to a major tag.
- Third-party actions are pinned to a full commit SHA, because a tag can be moved to new code.
- Dependabot (GH-D3) keeps both current.

**GH-A3 `id-token: write` only in release workflows.** Recommended. Checked by score and review. *Why: an OIDC token can publish packages; only the job that publishes needs one.*

### CI cost

Measured in one fleet: 3,112 runs in 30 days, most of them from pushes, and two orgs at or over the free plan's minutes. Every item here names the waste it stops.

**GH-C1 Push workflows are limited to the deploy branch and skip docs.** Required, repos with push-triggered workflows. *Why: a docs-only push otherwise runs the full CI, and agents push docs often.*
- Use `paths-ignore: ["docs/**", "**/*.md"]` (or `paths:` listing the code), matching Railway's watch patterns (RW-B3).

**GH-C2 Push workflows cancel superseded runs.** Required, repos with push-triggered workflows. *Why: ten quick pushes otherwise mean ten full runs instead of one.*
- But a cancelled run with Railway waiting for CI can strand a change (§10). X-12 catches that.

**GH-C3 Every job has a timeout.** Recommended. *Why: a hung step runs to GitHub's six-hour limit. One install step billed 46 minutes.* Add timeouts on network-install steps too.

**GH-C4 Heavy suites run off the push path.** Recommended. Checked by review. End-to-end tests, full matrices, link checks and audits run on pull requests, on a schedule or by hand.

**GH-C5 Schedules run at most daily.** Recommended. *Why: an hourly job is 720 runs a month.* A job that must run more often is declined with the reason.

**GH-C6 Linux runners only.** Recommended. *Why: Windows minutes cost 2x, and macOS 10x.*

### Public repos

**GH-P1 Public repos have SECURITY.md and a license.** Required, public repos.

**GH-P2 Visibility matches intent.** Required, when a fleet lists its public repos in its values. *Why: a repo made public by accident publishes its history.*

## 6. Cloudflare

These items apply to the zones that serve Railway custom domains. With a read-only API token, the scorecard reads each zone's settings, DNS records and cache rules. Without one, it probes each domain from outside: where it resolves, whether HTTP redirects to HTTPS, whether HSTS is sent, and whether TLS 1.1 is still accepted. Items that need the API then report "not checked".

**CF-S1 SSL mode is Full.** Required, zones serving Railway domains. *Why: Flexible sends traffic to the origin unencrypted and loops on Railway's own HTTPS redirect.*
- **Railway's documentation says to use Full, not Full (strict),** for proxied custom domains: strict "won't work as intended" and can stop Railway issuing certificates. So the scorecard passes Full, warns on strict, and fails Flexible or Off.
- Behind the proxy, Railway may show a domain's certificate as "issuing" indefinitely. That's expected (X-11).

**CF-S2 HTTPS always, TLS 1.2 minimum.** Required, zones serving Railway domains. *Why: TLS 1.0 and 1.1 are deprecated, and Cloudflare still accepts them by default.*
- Set the minimum TLS version to 1.2.
- HTTPS counts as enforced when Always Use HTTPS is on, *or* when every domain in the zone already redirects HTTP to HTTPS at the origin, as Railway does.

**CF-S3 HSTS is on.** Recommended. *Why: without it, a visitor's first request can be downgraded to HTTP.* Turn it on once every hostname in the zone serves HTTPS. A zone also passes when every domain sends the header from the origin.

**CF-D1 DNSSEC is on.** Next level. *Why: resolvers that check signatures reject forged DNS answers that would send visitors elsewhere.* It matters most for domains that handle sign-ins, payments or email. Most resolvers don't check, and a DS record left stale at the registrar takes the domain offline for those that do, so turn it on where that trade is worth it. Add the DS record at the registrar.

**CF-K1 Cache rules never cache API paths, or every path.** Required. *Why: a cached API response or logged-in page is served to the next visitor.*
- Limit cache rules to static paths, file extensions, or HTML for anonymous visitors, and exclude `/api`.
- Only rules that apply to a Railway domain's host count. A rule for another host, such as a media subdomain, doesn't.
- A static site that deliberately caches everything declines this in writing.

**CF-K2 robots.txt changes are purged.** Recommended. Checked by review. Cloudflare caches robots.txt, so purge it after a change. Leave Cloudflare's managed robots.txt off.

**CF-E1 Development Mode is off.** Recommended. *Why: it bypasses the cache, and it's easy to forget it's on.*

**CF-T1 Automation uses scoped API tokens.** Required. Checked by review. Never use the Global API Key. Give each token only the zones and permissions it needs. The scorecard's own token is read-only.

## 7. Supabase

These items apply to every Supabase project the scorecard can see. It reads them two ways:
- **With a personal access token,** through the Management API with GET requests only, advisors included.
- **Without one,** through the `supabase` CLI's read-only commands under the person's own login: `projects list`, `backups list`, `ssl-enforcement get` and `network-restrictions get`. The advisors then report "not checked".

Never run `supabase db advisors --linked` from automation: it creates a login role in the database.

**SB-A1 The Security Advisor reports no errors.** Required, Supabase projects. *Why: its errors are exposures, such as a public table with no row-level security that anyone with the anon key can read or write.* Errors fail and warnings warn. The advisor endpoints are experimental, so an unread advisor reports "not checked".

**SB-A2 The Performance Advisor reports no errors.** Recommended. *Why: an unindexed foreign key or a duplicate index slows every query that touches it.* Errors fail and warnings warn.

**SB-B1 The database is backed up daily.** Required. *Why: without a backup, one bad migration or deleted row is permanent.*
- It passes with a completed backup in the last 48 hours, or with point-in-time recovery on.
- The Free plan keeps no backups. A project on it runs its own scheduled `pg_dump` to storage it owns and declines this in writing, saying where the dump goes.

**SB-B2 Point-in-time recovery where loss is costly.** Next level. *Why: a daily backup can lose up to a day of writes.* Worth it for data users create that can't be recreated, such as payments, messages and uploads.

**SB-P1 The project is running on supported Postgres.** Required. *Why: a paused project takes its app down, and old Postgres stops getting security fixes.*
- It fails when the project is paused, unhealthy, or on Postgres older than 15.
- A paused project that no Railway project uses only warns: delete it, or decline with why it's kept.

SB-P2 to SB-P4 and SB-D4 read the project's metrics scrape. Its values are readings at the moment of the run, not averages, so they catch what's true now; Supabase's own reports show the history. SB-P2 alone compares two scrapes, a minute apart.

**SB-P2 Memory fits the compute.** Recommended. *Why: a database short of memory reads its own pages back from swap, from disk, on every query, so every query slows, and past that the out-of-memory killer ends a Postgres process.*
- It warns when the database reads 50 or more pages a second back from swap, over the minute between two scrapes. A database that fits reads back almost none; small instances near their limit read back a few to about 15.
- Memory in use, swap in use and memory commitment (`Committed_AS` against `CommitLimit`) are recorded, not judged.
  - Postgres fills memory with cache, and swap can hold parked pages for weeks without harm.
  - Linux doesn't enforce the commit limit on these instances, and small ones run past it without swapping.
  - The Capacity section shows commitment, so a database drifting toward trouble shows before it warns.
- One minute is a sample. A database that only swaps during a nightly job passes at other times, and a backup during the read can warn once; a warning that doesn't recur on the next run is noise.
- Each connection adds to memory, so capping pool sizes is usually the first fix, before a larger compute size.

**SB-P3 Connections have headroom.** Recommended. *Why: past the limit, new connections are refused, which a deploy or a traffic spike hits first.* It warns when 80% of the database's max connections are in use. Connecting through the pooler (X-5) is the usual fix.

**SB-P4 No long-running transaction.** Recommended. *Why: an open transaction stops vacuum cleaning up after it, so tables bloat and queries slow.* It warns when a transaction has been open for an hour.

**SB-N1 Database connections must use SSL.** Recommended. *Why: without enforcement, a client that forgets `sslmode` sends credentials and data in the clear.* Check that every client connects with SSL before turning it on. The supabase-js client and the REST API already use HTTPS.

**SB-D1 The database disk has headroom.** Required, Supabase projects. *Why: at 95% full Supabase puts the database in read-only mode, and every write fails until there's room.*
- It warns at 80% of the disk and fails at 90%, the levels RW-V4 uses for volumes.
- It fails whenever the database is in read-only mode, whatever the disk shows.
- Paid plans grow the disk on their own at 90%, at most once every 4 hours, so a disk that stays at 90% or more means autoscale isn't keeping up.

**SB-D2 Disk autoscale can still grow.** Recommended, Supabase projects on paid plans. *Why: autoscale stops at its maximum size, and after that the disk fills like a fixed one.* It warns when the disk reaches 80% of the maximum (200 GB unless the project sets another) and fails at 90%.

**SB-D3 Free plan databases stay under quota.** Required, Supabase projects on the Free plan. *Why: past the 500 MB quota a Free project goes read-only, and a full disk stops Postgres until the project upgrades.* It warns at 80% of 500 MB and fails at 90%.

**SB-D4 No replication slot holds WAL.** Recommended, Supabase projects. *Why: a slot nobody reads keeps every change since it stopped, until the disk fills.* It warns when a slot is 1 GB behind. A project with no slots passes.

Every run records each project's disk and database sizes as measurements, for growth over time, along with the scrape's readings (memory, swap, memory commitment, pages read back from swap per second, connections, WAL size, the longest transaction) and its running totals (commits, rollbacks, deadlocks, cache hits and reads, temporary bytes, statements and their time, pages read back from swap). The totals count from the last stats reset, so the change between two saved runs is what happened in between. SB-D1 to SB-D4 and SB-P2 to SB-P4 need a personal access token with the Disk Config, Read-only Mode, Add-ons and Logs permissions (Logs reads the metrics scrape, which gives the database size).

**SB-C1 config.toml is validated in CI.** Required, repos with `supabase/config.toml`. Checked by test. *Why: a malformed section failed a deploy.* Run `supabase start` or a config check in the CI that already runs on schema changes, not on every push (GH-C1).

**SB-C2 Migrations in the repo match production.** Recommended, repos with `supabase/migrations`. Checked by test. *Why: a migration applied by hand, or one never applied, makes the next deploy fail or drift.* Compare `supabase migration list` against the linked project before deploying a schema change (RW-M1).

**SB-T1 A restore has been practised.** Next level. Checked by recorded. Restore a backup into a new project, check the data, and record the date. A backup that's never been restored isn't known to work.

## 8. Cross-provider

**X-4 Railway services run near their Supabase database.** Recommended, Railway projects using Supabase. *Why: every query pays the round trip, so a database across the continent adds tens of milliseconds to each one, and more to a page that makes several.*
- Regions count as near when they're in the same area: US West (Railway `us-west*`, Supabase `us-west-1` and `us-west-2`), US East (`us-east*`; `us-east-1`, `us-east-2`, `ca-central-1`), Europe, and Southeast Asia.
- A service placed in another region on purpose, such as a monitor, is declined in writing.

**X-5 Services reach Postgres through the pooler.** Recommended, Railway services using Supabase. Checked by review. *Why: each deploy and replica opens its own connections, and a direct connection string runs out of slots under load.* Use the Supavisor pooler string (port 6543, transaction mode) for app traffic, and the direct string only for migrations.

**X-6 No secret-looking variable reaches a client build.** Required, every service. *Why: a variable with a public prefix (`NEXT_PUBLIC_`, `VITE_`, `PUBLIC_`, `EXPO_PUBLIC_`) is compiled into code anyone can download.*
- The scorecard checks variable **names** only: a public prefix together with `SERVICE_ROLE`, `SECRET`, `PRIVATE` or `PASSWORD`.

**X-7 Railway's CI wait is backed by required checks.** Recommended, services that wait for CI (`checkSuites`). *Why: if GitHub doesn't require the checks, waiting buys little. It still couples deploys to CI, so a cancelled or failed run, or exhausted Actions minutes, holds every deploy.* Require the checks (GH-B2), or stop waiting and gate in the build.

**X-8 The source repo and deploy branch exist, unarchived.** Required, services built from a repo. *Why: a service deploying from a missing, archived or renamed source can't ship a fix.*

**X-9 Railway deploys the repo's default branch.** Recommended, services built from a repo. *Why: the default branch is where reviewed changes land; a production service following another branch ships around review.*

**X-1 Railway custom domains are proxied to their target.** Required, Railway custom domains. *Why: a DNS-only domain bypasses Cloudflare's protections, and a record pointing at an old target serves a different service, or nothing.* With a token, the scorecard checks that the record is proxied and points at the target Railway shows for the domain. Without one, it checks from outside that the domain resolves to Cloudflare. A domain kept DNS-only on purpose is declined in writing.

**X-2 No DNS record points at a Railway target that's gone.** Required, every zone the token can read, including retired projects' zones. *Why: a dangling record invites a subdomain takeover.*
- The check flags any CNAME to `*.railway.app` that no production service's custom domain uses, and probes it from outside.
- Railway's "Application not found" answer fails it.
- A Cloudflare redirect answering first only warns, because nothing reaches the dead target today. Point the record at a placeholder anyway.
- A record serving a non-production environment is declined in writing.

**X-3 Cloudflare doesn't cache the health check.** Required, web services behind Cloudflare. *Why: a cached health check keeps answering "ok" after the service is down.*

**X-11 Each custom domain has a working certificate.** Recommended, Railway custom domains.
- It fails when Railway failed to issue a domain's certificate.
- It fails when a domain *not* behind Cloudflare has no valid certificate, because visitors are served Railway's.
- Behind the proxy, Cloudflare terminates TLS for visitors, so a certificate still "issuing" passes.

**X-12 The live commit includes every watched change.** Required, services built from a repo. *Why: in three projects a change silently never reached production:*
- cancelled CI with Railway waiting for it;
- a lost GitHub link;
- a Railway incident.

RW-L1 doesn't catch any of them, because nothing failed.
- The scorecard compares the live deployment's commit with the branch head through GitHub, and fails only when a newer commit changed a file the service's watch patterns cover.
- With no patterns, a service with a root directory watches that directory; any other service watches every file.
- Deployments that aren't live yet are left to RW-L1 to RW-L3.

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
- **With no watch patterns, a service with a root directory deploys only when that directory changes.** Measured: a README-only commit wasn't deployed to a service rooted at `/site`.
- **Private repos on GitHub Free** can't have branch protection, rulesets or secret scanning. Org settings (2FA, new-repo defaults) need an org owner's login to read.
- **GitHub Actions minutes running out** fails CI, and with `checkSuites` that stops every deploy.
- **Cloudflare in front of Railway uses SSL mode Full, not Full (strict).** Behind the proxy, a domain's Railway certificate can stay "issuing", and that's expected.
- **Cloudflare accepts TLS 1.0 and 1.1 by default.** Raise the minimum per zone.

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
- Every report leads with the jobs left: cases, settings and repo changes. Plan from that count, not from the number of findings, which grows with every service, zone and repo an item applies to.
- `--matrix` writes a Markdown status page for agents; `--html FILE` writes one self-contained report for people.

## 13. The standard checklist

Level: **R** required, **Rec** recommended, **N** next level. Checked by: **score**, **test**, **review**, **recorded**. Fixed by: **repo** (a change in the project's repo), **setting** (a provider setting), **case** (each one needs a look of its own), **drill** (practised and recorded).

| ID | Item | Level | Applies to | Checked by | Fixed by |
|---|---|---|---|---|---|
| RW-C1 | Config as code in the repo | R | repo-backed services | score | repo |
| RW-C2 | Railway reads no railway.json or railway.toml | R | every service | score | repo |
| RW-C3 | Variables stay out of the config file | R | repos with an IaC file | score, review | repo |
| RW-C4 | Live config matches the repo | Rec | repo-backed services | test | repo |
| RW-B1 | A current builder | R | repo-backed services | score | repo |
| RW-B2 | No watch pattern of /** | R | services with watch patterns | score | repo |
| RW-B3 | Watch patterns skip docs and Markdown | R | repo-backed services | score | repo |
| RW-B4 | One runtime version, pinned | Rec | repos | score | repo |
| RW-B5 | The build context leaves out docs and data | Rec | repos with docs/ or data/ | score | repo |
| RW-B6 | Builds don't depend on unpinned network fetches | Rec | repo-backed services | review | repo |
| RW-G1 | Production deploys from an allowed branch | R | repo-backed services | score | setting |
| RW-G2 | Deploys wait for CI where checks are required | Rec | repo-backed services | review | setting |
| RW-G3 | Services deploy from git | Rec | services not built from an image | score | setting |
| RW-R1 | The start command runs the process directly | R | web, worker | score, test | repo |
| RW-R2 | In-flight work finishes on SIGTERM | R | web, worker | test | repo |
| RW-R3 | The restart policy recovers | R | every service | score | repo |
| RW-R4 | Services that do work drain for at least 30 s | Rec | web, worker, cron | score | repo |
| RW-R5 | Draining covers the longest request | Rec | web that streams or uploads | review | repo |
| RW-R6 | The web process listens on $PORT | R | web | score, review | repo |
| RW-H1 | A health check that isn't the homepage | R | web | score | repo |
| RW-H2 | The health check reports real state | R | web, worker | test, review | repo |
| RW-H3 | Health check timeout set, 10 to 120 s | Rec | web | score | repo |
| RW-H4 | Long-running workers exit when stalled | Rec | worker | test, review | repo |
| RW-I1 | Images are pinned | R | image-backed services | score | setting |
| RW-I2 | Dockerfile base images are pinned | Rec | repos with a Dockerfile | score | repo |
| RW-E1 | One public entry point | Rec | web | score | setting |
| RW-E2 | Workers and cron have no public domain | Rec | worker, cron | score | setting |
| RW-E3 | The workspace restricts public TCP proxies | Rec | workspaces | score | setting |
| RW-V1 | Databases have no public TCP proxy | R | database | score | setting |
| RW-V2 | Every volume has a backup schedule | R | volumes | score | setting |
| RW-V3 | A restore has been done | N | volumes | recorded | drill |
| RW-V4 | Volumes have headroom | R | volumes | score | case |
| RW-M1 | Schema changes are ordered around the deploy | Rec | services with a database | review | repo |
| RW-L1 | The latest deployment didn't fail | R | every service | score | case |
| RW-L2 | No deployment waits for approval over an hour | R | every service | score | case |
| RW-L3 | Nothing stuck building over 30 minutes | Rec | every service | score | case |
| RW-L4 | Web services have an active deployment | R | web | score | case |
| RW-L6 | No variable change waits for a deploy | Rec | every service | score | case |
| RW-L7 | No crash loops | R | every service | score | case |
| RW-L8 | Crons keep running | R | cron services | score | case |
| RW-L9 | Few failed requests | Rec | web services | score | case |
| RW-L10 | Memory stays under its limit | Rec | every service | score | case |
| RW-F1 | Every project has a service | Rec | projects | score | case |
| RW-F2 | Project names are unique across workspaces | Rec | projects | score | case |
| RW-F3 | The repo carries the pointer stub, pinned | Rec | repos | score | repo |
| RW-N1 | Critical services run more than one replica | N | critical services | score | setting |
| RW-T1 | A rollback has been done | N | web | recorded | drill |
| GH-D1 | Dependabot alerts are on | R | repos that deploy | score | setting |
| GH-D2 | Dependabot security updates are on | R | repos that deploy | score | setting |
| GH-D3 | dependabot.yml covers every ecosystem and Actions | R | repos that deploy | score | repo |
| GH-D4 | No critical alert open over 7 days, no high over 30 | R | repos that deploy | score | case |
| GH-O1 | The org requires 2FA | R | orgs | score | setting |
| GH-O2 | New repos get Dependabot by default | Rec | orgs | score | setting |
| GH-S1 | Secret scanning is on | R | repos whose plan offers it | score | setting |
| GH-S2 | Push protection is on | R | repos whose plan offers it | score | setting |
| GH-S3 | No open secret-scanning alerts | R | repos whose plan offers it | score | case |
| GH-S4 | CodeQL on public repos | Rec | public repos | score | setting |
| GH-B1 | The deploy branch blocks force pushes and deletion | R | deploy branches, where the plan offers protection | score | setting |
| GH-B2 | The deploy branch requires status checks | Rec | deploy branches with CI, where the plan offers protection | score | setting |
| GH-A1 | Workflows declare permissions; the default token is read-only | R | repos with workflows | score | repo |
| GH-A2 | Actions are pinned | Rec | repos with workflows | score | repo |
| GH-A3 | id-token: write only in release workflows | Rec | repos with workflows | score, review | repo |
| GH-C1 | Push workflows are branch-limited and skip docs | R | repos with push workflows | score | repo |
| GH-C2 | Push workflows cancel superseded runs | R | repos with push workflows | score | repo |
| GH-C3 | Every job has a timeout | Rec | repos with workflows | score | repo |
| GH-C4 | Heavy suites run off the push path | Rec | repos with workflows | review | repo |
| GH-C5 | Schedules run at most daily | Rec | repos with scheduled workflows | score | repo |
| GH-C6 | Linux runners only | Rec | repos with workflows | score | repo |
| GH-P1 | Public repos have SECURITY.md and a license | R | public repos | score | repo |
| GH-P2 | Visibility matches intent | R | repos, when the fleet lists its public repos | score | setting |
| CF-S1 | SSL mode is Full | R | zones serving Railway domains | score | setting |
| CF-S2 | HTTPS always, TLS 1.2 minimum | R | zones serving Railway domains | score | setting |
| CF-S3 | HSTS is on | Rec | zones serving Railway domains | score | setting |
| CF-D1 | DNSSEC is on | N | zones serving Railway domains | score | setting |
| CF-K1 | Cache rules never cache API paths or every path | R | zones serving Railway domains | score | case |
| CF-K2 | robots.txt changes are purged | Rec | zones serving Railway domains | review | case |
| CF-E1 | Development Mode is off | Rec | zones serving Railway domains | score | setting |
| CF-T1 | Automation uses scoped API tokens | R | Cloudflare accounts | review | setting |
| SB-A1 | The Security Advisor reports no errors | R | Supabase projects | score | case |
| SB-A2 | The Performance Advisor reports no errors | Rec | Supabase projects | score | case |
| SB-B1 | The database is backed up daily | R | Supabase projects | score | setting |
| SB-B2 | Point-in-time recovery where loss is costly | N | Supabase projects | score | setting |
| SB-P1 | The project is running on supported Postgres | R | Supabase projects | score | case |
| SB-P2 | Memory fits the compute | Rec | Supabase projects | score | case |
| SB-P3 | Connections have headroom | Rec | Supabase projects | score | case |
| SB-P4 | No long-running transaction | Rec | Supabase projects | score | case |
| SB-N1 | Database connections must use SSL | Rec | Supabase projects | score | setting |
| SB-D1 | The database disk has headroom | R | Supabase projects | score | case |
| SB-D2 | Disk autoscale can still grow | Rec | Supabase projects on paid plans | score | case |
| SB-D3 | Free plan databases stay under quota | R | Supabase projects on the Free plan | score | case |
| SB-D4 | No replication slot holds WAL | Rec | Supabase projects | score | case |
| SB-C1 | config.toml is validated in CI | R | repos with supabase/config.toml | test | repo |
| SB-C2 | Migrations in the repo match production | Rec | repos with supabase/migrations | test | repo |
| SB-T1 | A restore has been practised | N | Supabase projects | recorded | drill |
| X-1 | Railway custom domains are proxied to their target | R | Railway custom domains | score | setting |
| X-2 | No DNS record points at a Railway target that's gone | R | zones serving Railway domains | score | case |
| X-3 | Cloudflare doesn't cache the health check | R | web services behind Cloudflare | score | case |
| X-4 | Railway services run near their Supabase database | Rec | Railway projects using Supabase | score | case |
| X-5 | Services reach Postgres through the pooler | Rec | Railway services using Supabase | review | case |
| X-6 | No secret-looking variable reaches a client build | R | every service | score | case |
| X-7 | Railway's CI wait is backed by required checks | Rec | services that wait for CI | score | setting |
| X-8 | The source repo and deploy branch exist, unarchived | R | services built from a repo | score | case |
| X-9 | Railway deploys the repo's default branch | Rec | services built from a repo | score | setting |
| X-11 | Each custom domain has a working certificate | Rec | Railway custom domains | score | case |
| X-12 | The live commit includes every watched change | R | services built from a repo | score | case |

## 14. Specs and sources

- Railway, Config as Code: deprecation of `railway.json` and `railway.toml` with a 2027-01-01 hard cutoff. Railway's 2026-08-20 changelog had announced a date a month earlier; the docs now name the later one. https://docs.railway.com/config-as-code (read 2026-11-30)
- Railway, Infrastructure as Code and `railway config` (plan, apply, migrate, cutover). https://docs.railway.com/infrastructure-as-code (read 2026-11-30)
- Railway public GraphQL API: `ServiceInstance`, `Deployment.meta.serviceManifest`, `tcpProxies`, `volumeInstanceBackupScheduleList`, `Environment.variables` (names only), read through `railway api describe`. (read 2026-11-18)
- Railway deployment records (`deployments` query): `meta.approvalReason` (`EXTERNAL_CONTRIBUTOR`), and SKIPPED deployments under leading-slash and `/**` watch patterns, read through `railway api`. (read 2026-11-19)
- GitHub REST API: `vulnerability-alerts`, `automated-security-fixes`, `dependabot/alerts`, `secret-scanning/alerts` (`hide_secret=true`), `code-scanning/default-setup`, `rules/branches`, branch protection, `actions/permissions/workflow`, `compare`, and the org endpoints, read through `gh api` with GET only. (read 2026-11-19)
- Railway, Working with domains: for Cloudflare-proxied custom domains use SSL/TLS mode Full; strict won't work as intended. https://docs.railway.com/networking/domains/working-with-domains (read 2026-11-19)
- Cloudflare API v4: `zones`, `zones/{id}/settings`, `dnssec`, `dns_records`, `rulesets/phases/http_request_cache_settings/entrypoint`, GET only; Cloudflare's published IP ranges, https://www.cloudflare.com/ips/ (read 2026-11-19)
- Railway `deploymentTriggers` (`checkSuites`, branch, repository), read through `railway api`. (read 2026-11-19)
- Supabase Management API: `v1/projects`, `database/backups`, `ssl-enforcement`, `network-restrictions`, `advisors/security` and `advisors/performance` (the last two experimental), GET only. https://supabase.com/docs/reference/api (read 2026-11-19)
- Supabase, Reports: the Memory commitment chart, `Committed_AS` against `CommitLimit`, as the leading sign of an out-of-memory kill; sustained swap activity, not swap held, as memory pressure (SB-P2). https://supabase.com/docs/guides/telemetry/reports (read 2026-11-30)
- Supabase CLI: `projects list`, `backups list`, `ssl-enforcement get`, `network-restrictions get` with `-o json`; `db advisors --linked` creates a login role, so it's left out. (read 2026-11-19)
- GitHub, plan features for private repositories (branch protection, rulesets, secret scanning, code scanning), read through the REST API's answers for free and Team orgs. (read 2026-11-18)
