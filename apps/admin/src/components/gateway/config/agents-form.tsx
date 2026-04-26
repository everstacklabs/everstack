import { ComingSoonPanel } from './coming-soon-panel'
import type { FeaturesConfig } from './types'

interface AgentsFormProps {
  config: FeaturesConfig
  onChange: (config: FeaturesConfig) => void
}

// Agents themselves are a live product (managed under the Agents
// section of the dashboard). The toggles on this panel were over the
// shared `features` config blob and didn't gate any agent behaviour.
// Hidden until the runtime-config wiring lands —
// see docs/audits/runtime-config.md.
export function AgentsForm(_: AgentsFormProps) {
  return (
    <ComingSoonPanel
      title="Agents configuration"
      intent="Configuring memory backends, embedding models, and other agent runtime knobs from this panel is on the roadmap."
      alreadyLive="Agents are fully functional — manage them under the Agents section in the sidebar."
    />
  )
}
