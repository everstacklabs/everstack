import { createFileRoute } from '@tanstack/react-router'
import { DetailOverview, LogsTab, MetricsTab, PortsTab, ProcessesTab, RecoveryTab, SettingsTab } from '@/components/deployments/sandbox'
import { DetailSections } from '@/components/deployments/sandbox/detail-sections'
import { SSHAccessSection } from '@/components/deployments/sandbox/ssh-access'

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

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/settings')({
  component: () => <DetailSections sections={sections} />,
})
