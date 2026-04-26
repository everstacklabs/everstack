import { ComingSoonPanel } from './coming-soon-panel'
import type { FeaturesConfig } from './types'

interface FunctionsFormProps {
  config: FeaturesConfig
  onChange: (config: FeaturesConfig) => void
}

// Serverless functions exist as a feature (Functions section in the
// sidebar). These dashboard knobs were never read by the function
// runtime. See docs/audits/runtime-config.md.
export function FunctionsForm(_: FunctionsFormProps) {
  return (
    <ComingSoonPanel
      title="Functions configuration"
      intent="Configuring function execution defaults (warm pool size, cold-start budgets, default memory) from this panel is on the roadmap."
      alreadyLive="Functions are fully functional — manage them under the Functions section in the sidebar."
    />
  )
}
