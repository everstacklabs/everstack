import { useState } from 'react'
import { Link, useLocation } from '@tanstack/react-router'
import { Button } from '@everstack/ui/components'
import { Download } from '@everstack/ui/icons'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { useAgent } from '@/hooks/deployments/use-agents'
import { AgentFormDialog } from '@/components/deployments/agents'
import { requestAgentSessionJsonDownload } from '@/components/deployments/agents/session-json-export-events'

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

function EditAgentButton() {
  const { pathname } = useLocation()
  const agentId = pathname.split('/').filter(Boolean)[2] ?? ''
  const { data: agent } = useAgent(agentId)
  const [editOpen, setEditOpen] = useState(false)

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="h-7"
        onClick={() => setEditOpen(true)}
        disabled={!agent}
      >
        Edit
      </Button>
      {agent && (
        <AgentFormDialog
          open={editOpen}
          onOpenChange={setEditOpen}
          agent={agent}
        />
      )}
    </>
  )
}

function DownloadSessionJsonButton() {
  const { pathname } = useLocation()
  const sessionDetailMatch = pathname.match(
    /^\/deployments\/agents\/sessions\/([^/]+)$/,
  )
  const isAgentChat = /^\/deployments\/agents\/[^/]+\/chat$/.test(pathname)

  if (!sessionDetailMatch && !isAgentChat) return null

  return (
    <Button
      variant="outline"
      size="sm"
      className="h-7"
      title="Download session JSON"
      onClick={() => requestAgentSessionJsonDownload(sessionDetailMatch?.[1])}
    >
      <Download />
      Download JSON
    </Button>
  )
}

// An agent's pages: the shell names the agent in the top bar (with its
// switcher) and draws these actions at the right of the agent's tabs, so the
// title is never shown there.
export const DeploymentsAgentsDetailActions: ActionGroup[] = [
  {
    title: 'Agent',
  },
  {
    actions: [
      {
        type: 'custom',
        key: 'edit-agent',
        requiredPermission: 'resource:edit',
        label: 'Edit',
        component: EditAgentButton,
      },
      {
        type: 'custom',
        key: 'download-session-json',
        label: 'Download JSON',
        component: DownloadSessionJsonButton,
      },
    ],
  },
]

export const DeploymentsAgentsSessionDetailActions: ActionGroup[] = [
  {
    title: <SessionBreadcrumb />,
  },
  {
    actions: [
      {
        type: 'custom',
        key: 'download-session-json',
        label: 'Download JSON',
        component: DownloadSessionJsonButton,
      },
    ],
  },
]

// The OpenAI session page draws its own row (back to Sessions, the model and
// state, Cancel turn, Delete): see
// components/deployments/agents/openai-session-detail.tsx.
export const DeploymentsAgentsOpenAISessionDetailActions: ActionGroup[] = []
