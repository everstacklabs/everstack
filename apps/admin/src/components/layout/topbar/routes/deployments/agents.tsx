import { Link, useLocation } from '@tanstack/react-router'
import { type ActionGroup } from '@/components/layout/topbar/types'

function SessionBreadcrumb() {
  const { pathname } = useLocation()
  const segments = pathname.split('/').filter(Boolean)
  // pathname: /deployments/agents/sessions/{sessionId}
  const sessionId = segments.length > 3 ? segments[3] : ''

  return (
    <div className="flex items-center gap-1.5">
      <Link
        to="/deployments/agents"
        className="text-sm text-brand-main-300 hover:text-white/80 light:hover:text-black/80 transition-colors font-normal"
      >
        Agents
      </Link>
      <span className="text-brand-main-400 text-sm">/</span>
      <span className="text-sm text-brand-main-300 font-normal">Sessions</span>
      {sessionId && (
        <>
          <span className="text-brand-main-400 text-sm">/</span>
          <span className="text-sm text-white light:text-brand-main-50 font-normal font-mono">
            {sessionId}
          </span>
        </>
      )}
    </div>
  )
}

// The list draws its own row (views, search, filters, New agent): see
// routes/deployments/agents/index.tsx.
export const DeploymentsAgentsActions: ActionGroup[] = [
  {
    title: 'Agents',
  },
]

// An agent's pages: the shell names the agent in the top bar (with its
// switcher). Edit and Download JSON sit at the right of the agent's tabs: see
// routes/deployments/agents/$agentId.tsx.
export const DeploymentsAgentsDetailActions: ActionGroup[] = [
  {
    title: 'Agent',
  },
]

// The session page draws Download JSON in its own row: see
// routes/deployments/agents/sessions.$sessionId.tsx.
export const DeploymentsAgentsSessionDetailActions: ActionGroup[] = [
  {
    title: <SessionBreadcrumb />,
  },
]

// The OpenAI session page draws its own row (back to Sessions, the model and
// state, Cancel turn, Delete): see
// components/deployments/agents/openai-session-detail.tsx.
export const DeploymentsAgentsOpenAISessionDetailActions: ActionGroup[] = []
