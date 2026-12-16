import { useEffect, useState } from 'react'
import { IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { useCurrentWorkspace } from '@/hooks/auth/use-workspace-members'
import { useTenantDeployments } from '@/hooks/deployments/use-agent-deployments'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useIssues } from '@/hooks/observability/use-issues'
import { useStorageConfigs } from '@/hooks/settings/use-storage'
import { getApiBaseUrl } from '@/lib/api-url'
import { agentNodes, bucketNodes, PAGE_SIZE } from './inventory'
import type { hostingAccess } from './use-hosting-access'

type Access = ReturnType<typeof hostingAccess>

export function useHostingInventory(access: Access) {
  const [agentPage, setAgentPage] = useState(0)
  const [bucketPage, setBucketPage] = useState(0)
  // ListAgents.total reports the length of this page. One lookahead row
  // tells us if there is another page without scanning the whole instance.
  const agents = useAgents({ limit: PAGE_SIZE + 1, offset: agentPage * PAGE_SIZE }, access.agents)
  const rows = access.agents ? agents.data ?? [] : []
  const deployments = useTenantDeployments(rows.length > 0)
  const storage = useStorageConfigs(access.storage)
  const configs = access.storage ? storage.data ?? [] : []
  const issues = useIssues({ statusFilter: IssueStatus.UNRESOLVED, limit: 1 }, { enabled: access.issues })
  const workspace = useCurrentWorkspace(access.workspace)
  const bucketCount = configs.length
  const agentCount = rows.length
  useEffect(() => {
    if (agentPage && agents.isSuccess && !agentCount) setAgentPage(agentPage - 1)
    if (bucketPage && storage.isSuccess && bucketPage * PAGE_SIZE >= bucketCount) {
      setBucketPage(Math.max(0, Math.ceil(bucketCount / PAGE_SIZE) - 1))
    }
  }, [agentPage, agents.isSuccess, agentCount, bucketPage, storage.isSuccess, bucketCount])

  const queries = [
    ...(access.agents ? [agents] : []),
    ...(rows.length ? [deployments] : []),
    ...(access.storage ? [storage] : []),
    ...(access.issues ? [issues] : []),
  ]
  return {
    queries,
    instanceName: (access.workspace && workspace.data?.name?.trim()) || new URL(getApiBaseUrl()).hostname,
    issues: access.issues && issues.isSuccess ? { count: issues.data.total, truncated: issues.data.truncated } : undefined,
    issuesPending: access.issues && issues.isPending,
    agents: agentNodes(rows, deployments.data ?? []),
    agentsPending: access.agents && agents.isPending,
    agentPaging: { page: agentPage, next: agentCount > PAGE_SIZE, onPage: setAgentPage },
    buckets: bucketNodes(configs, bucketPage),
    bucketsPending: access.storage && storage.isPending,
    bucketPaging: { page: bucketPage, next: bucketCount > (bucketPage + 1) * PAGE_SIZE, onPage: setBucketPage },
    problems: [
      access.agents && agents.isError && 'agents',
      !!rows.length && deployments.isError && 'agent deployments',
      access.storage && storage.isError && 'buckets',
      access.issues && issues.isError && 'issues',
    ].filter(Boolean),
  }
}
