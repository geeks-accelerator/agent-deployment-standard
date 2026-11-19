# Changelog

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
