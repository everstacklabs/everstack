import { ComingSoonPanel } from './coming-soon-panel'
import type { LoadBalancerConfig } from './types'

interface LoadBalancerFormProps {
  config: LoadBalancerConfig
  onChange: (config: LoadBalancerConfig) => void
}

// Load balancer strategy is fixed at gateway boot (round-robin by
// default). Per-tenant runtime control is on the roadmap. Hiding the
// form here keeps the UI from suggesting it's already wired —
// see docs/audits/runtime-config.md.
export function LoadBalancerForm(_: LoadBalancerFormProps) {
  return (
    <ComingSoonPanel
      title="Load balancer"
      intent="Choosing a routing strategy (round-robin, weighted, least-connections) from the dashboard is on the roadmap."
      alreadyLive="Provider routing already runs in the gateway with the strategy set at deployment time."
    />
  )
}
