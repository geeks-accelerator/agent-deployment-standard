package railway

// Every query here only reads. The guard tests fail on any write operation
// in non-test source.

const qWorkspaces = `query { me { workspaces { id name has2FAEnforcement
  projects(first: 100) { pageInfo { hasNextPage } edges { node { id name deletedAt } } } } } }`

const qWorkspacePolicy = `query($id: String!) { workspacePolicy(workspaceId: $id) { restrictPublicTcpProxies } }`

const qProject = `query($id: String!) { project(id: $id) { id name
  environments { edges { node { id name
    variables { edges { node { name serviceId updatedAt } } }
    volumeInstances { edges { node { id mountPath serviceId currentSizeMB sizeMB } } }
    serviceInstances { edges { node {
      serviceId serviceName builder healthcheckPath healthcheckTimeout
      restartPolicyType restartPolicyMaxRetries drainingSeconds overlapSeconds numReplicas
      watchPatterns startCommand railwayConfigFile rootDirectory sleepApplication cronSchedule nextCronRunAt clearanceEffective
      source { image repo }
      resolvedFileConfig { configFile }
      domains { serviceDomains { domain } customDomains { domain status { verified certificateStatus cdnProvider dnsRecords { fqdn recordType requiredValue } } } }
      activeDeployments { id }
      latestDeployment { id status createdAt meta instances { status } }
    } } }
  } } } } }`

const qTCPProxies = `query($env: String!, $service: String!) { tcpProxies(environmentId: $env, serviceId: $service) { domain proxyPort applicationPort } }`

const qBackupSchedules = `query($id: String!) { volumeInstanceBackupScheduleList(volumeInstanceId: $id) { kind cron retentionSeconds } }`

// qCrashed lists a project's deployments that ended CRASHED, newest first.
const qCrashed = `query($project: String!, $env: String!) {
  deployments(first: 50, input: {projectId: $project, environmentId: $env, status: {in: [CRASHED]}}) {
    edges { node { serviceId createdAt } } } }`

// qMetrics reads hourly CPU and memory per service, with their limits.
const qMetrics = `query($project: String!, $env: String!, $start: DateTime!) {
  metrics(projectId: $project, environmentId: $env, startDate: $start, sampleRateSeconds: 3600,
    groupBy: [SERVICE_ID], measurements: [CPU_USAGE, CPU_LIMIT, MEMORY_USAGE_GB, MEMORY_LIMIT_GB]) {
    measurement tags { serviceId } values { value } } }`

// qUsage is Railway's estimate of a project's usage this month.
const qUsage = `query($project: String!) {
  estimatedUsage(projectId: $project, measurements: [CPU_USAGE, MEMORY_USAGE_GB, NETWORK_TX_GB, DISK_USAGE_GB, BACKUP_USAGE_GB]) {
    measurement estimatedValue } }`

// qHTTPLogs reads up to 1,000 requests to a deployment from the last day.
// Only status, duration and whether the proxy hit an upstream error are read;
// paths, IPs and user agents are not requested.
const qHTTPLogs = `query($deployment: String!, $anchor: String!, $before: String!) {
  httpLogs(deploymentId: $deployment, anchorDate: $anchor, beforeDate: $before, beforeLimit: 1000) {
    timestamp httpStatus totalDuration upstreamErrors } }`

const qTriggers = `query($project: String!, $env: String!, $service: String!) {
  deploymentTriggers(projectId: $project, environmentId: $env, serviceId: $service) {
    edges { node { repository branch checkSuites provider } } } }`
