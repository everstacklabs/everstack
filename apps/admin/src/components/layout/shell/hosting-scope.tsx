import { createContext, useContext, useLayoutEffect, useState, type PropsWithChildren } from 'react'

export type HostingChoice = { id: string; name: string; domain?: string }
export type HostingInfo = {
  name: string
  databases: boolean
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
