import { type PropsWithChildren } from 'react'
import { cn } from '@/lib/utils'
import { useMediaQuery } from '@everstack/ui'
import { useState, useEffect } from 'react'
import { SideNavContext } from './main-nav'
import { AppSidebarNav } from './sidebar/app-sidebar-nav'
import { useContextPanelStore } from '@/stores/context-panel-store'
import { X } from 'lucide-react'
import { Button } from '@everstack/ui/components'

type ChatFirstLayoutProps = PropsWithChildren<{}>

export function ChatFirstLayout({ children }: ChatFirstLayoutProps) {
  const { isMobile } = useMediaQuery()
  const { isOpen: isPanelOpen, panelType, panelData, close: closePanel } = useContextPanelStore()


}

function ContextPanelContent({
  type,
  data,
}: {
  type: string | null
  data: Record<string, unknown>
}) {
  if (type === 'agent-detail') {
    const agentId = data.agentId as string
  }

  return (
    <p className="text-sm text-white/50 light:text-black/50">No content to display.</p>
  )
}
