import { ComingSoonPanel } from './coming-soon-panel'
import type { FeaturesConfig } from './types'

interface FastPathFormProps {
  config: FeaturesConfig
  onChange: (config: FeaturesConfig) => void
}

// FastPath engine is live — auth caching, exact-match cache, and
// pre-computed routes are all running. These dashboard toggles
// weren't read by the engine.
// See docs/audits/runtime-config.md.
export function FastpathForm(_: FastPathFormProps) {
  return (
    <ComingSoonPanel
      title="FastPath configuration"
      intent="Tuning fast-path cache sizes, TTLs, and bloom-filter parameters from this panel is on the roadmap."
      alreadyLive="FastPath is fully functional — auth caching, exact-match response cache, and pre-computed routing are all running."
    />
  )
}
