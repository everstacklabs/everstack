import { ComingSoonPanel } from './coming-soon-panel'
import type { FeaturesConfig } from './types'

interface SandboxFormProps {
  config: FeaturesConfig
  onChange: (config: FeaturesConfig) => void
}

// Sandbox subsystem is live (firecracker / k8s backends, agents drive
// it). These config knobs aren't consumed —
// see docs/audits/runtime-config.md.
export function SandboxForm(_: SandboxFormProps) {
  return (
    <ComingSoonPanel
      title="Sandbox configuration"
      intent="Choosing sandbox backend, resource limits, and pricing from this panel is on the roadmap."
      alreadyLive="Sandboxes are fully functional and managed by Everstack — backend selection happens at deployment time."
    />
  )
}
