import { replayBlock } from '@/lib/replay-privacy'
import { useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Code, ConnectError } from '@everstack/client'
import {
  DataRetentionScope,
  type DataRetentionSettings,
} from '@everstack/proto/everstack/config/v1/config_service_pb'
import {
  ConfirmPolicyChangeDialog,
  PolicyStaleNotice,
  ZERO_RETENTION_EFFECTS,
  describePolicyLoadError,
  describePolicySaveError,
  describeZeroRetentionChange,
  type PolicyLoadProblem,
} from '@everstack/admin-core'
import { Check, Database, ExternalLink, ShieldCheck, X, type LucideIcon } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { SkelLine, SkelRows } from '@everstack/ui/rows'
import { useSession } from '@/hooks/auth'
import { getDataRetention, updateDataRetention } from '@/server/gateway-config'
import { getCloudOrganizationUrl, isCloudManaged } from '@/lib/cloud-mode'
import {
  CARD,
  SETTINGS_LINK,
  SettingsCard,
  SettingsNote,
  SettingsRow,
} from '@/components/deployments/sandbox/settings-rows'
import { ui } from '@everstack/ui'

const { Switch } = ui

const ZERO_RETENTION_INFO =
  'Stop storing prompts, responses, agent history and files. The organization policy applies to every instance; this instance can add its own and never weaken the organization’s. Usage, billing and audit records are always kept.'

type PendingChange = { scope: DataRetentionScope; enabled: boolean }

/**
 * The instance's data policies. On a cloud instance the organization policy
 * is managed in the cloud app and shown here read-only; self-hosted has no
 * cloud app, so both scopes are managed here.
 */
export function DataRetentionPage() {
  const { data: session, isLoading: sessionLoading } = useSession()
  const organization = session?.user?.organizations?.[0]
  const orgId = organization?.id
  const cloudManaged = isCloudManaged()
  const queryClient = useQueryClient()
  const queryKey = ['data-retention', orgId] as const
  const settings = useQuery({
    queryKey,
    queryFn: getDataRetention,
    enabled: !!orgId,
    retry: (failures, error) =>
      failures < 2 && describePolicyLoadError(error).canRetry,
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
      <RetentionFrame>
        <div className={`${CARD} flex items-center gap-4 p-4`} role="status" aria-label="Loading data policies">
          <span className="size-10 shrink-0 rounded-lg bg-[var(--es-skel)]" aria-hidden="true" />
          <div className="min-w-0 flex-1 space-y-2">
            <SkelLine className="w-56 max-w-full" />
            <SkelLine className="h-2 w-80 max-w-full opacity-70" />
          </div>
        </div>
        <SettingsCard id="zero-retention" title="Zero data retention" info={ZERO_RETENTION_INFO}>
          <SkelRows count={2} label="Loading policies" bare lead="none" lines={2} trail="icon" />
        </SettingsCard>
      </RetentionFrame>
    )

  // Only a failed first load replaces the page. A failed refresh keeps the
  // policy already on screen, so an open dialog and its error are not lost.
  if (!orgId || !settings.data) {
    const problem = describePolicyLoadError(
      settings.isError
        ? settings.error
        : new ConnectError('no organization', Code.FailedPrecondition),
    )
    return (
      <RetentionFrame>
        <LoadProblem
          problem={problem}
          retrying={settings.isFetching}
          onRetry={orgId ? () => void settings.refetch() : undefined}
        />
      </RetentionFrame>
    )
  }

  const policy = settings.data
  const orgName = organization?.name?.trim() || 'this organization'
  const orgOn = policy.organization?.zeroDataRetention ?? false
  const instanceOn = policy.instance?.zeroDataRetention ?? false
  const requestChange = (scope: DataRetentionScope, enabled: boolean) => {
    update.reset()
    setPending({ scope, enabled })
  }
  const change = pending
    ? describeZeroRetentionChange({
        scope:
          pending.scope === DataRetentionScope.ORGANIZATION
            ? 'organization'
            : 'instance',
        enabling: pending.enabled,
        orgName,
        otherStillOn:
          pending.scope === DataRetentionScope.ORGANIZATION
            ? instanceOn
            : orgOn,
      })
    : null

  const locked = !policy.canManage || update.isPending

  return (
    <RetentionFrame>
      <InstanceStatus policy={policy} />
      {settings.isError && <PolicyStaleNotice />}

      <SettingsCard id="zero-retention" title="Zero data retention" info={ZERO_RETENTION_INFO}>
        {cloudManaged ? (
          <SettingsRow
            label="Whole organization"
            detail={`Set for every instance in ${orgName} from organization settings.`}
          >
            <span className="text-[13px] text-brand-main-50">{orgOn ? 'On' : 'Off'}</span>
            <a
              {...replayBlock}
              href={getCloudOrganizationUrl('settings/data-policies', organization?.slug)}
              target="_blank"
              rel="noopener noreferrer"
              className={`${SETTINGS_LINK} inline-flex items-center gap-1`}
            >
              Manage
              <ExternalLink className="size-3" aria-hidden />
            </a>
          </SettingsRow>
        ) : (
          <SettingsRow
            label="Whole organization"
            labelFor="retention-organization"
            detail={
              <span id="retention-organization-description">
                {`Every instance in ${orgName}, including ones created later.`}
              </span>
            }
          >
            <Switch
              id="retention-organization"
              aria-describedby="retention-organization-description"
              checked={orgOn}
              disabled={locked}
              onCheckedChange={(enabled) => requestChange(DataRetentionScope.ORGANIZATION, enabled)}
            />
          </SettingsRow>
        )}
        {policy.instanceId && (
          <SettingsRow
            label="This instance"
            labelFor="retention-instance"
            detail={
              <>
                <span id="retention-instance-description" className="block">
                  Stays on for this instance even if the organization policy is turned off.
                </span>
                {orgOn && (
                  <span className="mt-1 flex items-center gap-1.5 text-brand-main-300">
                    <Check className="size-3 shrink-0" aria-hidden />
                    Already covered by the organization policy
                  </span>
                )}
              </>
            }
          >
            <Switch
              id="retention-instance"
              aria-describedby="retention-instance-description"
              checked={instanceOn}
              disabled={locked}
              onCheckedChange={(enabled) => requestChange(DataRetentionScope.INSTANCE, enabled)}
            />
          </SettingsRow>
        )}
        {!policy.canManage && <SettingsNote>Only an organization owner can change these settings.</SettingsNote>}
      </SettingsCard>

      <ZeroRetentionEffectsCard />

      <ConfirmPolicyChangeDialog
        open={change !== null}
        enabling={pending?.enabled ?? false}
        title={change?.title ?? ''}
        description={change?.description ?? ''}
        saving={update.isPending}
        error={update.isError ? describePolicySaveError(update.error) : undefined}
        onCancel={() => setPending(null)}
        onConfirm={() => pending && update.mutate(pending)}
      />
    </RetentionFrame>
  )
}

/**
 * What zero data retention turns off. The lists are shared with the cloud
 * app (admin-core) and follow the gateway's allowlist; the card is this
 * page's own.
 */
function ZeroRetentionEffectsCard() {
  return (
    <SettingsCard
      id="zero-retention-effects"
      title="What changes when it’s on"
      sub={ZERO_RETENTION_EFFECTS.summary('The instance')}
    >
      <div className="grid grid-cols-1 gap-5 py-3 sm:grid-cols-2">
        <EffectList heading="Stays available" icon={Check} items={ZERO_RETENTION_EFFECTS.staysAvailable} />
        <EffectList heading="Turned off" icon={X} items={ZERO_RETENTION_EFFECTS.turnedOff} />
      </div>
      <SettingsNote>{ZERO_RETENTION_EFFECTS.footnote}</SettingsNote>
    </SettingsCard>
  )
}

function EffectList({ heading, icon: ItemIcon, items }: { heading: string; icon: LucideIcon; items: readonly string[] }) {
  return (
    <div>
      <h3 className="text-xs font-medium text-brand-main-400">{heading}</h3>
      <ul className="mt-2 space-y-1.5">
        {items.map((item) => (
          <li key={item} className="flex items-start gap-2 text-[13px] leading-6 text-brand-main-100">
            <ItemIcon className="mt-[5px] size-3.5 shrink-0 text-brand-main-300" aria-hidden />
            {item}
          </li>
        ))}
      </ul>
    </div>
  )
}

/** The page's scrolling frame: full width, padded to line up with the toolbar row. */
function RetentionFrame({ children }: { children: ReactNode }) {
  return (
    <div className="h-full min-h-0 w-full flex-1 overflow-auto">
      <div className="space-y-7 p-4 pb-10">{children}</div>
    </div>
  )
}

/** Replaces the page when no policy could be loaded at all. */
function LoadProblem({
  problem,
  retrying,
  onRetry,
}: {
  problem: PolicyLoadProblem
  retrying: boolean
  onRetry?: () => void
}) {
  const ProblemIcon = problem.icon
  return (
    <div role="alert" className="grid justify-items-center px-6 py-16 text-center">
      <span className="es-control mb-3 grid size-9 place-items-center rounded-lg text-brand-main-300">
        <ProblemIcon className="size-4" aria-hidden />
      </span>
      <p className="text-sm font-medium text-brand-main-50">{problem.title}</p>
      <p className="mt-1 max-w-lg text-balance text-sm text-brand-main-200">{problem.detail}</p>
      {problem.canRetry && onRetry && (
        <Button variant="outline" className="mt-4" disabled={retrying} onClick={onRetry}>
          {retrying ? 'Retrying…' : 'Try again'}
        </Button>
      )}
    </div>
  )
}

function InstanceStatus({ policy }: { policy: DataRetentionSettings }) {
  const on = policy.effectiveZeroDataRetention
  const fromOrg = policy.organization?.zeroDataRetention ?? false
  const fromInstance = policy.instance?.zeroDataRetention ?? false
  const detail = !on
    ? 'Prompts, responses, agent history and files are stored so features like traces, memory and caching work.'
    : fromOrg && fromInstance
      ? 'Set by both the organization policy and this instance’s own policy.'
      : fromOrg
        ? 'Set by the organization policy, which applies to every instance.'
        : fromInstance
          ? 'Set by this instance’s own policy.'
          : 'Set by a policy on one of this organization’s instances.'
  const StatusIcon = on ? ShieldCheck : Database
  return (
    <section role="status" aria-label="Summary" className={`${CARD} flex flex-wrap items-center gap-x-4 gap-y-2 p-4`}>
      <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-[var(--es-control-bg)] text-brand-main-300">
        <StatusIcon className="size-4" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-1">
        <p className="text-[15px] font-medium text-brand-main-50">
          {on ? 'Zero data retention is on for this instance' : 'Standard retention'}
        </p>
        <p className="mt-0.5 text-xs text-brand-main-400">{detail}</p>
      </div>
    </section>
  )
}
