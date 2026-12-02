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
