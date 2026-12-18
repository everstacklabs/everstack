import { getApiBaseUrl } from '@/lib/api-url'
import type { InstanceMcpTool } from '@/hooks/gateway/use-interop'

// Keep credentials out of the dashboard, clipboard and checked-in client
// configuration. Each client has its own syntax for referencing a variable.
export const MCP_CLIENTS = [
    { id: 'codex', label: 'Codex', lang: 'toml', hint: 'Add this server to ~/.codex/config.toml, then restart Codex.' },
    { id: 'claude-code', label: 'Claude Code', lang: 'json', hint: 'Merge into .mcp.json at the root of your project. Approve the server in Claude Code.' },
    { id: 'grok-build', label: 'Grok Build', lang: 'json', hint: 'In the Agents Window, use ~/.cursor/mcp.json for all projects or .cursor/mcp.json for this project.' },
    { id: 'vscode', label: 'VS Code', lang: 'json', hint: 'For editor-managed servers, merge into .vscode/mcp.json. For the Copilot agent, use the Copilot configuration.' },
    { id: 'copilot', label: 'Copilot', lang: 'json', hint: 'Merge into ~/.copilot/mcp-config.json for GitHub Copilot CLI or the Copilot agent in VS Code.' },
    { id: 'gemini', label: 'Gemini CLI', lang: 'json', hint: 'Merge into ~/.gemini/settings.json, then run /mcp in Gemini CLI.' },
    { id: 'opencode', label: 'OpenCode', lang: 'json', hint: 'For OpenCode v2, merge into opencode.jsonc in your project. Run opencode mcp list again after startup if the first check is empty.' },
    { id: 'windsurf', label: 'Windsurf', lang: 'json', hint: 'Open the MCP configuration in Cascade, merge into mcp_config.json, then refresh the servers.' },
    { id: 'claude', label: 'Claude Desktop', lang: 'json', hint: 'For a local connection, install Node.js and merge this mcp-remote bridge into claude_desktop_config.json. Restart Claude Desktop with the environment variable available.' },
    { id: 'adk', label: 'Google ADK', lang: 'python', hint: 'Run pip install "google-adk[mcp]" and add everstack_tools to your agent’s tools list.' },
    { id: 'raw', label: 'cURL', lang: 'bash', hint: 'Run this in a terminal to list the tools available to your key.' },
] as const

export type McpClient = (typeof MCP_CLIENTS)[number]['id']

export function mcpEndpointUrl(): string {
    const path = `${getApiBaseUrl()}/mcp`
    return typeof window === 'undefined' ? path : new URL(path, window.location.origin).href
}

function json(value: unknown): string {
    return JSON.stringify(value, null, 2)
}

export function buildMcpClientConfig(client: McpClient, url: string): string {
    const headers = { Authorization: 'Bearer ${EVERSTACK_API_KEY}' }
    const editorHeaders = { Authorization: 'Bearer ${env:EVERSTACK_API_KEY}' }
    switch (client) {
        case 'codex':
            return [
                '[mcp_servers.everstack]',
                `url = ${JSON.stringify(url)}`,
                'bearer_token_env_var = "EVERSTACK_API_KEY"',
            ].join('\n')
        case 'claude-code':
            return json({ mcpServers: { everstack: { type: 'http', url, headers } } })
        case 'grok-build':
            return json({ mcpServers: { everstack: { url, headers: editorHeaders } } })
        case 'vscode':
            return json({ servers: { everstack: { type: 'http', url, headers: editorHeaders } } })
        case 'copilot':
            return json({ mcpServers: { everstack: { type: 'http', url, headers, tools: ['*'] } } })
        case 'gemini':
            return json({ mcpServers: { everstack: { httpUrl: url, headers } } })
        case 'opencode':
            return json({ mcp: { servers: { everstack: { type: 'remote', url, oauth: false, headers: { Authorization: 'Bearer {env:EVERSTACK_API_KEY}' } } } } })
        case 'windsurf':
            return json({ mcpServers: { everstack: { serverUrl: url, headers: editorHeaders } } })
        case 'claude':
            return json({
                mcpServers: {
                    everstack: {
                        command: 'npx',
                        args: ['-y', 'mcp-remote', url, '--header', 'x-evs-api-key:${EVERSTACK_API_KEY}'],
                    },
                },
            })
        case 'adk':
            return [
                'import os',
                'from google.adk.tools.mcp_tool import McpToolset',
                'from google.adk.tools.mcp_tool.mcp_session_manager import StreamableHTTPConnectionParams',
                '',
                'everstack_tools = McpToolset(',
                '    connection_params=StreamableHTTPConnectionParams(',
                `        url=${JSON.stringify(url)},`,
                '        headers={"Authorization": "Bearer " + os.environ["EVERSTACK_API_KEY"]},',
                '    )',
                ')',
            ].join('\n')
        case 'raw':
            return [
                `curl -sS '${url.replaceAll("'", "'\\''")}' \\`,
                '  -H "Authorization: Bearer $EVERSTACK_API_KEY" \\',
                '  -H "Content-Type: application/json" \\',
                '  -H "Accept: application/json, text/event-stream" \\',
                `  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'`,
            ].join('\n')
    }
}

/** Derive argument names from the same schema used for tools/list. */
export function buildMcpToolCall({ name, inputSchema }: InstanceMcpTool): string {
    const args = Object.fromEntries((inputSchema.required ?? []).map((key) => {
        const property = inputSchema.properties?.[key]
        switch (property?.type) {
            case 'boolean': return [key, false]
            case 'number':
            case 'integer': return [key, property.minimum ?? 1]
            case 'array': return [key, []]
            case 'object': return [key, {}]
            default: return [key, key === 'message' ? 'Hello from Everstack' : `<${key}>`]
        }
    }))
    return json({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name, arguments: args } })
}

/** Agent Card URL for a published A2A agent. */
export function a2aAgentCardUrl(agentId: string): string {
    return `${a2aEndpointUrl(agentId)}/.well-known/agent.json`
}

/** A2A service endpoint for a published agent. */
export function a2aEndpointUrl(agentId: string): string {
    const path = `${getApiBaseUrl()}/a2a/agents/${encodeURIComponent(agentId)}`
    return typeof window === 'undefined' ? path : new URL(path, window.location.origin).href
}
