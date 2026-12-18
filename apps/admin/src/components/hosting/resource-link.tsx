import { Link } from '@tanstack/react-router'
import type { ReactNode } from 'react'
import { useHostingInfo } from '@/components/layout/shell/hosting-scope'
import { bucketTarget, siteTarget } from './hosting-search'

type Resource = { kind: 'app' | 'sandbox' | 'site' | 'agent' | 'bucket'; id: string }
  | { kind: 'project-bucket' | 'project-site'; id: string; project: string }
  | { kind: 'database'; id: string; hash?: 'connect' }
  | { kind: 'connect'; id: string; database: string }

export function ResourceLink({ resource, className, children, column }: {
  resource: Resource
  className: string
  children: ReactNode
  column?: string
}) {
  const { kind, id } = resource
  const project = useHostingInfo()?.project
  const state = project && { hostingProject: project, hostingColumn: column }
  const props = { className, children, 'data-service': kind + '/' + id, 'data-column': column }
  switch (kind) {
    case 'app':
      return <Link to="/hosting/apps/$sandboxId" params={{ sandboxId: id }} state={state} {...props} />
    case 'connect':
      return <Link to="/hosting/apps/$sandboxId" state={state}
        params={{ sandboxId: id }} search={{ tab: 'variables', database: resource.database }} {...props} />
    case 'sandbox':
      if (project) return <Link to="/hosting/$project/production" params={{ project: project.slug }}
        search={{ sandbox: id }} {...props} />
      return <Link to="/deployments/sandboxes/$sandboxId" params={{ sandboxId: id }} {...props} />
    case 'database':
      return <Link to="/hosting/databases/$databaseId" params={{ databaseId: id }} hash={resource.hash} state={state} {...props} />
    case 'agent':
      return <Link to="/deployments/agents/$agentId/overview" params={{ agentId: id }} {...props} />
    case 'bucket':
      return <Link to="/storage/overview" hash={`bucket-${id}`} {...props} />
    case 'project-bucket':
      return <Link {...bucketTarget(resource.project, id)} {...props} data-service={'bucket/' + id} />
    case 'project-site':
      return <Link {...siteTarget(resource.project, id)} {...props} data-service={'site/' + id} />
    case 'site':
      return <Link to="/sites/$slug" params={{ slug: id }} {...props} />
  }
}
