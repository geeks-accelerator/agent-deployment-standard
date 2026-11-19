# Changelog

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
