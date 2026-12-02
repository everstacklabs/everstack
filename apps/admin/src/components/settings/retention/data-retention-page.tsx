import { useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Icon } from '@iconify/react'
import { Code, ConnectError } from '@everstack/client'
import {
  DataRetentionScope,
  type DataRetentionSettings,
} from '@everstack/proto/everstack/config/v1/config_service_pb'
import { ui } from '@everstack/ui'
import { Loader, toast } from '@everstack/ui/components'
import { useSession } from '@/hooks/auth'
import { getDataRetention, updateDataRetention } from '@/server/gateway-config'
import { SettingsSection } from '@/components/settings/settings-section'

const {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  Button,
  Switch,
} = ui

const HEADING = 'text-white light:text-brand-main-50'
const MUTED = 'text-white/45 light:text-black/55'

/* What the policy does, as enforced by the gateway's allowlist. Keep these in
 * step with internal/retention/http.go when an API is added to or removed
 * from it. */
const STAYS_AVAILABLE = [
  'Chat completions, embeddings, moderation, rerank and model listing',
  'Provider and API key management',
  'Sign-in, team members and invitations',
]
const TURNED_OFF = [
  'Agents, sessions, memory and conversation history',
  'Sandboxes, checkpoints and SSH access',
  'Workflows, triggers, MCP and agent-to-agent endpoints',
  'Response caching',
  'Prompt and response content in logs and traces',
  'The rest of the dashboard, including data stored earlier',
]

type LoadProblem = {
  icon: string
  title: string
  detail: string
  canRetry: boolean
}

/** Turns a failed settings read into something the reader can act on. */
export function describeLoadError(error: unknown): LoadProblem {
  const code = error instanceof ConnectError ? error.code : undefined
  switch (code) {
    case Code.PermissionDenied:
      return {
        icon: 'lucide:lock',
        title: 'You don’t have access to data retention',
        detail:
          'Only members of this organization can view its retention policy. Ask an organization owner to add you.',
        canRetry: false,
      }
    case Code.Unauthenticated:
      return {
        icon: 'lucide:log-in',
        title: 'Your session has expired',
        detail: 'Sign in again to view data retention settings.',
        canRetry: false,
      }
    case Code.FailedPrecondition:
      return {
        icon: 'lucide:unplug',
        title: 'Data retention isn’t set up for this instance',
        detail:
          'This instance isn’t linked to an organization yet, so there is no policy to manage.',
        canRetry: true,
      }
    default:
      return {
        icon: 'lucide:cloud-off',
        title: 'Couldn’t load data retention settings',
        detail:
          'The policy service didn’t respond. Your current policy is unchanged and still enforced.',
        canRetry: true,
      }
  }
}

function describeSaveError(error: unknown): string {
  if (error instanceof ConnectError) {
    if (error.code === Code.Aborted)
      return 'These settings were changed somewhere else. The latest values are loaded; review them and try again.'
    if (error.code === Code.PermissionDenied)
      return 'Only an organization owner can change data retention.'
    if (error.code === Code.Unavailable)
      return 'The policy service didn’t respond, so this change may not have been saved. Check the current policy before trying again.'
    return error.rawMessage
  }
  return 'The change could not be saved. Try again.'
}

type PendingChange = { scope: DataRetentionScope; enabled: boolean }

export function DataRetentionPage() {
  const { data: session, isLoading: sessionLoading } = useSession()
  const organization = session?.user?.organizations?.[0]
  const orgId = organization?.id
  const queryClient = useQueryClient()
  const queryKey = ['data-retention', orgId] as const
  const settings = useQuery({
    queryKey,
    queryFn: getDataRetention,
    enabled: !!orgId,
    retry: (failures, error) =>
      failures < 2 && describeLoadError(error).canRetry,
  })
  const [pending, setPending] = useState<PendingChange | null>(null)
  const update = useMutation({
    mutationFn: ({ scope, enabled }: PendingChange) => {
      const current =
        scope === DataRetentionScope.ORGANIZATION
          ? settings.data?.organization
          : settings.data?.instance
      return updateDataRetention(scope, enabled, current?.version ?? 0n)
    },
    onSuccess: (data, { enabled }) => {
      queryClient.setQueryData(queryKey, data)
      setPending(null)
      toast.success(
        enabled
          ? 'Zero data retention turned on'
          : 'Zero data retention turned off',
      )
    },
    onError: () => {
      void settings.refetch()
    },
  })

  if (sessionLoading || settings.isLoading)
    return (
      <PageShell>
        <div className="flex min-h-64 items-center justify-center">
          <Loader loaderText="Loading data retention settings…" />
        </div>
      </PageShell>
    )

  // Only a failed first load replaces the page. A failed refresh keeps the
  // policy already on screen, so an open dialog and its error are not lost.
  if (!orgId || !settings.data) {
    const problem = settings.isError
      ? describeLoadError(settings.error)
      : describeLoadError(
          new ConnectError('no organization', Code.FailedPrecondition),
        )
    return (
      <PageShell>
        <div
          role="alert"
          className="flex min-h-64 flex-col items-center justify-center rounded-md border border-brand-main-600/85 bg-brand-main-900/55 px-6 py-10 text-center light:border-brand-main-700 light:bg-white"
        >
          <div className="mb-4 flex size-10 items-center justify-center rounded-md border border-brand-main-600 bg-brand-main-800/80 light:border-brand-main-700 light:bg-brand-main-900">
            <Icon icon={problem.icon} className={`size-5 ${MUTED}`} />
          </div>
          <h2 className={`text-sm font-medium ${HEADING}`}>{problem.title}</h2>
          <p className={`mt-1 max-w-sm text-xs leading-5 ${MUTED}`}>
            {problem.detail}
          </p>
          {problem.canRetry && orgId && (
            <Button
              variant="outline"
              className="mt-4"
              disabled={settings.isFetching}
              onClick={() => void settings.refetch()}
            >
              {settings.isFetching ? 'Retrying…' : 'Try again'}
            </Button>
          )}
        </div>
      </PageShell>
    )
  }

  const policy = settings.data
  const orgName = organization?.name?.trim() || 'this organization'
  const requestChange = (scope: DataRetentionScope, enabled: boolean) => {
    update.reset()
    setPending({ scope, enabled })
  }

}

function PageShell({ children }: { children: ReactNode }) {
  return (
    <div className="flex h-full w-full flex-col bg-brand-main-950">
      <div className="mx-auto flex w-full max-w-4xl flex-1 flex-col gap-4 overflow-y-auto px-4 py-5 sm:px-6 lg:px-8">
        {children}
      </div>
    </div>
  )
}

function StatusBanner({ policy }: { policy: DataRetentionSettings }) {
  const on = policy.effectiveZeroDataRetention
  const fromOrg = policy.organization?.zeroDataRetention ?? false
  const fromInstance = policy.instance?.zeroDataRetention ?? false
  const source = !on
    ? 'Prompts, responses, agent history and files are stored so features like traces, memory and caching work.'
    : fromOrg && fromInstance
      ? 'Set by both the organization policy and this instance’s own policy.'
      : fromOrg
        ? 'Set by the organization policy, which applies to every instance.'
        : fromInstance
          ? 'Set by this instance’s own policy.'
          : 'Set by a policy on one of this organization’s instances.'
  return (
    <div
      role="status"
      className={`flex items-start gap-3 rounded-md border px-4 py-3.5 ${
        on
          ? 'border-success-border bg-success-surface'
          : 'border-brand-main-600/85 bg-brand-main-900/55 light:border-brand-main-700 light:bg-white'
      }`}
    >
      <Icon
        icon={on ? 'lucide:shield-check' : 'lucide:database'}
        className={`mt-0.5 size-5 shrink-0 ${on ? 'text-success' : MUTED}`}
      />
      <div className="min-w-0">
        <p className={`text-sm font-medium ${HEADING}`}>
          {on
            ? 'Zero data retention is on for this instance'
            : 'Standard retention'}
        </p>
        <p className={`mt-0.5 text-xs leading-5 ${MUTED}`}>{source}</p>
      </div>
    </div>
  )
}

function PolicyRow({
  id,
  icon,
  label,
  description,
  note,
  checked,
  disabled,
  onChange,
}: {
  id: string
  icon: string
  label: string
  description: string
  note?: string
  checked: boolean
  disabled: boolean
  onChange: (enabled: boolean) => void
}) {
}

function EffectList({
  heading,
  icon,
  iconClass,
  items,
}: {
  heading: string
  icon: string
  iconClass: string
  items: string[]
}) {
  return (
    <div>
      <h4 className="text-xs font-medium text-white/60 light:text-black/60">
        {heading}
      </h4>
      <ul className="mt-2 space-y-1.5">
        {items.map((item) => (
          <li
            key={item}
            className={`flex items-start gap-2 text-xs leading-5 ${HEADING}`}
          >
            <Icon
              icon={icon}
              className={`mt-[3px] size-3.5 shrink-0 ${iconClass}`}
            />
            {item}
          </li>
        ))}
      </ul>
    </div>
  )
}

function ConfirmChangeDialog({
  change,
  policy,
  orgName,
  saving,
  error,
  onCancel,
  onConfirm,
}: {
  change: PendingChange | null
  policy: DataRetentionSettings
  orgName: string
  saving: boolean
  error?: string
  onCancel: () => void
  onConfirm: () => void
}) {
  const forOrg = change?.scope === DataRetentionScope.ORGANIZATION
  const target = forOrg ? orgName : 'this instance'
  const enabling = change?.enabled ?? false
  // Turning one policy off does nothing while the other still applies here.
  const otherStillOn = forOrg
    ? (policy.instance?.zeroDataRetention ?? false)
    : (policy.organization?.zeroDataRetention ?? false)

  let description: string
  if (enabling) {
    description = forOrg
      ? `Every instance in ${orgName} stops storing customer content for new requests. Agents, sandboxes, workflows, caching and most of the dashboard become unavailable until you turn this off.`
      : 'This instance stops storing customer content for new requests. Agents, sandboxes, workflows, caching and most of the dashboard become unavailable until you turn this off.'
  } else if (otherStillOn) {
    description = forOrg
      ? 'Other instances go back to storing customer content. This instance stays on zero data retention because its own policy is still on.'
      : 'Nothing changes yet: this instance stays on zero data retention because the organization policy is still on.'
  } else {
    description = forOrg
      ? `Instances in ${orgName} without their own policy go back to storing customer content for new requests.`
      : 'This instance goes back to storing customer content for new requests.'
  }

  return (
    <AlertDialog
      open={change !== null}
      onOpenChange={(open) => !open && !saving && onCancel()}
    >
      <AlertDialogContent className="border border-brand-main-700 bg-brand-main-900 text-brand-main-100 sm:max-w-md">
        <AlertDialogHeader>
          <AlertDialogTitle className={HEADING}>
            {enabling
              ? `Turn on zero data retention for ${target}?`
              : `Turn off zero data retention for ${target}?`}
          </AlertDialogTitle>
          <AlertDialogDescription className="text-white/55 light:text-black/55">
            {description}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {enabling && (
          <p className="rounded-md border border-warning-border bg-warning-surface px-3 py-2 text-xs leading-5 text-warning">
            Finish or stop running agents, sandboxes and workflows first. Work
            that is still running can’t save its state once this is on.
          </p>
        )}
        {error && (
          <p role="alert" className="text-sm text-danger">
            {error}
          </p>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={saving}>Cancel</AlertDialogCancel>
          <Button
            variant={enabling ? 'default' : 'destructive'}
            disabled={saving}
            onClick={onConfirm}
          >
            {saving ? 'Saving…' : enabling ? 'Turn on' : 'Turn off'}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
