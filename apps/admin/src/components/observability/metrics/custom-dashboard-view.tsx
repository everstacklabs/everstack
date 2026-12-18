import type { LucideIcon } from 'lucide-react'
import { useCallback, useMemo, useRef, useState } from 'react'
import { useBlocker } from '@tanstack/react-router'
import {
  ArrowDown,
  ArrowUp,
  MoreHorizontal,
  Pencil,
  Plus,
  Trash2,
  TriangleAlert,
  LayoutDashboard,
} from 'lucide-react'
import { ui } from '@everstack/ui'
import { Badge, Button, toast } from '@everstack/ui/components'
import { SkelBlock } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { cleanErrorMessage } from '@/lib/feature-gate-error'
import {
  isDashboardGone,
  useCustomDashboard,
  useCustomDashboards,
  useDeleteCustomDashboard,
  useForgetCustomDashboard,
  useUpdateCustomDashboard,
} from '@/hooks/observability/use-custom-dashboards'
import type { CustomDashboard } from '@/server/observability'
import { BoardCell, BoardGrid } from './metrics-board'
import { MetricWidget, type WidgetContext } from './metric-widget'
import {
  storedToProto,
  storedWidgetId,
  storedWidgetSize,
  storedWidgetTitle,
  widgetFromProto,
  type StoredWidget,
} from './dashboard-widgets'
import {
  ConfirmDialog,
  DashboardDetailsDialog,
  ENTERPRISE_NOTE,
  openUpgrade,
  toastDashboardError,
} from './dashboard-dialogs'
import { WidgetEditorDialog } from './widget-editor-dialog'
import {
  MAX_DASHBOARD_WIDGETS,
  draftFromSpec,
  emptyDraft,
  newWidgetId,
  validateWidgetList,
  type WidgetDraft,
} from './widget-rules'
import type { WidgetSpec } from './widgets'

const {
  Card,
  CardContent,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} = ui

/**
 * One custom dashboard: its header and actions, the widget grid, and the
 * editor. What the caller may do comes from the server: can_edit and
 * can_delete per dashboard, and the list's can_create for the plan. The
 * server enforces all of it again on every call.
 */
export function CustomDashboardView({
  id,
  ctx,
  upgradeUrl,
  onExit,
}: {
  id: string
  ctx: WidgetContext
  upgradeUrl: string
  /** Leaves the dashboard for the built-in tabs, replacing the history entry. */
  onExit: () => Promise<void> | void
}) {
  const q = useCustomDashboard(id)

  if (q.isPending) {
    return (
      <div role="status" aria-label="Loading dashboard" className="grid gap-3 p-4 md:grid-cols-2 xl:grid-cols-3">
        {Array.from({ length: 6 }, (_, i) => (
          <SkelBlock key={i} className="h-48 rounded-lg" />
        ))}
      </div>
    )
  }
  if (q.isError && !isDashboardGone(q.error)) {
    return (
      <StateMessage
        icon={TriangleAlert}
        heading="Could not load this dashboard"
        body={cleanErrorMessage(q.error)}
        actions={
          <>
            <Button variant="outline" onClick={() => void q.refetch()}>
              Retry
            </Button>
            <Button variant="ghost" onClick={() => void onExit()}>
              Back to metrics
            </Button>
          </>
        }
      />
    )
  }
  if (!q.data) {
    return (
      <StateMessage
        icon={LayoutDashboard}
        heading="This dashboard is not available"
        body="It may have been deleted, or its owner stopped sharing it."
        actions={
          <Button variant="outline" onClick={() => void onExit()}>
            Back to metrics
          </Button>
        }
      />
    )
  }
  return <DashboardBody key={q.data.id} dashboard={q.data} ctx={ctx} upgradeUrl={upgradeUrl} onExit={onExit} />
}

function StateMessage({
  icon,
  heading,
  body,
  actions,
}: {
  icon: LucideIcon
  heading: string
  body: string
  actions: React.ReactNode
}) {
  return (
    <ListEmpty icon={icon} title={heading} action={<div className="flex gap-2">{actions}</div>}>
      {body}
    </ListEmpty>
  )
}

type Pending =
  | { kind: 'rename' }
  | { kind: 'delete' }
  | { kind: 'unshare-others' }
  | { kind: 'discard' }
  | null

type EditorState = { draft: WidgetDraft; index: number | null } | null

function serialize(items: readonly StoredWidget[]): string {
  return JSON.stringify(items.map(storedToProto))
}

function DashboardBody({
  dashboard,
  ctx,
  upgradeUrl,
  onExit,
}: {
  dashboard: CustomDashboard
  ctx: WidgetContext
  upgradeUrl: string
  onExit: () => Promise<void> | void
}) {
  // The detail can arrive before the list; until the list says, can_create
  // is unknown and neither the edit actions nor the Enterprise note show.
  const canCreate = useCustomDashboards().data?.canCreate
  const update = useUpdateCustomDashboard()
  const remove = useDeleteCustomDashboard()
  const forget = useForgetCustomDashboard()

  const stored = useMemo(() => dashboard.widgets.map(widgetFromProto), [dashboard.widgets])
  // Seeded once when edit mode starts, so refetches and clock ticks never
  // overwrite work in progress.
  const [draft, setDraft] = useState<{ items: StoredWidget[]; seed: string } | null>(null)
  const [pending, setPending] = useState<Pending>(null)
  const [editor, setEditor] = useState<EditorState>(null)

  const editing = draft !== null
  const items = draft?.items ?? stored
  const dirty = !!draft && serialize(draft.items) !== draft.seed
  const canChange = dashboard.canEdit && canCreate === true
  const planBlocksOwner = dashboard.canEdit && canCreate === false
  const canUnshare = dashboard.shared && (dashboard.canEdit || dashboard.canDelete)
  const canDelete = dashboard.canEdit || dashboard.canDelete

  // Toolbar filters change the URL on this route; only leaving the
  // dashboard (another dashboard, a built-in tab, another page) prompts.
  const dirtyRef = useRef(dirty)
  dirtyRef.current = dirty
  const blocker = useBlocker({
    shouldBlockFn: ({ current, next }) => {
      if (!dirtyRef.current) return false
      const nextId = (next.search as { dashboard?: string }).dashboard
      return next.pathname !== current.pathname || nextId !== dashboard.id
    },
    enableBeforeUnload: () => dirtyRef.current,
    withResolver: true,
  })

  const startEditing = useCallback(() => {
    setDraft({ items: stored, seed: serialize(stored) })
  }, [stored])

  const stopEditing = () => {
    dirtyRef.current = false
    setDraft(null)
  }

  const cancelEditing = () => {
    if (dirty) setPending({ kind: 'discard' })
    else stopEditing()
  }

  const setItems = (next: StoredWidget[]) => setDraft((d) => (d ? { ...d, items: next } : d))

  const move = (index: number, delta: -1 | 1) => {
    const to = index + delta
    if (to < 0 || to >= items.length) return
    const next = [...items]
    const [it] = next.splice(index, 1)
    next.splice(to, 0, it!)
    setItems(next)
  }

  const openAdd = () => {
    if (items.length >= MAX_DASHBOARD_WIDGETS) return
    if (!editing) startEditing()
    setEditor({ draft: emptyDraft(newWidgetId(items.map(storedWidgetId))), index: null })
  }

  const applyWidget = (spec: WidgetSpec) => {
    if (!editor) return
    const item: StoredWidget = { kind: 'ok', spec }
    setDraft((d) => {
      if (!d) return d
      const next = [...d.items]
      if (editor.index === null) next.push(item)
      else next[editor.index] = item
      return { ...d, items: next }
    })
    setEditor(null)
  }

  const unavailableCount = items.filter((i) => i.kind === 'unavailable').length

  const save = async () => {
    if (!draft) return
    if (unavailableCount > 0) {
      toast.error('Remove the widgets marked unavailable before saving')
      return
    }
    const specs = draft.items.flatMap((i) => (i.kind === 'ok' ? [i.spec] : []))
    const err = validateWidgetList(specs)
    if (err) {
      toast.error('Could not save the dashboard', { description: err })
      return
    }
    try {
      await update.mutateAsync({ id: dashboard.id, widgets: draft.items.map(storedToProto) })
      stopEditing()
      toast.success('Dashboard saved')
    } catch (e) {
      toastDashboardError(e, 'save the dashboard', upgradeUrl)
    }
  }

  const rename = async (values: { name: string; description: string }) => {
    try {
      await update.mutateAsync({ id: dashboard.id, name: values.name, description: values.description })
      setPending(null)
      toast.success('Dashboard renamed')
    } catch (e) {
      if (toastDashboardError(e, 'rename the dashboard', upgradeUrl)) setPending(null)
    }
  }

  const setShared = async (shared: boolean) => {
    try {
      // An unshare carries nothing else, so a workspace admin, or an owner
      // whose plan lost the feature, can still make it.
      await update.mutateAsync({ id: dashboard.id, shared })
      toast.success(shared ? 'Dashboard shared with the workspace' : 'Dashboard is private again')
      if (!shared && !dashboard.canEdit) {
        // The caller only saw it because it was shared. Leave first, then
        // drop it, so the mounted view does not refetch a NotFound.
        setPending(null)
        await onExit()
        forget(dashboard.id)
      }
    } catch (e) {
      toastDashboardError(e, shared ? 'share the dashboard' : 'unshare the dashboard', upgradeUrl)
    }
  }

  const doDelete = async () => {
    try {
      await remove.mutateAsync(dashboard.id)
      toast.success('Dashboard deleted')
      setPending(null)
      stopEditing()
      await onExit()
      forget(dashboard.id)
    } catch (e) {
      toastDashboardError(e, 'delete the dashboard', upgradeUrl)
    }
  }

  const hasMenu = canChange || canUnshare || canDelete
  const atCap = items.length >= MAX_DASHBOARD_WIDGETS

  return (
    <div className="flex flex-col">
      <div className="flex flex-wrap items-start justify-between gap-3 px-3 pt-3">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="truncate text-sm font-semibold text-white light:text-brand-main-50">
              {dashboard.name}
            </h2>
            {dashboard.shared && <Badge variant="secondary">Shared</Badge>}
            {!dashboard.canEdit && (
              <span className="text-xs text-brand-main-400">Shared by another member</span>
            )}
          </div>
          {dashboard.description && (
            <p className="max-w-3xl whitespace-pre-line text-xs text-brand-main-300">
              {dashboard.description}
            </p>
          )}
          {planBlocksOwner && !editing && (
            <p className="text-xs text-brand-main-300">
              {ENTERPRISE_NOTE}{' '}
              <Button variant="link" className="h-auto p-0 text-xs" onClick={() => openUpgrade(upgradeUrl)}>
                See plans
              </Button>
            </p>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-2">
          {editing ? (
            <>
              <span className="text-xs text-brand-main-400">
                {items.length}/{MAX_DASHBOARD_WIDGETS} widgets
              </span>
              <Button variant="outline" className="h-8 gap-1.5 text-xs" disabled={atCap} onClick={openAdd}>
                <Plus className="size-3.5" />
                Add widget
              </Button>
              <Button variant="ghost" className="h-8 text-xs" disabled={update.isPending} onClick={cancelEditing}>
                Cancel
              </Button>
              <Button className="h-8 text-xs" disabled={update.isPending || !dirty} onClick={() => void save()}>
                {update.isPending ? 'Saving...' : 'Save'}
              </Button>
            </>
          ) : (
            <>
              {canChange && (
                <Button variant="outline" className="h-8 gap-1.5 text-xs" onClick={startEditing}>
                  <Pencil className="size-3.5" />
                  Edit
                </Button>
              )}
              {hasMenu && (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button variant="outline" size="icon" className="h-8 w-8" aria-label="Dashboard actions">
                      <MoreHorizontal className="size-3.5" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="border-brand-main-600 bg-brand-main-900">
                    {canChange && (
                      <DropdownMenuItem onSelect={() => setPending({ kind: 'rename' })}>Rename</DropdownMenuItem>
                    )}
                    {canChange && !dashboard.shared && (
                      <DropdownMenuItem onSelect={() => void setShared(true)}>Share with workspace</DropdownMenuItem>
                    )}
                    {canUnshare && (
                      <DropdownMenuItem
                        onSelect={() =>
                          dashboard.canEdit ? void setShared(false) : setPending({ kind: 'unshare-others' })
                        }
                      >
                        Stop sharing
                      </DropdownMenuItem>
                    )}
                    {canDelete && (
                      <>
                        {(canChange || canUnshare) && <DropdownMenuSeparator />}
                        <DropdownMenuItem
                          className="text-danger"
                          onSelect={() => setPending({ kind: 'delete' })}
                        >
                          Delete
                        </DropdownMenuItem>
                      </>
                    )}
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
            </>
          )}
        </div>
      </div>

      {editing && unavailableCount > 0 && (
        <p className="px-3 pt-2 text-xs text-danger">
          Remove the widgets marked unavailable before saving.
        </p>
      )}

      {items.length === 0 ? (
        <ListEmpty icon={LayoutDashboard} title="No widgets" action={canChange && <Button variant="outline" size="sm" onClick={openAdd}><Plus className="size-3.5" />Add widget</Button>}>
          {canChange ? "Add a widget to track a metric on this dashboard." : "Widgets appear here when an editor adds them."}
        </ListEmpty>
      ) : (
        <BoardGrid>
          {items.map((item, index) => (
            <BoardCell key={storedWidgetId(item)} size={storedWidgetSize(item)}>
              {editing && (
                <WidgetEditBar
                  title={storedWidgetTitle(item)}
                  canEdit={item.kind === 'ok'}
                  isFirst={index === 0}
                  isLast={index === items.length - 1}
                  onEdit={() => item.kind === 'ok' && setEditor({ draft: draftFromSpec(item.spec), index })}
                  onUp={() => move(index, -1)}
                  onDown={() => move(index, 1)}
                  onRemove={() => setItems(items.filter((_, i) => i !== index))}
                />
              )}
              {item.kind === 'ok' ? (
                // Keyed on the spec so an edited widget starts fresh: a table
                // keeps its clicked sort in state, and a sort on a column the
                // edit removed would be refused by the server.
                <MetricWidget key={JSON.stringify(item.spec)} spec={item.spec} ctx={ctx} />
              ) : (
                <UnavailableWidget title={item.raw.title} reason={item.reason} />
              )}
            </BoardCell>
          ))}
        </BoardGrid>
      )}

      <WidgetEditorDialog
        open={editor !== null}
        onOpenChange={(open) => !open && setEditor(null)}
        initial={editor?.draft ?? EMPTY_DRAFT}
        isNew={editor?.index === null}
        onSubmit={applyWidget}
      />

      <DashboardDetailsDialog
        open={pending?.kind === 'rename'}
        onOpenChange={(open) => !open && setPending(null)}
        heading="Rename dashboard"
        description="Change the name and description."
        submitLabel="Save"
        initialName={dashboard.name}
        initialDescription={dashboard.description}
        pending={update.isPending}
        onSubmit={(values) => void rename(values)}
      />

      <ConfirmDialog
        open={pending?.kind === 'delete'}
        onOpenChange={(open) => !open && setPending(null)}
        heading="Delete dashboard"
        body={
          <>
            Delete <span className="font-medium">{dashboard.name}</span>? This cannot be undone
            {dashboard.shared ? ', and the workspace loses it too.' : '.'}
          </>
        }
        confirmLabel="Delete"
        pendingLabel="Deleting..."
        pending={remove.isPending}
        destructive
        onConfirm={() => void doDelete()}
      />

      <ConfirmDialog
        open={pending?.kind === 'unshare-others'}
        onOpenChange={(open) => !open && setPending(null)}
        heading="Stop sharing this dashboard"
        body="It becomes private to the member who made it, and you will no longer see it."
        confirmLabel="Stop sharing"
        pending={update.isPending}
        onConfirm={() => void setShared(false)}
      />

      <ConfirmDialog
        open={pending?.kind === 'discard' || blocker.status === 'blocked'}
        onOpenChange={(open) => {
          if (open) return
          setPending(null)
          if (blocker.status === 'blocked') blocker.reset()
        }}
        heading="Discard changes?"
        body="Your changes to this dashboard have not been saved."
        confirmLabel="Discard"
        destructive
        onConfirm={() => {
          setPending(null)
          stopEditing()
          if (blocker.status === 'blocked') blocker.proceed()
        }}
      />
    </div>
  )
}

const EMPTY_DRAFT = emptyDraft('new')

function WidgetEditBar({
  title,
  canEdit,
  isFirst,
  isLast,
  onEdit,
  onUp,
  onDown,
  onRemove,
}: {
  title: string
  canEdit: boolean
  isFirst: boolean
  isLast: boolean
  onEdit: () => void
  onUp: () => void
  onDown: () => void
  onRemove: () => void
}) {
  return (
    <div className="mb-1 flex items-center justify-between gap-2 rounded border border-dashed border-brand-main-600 bg-brand-main-800/50 px-2 py-1">
      <span className="min-w-0 truncate text-xs text-brand-main-300">{title}</span>
      <div className="flex shrink-0 items-center gap-0.5">
        {canEdit && (
          <Button variant="ghost" size="icon" className="h-6 w-6" aria-label="Edit widget" onClick={onEdit}>
            <Pencil className="size-3.5" />
          </Button>
        )}
        <Button variant="ghost" size="icon" className="h-6 w-6" aria-label="Move up" disabled={isFirst} onClick={onUp}>
          <ArrowUp className="size-3.5" />
        </Button>
        <Button variant="ghost" size="icon" className="h-6 w-6" aria-label="Move down" disabled={isLast} onClick={onDown}>
          <ArrowDown className="size-3.5" />
        </Button>
        <Button variant="ghost" size="icon" className="h-6 w-6" aria-label="Remove widget" onClick={onRemove}>
          <Trash2 className="size-3.5" />
        </Button>
      </div>
    </div>
  )
}

/** A stored widget this console cannot draw; the rest of the board still works. */
function UnavailableWidget({ title, reason }: { title: string; reason: string }) {
  return (
    <Card className="rounded border-brand-main-600 bg-brand-main-900/50">
      <CardContent className="space-y-1">
        <div className="truncate text-xs font-medium text-brand-main-200">{title || 'Untitled widget'}</div>
        <p className="text-xs text-brand-main-300">
          This widget uses a metric that is no longer available.
        </p>
        <p className="text-xs text-brand-main-450">{reason}</p>
      </CardContent>
    </Card>
  )
}
