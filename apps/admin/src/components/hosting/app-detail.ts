import type { useDeployment } from '@/components/deployments/sandbox/deployments/use-deployments'
import type { AppCapabilities, AppStatus, Release } from '@/server/sandbox-app'
import type { SandboxInstance } from '@/server/sandbox'
import type { AppNode } from './map-model'
import type { useHostingMap } from './use-hosting-map'

export type Overview = ReturnType<typeof useHostingMap>
export type Change = { fromId?: string; rollbackId?: string; databaseId?: string }

export type AppDetail = {
  data: Overview
  node: AppNode
  machine: SandboxInstance
  app: AppStatus
  current?: Release
  capabilities: AppCapabilities
  history: ReturnType<typeof useDeployment>
  edit: boolean
  deploy?: (change: Change) => void
  done: (id?: string) => void
}

export function releaseNumber(id: string) {
  return id.length > 12 ? id.slice(0, 8) : id
}
