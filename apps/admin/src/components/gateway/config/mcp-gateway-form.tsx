import { ComingSoonPanel } from './coming-soon-panel'
import { type FeaturesConfig } from './types'

interface MCPGatewayFormProps {
  config: FeaturesConfig
  onChange: (config: FeaturesConfig) => void
}

// MCP gateway is wired and live — these toggles weren't read by it.
// See docs/audits/runtime-config.md.
export function McpGatewayForm(_: MCPGatewayFormProps) {
  return (
    <ComingSoonPanel
      title="MCP gateway configuration"
      intent="Configuring MCP servers, tools, and routing from this panel is on the roadmap."
      alreadyLive="MCP servers are fully functional — manage them under the MCP section in the sidebar."
    />
  )
}
