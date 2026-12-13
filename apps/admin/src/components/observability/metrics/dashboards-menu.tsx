import { useMemo, useState } from 'react'
import { ChevronDown, LayoutDashboard, Plus, Copy } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Badge, toast } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { replayMask } from '@/lib/replay-privacy'
import {
  useCreateCustomDashboard,
  useCustomDashboards,
} from '@/hooks/observability/use-custom-dashboards'
import type { CustomDashboard } from '@/server/observability'
import { DashboardDetailsDialog, ENTERPRISE_NOTE, openUpgrade, toastDashboardError } from './dashboard-dialogs'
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

type CreateMode = { kind: 'blank' } | { kind: 'tab'; tab: MetricsTab }

/**
 * The "Dashboards" dropdown beside the built-in tabs: the caller's own
 * dashboards, those shared by others, and the create actions. Whether the
 * create actions show is the server's can_create, not the console's edition
 * check, which unlocks everything on Cloud while the server enforces the plan.
 */
export function DashboardsMenu({
  activeId,
  activeTab,
  upgradeUrl,
  onOpen,
}: {
  activeId: string | undefined
  activeTab: MetricsTab
  upgradeUrl: string
  onOpen: (id: string) => void
}) {
  const list = useCustomDashboards()
  const create = useCreateCustomDashboard()
  const [createMode, setCreateMode] = useState<CreateMode | null>(null)

  const { own, others } = useMemo(() => {
    const all = list.data?.dashboards ?? []
    const byName = (a: CustomDashboard, b: CustomDashboard) => a.name.localeCompare(b.name)
    return {
      own: all.filter((d) => d.canEdit).sort(byName),
      others: all.filter((d) => !d.canEdit).sort(byName),
    }
  }, [list.data])
  const atCap = own.length >= MAX_DASHBOARDS_PER_USER
  // Undefined until the list loads, so neither the create actions nor the
  // Enterprise note flash in before the server has said which applies.
  const canCreate = list.data?.canCreate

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
      if (toastDashboardError(err, 'create the dashboard', upgradeUrl)) setCreateMode(null)
    }
  }

  const active = !!activeId
  // While a dashboard is open no view tab is selected; the menu names it.
  const activeName = activeId ? (list.data?.dashboards ?? []).find((d) => d.id === activeId)?.name || 'Dashboard' : undefined

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button
            type="button"
            className={cn(QUIET_BUTTON, active && 'bg-[var(--es-press)] text-brand-main-50')}
          >
            <LayoutDashboard />
            {activeName ? (
              <span data-tab-label className="max-w-48 truncate max-xl:sr-only" {...replayMask}>
                {activeName}
              </span>
            ) : (
              <span data-tab-label className="max-xl:sr-only">Dashboards</span>
            )}
            <ChevronDown data-tab-label className="max-xl:hidden" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" sideOffset={6} className="w-72">
          {list.isPending ? (
            <DropdownMenuItem disabled>Loading dashboards...</DropdownMenuItem>
          ) : list.isError ? (
            <DropdownMenuItem
              onSelect={(e) => {
                e.preventDefault()
                void list.refetch()
              }}
            >
              Could not load dashboards. Retry
            </DropdownMenuItem>
          ) : own.length === 0 && others.length === 0 ? (
            <DropdownMenuItem disabled>No dashboards yet</DropdownMenuItem>
          ) : (
            <>
              {own.length > 0 && (
                <>
                  <DropdownMenuLabel className="text-xs text-brand-main-300">
                    Your dashboards
                  </DropdownMenuLabel>
                  {own.map((d) => (
                    <DashboardItem key={d.id} dashboard={d} active={d.id === activeId} onOpen={onOpen} />
                  ))}
                </>
              )}
              {others.length > 0 && (
                <>
                  {own.length > 0 && <DropdownMenuSeparator />}
                  <DropdownMenuLabel className="text-xs text-brand-main-300">
                    Shared by others
                  </DropdownMenuLabel>
                  {others.map((d) => (
                    <DashboardItem key={d.id} dashboard={d} active={d.id === activeId} onOpen={onOpen} />
                  ))}
                </>
              )}
            </>
          )}

          {canCreate !== undefined && <DropdownMenuSeparator />}
          {canCreate === false && (
            <>
              <div className="px-2 py-1.5 text-xs text-brand-main-300">{ENTERPRISE_NOTE}</div>
              <DropdownMenuItem onSelect={() => openUpgrade(upgradeUrl)} className="text-xs">
                See plans
              </DropdownMenuItem>
            </>
          )}
          {canCreate === true && (
            <>
              <DropdownMenuItem disabled={atCap} onSelect={() => setCreateMode({ kind: 'blank' })}>
                <Plus className="size-3.5" />
                New dashboard
              </DropdownMenuItem>
              {!active && (
                <DropdownMenuItem
                  disabled={atCap}
                  onSelect={() => setCreateMode({ kind: 'tab', tab: activeTab })}
                >
                  <Copy className="size-3.5" />
                  Save tab as dashboard
                </DropdownMenuItem>
              )}
              {atCap && (
                <div className="px-2 py-1.5 text-xs text-brand-main-300">
                  You have {MAX_DASHBOARDS_PER_USER} dashboards, the most allowed. Delete one to add another.
                </div>
              )}
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>

      <DashboardDetailsDialog
        open={createMode !== null}
        onOpenChange={(open) => !open && setCreateMode(null)}
        heading={createMode?.kind === 'tab' ? 'Save tab as dashboard' : 'New dashboard'}
        description={
          createMode?.kind === 'tab'
            ? `Copies the ${TAB_LABELS[createMode.tab]} widgets into a dashboard you can change. Only you can see it until you share it.`
            : 'Starts empty. Only you can see it until you share it.'
        }
        submitLabel="Create"
        initialName={createMode?.kind === 'tab' ? TAB_LABELS[createMode.tab] : ''}
        pending={create.isPending}
        onSubmit={(values) => void submitCreate(values)}
      />
    </>
  )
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
      className={cn('justify-between gap-2', active && 'bg-[var(--es-press)] text-brand-main-50')}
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
