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
      watchPatterns startCommand railwayConfigFile rootDirectory sleepApplication cronSchedule clearanceEffective
      source { image repo }
      resolvedFileConfig { configFile }
      domains { serviceDomains { domain } customDomains { domain status { verified certificateStatus cdnProvider dnsRecords { fqdn recordType requiredValue } } } }
      activeDeployments { id }
      latestDeployment { id status createdAt meta }
    } } }
  } } } } }`

const qTCPProxies = `query($env: String!, $service: String!) { tcpProxies(environmentId: $env, serviceId: $service) { domain proxyPort applicationPort } }`

const qBackupSchedules = `query($id: String!) { volumeInstanceBackupScheduleList(volumeInstanceId: $id) { kind cron retentionSeconds } }`

const qTriggers = `query($project: String!, $env: String!, $service: String!) {
  deploymentTriggers(projectId: $project, environmentId: $env, serviceId: $service) {
    edges { node { repository branch checkSuites provider } } } }`
