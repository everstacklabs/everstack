import { createFileRoute } from '@tanstack/react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { DataRetentionScope } from '@everstack/proto/everstack/config/v1/config_service_pb'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { useSession } from '@/hooks/auth'
import { getDataRetention, updateDataRetention } from '@/server/gateway-config'

const { Switch, Button } = ui

export const Route = createFileRoute('/settings/gateway')({
  component: SettingsGatewayPage,
})

function SettingsGatewayPage() {
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id
  const queryClient = useQueryClient()
  const queryKey = ['data-retention', orgId] as const
  const settings = useQuery({
    queryKey,
    queryFn: getDataRetention,
    enabled: !!orgId,
  })
  const update = useMutation({
    mutationFn: ({
      scope,
      enabled,
    }: {
      scope: DataRetentionScope
      enabled: boolean
    }) => {
      const current =
        scope === DataRetentionScope.ORGANIZATION
          ? settings.data?.organization
          : settings.data?.instance
      return updateDataRetention(scope, enabled, current?.version ?? 0n)
    },
    onSuccess: (data) => {
      queryClient.setQueryData(queryKey, data)
      toast.success('Data retention policy updated')
    },
    onError: (error) => {
      toast.error(error.message)
      void settings.refetch()
    },
  })

  if (settings.isLoading || !orgId)
    return (
      <div className="p-6 text-sm text-muted-foreground">
        Loading data retention settings…
      </div>
    )
  if (settings.isError)
  const policy = settings.data
  if (!policy) return null

}
