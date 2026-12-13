/**
 * The page for a sandbox that does not exist yet. It reads like a stopped
 * sandbox's page: what it will start as, what Start does, one button. The
 * values live in the address bar; nothing exists until Start is pressed, so
 * leaving the page leaves nothing behind.
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { ArrowUpRight, Lock, Play } from 'lucide-react'
import { Button, toast } from '@everstack/ui/components'
import { useSandboxInstances, useSandboxLifecycleLive, useStartNewSandbox } from '@/hooks/deployments/use-sandbox'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { useLicenseStatus } from '@/hooks/license/use-license-status'
import { getCloudBillingUrl, isCloudManaged } from '@/lib/cloud-mode'
import { cleanErrorMessage } from '@/lib/feature-gate-error'
import {
  createParams,
  draftFrom,
  draftKey,
  draftName,
  draftTemplate,
  DRAFT_AUTO_STOP_MINUTES,
  type DraftSearch,
} from './command-line'
import { CenterState } from './console-state'
import { PrestartView } from './prestart-view'
import { idleWords, networkWords, specWords, templateIncludes } from './sandbox-model'
import { PHRASE, Sep, Spinner, StateWord, StatusLine } from './status-line'
import { useSandboxDraftOptions } from './use-sandbox-draft'

const KEY_PREFIX = 'everstack:sandbox-draft:'

/**
 * What one draft keeps between presses: the name it will have and its retry
 * key. Both are made once and kept for the tab, so a second press or a retry
 * after a dropped reply asks for the same sandbox instead of a second one.
 * Forgotten once the sandbox exists.
 */
interface Ticket {
  filedUnder: string
  name: string
  /** Absent where nothing can be kept (private mode): then no key is sent. */
  retryKey?: string
}

function readTicket(filedUnder: string): Ticket | undefined {
  try {
    const kept = JSON.parse(window.sessionStorage.getItem(KEY_PREFIX + filedUnder) ?? 'null') as Partial<Ticket> | null
    if (kept && typeof kept.name === 'string' && typeof kept.retryKey === 'string') {
      return { filedUnder, name: kept.name, retryKey: kept.retryKey }
    }
  } catch {
    // Nothing kept, or nothing readable.
  }
  return undefined
}

function makeTicket(filedUnder: string, taken: string[]): Ticket {
  const name = draftName(taken)
  try {
    const retryKey = crypto.randomUUID()
    window.sessionStorage.setItem(KEY_PREFIX + filedUnder, JSON.stringify({ name, retryKey }))
    return { filedUnder, name, retryKey }
  } catch {
    return { filedUnder, name }
  }
}

function forgetTicket(filedUnder: string) {
  try {
    window.sessionStorage.removeItem(KEY_PREFIX + filedUnder)
  } catch {
    // Nothing was kept.
  }
}

export function DraftStart({ search }: { search: DraftSearch }) {
  const navigate = useNavigate()
  const { can, isLoading: permissionsLoading } = usePermissions()
  const options = useSandboxDraftOptions()
  const { data: license } = useLicenseStatus()
  const start = useStartNewSandbox()
  // Keeps the list fresh for the way back, and tells us whether this gateway
  // reports changes as they happen (the same gateways accept a retry key).
  const { data: existing, isLoading: existingLoading } = useSandboxInstances()
  const acceptsRetryKey = useSandboxLifecycleLive()
  const [ticket, setTicket] = useState<Ticket>()
  // True from the press until the request settles: two quick presses are one.
  const sending = useRef(false)

  const draft = useMemo(() => draftFrom(search, options.templates, options.limits), [search, options.templates, options.limits])
  const template = draftTemplate(draft, options.templates)
  const size = options.limits.sizes.find((item) => item.cpu === draft.cpu && item.memoryMb === draft.memoryMb)
  const diskMb = size?.diskMb ?? template?.diskMb
  const network = networkWords(draft.network)
  const idle = idleWords(DRAFT_AUTO_STOP_MINUTES)
  const imageName = template?.name ?? draft.template
  const includes = templateIncludes(draft.template)
  const sent = template ? { templateId: template.id, diskMb: size?.diskMb, machineClass: options.machineClass || undefined } : undefined
  const filedUnder = sent ? draftKey(draft, sent) : ''
  // The name waits for the list, so it is one no sandbox here already has.
  useEffect(() => {
    if (!filedUnder || existingLoading || ticket?.filedUnder === filedUnder) return
    setTicket(readTicket(filedUnder) ?? makeTicket(filedUnder, (existing?.instances ?? []).map((inst) => inst.name ?? '')))
  }, [filedUnder, existingLoading, existing?.instances, ticket?.filedUnder])
  const named = ticket?.filedUnder === filedUnder ? ticket : undefined

  const paused = isCloudManaged() && license !== undefined && !(license.license?.sandbox_billing_enabled ?? false)

  if (permissionsLoading || !options.ready) {
    return <CenterState icon={<Spinner className="size-5" />} title="Getting things ready" />
  }

  if (!can('resource:create')) {
    return (
      <CenterState
        icon={<Lock aria-hidden className="size-6" />}
        title="You cannot start a sandbox here"
        actions={
          <Button asChild size="sm" variant="outline">
            <Link to="/deployments/sandboxes">All sandboxes</Link>
          </Button>
        }
      >
        Your role in this organization can look at sandboxes but not start one. An owner or admin can.
      </CenterState>
    )
  }

  if (!template) {
    return (
      <CenterState
        icon={<Lock aria-hidden className="size-6" />}
        title="That image is not available here"
        actions={
          <Button asChild size="sm" variant="outline">
            <Link to="/deployments/sandboxes">All sandboxes</Link>
          </Button>
        }
      >
        Pick another image and start again.
      </CenterState>
    )
  }

  const press = () => {
    if (!sent || !named || sending.current) return
    sending.current = true
    const requestId = acceptsRetryKey ? named.retryKey : undefined
    start.mutate(createParams(draft, { ...sent, name: named.name, requestId }), {
      onSuccess: (created) => {
        forgetTicket(filedUnder)
        // Replace, so Back from the new sandbox does not land on a spent draft.
        void navigate({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: created.id }, replace: true })
      },
      onError: (error) => {
        sending.current = false
        toast.error(cleanErrorMessage(error) || 'The sandbox did not start. Try again.')
      },
    })
  }

  return (
    <PrestartView
      title="Your new sandbox"
      lead="It does not exist yet. Leaving this page creates nothing."
      rowsLabel="It will start as"
      rows={[
        { label: 'Name', value: named ? <span className="font-mono">{named.name}</span> : '' },
        { label: 'Image', value: imageName, detail: includes ? `with ${includes}` : undefined },
        {
          label: 'Size',
          value: size ? size.id : specWords({ cpu: draft.cpu, memoryMb: draft.memoryMb, diskMb }, true),
          detail: size ? specWords({ cpu: draft.cpu, memoryMb: draft.memoryMb, diskMb }, true) : undefined,
        },
        { label: 'Network', value: network.title, detail: network.detail },
        { label: 'Auto-stop', value: `After ${idle} idle` },
      ]}
      stepsLabel="What Start does"
      steps={[
        { title: 'Creates the machine', detail: `${imageName} on ${specWords({ cpu: draft.cpu, memoryMb: draft.memoryMb })}` },
        { title: 'Starts with an empty /workspace', detail: 'sleep saves this folder when possible. Use a volume for files that need separate storage.' },
        { title: 'Opens a shell on this page', detail: 'as soon as the machine is up' },
        { title: `Stops after ${idle} idle`, detail: 'a shell, a command, a file change or a preview request each count as use' },
      ]}
      notice={
        paused ? (
          <div className="flex max-w-2xl flex-wrap items-center justify-between gap-3 rounded-md border border-warning-border bg-warning-surface px-3.5 py-3">
            <div className="min-w-0 text-sm">
              <b className="block font-medium text-brand-main-50">Sandbox compute is paused</b>
              <span className="text-brand-main-300">This month's included sandbox hours are used up. Add credit to keep running.</span>
            </div>
          </div>
        ) : undefined
      }
      action={
        paused ? (
          <Button variant="outline" onClick={() => window.open(getCloudBillingUrl(), '_blank', 'noopener')}>
            Open billing
            <ArrowUpRight aria-hidden className="size-3.5" />
          </Button>
        ) : (
          <Button disabled={start.isPending || !named} onClick={press}>
            {start.isPending ? <Spinner /> : <Play aria-hidden className="size-3.5" />}
            {start.isPending ? 'Starting' : 'Start'}
          </Button>
        )
      }
      note={
        <Link to="/deployments/sandboxes" className={PHRASE}>
          Back to sandboxes
        </Link>
      }
      footer={
        <StatusLine label="Sandbox status">
          <StateWord tone="idle">Not created yet</StateWord>
          <Sep />
          <span>nothing is running</span>
        </StatusLine>
      }
    />
  )
}
