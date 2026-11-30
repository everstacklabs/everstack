import { useMemo, useState } from 'react'
import { ChevronDown, LayoutDashboard, Plus, Copy } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Badge, Button, toast } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import type { FeatureGateState } from '@/hooks/ee/use-feature-gate'
import {
  useCreateCustomDashboard,
  useCustomDashboards,
} from '@/hooks/observability/use-custom-dashboards'
import type { CustomDashboard } from '@/server/observability'
import { DashboardDetailsDialog, toastDashboardError } from './dashboard-dialogs'
import { widgetToProto } from './dashboard-widgets'
import { MAX_DASHBOARDS_PER_USER, cloneWidgets } from './widget-rules'
import { TAB_LABELS, TAB_WIDGETS, type MetricsTab } from './widgets'

const {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} = ui

/** Opens the upgrade page the gate names; the same targets as FeatureGateBanner. */
export function openUpgrade(url: string) {
  if (url.startsWith('http')) window.open(url, '_blank', 'noopener,noreferrer')
  else window.location.assign(url)
}

type CreateMode = { kind: 'blank' } | { kind: 'tab'; tab: MetricsTab }

/**
 * The "Dashboards" dropdown beside the built-in tabs: the caller's own
 * dashboards, those shared by others, and the create actions.
 */
export function DashboardsMenu({
  activeId,
  activeTab,
  gate,
  onOpen,
}: {
  activeId: string | undefined
  activeTab: MetricsTab
  gate: FeatureGateState
  onOpen: (id: string) => void
}) {
  const list = useCustomDashboards()
  const create = useCreateCustomDashboard()
  const [createMode, setCreateMode] = useState<CreateMode | null>(null)

  const { own, others } = useMemo(() => {
    const all = list.data ?? []
    const byName = (a: CustomDashboard, b: CustomDashboard) => a.name.localeCompare(b.name)
    return {
      own: all.filter((d) => d.canEdit).sort(byName),
      others: all.filter((d) => !d.canEdit).sort(byName),
    }
  }, [list.data])
  const atCap = own.length >= MAX_DASHBOARDS_PER_USER

  const submitCreate = async (values: { name: string; description: string }) => {
    if (!createMode) return
    try {
      const widgets =
        createMode.kind === 'tab' ? cloneWidgets(TAB_WIDGETS[createMode.tab]).map(widgetToProto) : []
      const dashboard = await create.mutateAsync({ ...values, widgets })
      setCreateMode(null)
      toast.success('Dashboard created')
      if (dashboard) onOpen(dashboard.id)
    } catch (err) {
      toastDashboardError(err, 'create the dashboard')
    }
  }

  const active = !!activeId

}

function DashboardItem({
  dashboard,
  active,
  onOpen,
}: {
  dashboard: CustomDashboard
  active: boolean
  onOpen: (id: string) => void
}) {
  return (
    <DropdownMenuItem
      onSelect={() => onOpen(dashboard.id)}
      className={cn('justify-between gap-2', active && 'bg-brand-secondary-600/20 text-brand-secondary-300')}
    >
      <span className="min-w-0 truncate">{dashboard.name}</span>
      {dashboard.canEdit && dashboard.shared && (
        <Badge variant="secondary" className="text-xs">
          Shared
        </Badge>
      )}
    </DropdownMenuItem>
  )
}
