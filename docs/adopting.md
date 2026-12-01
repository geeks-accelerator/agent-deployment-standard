# Adopting the standard: instructions for a project's agent

To switch a project over, give its coding agent one line:

> Adopt the Agent Deployment Standard in this repo by following https://github.com/geeks-accelerator/agent-deployment-standard/blob/v[version]/docs/adopting.md

Everything below is for that agent.

1. **Score the project.** Run `deployment-audit --project [railway-project] --repo .` from the repo. It's read-only. Exit code 1 means a required item failed.
   - With no Railway login on this machine, set `RAILWAY_API_TOKEN` to an account or workspace token. Railway has no read-only token, so the token can do anything its owner can; the scorecard only ever sends queries, and guard tests fail on any write.

2. **Add the pointer stub (one commit).**
   - Put the stub from [STANDARD.md §11](../STANDARD.md#11-adopting-the-standard-in-a-repo) in `CLAUDE.md` or `AGENTS.md`, linked at the latest release tag, not `main`.
   - Keep project-specific notes there.
   - Add one rule for yourself: after changing deployment settings, run the scorecard again.

3. **Fix what it reports,** required items first. STANDARD.md has the reason and the fix for each ID. The scorecard's "Work" lines sort it for you: "Repo changes" are yours to make in one pull request, "Settings" are the owner's to change (step 6), and "Cases" each need a look before anyone changes anything. Four rules:
   - **Change Railway settings in `.railway/railway.ts`** (or `.py`/`.go`, matching the repo's language), preview with `railway config plan`, and **ask the owner before `railway config apply`**.
   - **Decline in writing.** If an item doesn't fit, add `- RW-ID: reason` (or `- RW-ID (service): reason`) under "Declined items" in the stub. Never fake a pass.
   - **Every restriction names the harm it prevents.** Don't add approval gates, replicas or CI runs "to be safe".
   - **Push at the end of a task, not after every commit.** Every push to the deploy branch can start a CI run and a Railway build. Ten pushes in ten minutes can mean ten full runs.

4. **Add the guard tests the scorecard can't run.** These are the `test` items:
   - **RW-R1 and RW-R2:** a test that fails if the start command goes back to `npm run` or a shell without `exec`, and one that checks the server drains on SIGTERM.
   - **RW-H2:** a test that the health endpoint reports real state (a database ping, a worker heartbeat), not a constant `ok`.
   - **RW-C4:** `railway config plan` in CI, expecting no changes.

5. **Re-score and report.** Run the scorecard again and report the before and after: the score per level, what's fixed, and what you declined and why.

6. **Ask the owner before anything public or hard to undo,** and for every item the checklist marks "fixed by setting": `railway config apply` or `cutover`, deleting a service or volume, changing a domain or DNS, database migrations, repo or org settings.

## Lessons from the fleet the standard came from

- **Railway reads `railway.json` and `railway.toml` only until 2027-01-01,** a hard cutoff.
  - Migrate with `railway config migrate --show`, then `--apply`.
  - Check the generated file against what the latest deployment actually ran (`deployment-audit --snapshot`). The tool has generated the wrong builder and health check.
  - Then plan, `cutover` (reversible with `undo`), and plan again showing "up to date".
  - Delete the old file only after cutover clears the service's config-file path. Deleting it first broke deploys.
- **`railway config init` imports the service settings,** which can be stale. Compare them with the deployment's manifest before applying anything.
- **Stop on any plan that would destroy or replace** a service, volume, domain, database or network. Never use `--confirm-destructive`.
- **Service settings aren't always what ran.** A config file or a detected Dockerfile can decide the builder, start command or health check without the service settings showing it. Trust the deployment's manifest; the scorecard reads it.
- **`npm run start` swallows SIGTERM,** so in-flight requests die on every deploy. Start the server directly.
- **`ON_FAILURE` with 3 retries left a worker permanently dead** after three transient errors. Use `ALWAYS`, or at least 10 retries.
- **The watch pattern `/**` matched nothing** and skipped every deploy, twice. Patterns are relative to the repo root even when the service has a root directory.
- **An allow-list of watch patterns must include the Dockerfile and `.dockerignore`.** A change to them alone must still deploy.
- **After changing watch patterns, push something that must deploy and check that it does.** Not only that a docs push is skipped.
- **A health check pointed at `/`** checks the homepage, not the service.
- **A deploy waiting for approval holds every later push** until someone approves or removes it. Railway holds pushes from commit authors who aren't workspace members (`EXTERNAL_CONTRIBUTOR`).
- **Variables are captured per deployment.** After changing one, redeploy.
- **Migrations go in the pre-deploy command, never at startup.** Expand before the code that needs it, and contract after the code stops using it.
- **Test SIGTERM in the production image** with `docker stop`. Macs and Debian handle shell signals differently.
- **CI cost comes from pushes.** A workflow on `push` with no `paths-ignore` and no `cancel-in-progress` runs in full for every docs commit and every rapid-fire push. See [recipes.md](recipes.md).
