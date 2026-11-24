# Security

The scorecard only reads. Every Railway call is a GraphQL query, and every GitHub, Cloudflare and Supabase call is a GET. The `supabase` CLI runs only `list` and `get` commands. Guard tests look for a write in the source and fail the build; they are pattern checks, so a change to a provider package still needs a person to read it.

If you find a way it could change, harm or leak data from a fleet it audits, or from the machine that runs it, please report it privately to privacy@geeksinthewoods.com rather than opening a public issue. We'll reply within a week.

## What it reads

- **Railway:** projects, services, deployments and their manifests, variable names (never values), volumes and backup schedules, 30 days of CPU and memory, usage estimates, and up to 1,000 recent requests per web service as status, duration and an error flag (no path, address or user agent).
- **GitHub:** repo and org security settings, counts and ages of open alerts (secret alerts with `hide_secret=true`), branch protection, Actions token permissions, and the file names changed between a deployed commit and its branch head.
- **Cloudflare:** each zone's settings, DNSSEC state, DNS records and cache rules.
- **Supabase:** project settings, backups, advisor titles, disk and compute size, and the metrics scrape. No logs, no SQL, no table data.
- **From outside:** for each Railway custom domain, and each DNS record that points at Railway, one DNS lookup and three connections, with no redirects followed.
- **It never reads** a variable's value, a secret, a log line, or the `railway` CLI's token file. Tokens for Cloudflare and Supabase come from the environment or a file that only you can read, and are never printed.

## What it writes, and what that holds

- **Results** (`--save`, `--json`, the Markdown status page, the HTML report): findings, measurements and read problems. A finding's text can name a domain, a DNS target and the addresses it resolves to, a cache rule, a commit author, a start command, a variable name, a repo or a workflow file. A read problem can quote the first line of a provider's error.
- **Snapshots** (`--snapshot`): everything that was read and kept, including every DNS record of each zone the Cloudflare token can see, and the paths of local clones.
- None of this is secret, and all of it describes how a fleet is built. Keep results and snapshots where the fleet's operators can read them, and decide deliberately before committing them to a repo others can see.
- The HTML report is rendered with Go's `html/template`, which escapes every value, and loads nothing from the network.

## Limits on what it does

- Every provider request goes through one function per transport, with a timeout. Every HTTP response is size-capped.
- On a rate-limit answer it waits once and retries once, never in a loop.
- A read that fails or comes back incomplete should make its items "not checked", never a pass. Known gaps: two recommended Supabase checks (SB-D4, SB-P4) read a missing metric as zero, and a few failed reads are scored as a failure where "not checked" would be truer.

Run it only against fleets you run, or with the owner's permission.
