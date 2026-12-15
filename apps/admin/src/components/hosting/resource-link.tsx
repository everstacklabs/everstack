import { Link } from '@tanstack/react-router'
import type { ReactNode } from 'react'

type Resource = { kind: 'app' | 'sandbox' | 'site' | 'database' | 'agent' | 'bucket'; id: string }

export function ResourceLink({ resource, className, children }: {
  resource: Resource
  className: string
  children: ReactNode
}) {
  const { kind, id } = resource
  const props = { className, children }
  switch (kind) {
    case 'app':
      return <Link to="/deployments/sandboxes/$sandboxId/deployments" params={{ sandboxId: id }} {...props} />
    case 'sandbox':
      return <Link to="/deployments/sandboxes/$sandboxId" params={{ sandboxId: id }} {...props} />
    case 'database':
      return <Link to="/deployments/sandboxes" search={{ view: 'databases' }} hash={`database-${id}`} {...props} />
    case 'agent':
      return <Link to="/deployments/agents/$agentId/overview" params={{ agentId: id }} {...props} />
    case 'bucket':
      return <Link to="/storage/overview" hash={`bucket-${id}`} {...props} />
    case 'site':
      return <Link to="/sites/$slug" params={{ slug: id }} {...props} />
  }
}
