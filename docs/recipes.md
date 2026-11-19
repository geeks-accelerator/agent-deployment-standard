# Recipes

Working snippets for the most common fixes. Placeholders are in `[brackets]`.

## RW-B3: watch patterns that skip docs

In `.railway/railway.ts`:

```ts
build: {
  builder: "RAILPACK",
  // Docs and Markdown don't deploy. No leading slash: patterns are repo-root relative (RW-B2).
  watchPatterns: ["**", "!docs/**", "!**/*.md"],
},
```

For a service that uses only part of the repo, list what it reads instead: `["apps/[service]/**", "packages/shared/**", "package-lock.json"]`.

## RW-R1, RW-R3, RW-R4, RW-H1, RW-H3: a web service's deploy settings

```ts
deploy: {
  startCommand: "node [server.js]",     // not `npm run start`: npm doesn't pass SIGTERM on
  restartPolicyType: "ALWAYS",
  drainingSeconds: 30,                  // longer for uploads or streamed responses (RW-R5)
},
healthcheck: "/api/health",             // cheap, and reports real state (RW-H2)
healthcheckTimeout: 60,
```

For Next.js, `node node_modules/next/dist/bin/next start` runs the server directly.

## RW-C3: variables stay in Railway

```ts
return project("[project]", {
  variables: { managed: false },
  resources: [web],
});
```

## RW-C1: keeping `.railway/railway.ts` small on npm

`railway.ts` needs Railway's `railway` package in `.railway/`. Keep that supply chain minimal:

- Pin it exactly in `.railway/package.json` (`"railway": "[x.y.z]"`, no `^`), and commit `package-lock.json`.
- Install with `npm ci --ignore-scripts` in `.railway/`.
- Add `.railway` to Dependabot:

```yaml
- package-ecosystem: npm
  directory: /.railway
  schedule:
    interval: weekly
```

For a Go or Python repo, `railway config migrate --lang go` (or `py`) writes the file in the repo's own language instead.

## GH-C1, GH-C2, GH-C3: CI that doesn't run for every push

```yaml
on:
  push:
    branches: [main]
    paths-ignore: ["docs/**", "**/*.md"]
  pull_request:
    paths-ignore: ["docs/**", "**/*.md"]

concurrency:
  group: ${{ github.workflow }}-${{ github.ref }}
  cancel-in-progress: true

permissions:
  contents: read

jobs:
  check:
    runs-on: ubuntu-latest
    timeout-minutes: 10
    steps:
      - uses: actions/checkout@v7
      # type check, unit tests, build: the fast path only.
      # e2e, full matrices and audits run on pull_request, a schedule or workflow_dispatch (GH-C4).
```

Keep the CI `paths-ignore` and the Railway watch patterns in step, so neither runs for a change the other ignores.

## GH-D3: a `dependabot.yml` that covers the repo

```yaml
version: 2
updates:
  - package-ecosystem: npm
    directory: /
    schedule:
      interval: weekly
  - package-ecosystem: npm          # .railway/railway.ts's one dependency
    directory: /.railway
    schedule:
      interval: weekly
  - package-ecosystem: docker       # pinned FROM lines (RW-I2)
    directory: /
    schedule:
      interval: weekly
  - package-ecosystem: github-actions
    directory: /
    schedule:
      interval: weekly
```

## CF-S1, CF-S2, CF-S3: a Cloudflare zone in front of Railway

In the zone's **SSL/TLS** settings:
- **Overview:** SSL mode **Full**. Not Flexible, which loops on Railway's HTTPS redirect; not Full (strict), which Railway's docs say won't work as intended.
- **Edge Certificates:** Always Use HTTPS on; Minimum TLS Version 1.2; HSTS on once every hostname serves HTTPS.

Each Railway custom domain is a **proxied** (orange cloud) CNAME to the target Railway shows for it (X-1).

## RW-V2: a volume backup schedule

In the Railway dashboard: the service, then **Volumes**, then **Backups**, then add a daily schedule. Then restore once into a scratch service and record the date (RW-V3).
