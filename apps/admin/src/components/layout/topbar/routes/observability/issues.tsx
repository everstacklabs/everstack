import { type ActionGroup } from '@/components/layout/topbar/types'

// Title only, as on Traces: the window, refresh and Connect SDK sit in the
// tab bar's trailing slot, and an issue's own actions sit beside its title.
export const ObservabilityIssuesActions: ActionGroup[] = [
  {
    title: 'Issues',
  },
]
