import { createContext, useContext, useLayoutEffect, useState, useSyncExternalStore, type PropsWithChildren } from 'react'
import { getActiveOrgId, subscribeActiveOrg } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { useSession } from '@/hooks/auth/use-auth'

export type HostingChoice = { id: string; name: string; domain?: string; releaseId?: string }
export type HostingSection = 'overview' | 'deployments' | 'variables' | 'domains' | 'stores'
export type HostingInfo = {
  name: string
  databases: boolean
  stores: HostingChoice[]
  releases?: HostingChoice[]
  active?: HostingSection
  crumb?: string
  parent?: HostingChoice
  sites: boolean
  issues?: string
  waiting?: number
  deployments: HostingChoice[]
  variables: HostingChoice[]
  jobs: HostingChoice[]
  domains: HostingChoice[]
}

const Read = createContext<HostingInfo | undefined>(undefined)
const Publish = createContext<((info: HostingInfo | undefined) => void) | undefined>(undefined)

// The page owns the bounded reads. Only its navigation labels and targets
// travel back to the shared shell, never release or log content.
export function HostingScope({ children }: PropsWithChildren) {
  const { data } = useSession()
  const org = useSyncExternalStore(subscribeActiveOrg, getActiveOrgId)
  // The session can change a render before its transport interceptor. Drop
  // the old tree immediately, including portal forms and uncached output.
  if ((data?.user?.organizations?.[0]?.id ?? null) !== org) return null
  return <ScopeState key={JSON.stringify([org, getApiBaseUrl(), data?.user?.user?.id])}>{children}</ScopeState>
}

function ScopeState({ children }: PropsWithChildren) {
  const [info, setInfo] = useState<HostingInfo>()
  return (
    <Publish.Provider value={setInfo}>
      <Read.Provider value={info}>{children}</Read.Provider>
    </Publish.Provider>
  )
}

export function useHostingInfo() {
  return useContext(Read)
}

export function usePublishHosting(info: HostingInfo) {
  const publish = useContext(Publish)
  useLayoutEffect(() => {
    publish?.(info)
    return () => publish?.(undefined)
  }, [info, publish])
}
