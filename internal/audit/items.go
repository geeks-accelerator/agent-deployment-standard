package audit

// items is the checklist the scorecard runs, in STANDARD.md order. A guard
// test keeps it identical to STANDARD.md §13: same IDs, same levels.
var items = []Item{
	{ID: "RW-C1", Title: "Config as code in the repo", Level: Required, AppliesTo: "repo-backed services", CheckedBy: []string{"score"},
		Fix: "Add .railway/railway.ts (or .py/.go): `railway config init`, then `railway config plan`."},
	{ID: "RW-C2", Title: "Railway reads no railway.json or railway.toml", Level: Required, AppliesTo: "every service", CheckedBy: []string{"score"},
		Fix: "`railway config migrate --show`, `--apply`, then `railway config migrate cutover`; delete the old file in the same commit."},
	{ID: "RW-C3", Title: "Variables stay out of the config file", Level: Required, AppliesTo: "repos with an IaC file", CheckedBy: []string{"score", "review"},
		Fix: "Declare `variables: { managed: false }` and keep values in Railway."},
	{ID: "RW-C4", Title: "Live config matches the repo", Level: Recommended, AppliesTo: "repo-backed services", CheckedBy: []string{"test"}},
	{ID: "RW-B1", Title: "A current builder", Level: Required, AppliesTo: "repo-backed services", CheckedBy: []string{"score"},
		Fix: "Build with RAILPACK, or DOCKERFILE when the repo has one."},
	{ID: "RW-B2", Title: "No watch pattern of /**", Level: Required, AppliesTo: "services with watch patterns", CheckedBy: []string{"score"},
		Fix: "Replace `/**` with `**`: Railway matched nothing against `/**` and skipped every deploy."},
	{ID: "RW-B3", Title: "Watch patterns skip docs and Markdown", Level: Required, AppliesTo: "repo-backed services", CheckedBy: []string{"score"},
		Fix: "Set watch patterns: list what the service builds from, or at least `[\"**\", \"!docs/**\", \"!**/*.md\"]`; keep the Dockerfile covered."},
	{ID: "RW-B4", Title: "One runtime version, pinned", Level: Recommended, AppliesTo: "repos", CheckedBy: []string{"score"},
		Fix: "Name one Node version (major.minor at least) and use it in engines, .nvmrc and the Dockerfile FROM."},
	{ID: "RW-B5", Title: "The build context leaves out docs and data", Level: Recommended, AppliesTo: "repos with docs/ or data/", CheckedBy: []string{"score"},
		Fix: "Add a .dockerignore (or .railwayignore) that leaves out docs/ and data/; list node_modules too."},
	{ID: "RW-B6", Title: "Builds don't depend on unpinned network fetches", Level: Recommended, AppliesTo: "repo-backed services", CheckedBy: []string{"review"}},
	{ID: "RW-G1", Title: "Production deploys from an allowed branch", Level: Required, AppliesTo: "repo-backed services", CheckedBy: []string{"score"},
		Fix: "Point the production service at main."},
	{ID: "RW-G2", Title: "Deploys wait for CI where checks are required", Level: Recommended, AppliesTo: "repo-backed services", CheckedBy: []string{"review"}},
	{ID: "RW-G3", Title: "Services deploy from git", Level: Recommended, AppliesTo: "services not built from an image", CheckedBy: []string{"score"},
		Fix: "Connect the service to its GitHub repo and branch, or decline with the reason it's uploaded."},
	{ID: "RW-R1", Title: "The start command runs the process directly", Level: Required, AppliesTo: "web, worker", CheckedBy: []string{"score", "test"},
		Fix: "Start with `node ...` or the binary itself; end a shell script with `exec`."},
	{ID: "RW-R2", Title: "In-flight work finishes on SIGTERM", Level: Required, AppliesTo: "web, worker", CheckedBy: []string{"test"}},
	{ID: "RW-R3", Title: "The restart policy recovers", Level: Required, AppliesTo: "every service", CheckedBy: []string{"score"},
		Fix: "Use ALWAYS, or ON_FAILURE with at least 10 retries (NEVER only for cron)."},
	{ID: "RW-R4", Title: "Services that do work drain for at least 30 s", Level: Recommended, AppliesTo: "web, worker, cron", CheckedBy: []string{"score"},
		Fix: "Set drainingSeconds to at least 30, and longer than the code's own shutdown deadline."},
	{ID: "RW-R5", Title: "Draining covers the longest request", Level: Recommended, AppliesTo: "web that streams or uploads", CheckedBy: []string{"review"}},
	{ID: "RW-R6", Title: "The web process listens on $PORT", Level: Required, AppliesTo: "web", CheckedBy: []string{"score", "review"},
		Fix: "Drop the hard-coded port; listen on the PORT Railway sets."},
	{ID: "RW-H1", Title: "A health check that isn't the homepage", Level: Required, AppliesTo: "web", CheckedBy: []string{"score"},
		Fix: "Serve a cheap health endpoint and set healthcheckPath to it."},
	{ID: "RW-H2", Title: "The health check reports real state", Level: Required, AppliesTo: "web, worker", CheckedBy: []string{"test", "review"}},
	{ID: "RW-H3", Title: "Health check timeout set, 10 to 120 s", Level: Recommended, AppliesTo: "web", CheckedBy: []string{"score"},
		Fix: "Set healthcheckTimeout explicitly, between 10 and 120 seconds."},
	{ID: "RW-H4", Title: "Long-running workers exit when stalled", Level: Recommended, AppliesTo: "worker", CheckedBy: []string{"test", "review"}},
	{ID: "RW-I1", Title: "Images are pinned", Level: Required, AppliesTo: "image-backed services", CheckedBy: []string{"score"},
		Fix: "Pin the image to a full version or a digest."},
	{ID: "RW-I2", Title: "Dockerfile base images are pinned", Level: Recommended, AppliesTo: "repos with a Dockerfile", CheckedBy: []string{"score"},
		Fix: "Pin each FROM to at least major.minor (node:26.12-bookworm-slim), and let Dependabot move it."},
	{ID: "RW-E1", Title: "One public entry point", Level: Recommended, AppliesTo: "web", CheckedBy: []string{"score"},
		Fix: "Remove the *.up.railway.app domain once the custom domain is live."},
	{ID: "RW-E2", Title: "Workers and cron have no public domain", Level: Recommended, AppliesTo: "worker, cron", CheckedBy: []string{"score"},
		Fix: "Remove the domain; reach the service over the private network."},
	{ID: "RW-E3", Title: "The workspace restricts public TCP proxies", Level: Recommended, AppliesTo: "workspaces", CheckedBy: []string{"score"},
		Fix: "Turn on the workspace policy that restricts public TCP proxies."},
	{ID: "RW-V1", Title: "Databases have no public TCP proxy", Level: Required, AppliesTo: "database", CheckedBy: []string{"score"},
		Fix: "Remove the TCP proxy; connect over the private network."},
	{ID: "RW-V2", Title: "Every volume has a backup schedule", Level: Required, AppliesTo: "volumes", CheckedBy: []string{"score"},
		Fix: "Add a daily backup schedule to the volume."},
	{ID: "RW-V3", Title: "A restore has been done", Level: Next, AppliesTo: "volumes", CheckedBy: []string{"recorded"},
		Fix: "Restore a backup to a scratch service and record the date."},
	{ID: "RW-M1", Title: "Schema changes are ordered around the deploy", Level: Recommended, AppliesTo: "services with a database", CheckedBy: []string{"review"}},
	{ID: "RW-L1", Title: "The latest deployment didn't fail", Level: Required, AppliesTo: "every service", CheckedBy: []string{"score"},
		Fix: "Read the build or deploy log, fix it and redeploy."},
	{ID: "RW-L2", Title: "No deployment waits for approval over an hour", Level: Required, AppliesTo: "every service", CheckedBy: []string{"score"},
		Fix: "Approve or remove the waiting deployment; later pushes are skipped until then."},
	{ID: "RW-L3", Title: "Nothing stuck building over 30 minutes", Level: Recommended, AppliesTo: "every service", CheckedBy: []string{"score"},
		Fix: "Cancel the stuck deployment and redeploy."},
	{ID: "RW-L4", Title: "Web services have an active deployment", Level: Required, AppliesTo: "web", CheckedBy: []string{"score"},
		Fix: "Redeploy; the domain has nothing behind it."},
	{ID: "RW-L5", Title: "Deployed within 180 days", Level: Recommended, AppliesTo: "every service", CheckedBy: []string{"score"},
		Fix: "Redeploy to pick up a current base image, or retire the service."},
	{ID: "RW-L6", Title: "No variable change waits for a deploy", Level: Recommended, AppliesTo: "every service", CheckedBy: []string{"score"},
		Fix: "Redeploy the service: Railway captures variables per deployment."},
	{ID: "RW-F1", Title: "Every project has a service", Level: Recommended, AppliesTo: "projects", CheckedBy: []string{"score"},
		Fix: "Delete the empty project, or add its service."},
	{ID: "RW-F2", Title: "Project names are unique across workspaces", Level: Recommended, AppliesTo: "projects", CheckedBy: []string{"score"},
		Fix: "Rename or retire one of the projects."},
	{ID: "RW-F3", Title: "The repo carries the pointer stub, pinned", Level: Recommended, AppliesTo: "repos", CheckedBy: []string{"score"},
		Fix: "Add the stub from STANDARD.md §11 to CLAUDE.md or AGENTS.md, linked at a release tag."},
	{ID: "RW-N1", Title: "Critical services run more than one replica", Level: Next, AppliesTo: "critical services", CheckedBy: []string{"score"},
		Fix: "Run two replicas or two regions, or decline with the reason."},
	{ID: "RW-T1", Title: "A rollback has been done", Level: Next, AppliesTo: "web", CheckedBy: []string{"recorded"},
		Fix: "Roll back to the previous deployment once, and record the date."},
	{ID: "X-6", Title: "No secret-looking variable reaches a client build", Level: Required, AppliesTo: "every service", CheckedBy: []string{"score"},
		Fix: "Rename the variable without the public prefix and read it only on the server."},
}

var (
	itemByID  = map[string]Item{}
	itemOrder = map[string]int{}
)

func init() {
	for i, it := range items {
		itemByID[it.ID] = it
		itemOrder[it.ID] = i
	}
}

// Items returns the checklist, in order.
func Items() []Item { return append([]Item(nil), items...) }
