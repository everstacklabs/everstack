import { type ActionGroup } from '@/components/layout/topbar/types'
import { IssueConnectSheet } from '@/components/observability/issue-connect-sheet'

// The window, status and search controls live in the page toolbar, placed
// as on the Metrics page; the topbar keeps the title and the setup action.

function IssuesConnectAction() {
  return <IssueConnectSheet variant="topbar" />
}

export const ObservabilityIssuesActions: ActionGroup[] = [
  {
    title: 'Issues',
    actions: [{ type: 'custom', key: 'issues-connect', label: 'Connect SDK', component: IssuesConnectAction }],
  },
]
