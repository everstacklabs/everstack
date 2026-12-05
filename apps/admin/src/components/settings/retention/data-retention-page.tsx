import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Code, ConnectError } from '@everstack/client'
import {
  DataRetentionScope,
  type DataRetentionSettings,
} from '@everstack/proto/everstack/config/v1/config_service_pb'
import {
  ConfirmPolicyChangeDialog,
  PolicyCard,
  PolicyFootnote,
  PolicyGroup,
  PolicyLoadProblemCard,
  PolicyPageShell,
  PolicySection,
  PolicyStaleNotice,
  PolicyStatusRow,
  PolicySwitchRow,
  ZeroRetentionEffects,
  ZeroRetentionStatus,
  describePolicyLoadError,
  describePolicySaveError,
  describeZeroRetentionChange,
} from '@everstack/admin-core'
import { Building2, Database, ExternalLink, Lock, Server } from '@everstack/ui'
import { Loader, toast } from '@everstack/ui/components'
import { useSession } from '@/hooks/auth'
import { getDataRetention, updateDataRetention } from '@/server/gateway-config'
import { getCloudOrganizationUrl, isCloudManaged } from '@/lib/cloud-mode'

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
      <PolicyPageShell>
        <div className="flex min-h-64 items-center justify-center">
          <Loader loaderText="Loading data policies…" />
        </div>
      </PolicyPageShell>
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
      <PolicyPageShell>
        <PolicyLoadProblemCard
          problem={problem}
          retrying={settings.isFetching}
          onRetry={orgId ? () => void settings.refetch() : undefined}
        />
      </PolicyPageShell>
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

  return (
    <PolicyPageShell>
      <div className="flex flex-col gap-3">
        <InstanceStatus policy={policy} />
        {settings.isError && <PolicyStaleNotice />}
      </div>

      <PolicyGroup
        icon={Database}
        title="Gateway storage"
        description="What this instance keeps from the requests it serves. Usage, billing and audit records are always kept."
      >
        <PolicySection
          title="Zero data retention"
          description="Stop storing prompts, responses, agent history and files. The organization policy applies to every instance; this instance can add its own and never weaken the organization’s."
          footer={
            policy.canManage ? undefined : (
              <PolicyFootnote icon={Lock}>
                Only an organization owner can change these settings.
              </PolicyFootnote>
            )
          }
        >
          <PolicyCard>
            {cloudManaged ? (
              <PolicyStatusRow
                id="retention-organization"
                icon={Building2}
                label="Whole organization"
                description={`Set for every instance in ${orgName} from organization settings.`}
                on={orgOn}
                action={
                  <a
                    href={getCloudOrganizationUrl(
                      'settings/data-policies',
                      organization?.slug,
                    )}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex items-center gap-1 text-xs text-white/70 underline-offset-4 hover:text-white hover:underline light:text-black/65 light:hover:text-black"
                  >
                    Manage
                    <ExternalLink className="size-3" aria-hidden />
                  </a>
                }
              />
            ) : (
              <PolicySwitchRow
                id="retention-organization"
                icon={Building2}
                label="Whole organization"
                description={`Every instance in ${orgName}, including ones created later.`}
                checked={orgOn}
                disabled={!policy.canManage || update.isPending}
                onChange={(enabled) =>
                  requestChange(DataRetentionScope.ORGANIZATION, enabled)
                }
              />
            )}
            {policy.instanceId && (
              <PolicySwitchRow
                id="retention-instance"
                icon={Server}
                label="This instance"
                description="Stays on for this instance even if the organization policy is turned off."
                note={
                  orgOn
                    ? 'Already covered by the organization policy'
                    : undefined
                }
                checked={instanceOn}
                disabled={!policy.canManage || update.isPending}
                onChange={(enabled) =>
                  requestChange(DataRetentionScope.INSTANCE, enabled)
                }
              />
            )}
          </PolicyCard>
        </PolicySection>

        <ZeroRetentionEffects subject="The instance" />
      </PolicyGroup>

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
    </PolicyPageShell>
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
  return (
    <ZeroRetentionStatus
      on={on}
      title={
        on
          ? 'Zero data retention is on for this instance'
          : 'Standard retention'
      }
      detail={detail}
    />
  )
}
