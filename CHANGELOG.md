# Changelog

## 0.15.0 (2026-11-30)

The cutoff date is corrected, and three checks change. **Can newly fail:** nothing required. SB-P2 (recommended) now warns on swap activity, pages read back from swap, instead of swap in use. RW-L5 is gone, and CF-D1 is next level, so it never fails. The standard is 0.11.

- **The config cutoff is 2027-01-01.** Railway's docs now say `railway.json` and `railway.toml` "stop being read on 2027-01-01 (hard cutoff)". The scorecard said 2026-12-01, the date Railway's 2026-08-20 changelog announced, and from that day would have said Railway's docs say it stopped. RW-C1 and RW-C2, STANDARD.md, the adoption guide and the README name the new date, and the sources are re-read.
- **RW-L5 is removed.** A service that hasn't been deployed in 180 days is often a finished static site, not a forgotten one, and the check flagged those as work. The `staleDays` fleet value goes with it; a values file that still sets it is refused, so remove it.
- **CF-D1 (DNSSEC) is next level.** It matters most for domains that handle sign-ins, payments or email. Most resolvers don't check it, and a stale DS record at the registrar takes a domain offline for those that do.
- **SB-P2 judges swap activity, not swap in use.** The provider scrapes each database's metrics a second time, a minute after the first, and SB-P2 warns at 50 or more pages a second read back from swap. Without a second reading, SB-P2 is "not checked", never a pass.
  - **Why swap activity:** on one real fleet of 15 databases, swap in use warned on a database that wasn't short of memory and missed the one that was.
    - In two readings, the starved database read 230 and 126 pages a second back from swap. No other read more than 15, and most read none.
    - Memory commitment, also tried, warned on 9 databases at 90% and 5 at 100%. Linux doesn't enforce the commit limit there, so small instances run past it without harm.
  - **Fleet value:** `swapWarnPercent` is replaced by `swapInWarnPerSecond` (default 50).
  - **Cost:** about one more Supabase request per database. Supabase now reads alongside GitHub and Cloudflare, so the minute's wait mostly overlaps them.
  - **Measurements** add `swap_in_per_sec`, `memory_commit_pct` and `swap_in_pages_total`. The HTML Capacity section shows commitment and the swap-in rate, and the pages read back from swap between two saved runs.
- **RW-L2's fix** says to author commits as the GitHub account linked to a workspace member, before adding bot accounts to the workspace. Its fix no longer says later pushes are skipped: they wait.
- **The adoption guide** no longer calls a Railway account or workspace token read-only. Railway has no read-only token.

## 0.14.0 (2026-11-24)

Results you can trust. Nothing can newly fail. Some passes become "not checked", because the read behind them failed or was incomplete. The standard stays 0.10, with its Railway sources re-read.

- **A pass means it was read.** Five checks no longer pass on a read that didn't happen:
  - **GH-A1** is "not checked" when the default token setting couldn't be read, unless a workflow already fails it.
  - **CF-S2**, without a Cloudflare token, is "not checked" when the old-TLS probe got no answer. A timeout used to read as a refusal. Its text now says "TLS 1.0 or 1.1", which is what the probe offers.
  - **CF-S3**, without a token, is "not checked" when HTTPS didn't answer.
  - **Railway items** in a project Railway answered only in part (X-6 and RW-L6 among them) are "not checked". Failures stand, since what they rest on was read.
  - **X-12** is "not checked" when GitHub's compare listed its limit of 300 files and none of them is watched.
- **The config cutoff is one date, in one place** (`audit.ConfigCutoff`). RW-C1 and RW-C2 say Railway "stops reading" the old files before 2026-12-01 and, from that day, that Railway's docs say it stopped.
- **Dated sources get re-read.** A guard test fails once a date named by a STANDARD.md §14 source has passed, until the source is read again. It will fail on 2026-12-01, on purpose.
- **Slow statements are removed.** The provider no longer queries Supabase logs at all. The scrubbing replaced literals with patterns, and comments, unterminated strings, escaped quotes and unquoted values got through. The Logs permission is still needed, for the metrics scrape. The `slow_statements_24h` and `slowest_statement_ms` measurements stop.
- **The docs say what the tool does.** SECURITY.md covers all four providers and says what results and snapshots hold. The README's probe description, version pins and sample output are corrected, and a guard test keeps the pins in step.

## 0.13.0 (2026-11-24)

Jobs, not findings. Nothing can newly fail: no check changes, and results files are unchanged. The standard is 0.10.

- **Every item says what kind of work its fix is.** STANDARD.md §13 has a "Fixed by" column: `repo` (a change in the project's repo), `setting` (a provider setting), `case` (each one needs its own look) or `drill` (practised and recorded). A guard test keeps the column and the code in step, and keeps `drill` to the items checked by `recorded`.
- **Every report leads with the jobs left.** A finding is one item on one target, so a setting missing on forty zones is forty findings. A job is one case, one setting changed wherever it's missing, or one project's repo changes in a single pull request.
  - The terminal report ends with a `Work:` summary in place of `Most common:`. On a one-project run it is that project's to-do list.
  - `--history` opens with the job count and the previous saved run's. `--project` counts that project's work.
  - `--matrix` has a "Work to do" section first: cases, then settings, then repo changes by project. Its "Fleet-wide" section no longer lists what passed.
  - The HTML report has a "Jobs left" card and the same three lists, in place of the "Required failures" card, the by-item table and the "Needs attention" table. Cases keep their age and fix.
  - `--rules` prints each item's kind.
- **Nothing is saved for this.** The kinds come from the checklist in code, so every run already in a history folder is counted the same way.

## 0.12.1 (2026-11-20)

Nothing can newly fail. RW-R4 now warns, instead of failing as "unset", when a service's draining time is set only by the `RAILWAY_DEPLOYMENT_DRAINING_SECONDS` variable: Railway reads it, but it doesn't show in the service's settings and the scorecard reads variable names, never values. With the variable and the setting both set, the setting is scored and the reason names the second source.

## 0.12.0 (2026-11-19)

Request counts. Nothing can newly fail; the standard is unchanged at 0.9.

- **Every read prints how many API requests each provider was sent,** and the snapshot keeps the counts (`requests`). Saved runs record them as fleet-level measurements (`api_requests_railway` and so on), so load shows over time next to each provider's rate limit.
- Outside-in probes of a fleet's own domains aren't API requests and aren't counted. A rate-limit retry counts once, except Cloudflare's, which is counted per HTTP request.

## 0.11.0 (2026-11-19)

Slow statements. Nothing can newly fail; the standard is unchanged at 0.9.

- **The Supabase provider reads the last day's slow-statement log** (Postgres's `duration:` lines and auto_explain plans, up to 500), one logs query per project, and fingerprints each line as it reads it: every literal becomes `?`, and a Data API call is named by its function. It keeps the 10 slowest shapes in total per project.
- **The HTML Capacity section** lists the 20 slowest shapes across the fleet, by total time. They're shown in that run's report only and never saved.
- **Measurements:** each project's slow-statement count and slowest duration for the day.
- **Guard:** the Supabase package may not name an endpoint that runs SQL against the database.

## 0.10.0 (2026-11-19)

The HTML report's Capacity section. Nothing can newly fail; the standard is unchanged at 0.9.

- **Storage:** every volume and Supabase disk, fullest first, with its change since the previous saved run and, for volumes, a rough "full in" from the growth rate (needs runs a day or more apart).
- **Railway services:** 30-day CPU and memory (peak and 95th percentile), replicas and p95 latency, largest memory first. Hints: idle for the window, replicas all idle, memory peak up by half (often a leak).
- **Supabase databases:** memory and swap, connections, cache hit ratio and average query time at the run, and the deadlocks, rollbacks, commits and temp-file spill since the previous run. A total that went down is reported as a stats reset.
- **Railway usage:** each project's estimated CPU and memory as monthly averages, and network out, with a hint when one is up by half.
- Only the HTML report shows capacity; the Markdown status page, usually committed, doesn't.
- Sizes are decimal GB, as the Railway and Supabase dashboards show them, in the report and in SB-D1 and SB-D2's reasons.
- Each service's replica count is recorded as a measurement.

## 0.9.0 (2026-11-19)

Supabase health from the metrics scrape. **Can newly fail:** nothing required; SB-D4 and SB-P2 to SB-P4 (recommended) can warn. Standard version 0.9.

- **SB-D4 No replication slot holds WAL:** warns when a slot is 1 GB behind.
- **SB-P2 Memory fits the compute:** warns at 70% swap used, Supabase's own sign that the compute doesn't fit.
- **SB-P3 Connections have headroom:** warns at 80% of the database's max connections, which the scrape reports directly.
- **SB-P4 No long-running transaction:** warns when one has been open an hour.
- **New fleet values:** `swapWarnPercent`, `connectionWarnPercent`, `slotLagWarnMB`, `longTransactionMinutes`.
- **Measurements:** the scrape's readings (memory, swap, connections, WAL size, longest transaction) and running totals (commits, rollbacks, deadlocks, cache hits and reads, temporary bytes, statements and their time). The change in a total between two saved runs is what happened in between.
- The provider keeps only the project's own database's series, so a read replica's readings can't stand in for it.

## 0.8.0 (2026-11-19)

Railway health from what services are doing. **Can newly fail:** RW-L7 and RW-L8 (required), RW-L9 and RW-L10 (recommended). Standard version 0.8.

- **RW-L7 No crash loops:** 3 or more crashed deployments in 7 days, or a crashed instance in the live deployment, fails; a restarting one warns.
- **RW-L8 Crons keep running:** fails when Railway's next run time is over an hour past.
- **RW-L9 Few failed requests:** warns when 1% or more of up to 1,000 sampled requests from the last day were 5xx. Only status, duration and the upstream-error flag are read.
- **RW-L10 Memory stays under its limit:** warns when the 30-day hourly peak reached 80% of the limit.
- **New fleet values:** `crashLoopCount`, `errorRatePercent`, `memoryWarnPercent`.
- **Measurements:** per service, CPU and memory peak and 95th percentile, crash count, request error rates and p95 latency; per project, Railway's estimated monthly usage.
- **The Railway collector** reads, per project, crashed deployments, metrics and estimated usage, and per web service a request sample: about 120 more requests a run. `Options.Now` anchors the windows.

## 0.7.0 (2026-11-19)

Supabase disk checks. **Can newly fail:** SB-D1 and SB-D3 (required), SB-D2 (recommended). Standard version 0.7.

- **SB-D1 The database disk has headroom:** warns at 80% and fails at 90%, the levels volumes use, and fails whenever the database is in read-only mode.
- **SB-D2 Disk autoscale can still grow:** the disk against autoscale's maximum (200 GB unless the project sets one), on paid plans.
- **SB-D3 Free plan databases stay under quota:** the database against the Free plan's 500 MB.
- **The Supabase provider** reads the disk, read-only mode, compute size and the Prometheus metrics scrape with a token. The token needs four more read permissions: Logs, Read-only Mode, Add-ons and Disk Config.
- **Measurements:** each project's disk and database sizes.
- **SB-B1's reason** gives the last backup's age.

## 0.6.0 (2026-11-19)

The first step of capacity checks. **Can newly fail:** RW-V4 (required). Standard version 0.6.

- **RW-V4 Volumes have headroom:** warns at 80% of a volume's size and fails at 90%. The levels are fleet values (`diskWarnPercent`, `diskFailPercent`). The snapshot's volume `sizeMB` is now `usedMB`, next to the new `limitMB`.
- **Results schema 2.** Saved runs keep measurements: numbers such as each volume's used and total size, for growth over time. Each item's title, level and fix are written once per file instead of on every finding, and files are compact JSON: about half the size. Schema 1 files still load.
- **History keeps a run at least daily.** `--save` still skips a run whose findings match the latest saved run, but only while that run is under a day old.
- **Rate limits:** every transport (Railway, GitHub, Cloudflare, Supabase) waits once when a provider says it's busy, if the wait is a minute or less, then retries once. It never loops.
- The Supabase CLI path keeps the first line of the CLI's error output.

## 0.5.0 (2026-11-19)

Supabase is scored. **Can newly fail:** SB-A1, SB-B1 and SB-P1 (required), and SB-A2, SB-N1 and X-4 (recommended). Standard version 0.5.

- **The Supabase provider** reads every project the login can see: status, Postgres version, backups and point-in-time recovery, SSL enforcement and network restrictions. With a personal access token it reads the Management API, GET only, and the Security and Performance Advisors. Without one it runs the `supabase` CLI's read-only commands, and the advisors report "not checked".
- **Linking:** a Supabase project's findings are filed under the Railway project that uses it, through a clone's `supabase/.temp/project-ref`, the new `supabaseLinks` fleet value, or a name that matches ignoring punctuation. An unlinked project is filed under its own name.
- **New items:** SB-A1, SB-A2, SB-B1, SB-B2 (next level), SB-P1, SB-N1, SB-T1 (recorded), X-4 (scored); SB-C1 (required, test), SB-C2 (test) and X-5 (review) are listed on every run.
- **Guard:** the Supabase package may not name a CLI subcommand that writes, or `db advisors`, which creates a login role.
- **The CLI runs in an empty temporary directory,** because `supabase` caches the project it's asked about in `./supabase/.temp`. Run from inside a repo, it would otherwise leave that file there.

## 0.4.2 (2026-11-19)

Nothing can newly fail. Reports now name the standard version correctly (0.4); they said 0.1. A guard test keeps `audit.StandardVersion` equal to STANDARD.md's `**Version:**` line.

## 0.4.1 (2026-11-19)

From the first run with a Cloudflare token (86 zones). **Can newly fail:** X-2 now covers every zone the token reads, not only zones serving Railway domains. Everything else here only removes false failures.

- **X-2** probes each candidate record from outside. Railway's "Application not found" fails; a Cloudflare redirect answering first only warns.
- **CF-S2** accepts HTTPS enforced by the origin's redirect, and **CF-S3** accepts HSTS sent by the origin.
- **CF-K1** counts only rules that apply to a Railway domain's host. It matches `/api` prefixes, not single pages under `/api`, and not rules that exclude `/api`.
- **X-3** matches the exact health path.
- **Cache-rule host matching** uses whole host names, so `media.example.com` no longer counts as `example.com`.
- **Probes** record the HTTPS status, Railway's "Application not found" answer, and Cloudflare-side redirects.

## 0.4.0 (2026-11-19)

Cloudflare is scored. **Can newly fail:**
- CF-S1, CF-S2 and CF-K1;
- X-1, X-2 and X-3 (Required);
- CF-S3, CF-D1, CF-E1 and X-11 (Recommended).

Without a token, the items that need the API are "not checked", and the outside-in probe still scores CF-S2, CF-S3 and X-1.

- **Cloudflare provider:**
  - reads zones, settings, DNSSEC, DNS records and cache rules with a read-only token, GET only (a guard test checks this);
  - takes the token from `CLOUDFLARE_API_TOKEN` or a chmod-600 file, and refuses a file others can read;
  - probes each Railway custom domain from outside: DNS against Cloudflare's IP ranges, HTTP-to-HTTPS, HSTS, TLS 1.1.
- **CF-S1 passes SSL mode Full, warns on strict, and fails Flexible or Off,** following Railway's documentation: strict won't work as intended behind Railway.
- **The Railway collector** reads each custom domain's required DNS target, so X-1 and X-2 can tell a live record from a dangling one.
- **X-10 is folded into X-1.**
- **X-11** fails only when a certificate failed to issue, or when a domain not behind Cloudflare lacks a valid one. Behind the proxy, "issuing" is expected.
- **The text report** collapses repeated "not checked" lines into one per item and reason, with a count.

## 0.3.0 (2026-11-19)

GitHub is scored. **Can newly fail:**
- every GitHub item;
- X-8 and X-12 (Required).

`--providers railway` turns GitHub off.

- **GitHub provider:**
  - reads through `gh api` or `GITHUB_TOKEN`, GET only: repo security settings, Dependabot and secret-scanning alerts (counted with `hide_secret=true`), CodeQL, deploy-branch protection (rulesets and classic), the default Actions token, org plan, 2FA and new-repo defaults;
  - compares each live deployment's commit with its branch head.
- **Workflow and Dependabot parsing** from local clones: triggers, path filters, cancellation, job timeouts, schedules, runners, action pins, permissions and `id-token`.
- **GitHub items:**

  | Group | Items |
  |---|---|
  | Dependabot | GH-D1 to GH-D4 |
  | Org | GH-O1, GH-O2 |
  | Secret and code scanning | GH-S1 to GH-S4 |
  | Deploy branch | GH-B1, GH-B2 |
  | Actions | GH-A1 to GH-A3 |
  | CI cost | GH-C1 to GH-C6 |
  | Public repos | GH-P1, GH-P2 |

  Items the plan can't support report "not available on this plan".
- **Cross-provider:**
  - X-7: Railway's CI wait is backed by required checks.
  - X-8: the source repo and branch exist, unarchived.
  - X-9: Railway deploys the default branch.
  - X-12: the live commit includes every watched change. With no patterns, a root directory bounds what's watched.
- **The Railway collector** reads each service's deploy trigger (branch, repository, `checkSuites`).
- **Values:** `alertCriticalDays` (7), `alertHighDays` (30) and `publicRepos`.

## 0.2.0 (2026-11-19)

From the commit history of six projects, about 16,000 commits, plus Railway's deployment records. **Can newly fail:**
- RW-B2 becomes Required.
- Three checks are stricter: RW-B3 (the Dockerfile must be covered), RW-R4 (now workers and crons), and RW-R6, which is new and Required.
- Several new Recommended items.

One is looser: RW-H1 now warns on `/` instead of failing.

- **RW-B2 targets `/**`.** Measured on Railway: `/**` matched nothing and skipped every deploy, twice, while `!/docs/**` and `/cmd/api/**` worked. Required, because it's silent.
- **RW-B3:** an allow-list must cover the Dockerfile, since a change to it alone must deploy. Allow-lists are preferred for multi-service repos. Prove both directions after a change.
- **RW-R4** covers workers and crons. Railway documents no draining default, and one worker lost interrupted runs for months.
- **RW-H1:** `/` warns. It's right for a static file server.
- **RW-H2:** whether dependencies count is a written choice.
- **RW-H3:** migrations aren't a reason for a slow start (see RW-M1).
- **RW-L2** names the approval reason and the commit author (`EXTERNAL_CONTRIBUTOR`).
- **RW-C2's how-to:** check the generated file against the deployment's manifest, and delete the old file only after cutover.
- **New:**

  | ID | Item | Level |
  |---|---|---|
  | RW-R6 | listens on `$PORT` | Required |
  | RW-G3 | deploys from git | Recommended |
  | RW-L6 | no variable change waits for a deploy | Recommended |
  | RW-B4 | one runtime version, pinned | Recommended |
  | RW-B5 | build context leaves out docs and data | Recommended |
  | RW-I2 | Dockerfile base images pinned | Recommended |
  | RW-B6 | no unpinned network fetches | Recommended, review |
  | RW-H4 | workers exit when stalled | Recommended, test/review |
  | RW-M1 | schema changes ordered around the deploy | Recommended, review |

- **The collector** reads each deployment's approval reason and commit author, and when each service's variables last changed.
- **Repo scanning** reads Node versions, Dockerfile base images, ignore files and docs/data folders.
- **Sixteen new gotchas in §10.**

## 0.1.0 (2026-11-18)

The first pre-release. Railway is scored; GitHub, Cloudflare and Supabase are drafts. Everything can newly fail, since nothing was scored before.

- **STANDARD.md v0.1:** principles, the fleet's evidence, what applies to which kind of service, 34 Railway items and one cross-provider item (X-6), with a checklist the code is tested against.
- **`deployment-audit`:**
  - reads Railway through the `railway` CLI or `RAILWAY_API_TOKEN`, read-only, and reads each deployment's manifest as the effective config;
  - reads local clones for config files, IaC variable ownership and the pointer stub, including declines;
  - classifies services as web, worker, cron, database or utility-image.
- **Reports:** text, JSON, a Markdown status page (`--matrix`) and a self-contained HTML report (`--html`).
- **History:** `--save` (skipped when nothing changed), `--history` timelines (first seen, fixed, regressed, days open), and `--compare`.
- **Fleet values (`--values`)** and drills recorded by hand (`--recorded`).
