import { RelativeTime } from '@everstack/admin-core'
import { ListError } from '@/components/layout/shell/list-error'
import { replayMask } from '@/lib/replay-privacy'
import { useMemo, useState } from 'react'
import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { Pause, Play, Rocket, Trash2 } from 'lucide-react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import {
  useTroopers,
  useDeleteTrooper,
  useProvisionTrooper,
  useSleepTrooper,
  useWakeTrooper,
} from '@/hooks/deployments/use-troopers'
import type { Trooper } from '@/server/troopers'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { TrooperFormSheet } from '@/components/deployments/troopers/trooper-form-sheet'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import type { SandboxTone } from '@/components/deployments/sandbox/sandbox-model'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews, type PageView } from '@/components/layout/shell/page-views'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const { Button, Dialog, DialogContent, DialogTitle, DialogDescription } = ui

const troopersSearchSchema = z.object({
  status: z.string().optional().catch(undefined),
  search: z.string().optional().catch(undefined),
})

/** Only the status view is remembered; a search is a one-off. */
const MEMORY_KEYS = ['status'] as const

export const Route = createFileRoute('/deployments/troopers/')({
  component: TroopersPage,
  validateSearch: troopersSearchSchema,
  beforeLoad: restorePageMemory('troopers', MEMORY_KEYS, (s) => troopersSearchSchema.safeParse(s).success),
})

type TrooperState = { label: string; tone: SandboxTone; busy?: boolean }

/** Each status as a word; colour only where something is happening or wrong. */
const TROOPER_STATE: Record<string, TrooperState> = {
  created: { label: 'Created', tone: 'idle' },
  provisioning: { label: 'Provisioning', tone: 'warn', busy: true },
  running: { label: 'Running', tone: 'ok' },
  sleeping: { label: 'Idle', tone: 'idle' },
  waking: { label: 'Waking', tone: 'warn', busy: true },
  failed: { label: 'Failed', tone: 'bad' },
  terminated: { label: 'Terminated', tone: 'idle' },
}

/** The statuses in the order their views are listed. */
const STATUS_ORDER = Object.keys(TROOPER_STATE)

function trooperState(status: string): TrooperState {
  return TROOPER_STATE[status] ?? { label: status.charAt(0).toUpperCase() + status.slice(1), tone: 'idle' }
}

const EMPTY_TROOPERS: Trooper[] = []

function TroopersPage() {
  const navigate = useNavigate()
  const search = Route.useSearch()
  const navigateTroopers = Route.useNavigate()
  useRememberPage('troopers', { status: search.status }, MEMORY_KEYS)
  const update = (patch: Partial<z.infer<typeof troopersSearchSchema>>) =>
    navigateTroopers({ search: (prev) => ({ ...prev, ...patch }), replace: true })
  const [showCreate, setShowCreate] = useState(false)
  const [deleteConfirmId, setDeleteConfirmId] = useState<string | null>(null)
  const [deleteConfirmName, setDeleteConfirmName] = useState('')

  const { data, isLoading, error, refetch } = useTroopers()
  const allTroopers = data?.troopers ?? EMPTY_TROOPERS
  const statusView = search.status ?? 'all'
  const query = (search.search ?? '').trim().toLowerCase()
  const searched = useMemo(
    () =>
      allTroopers.filter(
        (ws) =>
          !query ||
          [ws.name, ws.model, ws.sandbox?.image, ws.id].filter(Boolean).join(' ').toLowerCase().includes(query),
      ),
    [allTroopers, query],
  )
  const troopers = statusView === 'all' ? searched : searched.filter((ws) => ws.status === statusView)

  // One view per status the instances actually have, plus the open one.
  const presentStatuses = [...new Set(allTroopers.map((ws) => ws.status).filter(Boolean))]
  if (statusView !== 'all' && !presentStatuses.includes(statusView)) presentStatuses.push(statusView)
  const rank = (s: string) => (STATUS_ORDER.includes(s) ? STATUS_ORDER.indexOf(s) : STATUS_ORDER.length)
  presentStatuses.sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
  const statusTabs: PageView<string>[] = [
    { key: 'all', label: 'All', count: searched.length },
    ...presentStatuses.map((s) => ({
      key: s,
      label: trooperState(s).label,
      count: searched.filter((ws) => ws.status === s).length,
    })),
  ]

  const deleteMutation = useDeleteTrooper()
  const provisionMutation = useProvisionTrooper()
  const sleepMutation = useSleepTrooper()
  const wakeMutation = useWakeTrooper()

  const create = () => setShowCreate(true)

  function handleDelete(id: string) {
    deleteMutation.mutate(id, {
      onSuccess: () => {
        toast.success('Instance deleted')
        setDeleteConfirmId(null)
      },
      onError: (e) => toast.error(`Failed: ${e.message}`),
    })
  }

  const columns: ColumnConfig<Trooper>[] = [
    {
      id: 'name',
      header: 'Name',
      width: 260,
      minWidth: 140,
    },
    {
      id: 'model',
      header: 'Model',
      width: 200,
      minWidth: 120,
      render: (ws) => <span className="truncate font-mono text-xs text-brand-main-200">{ws.model || '-'}</span>,
    },
    {
      id: 'status',
      header: 'Status',
      width: 140,
      minWidth: 100,
      render: (ws) => {
        const state = trooperState(ws.status)
        return (
          <StateWord tone={state.tone} busy={state.busy} className="text-xs">
            {state.label}
          </StateWord>
        )
      },
    },
    {
      id: 'image',
      header: 'Image',
      width: 160,
      minWidth: 120,
      render: (ws) => <span className="truncate font-mono text-xs text-brand-main-300">{ws.sandbox?.image || '-'}</span>,
    },
    {
      id: 'createdAt',
      header: 'Created',
      width: 180,
      minWidth: 140,
      render: (ws) => (
        <span className="text-xs text-brand-main-300">
          <RelativeTime value={ws.createdAt} />
        </span>
      ),
    },
  ]

  const isIntermediate = (ws: Trooper) => ['provisioning', 'waking'].includes(ws.status)

}
