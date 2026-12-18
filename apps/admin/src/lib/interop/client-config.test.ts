import { describe, expect, it, vi } from 'vitest'
import { MCP_CLIENTS, buildMcpClientConfig, buildMcpToolCall, mcpEndpointUrl, type McpClient } from './client-config'

vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://my-instance.example/gateway' }))

const url = 'https://my-instance.example/gateway/mcp'
const config = (client: McpClient) => buildMcpClientConfig(client, url)
const server = (client: McpClient) => JSON.parse(config(client)).mcpServers.everstack

describe('instance MCP setup', () => {
    it('uses the configured gateway including its base path, with no embedded key', () => {
        expect(mcpEndpointUrl()).toBe(url)
        for (const client of MCP_CLIENTS) {
            const snippet = config(client.id)
            expect(snippet).toContain(url)
            expect(snippet).toContain('EVERSTACK_API_KEY')
            expect(snippet).not.toContain('<YOUR_')
            if (client.lang === 'json') expect(() => JSON.parse(snippet)).not.toThrow()
        }
    })

    it('uses each client’s HTTP transport, config root and variable syntax', () => {
        const headers = { Authorization: 'Bearer ${EVERSTACK_API_KEY}' }
        const editor = { Authorization: 'Bearer ${env:EVERSTACK_API_KEY}' }
        expect(server('claude-code')).toEqual({ type: 'http', url, headers })
        expect(server('grok-build')).toEqual({ url, headers: editor })
        expect(JSON.parse(config('vscode')).servers.everstack).toEqual({ type: 'http', url, headers: editor })
        expect(server('copilot')).toMatchObject({ type: 'http', url, headers })
        expect(server('windsurf')).toEqual({ serverUrl: url, headers: editor })
        expect(server('gemini')).toEqual({ httpUrl: url, headers })
        expect(JSON.parse(config('opencode')).mcp.servers.everstack).toMatchObject({
            type: 'remote', url, oauth: false, headers: { Authorization: 'Bearer {env:EVERSTACK_API_KEY}' },
        })
        expect(server('claude')).toMatchObject({ command: 'npx', args: expect.arrayContaining([url, '--header', 'x-evs-api-key:${EVERSTACK_API_KEY}']) })
        expect(config('codex')).toContain('bearer_token_env_var = "EVERSTACK_API_KEY"')
        expect(MCP_CLIENTS.find((client) => client.id === 'adk')?.hint).toContain('google-adk[mcp]')
        expect(config('adk')).toContain('from google.adk.tools.mcp_tool.mcp_session_manager import StreamableHTTPConnectionParams')
        expect(config('raw')).toContain('"method":"tools/list"')
    })

    it('uses the live schema and includes only required arguments in a tools/call example', () => {
        const inputSchema = {
            properties: { agent_id: { type: 'string' }, message: { type: 'string' }, timeout: { type: 'integer' } },
            required: ['agent_id', 'message'],
        }
        expect(JSON.parse(buildMcpToolCall({ name: 'run_agent', description: '', inputSchema }))).toEqual({
            jsonrpc: '2.0', id: 1, method: 'tools/call',
            params: { name: 'run_agent', arguments: { agent_id: '<agent_id>', message: 'Hello from Everstack' } },
        })
        expect(JSON.parse(buildMcpToolCall({ name: 'everstack_whoami', description: '', inputSchema: {} })).params.arguments).toEqual({})
    })
})
