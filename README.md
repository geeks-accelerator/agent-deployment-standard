# Agent Deployment Standard

**A deployment standard your coding agents follow: Railway, GitHub, Cloudflare and Supabase.** It comes with a read-only scorecard, `deployment-audit`, that checks your live deployments against the standard.

> **Status: pre-release.** Nothing is scored yet. Railway comes first (v1), then GitHub, Cloudflare and Supabase, one provider per major version.
>
> What works today is the read-only collector:
>
> ```
> go run ./cmd/deployment-audit --snapshot --repos-under ~/projects > snapshot.json
> ```
>
> It reads every Railway project your `railway` login can see (or `RAILWAY_API_TOKEN`), plus your local clones' config files, and prints one JSON snapshot. Variable values and commit messages are never read.

## What it will do

- **Score each deployment** against `STANDARD.md`. Every item has an ID, a level, the harm it prevents and a "done when". The scorecard prints pass, warn or fail for each item, with the reason.
- **Check across providers.** For example, whether every Railway custom domain is proxied in Cloudflare, and whether the branch Railway deploys from is the one GitHub protects.
- **Stay read-only.** It never deploys, applies config or changes a setting, and it never fetches secret values.
- **Have no dependencies:** Go standard library only.

## Covers

Railway, GitHub, Cloudflare and Supabase, and nothing else. It isn't tested against other platforms.

## License

MIT
