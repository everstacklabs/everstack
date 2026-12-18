import { createContext, useContext, useEffect, useLayoutEffect, useState, type PropsWithChildren, type ReactNode } from 'react'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'

export type HostingChoice = { id: string; name: string; domain?: string; releaseId?: string }
export type ProjectHint = { slug: string; id: string; scope: string }
declare module '@tanstack/react-router' {
  interface HistoryState {
    hostingProject?: ProjectHint
    hostingBuild?: { project: string; scope: string; machine: string; id: string }
    hostingReturn?: { scope: string; project: string; resource: string; column?: string }
    hostingColumn?: string
    hostingSettings?: ProjectHint
  }
}

export type HostingSection = 'overview' | 'deployments' | 'variables' | 'domains' | 'stores' | 'usage'
export type HostingInfo = {
  name: string
  project?: ProjectHint
  pendingProject?: boolean
  switcher?: ReactNode
  createProject?: (trigger: HTMLButtonElement | null) => void
  environmentSwitcher?: ReactNode
  start?: () => void
  settings?: () => void
  /** The verified caller may open this project's usage page. */
  usage?: boolean
  projects?: Array<{ id: string; name: string; slug: string }>
  databases: boolean
  stores: HostingChoice[]
  machines?: HostingChoice[]
  releases?: HostingChoice[]
  active?: HostingSection
  crumb?: string
  crumbMark?: ReactNode
  parent?: HostingChoice
  sites: boolean
  issues?: string
  waiting?: number
  deployments: HostingChoice[]
  variables: HostingChoice[]
  jobs: HostingChoice[]
  domains: HostingChoice[]
}

/**
 * One step of a scoped Deployments page's crumbs: project, environment,
 * thing. `switcher` takes the step's place where there is another to pick.
 */
export type ScopeCrumb = { label: string; to: string; mark?: ReactNode; switcher?: ReactNode }

const Read = createContext<HostingInfo | undefined>(undefined)
const ReadCrumbs = createContext<ScopeCrumb[] | undefined>(undefined)
const PublishCrumbs = createContext<((crumbs: ScopeCrumb[] | undefined) => void) | undefined>(undefined)
const Publish = createContext<((info: HostingInfo | undefined) => void) | undefined>(undefined)
const Identity = createContext<readonly [string, string | null, string | undefined] | null>(null)

export function useHostingKey() {
  return useContext(Identity) ?? [getApiBaseUrl(), getActiveOrgId(), undefined] as const
}

// The page owns the bounded reads. Only its navigation labels and targets
// travel back to the shared shell, never release or log content.
export function HostingScope({ children }: PropsWithChildren) {
  const key = useHostingIdentity()
  if (!key) return null
  return <Identity.Provider value={key}><ScopeState key={JSON.stringify(key)}>{children}</ScopeState></Identity.Provider>
}

function ScopeState({ children }: PropsWithChildren) {
  const [info, setInfo] = useState<HostingInfo>()
  const [crumbs, setCrumbs] = useState<ScopeCrumb[]>()
  useEffect(() => {
    if (!info?.project || !info.start) return
    const start = info.start
    // Handle these before the window-level console shortcuts. Leaving the
    // project also hands the shortcuts back to the normal console palette.
    const onKey = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.altKey || event.shiftKey || event.isComposing) return
      const target = event.target instanceof Element ? event.target : null
      if (target?.closest('.xterm, [role="menu"], [role="dialog"]:not([data-hosting-start])')) return
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        start()
      } else if (event.key === '/' && !event.metaKey && !event.ctrlKey &&
        !target?.closest('input, textarea, select, [contenteditable], [role="dialog"]')) {
        event.preventDefault()
        start()
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [info])
  return (
    <Publish.Provider value={setInfo}>
      <PublishCrumbs.Provider value={setCrumbs}>
        <ReadCrumbs.Provider value={crumbs}>
          <Read.Provider value={info}>{children}</Read.Provider>
        </ReadCrumbs.Provider>
      </PublishCrumbs.Provider>
    </Publish.Provider>
  )
}

export function useHostingInfo() {
  return useContext(Read)
}

export function useScopeCrumbs() {
  return useContext(ReadCrumbs)
}

/**
 * The scoped project and thing pages name their scope in the top bar
 * without publishing a project: the sidebar and palette stay as they are.
 */
export function usePublishScopeCrumbs(crumbs: ScopeCrumb[] | undefined) {
  const publish = useContext(PublishCrumbs)
  useLayoutEffect(() => {
    publish?.(crumbs)
    return () => publish?.(undefined)
  }, [crumbs, publish])
}

export function usePublishHosting(info: HostingInfo) {
  const publish = useContext(Publish)
  useLayoutEffect(() => {
    publish?.(info)
    return () => publish?.(undefined)
  }, [info, publish])
}
