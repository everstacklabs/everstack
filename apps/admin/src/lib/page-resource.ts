// The gateway uses resource.view for the page and checks every operation independently.
const sectionResources: Record<string, string> = {
  'deployments/agents': 'agents',
  'deployments/voice': 'agents',
  'deployments/channels': 'channels',
  'deployments/functions': 'functions',
  'deployments/memory': 'memory',
  'deployments/models': 'models',
  'deployments/sandboxes': 'sandboxes',
  'hosting/apps': 'sandboxes',
  'hosting/databases': 'sandboxes',
  'deployments/studio': 'workflows',
  // Redirects kept for old bookmarks take their destination's resource.
  'deployments/troopers': 'agents',
  'evaluations/annotation-queues': 'annotations',
  'evaluations/datasets': 'datasets',
  'evaluations/new': 'evals',
  'evaluations/online-evals': 'evals',
  'evaluations/playground': 'inference',
  'evaluations/playgrounds': 'inference',
  'evaluations/prompt-partials': 'prompts',
  'evaluations/prompts-library': 'prompts',
  'evaluations/runs': 'evals',
  'evaluations/score-configs': 'evals',
  'gateway/a2a': 'a2a',
  'gateway/bots': 'bots',
  'gateway/config': 'settings',
  'gateway/guardrails': 'settings',
  'gateway/mcp': 'mcp',
  'license/status-and-usage': 'settings',
  'observability/alerts': 'alerts',
  'observability/issues': 'issues',
  'observability/logs': 'observability',
  'observability/metrics': 'observability',
  'observability/outcomes': 'observability',
  'observability/saved-queries': 'observability',
  'observability/sessions': 'observability',
  'observability/traces': 'observability',
  'observability/users': 'observability',
  'settings/billing': 'settings',
  'settings/catalog': 'models',
  'settings/domain': 'settings',
  'settings/events': 'settings',
  'settings/gateway': 'settings',
  'settings/general': 'settings',
  'settings/integrations': 'settings',
  'settings/members': 'members',
  'settings/team': 'members',
  'storage/overview': 'storage',
  'vault/api-keys': 'api_keys',
  'vault/config': 'settings',
  'vault/llm-providers': 'providers',
}

/**
 * `deployments` is the Deployments nav switch. Off, `/deployments` is still
 * master's redirect to Studio and classifies as workflows. `pages` is the
 * project and thing pages' switch: off, those paths are unknown.
 */
export function pageResource(pathname: string, deployments = false, pages = false): string | null {
  const [section, page, child] = pathname.split('/').filter(Boolean)
  // Home, account settings and onboarding operate on the signed-in person.
  if (!section || section === 'start' || (section === 'account' && page === 'profile') ||
      (section === 'settings' && page === 'ssh-keys')) return null
  if (section === 'chat') return 'inference'
  if (section === 'sites') return 'sites'
  if (section === 'hosting' && !page) return 'hosting'
  // The Deployments entry and its project list read what Hosting reads.
  if (deployments && section === 'deployments' && (!page || (page === 'projects' && !child))) return 'hosting'
  if (section === 'hosting' && (child === 'production' || child === 'usage')) return 'sandboxes'
  // The scoped project and thing pages read what the project page reads.
  // Both name at least two more segments: a project and environment, or a kind and id.
  if (pages && section === 'deployments' && (page === 'projects' || page === 'unplaced') && pathname.split('/').filter(Boolean).length >= 4) return 'sandboxes'
  if (!page) {
    if (section === 'evaluations') return 'evals'
    if (section === 'observability') return 'observability'
    if (section === 'gateway') return 'settings'
    if (section === 'deployments') return 'workflows'
  }
  // The router resolves named libraries before /evaluations/$evaluationId.
  // Older schedules can have text IDs, so mirror that order here.
  const named = sectionResources[[section, page].join('/')]
  if (named) return named
  if (section === 'evaluations' && page && !child) return 'evals'
  return 'unclassified'
}
