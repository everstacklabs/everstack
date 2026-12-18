import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { CopyField, CodeBox } from '@/components/gateway/interop/copy-field'
import { AdkStatusPanel } from '@/components/gateway/interop/adk-status-panel'
import { SlidingTabsList, SlidingTabsTrigger } from '@everstack/ui/rows'
import { MCP_CLIENTS, mcpEndpointUrl, buildMcpClientConfig, type McpClient } from '@/lib/interop/client-config'
import { InstanceMcpTools } from './instance-mcp-tools'

const { Tabs, TabsContent, Select, SelectTrigger, SelectValue, SelectItem, SelectContent } = ui

// Keep assets local for self-hosted instances. VS Code and ADK use their
// official brand assets, cURL uses Simple Icons, the remaining marks use LobeHub.
const logos: Record<McpClient, { src: string; mono?: boolean }> = {
    codex: { src: '/mcp-clients/codex.svg' },
    'claude-code': { src: '/mcp-clients/claude-code.svg' },
    'grok-build': { src: '/bots/grok.svg', mono: true },
    vscode: { src: '/mcp-clients/vscode.svg' },
    copilot: { src: '/providers/lobehub/githubcopilot.svg', mono: true },
    gemini: { src: '/mcp-clients/gemini-cli.svg' },
    opencode: { src: '/mcp-clients/opencode.svg', mono: true },
    windsurf: { src: '/mcp-clients/windsurf.svg', mono: true },
    claude: { src: '/providers/lobehub/claude.svg' },
    adk: { src: '/mcp-clients/google-adk.png' },
    raw: { src: '/mcp-clients/curl.svg', mono: true },
}

function ClientLabel({ client }: { client: (typeof MCP_CLIENTS)[number] }) {
    const { src, mono } = logos[client.id]
    return (
        <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
            <img alt="" src={src} width={16} height={16} className={`size-4 shrink-0 object-contain ${mono ? 'dark:invert' : ''}`} />
            {client.label}
        </span>
    )
}

function ConnectClient({ url }: { url: string }) {
    const [client, setClient] = useState<(typeof MCP_CLIENTS)[number]>(MCP_CLIENTS[0])
    const select = (id: string) => setClient(MCP_CLIENTS.find((c) => c.id === id) ?? MCP_CLIENTS[0])

    return (
        <section className="@container space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-sm font-medium text-brand-main-50">Connect a client</h2>
                <Select value={client.id} onValueChange={select}>
                    <SelectTrigger aria-label="MCP client" className="h-8 w-44 max-w-full @min-[70rem]:hidden">
                        <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                        {MCP_CLIENTS.map((c) => (
                            <SelectItem key={c.id} value={c.id}><ClientLabel client={c} /></SelectItem>
                        ))}
                    </SelectContent>
                </Select>
            </div>
            <Tabs value={client.id} onValueChange={select} className="gap-3">
                <SlidingTabsList aria-label="MCP client" className="hidden @min-[70rem]:flex">
                    {MCP_CLIENTS.map((c) => (
                        <SlidingTabsTrigger key={c.id} value={c.id}>
                            <ClientLabel client={c} />
                        </SlidingTabsTrigger>
                    ))}
                </SlidingTabsList>
                <TabsContent key={client.id} value={client.id} className="min-w-0 space-y-2">
                    {client.id === 'claude' && (
                        <p className="text-[13px] leading-5 text-brand-main-200">
                            For a public HTTPS endpoint, open Customize → Connectors → Add custom connector.
                            Paste the URL above, choose API key, then send it as Authorization Bearer.
                        </p>
                    )}
                    <p className="text-[13px] leading-5 text-brand-main-300">{client.hint}</p>
                    <CodeBox
                        code={buildMcpClientConfig(client.id, url)}
                        language={client.lang}
                        copyLabel={`Copy ${client.label} configuration`}
                    />
                </TabsContent>
            </Tabs>
        </section>
    )
}

export function InstanceMcpPanel() {
    const url = mcpEndpointUrl()
    return (
        <div className="min-w-0 space-y-6 p-4">
            <section className="space-y-2">
                <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                    <h2 className="text-sm font-medium text-brand-main-50">Instance MCP endpoint</h2>
                    <span className="text-xs text-brand-main-400">Streamable HTTP</span>
                </div>
                <CopyField value={url} ariaLabel="Copy instance MCP endpoint" wrap />
                <p className="text-[13px] leading-5 text-brand-main-300">
                    Create a key in{' '}
                    <Link to="/vault/api-keys" className="text-brand-main-100 underline underline-offset-2 hover:text-brand-main-50">
                        Gateway → API keys
                    </Link>
                    . For a restricted key, set <strong className="font-medium text-brand-main-100">MCP servers and tools</strong> to Write.
                    Set <code className="text-brand-main-100">EVERSTACK_API_KEY</code> in your client’s environment.
                </p>
            </section>
            <ConnectClient url={url} />
            <InstanceMcpTools />
            <AdkStatusPanel />
        </div>
    )
}
