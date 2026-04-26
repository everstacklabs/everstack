import { ComingSoonPanel } from './coming-soon-panel'
import type { CORSConfig } from './types'

interface CORSFormProps {
  config: CORSConfig
  onChange: (config: CORSConfig) => void
}

// CORS is enforced from deployment-time config today. Per-tenant
// runtime control isn't wired. See docs/audits/runtime-config.md.
export function CORSForm(_: CORSFormProps) {
  return (
    <ComingSoonPanel
      title="CORS"
      intent="Editing allowed origins/methods/headers from the dashboard is on the roadmap."
      alreadyLive="CORS is enforced based on the gateway's deployment config."
    />
  )
}
