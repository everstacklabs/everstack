import { createFileRoute } from '@tanstack/react-router'
import { DetailOverview, LogsTab, MetricsTab, PortsTab, ProcessesTab, RecoveryTab, SettingsTab } from '@/components/deployments/sandbox'
import { DetailSections } from '@/components/deployments/sandbox/detail-sections'
import { SSHAccessSection } from '@/components/deployments/sandbox/ssh-access'
import { useSandboxContext } from '@/components/deployments/sandbox/sandbox-context'
import { recoveryAvailable, useRecoverySettings } from '@/components/deployments/sandbox/recovery-tab'

const sections = [
  { id: 'general', title: 'General', component: SettingsTab },
  { id: 'overview', title: 'Instance details', component: DetailOverview },
  { id: 'ssh', title: 'SSH access', component: SSHAccessSection },
  { id: 'ports', title: 'Ports', component: PortsTab },
  { id: 'recovery', title: 'Recovery', component: RecoveryTab },
  { id: 'logs', title: 'Logs', component: LogsTab },
  { id: 'metrics', title: 'Metrics', component: MetricsTab },
  { id: 'processes', title: 'Processes', component: ProcessesTab },
]

function SandboxSettings() {
  const { activeSandboxId, instances } = useSandboxContext()
  const instance = instances.find((item) => item.id === activeSandboxId)
  const recovery = useRecoverySettings(activeSandboxId, instance?.tenantId)
  // Recovery shows only once the server says it can capture or restore.
  const shown = recoveryAvailable(recovery.data)
    ? sections
    : sections.filter((section) => section.id !== 'recovery')
  return <DetailSections sections={shown} />
}

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/settings')({
  component: SandboxSettings,
})
