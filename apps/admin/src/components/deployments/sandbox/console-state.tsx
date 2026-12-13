/**
 * The Console page for a sandbox that has no shell to show: starting,
 * stopped, archived, in error, being deleted, or gone. Each state says what
 * the sandbox is, what happens next and the one thing you can do about it.
 * A started sandbox never reaches this file; it gets the terminal.
 */
import type { ReactNode } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { Archive, Play, RotateCw, SearchX, Trash2, TriangleAlert } from 'lucide-react'
import { Button, toast } from '@everstack/ui/components'
import {
  useRecoverSandbox,
  useRecreateSandbox,
  useReviveSandbox,
  useSandboxMachines,
  useSandboxTemplates,
} from '@/hooks/deployments/use-sandbox'
import type { SandboxInstance } from '@/server/sandbox'
import { cn } from '@/lib/utils'
import { replayMask } from '@/lib/replay-privacy'
import { PrestartView, type PrestartRow, type PrestartStep } from './prestart-view'
import {
  autoStopMinutes,
  errorSentence,
  idleWords,
  imageWords,
  keptByAgent,
  networkRule,
  networkWords,
  phaseLabel,
  sandboxNetworkMode,
  sandboxPhase,
  sandboxSpec,
  sandboxTitle,
  shortDate,
  sizeName,
  specWords,
  timeAgo,
  type SandboxTone,
} from './sandbox-model'
import { Sep, Spinner, StateWord, StatusLine, StatusRight } from './status-line'
import { continuityFacts } from './continuity'
import { useSandboxBilled } from './use-sandbox-billed'

const ICON_TONE: Record<SandboxTone, string> = {
  ok: 'text-success',
  warn: 'text-warning',
  bad: 'text-danger',
  idle: 'text-brand-main-450',
}

/** A state said in the middle of the page: a mark, a title, a sentence, then what to do. */
export function CenterState({
  icon,
  tone = 'idle',
  title,
  children,
  actions,
  className,
}: {
  icon: ReactNode
  tone?: SandboxTone
  title: ReactNode
  children?: ReactNode
  actions?: ReactNode
  className?: string
}) {
  return (
    <div
      role="status"
      className={cn(
        'flex min-h-0 flex-1 flex-col items-center justify-center bg-[var(--term-bg)] p-6 text-center',
        className,
      )}
    >
      <span className={cn('mb-3', ICON_TONE[tone])}>{icon}</span>
      <h2 className="text-base font-medium text-brand-main-50">{title}</h2>
      {children && <p className="mt-1 max-w-md text-sm text-brand-main-400">{children}</p>}
      {actions && <div className="mt-4 flex flex-wrap items-center justify-center gap-2">{actions}</div>}
    </div>
  )
}

function Page({ children, footer }: { children: ReactNode; footer?: ReactNode }) {
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {children}
      {footer}
    </div>
  )
}

function AllSandboxes() {
  return (
    <Button asChild variant="outline" size="sm">
      <Link to="/deployments/sandboxes">All sandboxes</Link>
    </Button>
  )
}

function useSandboxWords(inst: SandboxInstance) {
  const { data: templates } = useSandboxTemplates()
  const { data: catalog } = useSandboxMachines()
  const spec = sandboxSpec(inst)
  return {
    name: sandboxTitle(inst),
    image: imageWords(inst.image, templates),
    spec,
    size: sizeName(spec, catalog?.sizes ?? []),
    network: networkWords(networkRule(sandboxNetworkMode(inst))),
  }
}

/** "small, Node.js", or whichever halves are known. */
function shapeWords(words: ReturnType<typeof useSandboxWords>): string {
  return [words.size ?? specWords(words.spec), words.image.name].filter(Boolean).join(', ')
}

export function ConsoleState({ instance, loading }: { instance: SandboxInstance | undefined; loading: boolean }) {
  if (!instance) {
    if (loading) {
      return (
        <Page>
          <CenterState icon={<Spinner className="size-5" />} title="Opening sandbox" />
        </Page>
      )
    }
    return (
      <Page>
        <CenterState icon={<SearchX aria-hidden className="size-6" />} title="This sandbox was not found" actions={<AllSandboxes />}>
          It may have been deleted, or the link is not quite right.
        </CenterState>
      </Page>
    )
  }
  switch (sandboxPhase(instance)) {
    case 'unknown':
      return (
        <Page>
          <CenterState icon={<TriangleAlert aria-hidden className="size-6" />} title="Sandbox state unavailable" actions={<AllSandboxes />}>
            Waiting for the gateway to report the current state.
          </CenterState>
        </Page>
      )
    case 'sleeping':
    case 'stopped':
      return <StoppedState instance={instance} />
    case 'error':
      return <ErrorState instance={instance} />
    case 'archived':
      return <ArchivedState instance={instance} />
    case 'deleted':
      return <DeletedState instance={instance} />
    default:
      return <BusyState instance={instance} />
  }
}

// ─── Starting, stopping, archiving, deleting ────────────────────────

const BUSY_COPY: Record<string, { title: (name: string) => string; detail: string }> = {
  starting: {
    title: (name) => `Starting ${name}`,
    detail: 'Your shell opens here as soon as the machine is up.',
  },
  stopping: {
    title: (name) => `Stopping ${name}`,
    detail: 'Saving /workspace before stopping. Compute can continue until the machine is released.',
  },
  archiving: {
    title: (name) => `Archiving ${name}`,
    detail: 'Updating the archive. Wait for the gateway to confirm the saved copy.',
  },
  deleting: {
    title: (name) => `Deleting ${name}`,
    detail: 'Its files and shells are being removed.',
  },
}

function BusyState({ instance }: { instance: SandboxInstance }) {
  const words = useSandboxWords(instance)
  const phase = sandboxPhase(instance)
  const copy = BUSY_COPY[phase] ?? BUSY_COPY.starting!
  const shape = shapeWords(words)
  return (
    <Page
      footer={
        <StatusLine label="Sandbox status">
          <StateWord tone="warn" busy>
            {phaseLabel(phase)}
          </StateWord>
          {shape && (
            <>
              <Sep />
              <span>{shape}</span>
            </>
          )}
        </StatusLine>
      }
    >
      <CenterState icon={<Spinner className="size-5" />} title={<span {...replayMask}>{copy.title(words.name)}</span>}>
        {copy.detail}
      </CenterState>
    </Page>
  )
}

// ─── Stopped: the pre-start screen ──────────────────────────────────

/** "15 minutes", "2 hours": the spelled-out form for a sentence. */
function idleWordsLong(minutes: number): string {
  const words = idleWords(minutes)
  return words.endsWith(' min') ? `${minutes} ${minutes === 1 ? 'minute' : 'minutes'}` : words
}

function repoWords(url: string | undefined): string {
  const value = url?.trim() ?? ''
  if (!value) return ''
  return value
    .replace(/^[a-z]+:\/\/[^/]+\//i, '')
    .replace(/^git@[^:]+:/, '')
    .replace(/\.git$/, '')
}

function StoppedState({ instance }: { instance: SandboxInstance }) {
  const words = useSandboxWords(instance)
  const billed = useSandboxBilled()
  const start = useReviveSandbox()
  const minutes = autoStopMinutes(instance)
  const sleeping = sandboxPhase(instance) === 'sleeping'
  const verb = sleeping ? 'Wake' : 'Start'
  const state = sleeping ? 'sleeping' : 'stopped'
  const stoppedAgo = timeAgo(instance.stoppedAt)
  const usedAgo = timeAgo(instance.lastUsedAt)
  const until = shortDate(instance.revivableUntil)
  const repo = repoWords(instance.gitRepoUrl)
  const sizeLong = specWords(words.spec, true)

  const facts = continuityFacts(instance, billed)
  const rows: PrestartRow[] = [
    { label: 'Recovery', value: facts.scope, detail: 'Files outside /workspace require separate storage.' },
    { label: 'Last verified save', value: facts.save, detail: facts.verifiedAt || undefined },
    { label: 'Stop reason', value: facts.reason },
  ]
  if (facts.billing) rows.push({ label: 'Billing', value: facts.billing })
  if (words.image.name) rows.push({ label: 'Image', value: words.image.name, detail: words.image.includes })
  if (sizeLong) {
    rows.push(words.size ? { label: 'Size', value: words.size, detail: sizeLong } : { label: 'Size', value: sizeLong })
  }
  if (words.network.title) rows.push({ label: 'Network', value: words.network.title, detail: words.network.detail })
  if (repo) {
    rows.push({
      label: 'Code',
      value: <span className="font-mono" {...replayMask}>{repo}</span>,
      detail: instance.gitBranch ? `branch ${instance.gitBranch}, cloned at create` : 'cloned at create',
    })
  }
  if (instance.sshEnabled && instance.name?.trim()) {
    rows.push({
      label: 'SSH',
      value: 'On',
      detail: <span className="font-mono" {...replayMask}>evs sandbox ssh {instance.name.trim()}</span>,
    })
  }
  if (minutes) {
    rows.push({
      label: 'Auto-stop',
      value: `After ${idleWords(minutes)} idle`,
      detail: (
        <Link
          to="/deployments/sandboxes/$sandboxId/settings"
          params={{ sandboxId: instance.id }}
          className="underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-200"
        >
          Change
        </Link>
      ),
    })
  } else if (instance.autoStopConfigured && instance.autoStopInterval === 0) {
    rows.push({ label: 'Auto-stop', value: 'Disabled' })
  } else if (keptByAgent(instance)) {
    rows.push({ label: 'Auto-stop', value: 'Set by its agent' })
  }

  const machine = [words.image.name, words.size ?? specWords(words.spec)].filter(Boolean).join(' on ')
  const steps: PrestartStep[] = [
    {
      title: 'Boots a fresh machine',
      // The rules sit beside the steps on a wide page and above them on a narrow one.
      detail: machine ? <>{machine}, with the network rules <span className="lg:hidden">above</span><span className="max-lg:hidden">on the left</span></> : undefined,
    },
    { title: facts.verified ? 'Restores /workspace' : 'Checks for a saved workspace',
      detail: facts.verified ? 'Restores the files saved when the sandbox went to sleep.' : 'Files from the previous run may be unavailable.' },
    { title: 'Opens a new shell on this page', detail: 'previous shell sessions have ended' },
  ]
  if (minutes) {
    steps.push({
      title: `${sleeping ? 'Goes back to sleep' : 'Stops again'} after ${idleWordsLong(minutes)} idle`,
      detail: 'a shell, a command, a file change or a preview request each count as use',
    })
  }

  const lead = [
    stoppedAgo ? `${sleeping ? 'Went to sleep' : 'Stopped'} ${stoppedAgo}.` : '',
    facts.alert || 'The saved workspace will be verified again before boot.',
  ]
    .filter(Boolean)
    .join(' ')

  return (
    <PrestartView
      title={`${words.name} is ${state}`}
      lead={lead}
      rowsLabel={sleeping ? "It will wake as" : "It will start as"}
      rows={rows}
      stepsLabel={`What ${verb} does`}
      steps={steps}
      action={
        <Button
          disabled={start.isPending}
          onClick={() => start.mutate(instance.id, { onError: (error) => toast.error(error.message) })}
        >
          {start.isPending ? <Spinner /> : <Play aria-hidden className="size-3.5" />}
          <span {...replayMask}>{verb} {words.name}</span>
        </Button>
      }
      note={until ? `${verb} is available until ${until}.` : undefined}
      footer={
        <StatusLine label="Sandbox status">
          <StateWord tone="idle">{sleeping ? 'Sleeping' : 'Stopped'}</StateWord>
          <Sep />
          <span>{facts.verified ? '/workspace verified at save' : 'Workspace recovery unconfirmed'}</span>
          {usedAgo && (
            <>
              <Sep />
              <span>last used {usedAgo}</span>
            </>
          )}
          {billed && (
            <StatusRight>
              <span>{facts.billing}</span>
            </StatusRight>
          )}
        </StatusLine>
      }
    />
  )
}

// ─── Error ──────────────────────────────────────────────────────────

function ErrorState({ instance }: { instance: SandboxInstance }) {
  const navigate = useNavigate()
  const name = sandboxTitle(instance)
  const recover = useRecoverSandbox()
  const recreate = useRecreateSandbox()
  const busy = recover.isPending || recreate.isPending
  const facts = continuityFacts(instance, useSandboxBilled())
  const why = facts.alert ? `${facts.alert} ${facts.next}.` : errorSentence(instance.errorReason)
  return (
    <Page
      footer={
        <StatusLine label="Sandbox status">
          <StateWord tone="bad">Error</StateWord>
          <Sep />
          <span>{why.charAt(0).toLowerCase() + why.slice(1).replace(/\.$/, '')}</span>
        </StatusLine>
      }
    >
      <CenterState
        tone="bad"
        icon={<TriangleAlert aria-hidden className="size-6" />}
        title={<span {...replayMask}>{name} stopped unexpectedly</span>}
        actions={facts.alert ? (
          <>
            <Link to="/deployments/sandboxes/$sandboxId/activity" params={{ sandboxId: instance.id }} className="text-sm underline underline-offset-4">
              Review activity
            </Link>
            <Link to="/deployments/sandboxes/$sandboxId/settings" params={{ sandboxId: instance.id }} hash="backups" className="text-sm underline underline-offset-4">
              Sandbox settings
            </Link>
          </>
        ) : <>
            <Button
              size="sm"
              disabled={busy}
              onClick={() =>
                recover.mutate(instance.id, {
                  onSuccess: () => toast.success('Recovery started'),
                  onError: (error) => toast.error(error.message),
                })
              }
            >
              {recover.isPending ? <Spinner /> : <RotateCw aria-hidden className="size-3.5" />}
              Recover
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() =>
                recreate.mutate(
                  { sandboxId: instance.id },
                  {
                    onSuccess: (created) =>
                      void navigate({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: created.id } }),
                    onError: (error) => toast.error(error.message),
                  },
                )
              }
            >
              {recreate.isPending && <Spinner />}
              Recreate
            </Button>
          </>
        }
      >
        {why} {facts.alert ? (
          <span className="mt-3 block text-xs wrap-anywhere">
            {[facts.scope, `Last verified save · ${facts.save}`, `Stop reason · ${facts.reason}`, facts.billing].filter(Boolean).join(' • ')}
          </span>
        ) : 'Recover tries to bring it back. Recreate makes a new one from the same settings.'}
      </CenterState>
    </Page>
  )
}

// ─── Archived ───────────────────────────────────────────────────────

function ArchivedState({ instance }: { instance: SandboxInstance }) {
  const name = sandboxTitle(instance)
  const start = useReviveSandbox()
  const ago = timeAgo(instance.archivedAt)
  const facts = continuityFacts(instance, useSandboxBilled())
  return (
    <Page
      footer={
        <StatusLine label="Sandbox status">
          <StateWord tone="idle">Archived</StateWord>
          <Sep />
          <span>{facts.save}</span>
          {ago && (
            <>
              <Sep />
              <span>archived {ago}</span>
            </>
          )}
        </StatusLine>
      }
    >
      <CenterState
        icon={<Archive aria-hidden className="size-6" />}
        title={<span {...replayMask}>{name} is archived</span>}
        actions={
          <Button
            size="sm"
            disabled={start.isPending}
            onClick={() => start.mutate(instance.id, { onError: (error) => toast.error(error.message) })}
          >
            {start.isPending ? <Spinner /> : <Play aria-hidden className="size-3.5" />}
            Restore
          </Button>
        }
      >
        {facts.alert || 'Restore checks the saved workspace before boot.'}
        <span className="mt-3 block text-xs wrap-anywhere">
          {[facts.scope, `Last verified save · ${facts.save}`, `Stop reason · ${facts.reason}`, facts.billing].filter(Boolean).join(' • ')}
        </span>
      </CenterState>
    </Page>
  )
}

// ─── Deleted ────────────────────────────────────────────────────────

function DeletedState({ instance }: { instance: SandboxInstance }) {
  const name = sandboxTitle(instance)
  return (
    <Page
      footer={
        <StatusLine label="Sandbox status">
          <StateWord tone="idle">Deleted</StateWord>
        </StatusLine>
      }
    >
      <CenterState
        icon={<Trash2 aria-hidden className="size-6" />}
        title={<span {...replayMask}>{name} was deleted</span>}
        actions={<AllSandboxes />}
      >
        Its files and shells are gone. Activity and usage stay in the record.
      </CenterState>
    </Page>
  )
}
