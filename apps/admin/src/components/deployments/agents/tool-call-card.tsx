import { useState, useMemo } from 'react'
import { Terminal, Database, ChevronRight, ChevronDown, Box, ExternalLink, GitBranch } from 'lucide-react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'

import { AgentMarkdown } from './agent-markdown'

const { Collapsible, CollapsibleContent, CollapsibleTrigger } = ui

export const SANDBOX_TOOLS = new Set([
    'sandbox_execute', 'sandbox_shell',
    'sandbox_write_file', 'sandbox_read_file', 'sandbox_list_files',
    'sandbox_expose_port', 'sandbox_unexpose_port', 'sandbox_list_ports',
    'sandbox_list_templates', 'sandbox_set_template',
])

export const SANDBOX_TOOL_LABELS: Record<string, string> = {
    sandbox_execute: 'Terminal',
    sandbox_shell: 'Terminal',
    sandbox_write_file: 'Write File',
    sandbox_read_file: 'Read File',
    sandbox_list_files: 'List Files',
    sandbox_expose_port: 'Expose Port',
    sandbox_unexpose_port: 'Close Port',
    sandbox_list_ports: 'List Ports',
    sandbox_list_templates: 'List Templates',
    sandbox_set_template: 'Set Template',
}

const SPAWN_TOOLS = new Set(['spawn_agent'])
const MEMORY_TOOLS = new Set(['memory_store', 'memory_query', 'memory_search'])

interface ToolCallCardProps {
    toolCallId: string
    toolName: string
    toolArgs?: string
    toolResult?: string
    toolSuccess?: boolean
    toolDurationMs?: number
    status?: 'running' | 'done' | 'failed'
    sandboxId?: string
    sandboxExitCode?: number
    sandboxDurationMs?: number
    sandboxParentDurationMs?: number
    sessionId?: string
}

function tryParseJson(str: string | undefined): any | null {
    if (!str) return null
    try {
        return JSON.parse(str)
    } catch {
        return null
    }
}

/** Compact stdout preview shown when a sandbox tool card is collapsed */
function SandboxPreview({ result }: { result: string }) {
    const parsed = tryParseJson(result)
    const output = parsed
        ? (parsed.stdout ?? parsed.output ?? parsed.result)
        : result

    if (!output || typeof output !== 'string') return null

    const lines = output.split('\n')
    const preview = lines.slice(0, 5).join('\n')
    const truncated = lines.length > 5

    return (
        <div className="px-3 pb-1.5 -mt-0.5">
            <pre className="text-[10px] font-mono text-white/35 whitespace-pre-wrap break-all leading-tight">
                {preview}{truncated && '\n...'}
            </pre>
        </div>
    )
}

/** Cyan-tinted banner showing sandbox metadata and "View Sandbox" link */
function SandboxBanner({
    sandboxId,
    sandboxExitCode,
    sandboxDurationMs,
    sandboxParentDurationMs,
    sessionId,
    status,
}: {
    sandboxId: string
    sandboxExitCode?: number
    sandboxDurationMs?: number
    sandboxParentDurationMs?: number
    sessionId?: string
    status?: 'running' | 'done' | 'failed'
}) {
    return (
        <div className="flex items-center gap-2 px-3 py-1.5 bg-cyan-500/8 border-t border-cyan-500/10 text-[10px]">
            <Box className="w-3 h-3 text-cyan-400/70 shrink-0" />
            <span className="font-mono text-cyan-400/60">{sandboxId.slice(0, 12)}</span>
            {status === 'running' && (
                <span className="flex items-center gap-1 text-cyan-300">
                    <span className="inline-block w-1.5 h-1.5 rounded-full bg-cyan-400 animate-pulse" />
                    Executing in sandbox
                </span>
            )}
            {sandboxExitCode != null && status !== 'running' && (
                <span className={`px-1.5 py-0.5 rounded font-mono font-medium ${
                    sandboxExitCode === 0
                        ? 'bg-green-500/15 text-green-400'
                        : 'bg-red-500/15 text-red-400'
                }`}>
                    exit {sandboxExitCode}
                </span>
            )}
            {sandboxDurationMs != null && sandboxDurationMs > 0 && (
                <span className="text-white/30">{sandboxDurationMs}ms</span>
            )}
            {sandboxParentDurationMs != null && sandboxParentDurationMs > 0 && (
                <span className="text-white/30">total {sandboxParentDurationMs}ms</span>
            )}
            {sessionId && (
                <Link
                    to="/deployments/sandboxes"
                    search={{ tab: 'logs', sessionId }}
                    target="_blank"
                    className="ml-auto flex items-center gap-1 text-cyan-400/70 hover:text-cyan-300 transition-colors"
                >
                    View Sandbox <ExternalLink className="w-2.5 h-2.5" />
                </Link>
            )}
        </div>
    )
}

/** Render sandbox tool arguments: adapts display based on tool name */
function SandboxArgs({ args, toolName }: { args: string; toolName: string }) {
    const parsed = tryParseJson(args)
    if (!parsed) return <GenericJson text={args} />

    // File-based sandbox tools: show path prominently
    if (toolName === 'sandbox_write_file' || toolName === 'sandbox_read_file' || toolName === 'sandbox_list_files') {
        const path = parsed.path ?? parsed.file_path ?? parsed.directory
        const content = parsed.content ?? parsed.data
        const rest = { ...parsed }
        delete rest.path
        delete rest.file_path
        delete rest.directory
        delete rest.content
        delete rest.data

        return (
            <div className="space-y-2">
                {path && (
                    <div>
                        <div className="text-[10px] uppercase tracking-wider text-white/30 mb-1">Path</div>
                        <div className="flex items-start gap-2 rounded-md bg-black/30 border border-brand-main-800/40 px-3 py-2">
                            <Box className="w-3.5 h-3.5 text-cyan-400/70 shrink-0 mt-0.5" />
                            <code className="text-[11px] font-mono text-cyan-300/90 whitespace-pre-wrap break-all">{path}</code>
                        </div>
                    </div>
                )}
                {content && toolName === 'sandbox_write_file' && (
                    <div>
                        <div className="text-[10px] uppercase tracking-wider text-white/30 mb-1">Content</div>
                        <div className="rounded-md bg-black/30 border border-brand-main-800/40 px-3 py-2 max-h-48 overflow-y-auto">
                            <pre className="text-[11px] font-mono text-white/70 whitespace-pre-wrap break-all">{content}</pre>
                        </div>
                    </div>
                )}
                {Object.keys(rest).length > 0 && (
                    <GenericJson text={JSON.stringify(rest, null, 2)} label="Options" />
                )}
            </div>
        )
    }

    // sandbox_execute / sandbox_shell: existing command/code logic
    const command = parsed.command ?? parsed.cmd ?? parsed.script
    const code = parsed.code
    const language = parsed.language ?? parsed.lang ?? ''
    const rest = { ...parsed }
    delete rest.command
    delete rest.cmd
    delete rest.script
    delete rest.code
    delete rest.language
    delete rest.lang

    return (
        <div className="space-y-2">
            {command && (
                <div>
                    <div className="text-[10px] uppercase tracking-wider text-white/30 mb-1">Command</div>
                    <div className="flex items-start gap-2 rounded-md bg-black/30 border border-brand-main-800/40 px-3 py-2">
                        <Terminal className="w-3.5 h-3.5 text-green-400/70 shrink-0 mt-0.5" />
                        <code className="text-[11px] font-mono text-green-300/90 whitespace-pre-wrap break-all">{command}</code>
                    </div>
                </div>
            )}
            {code && (
                <div>
                    <div className="flex items-center gap-2 mb-1">
                        <span className="text-[10px] uppercase tracking-wider text-white/30">Code</span>
                        {language && (
                            <span className="px-1.5 py-0.5 rounded text-[10px] font-medium bg-brand-secondary-500/15 text-brand-secondary-300">
                                {language}
                            </span>
                        )}
                    </div>
                    <div className="rounded-md bg-black/30 border border-brand-main-800/40 max-h-72 overflow-y-auto">
                        <AgentMarkdown>{`\`\`\`${language}\n${code}\n\`\`\``}</AgentMarkdown>
                    </div>
                </div>
            )}
            {Object.keys(rest).length > 0 && (
                <GenericJson text={JSON.stringify(rest, null, 2)} label="Options" />
            )}
        </div>
    )
}

/** Render port tool arguments: show port number and protocol */
function PortArgs({ args, toolName }: { args: string; toolName: string }) {
    const parsed = tryParseJson(args)
    if (!parsed) return <GenericJson text={args} />

    const port = parsed.port
    const protocol = parsed.protocol

    return (
        <div className="space-y-2">
            {port != null && (
                <div className="flex items-center gap-2">
                    <span className="text-[10px] uppercase tracking-wider text-white/30">Port</span>
                    <code className="text-[11px] font-mono text-cyan-300/90 px-1.5 py-0.5 rounded bg-cyan-500/10">{port}</code>
                    {protocol && protocol !== 'tcp' && (
                        <span className="text-[10px] font-mono text-white/30">{protocol}</span>
                    )}
                </div>
            )}
            {toolName === 'sandbox_list_ports' && (
                <p className="text-[11px] text-white/40">Listing all exposed ports</p>
            )}
        </div>
    )
}

/** Render port exposure result: show URL as clickable link */
function PortResult({ result }: { result: string }) {
    const urlMatch = result.match(/(https?:\/\/\S+)/)
    if (urlMatch) {
        return (
            <div>
                <div className="text-[10px] uppercase tracking-wider text-white/30 mb-1">Exposed URL</div>
                <div className="flex items-center gap-2 rounded-md bg-cyan-500/8 border border-cyan-500/15 px-3 py-2">
                    <ExternalLink className="w-3.5 h-3.5 text-cyan-400/70 shrink-0" />
                    <a
                        href={urlMatch[1]}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="text-[11px] font-mono text-cyan-300 hover:text-cyan-200 underline underline-offset-2 decoration-cyan-500/30 hover:decoration-cyan-400/50 transition-colors break-all"
                    >
                        {urlMatch[1]}
                    </a>
                </div>
            </div>
        )
    }

    // Fallback: plain text result (e.g. unexpose confirmation, list output)
    return (
        <div>
            <div className="text-[10px] uppercase tracking-wider text-white/30 mb-1">Result</div>
            <div className="rounded-md bg-black/30 border border-brand-main-800/40 px-3 py-2 max-h-64 overflow-y-auto">
                <pre className="text-[11px] font-mono text-white/70 whitespace-pre-wrap break-all">{result}</pre>
            </div>
        </div>
    )
}

/** Render sandbox_execute result: terminal-style stdout/stderr */
function SandboxResult({ result }: { result: string }) {
    const parsed = tryParseJson(result)

    // Plain text result — render as terminal output
    if (!parsed) {
        return (
            <div>
                <div className="text-[10px] uppercase tracking-wider text-white/30 mb-1">Output</div>
                <div className="rounded-md bg-black/30 border border-brand-main-800/40 px-3 py-2 max-h-64 overflow-y-auto">
                    <pre className="text-[11px] font-mono text-white/70 whitespace-pre-wrap break-all">{result}</pre>
                </div>
            </div>
        )
    }

    const stdout = parsed.stdout ?? parsed.output ?? parsed.result
    const stderr = parsed.stderr ?? parsed.error_output
    const exitCode = parsed.exit_code ?? parsed.exitCode ?? parsed.return_code

    // If no recognizable fields, fall back to formatted JSON
    if (stdout == null && stderr == null && exitCode == null) {
        return <GenericJson text={JSON.stringify(parsed, null, 2)} label="Result" />
    }

    return (
        <div className="space-y-2">
            {exitCode != null && (
                <div className="flex items-center gap-2">
                    <span className="text-[10px] uppercase tracking-wider text-white/30">Exit code</span>
                    <span className={`px-1.5 py-0.5 rounded text-[10px] font-mono font-medium ${
                        exitCode === 0
                            ? 'bg-green-500/15 text-green-400'
                            : 'bg-red-500/15 text-red-400'
                    }`}>
                        {exitCode}
                    </span>
                </div>
            )}
            {stdout && (
                <div>
                    <div className="text-[10px] uppercase tracking-wider text-white/30 mb-1">Output</div>
                    <div className="rounded-md bg-black/30 border border-brand-main-800/40 px-3 py-2 max-h-64 overflow-y-auto">
                        <pre className="text-[11px] font-mono text-white/70 whitespace-pre-wrap break-all">{stdout}</pre>
                    </div>
                </div>
            )}
            {stderr && (
                <div>
                    <div className="text-[10px] uppercase tracking-wider text-white/30 mb-1">Stderr</div>
                    <div className="rounded-md bg-red-950/30 border border-red-500/15 px-3 py-2 max-h-48 overflow-y-auto">
                        <pre className="text-[11px] font-mono text-red-300/80 whitespace-pre-wrap break-all">{stderr}</pre>
                    </div>
                </div>
            )}
        </div>
    )
}

/** Render spawn_agent arguments: show task and config inline */
function SpawnArgs({ args }: { args: string }) {
    const parsed = tryParseJson(args)
    if (!parsed) return <GenericJson text={args} />

    const task = parsed.task ?? parsed.prompt ?? parsed.input ?? parsed.message
    const model = parsed.model
    const agentId = parsed.agent_id ?? parsed.agentId
    const rest = { ...parsed }
    delete rest.task
    delete rest.prompt
    delete rest.input
    delete rest.message
    delete rest.model
    delete rest.agent_id
    delete rest.agentId

    return (
        <div className="space-y-2">
            {task && (
                <div>
                    <div className="text-[10px] uppercase tracking-wider text-white/25 mb-1">Task</div>
                    <p className="text-[11px] text-white/60 leading-relaxed">{task}</p>
                </div>
            )}
            {(model || agentId) && (
                <div className="flex items-center gap-3">
                    {model && (
                        <span className="text-[10px] font-mono text-white/30">{model}</span>
                    )}
                    {agentId && (
                        <span className="text-[10px] font-mono text-white/20">{agentId}</span>
                    )}
                </div>
            )}
            {Object.keys(rest).length > 0 && (
                <GenericJson text={JSON.stringify(rest, null, 2)} label="Config" />
            )}
        </div>
    )
}

/** Render spawn_agent result */
function SpawnResult({ result }: { result: string }) {
    const parsed = tryParseJson(result)

    const content = parsed
        ? (parsed.result ?? parsed.output ?? parsed.response ?? parsed.message ?? parsed.content)
        : null

    if (typeof content === 'string') {
        return (
            <div>
                <div className="text-[10px] uppercase tracking-wider text-white/25 mb-1">Result</div>
                <div className="rounded-md bg-brand-main-900/40 border border-brand-main-800/20 px-3 py-2 max-h-48 overflow-y-auto text-[11px] text-white/60">
                    <AgentMarkdown>{content}</AgentMarkdown>
                </div>
            </div>
        )
    }

    if (!parsed) {
        return (
            <div>
                <div className="text-[10px] uppercase tracking-wider text-white/25 mb-1">Result</div>
                <p className="text-[11px] text-white/50">{result}</p>
            </div>
        )
    }

    return <GenericJson text={JSON.stringify(parsed, null, 2)} label="Result" />
}

/** Render memory tool arguments: show key + content inline */
function MemoryArgs({ args }: { args: string }) {
    const parsed = tryParseJson(args)
    if (!parsed) return <GenericJson text={args} />

    const key = parsed.key ?? parsed.namespace ?? parsed.id ?? parsed.name
    const query = parsed.query ?? parsed.search ?? parsed.q
    const content = parsed.content ?? parsed.value ?? parsed.data
    const rest = { ...parsed }
    delete rest.key
    delete rest.namespace
    delete rest.id
    delete rest.name
    delete rest.query
    delete rest.search
    delete rest.q
    delete rest.content
    delete rest.value
    delete rest.data

    return (
        <div className="space-y-2">
            {key && (
                <div className="flex items-center gap-2">
                    <span className="text-[10px] uppercase tracking-wider text-white/25">Key</span>
                    <code className="text-[11px] font-mono text-white/50">{key}</code>
                </div>
            )}
            {query && (
                <div>
                    <div className="text-[10px] uppercase tracking-wider text-white/25 mb-1">Query</div>
                    <p className="text-[11px] text-white/50">{query}</p>
                </div>
            )}
            {content && (
                <div>
                    <div className="text-[10px] uppercase tracking-wider text-white/25 mb-1">Content</div>
                    <div className="rounded-md bg-brand-main-900/40 border border-brand-main-800/20 px-3 py-2 max-h-48 overflow-y-auto text-[11px] text-white/60">
                        <AgentMarkdown>{String(content)}</AgentMarkdown>
                    </div>
                </div>
            )}
            {Object.keys(rest).length > 0 && (
                <GenericJson text={JSON.stringify(rest, null, 2)} label="Options" />
            )}
        </div>
    )
}

/** Render memory tool result */
function MemoryResult({ result }: { result: string }) {
    const parsed = tryParseJson(result)

    const content = parsed
        ? (parsed.content ?? parsed.value ?? parsed.data ?? parsed.message ?? parsed.result)
        : null

    if (typeof content === 'string') {
        return (
            <div>
                <div className="text-[10px] uppercase tracking-wider text-white/25 mb-1">Result</div>
                <div className="rounded-md bg-brand-main-900/40 border border-brand-main-800/20 px-3 py-2 max-h-48 overflow-y-auto text-[11px] text-white/60">
                    <AgentMarkdown>{content}</AgentMarkdown>
                </div>
            </div>
        )
    }

    if (!parsed) {
        return (
            <div>
                <div className="text-[10px] uppercase tracking-wider text-white/25 mb-1">Result</div>
                <p className="text-[11px] text-white/50">{result}</p>
            </div>
        )
    }

    return <GenericJson text={JSON.stringify(parsed, null, 2)} label="Result" />
}

/** Generic JSON block used as fallback */
function GenericJson({ text, label = 'Arguments' }: { text: string; label?: string }) {
    return (
        <div>
            <div className="text-[10px] uppercase tracking-wider text-white/30 mb-1">{label}</div>
            <pre className="text-white/50 overflow-x-auto whitespace-pre-wrap break-all font-mono text-[11px] max-h-48 overflow-y-auto">
                {text}
            </pre>
        </div>
    )
}

export function ToolCallCard({
    toolName,
    toolArgs,
    toolResult,
    toolSuccess,
    toolDurationMs,
    status = 'done',
    sandboxId,
    sandboxExitCode,
    sandboxDurationMs,
    sandboxParentDurationMs,
    sessionId,
}: ToolCallCardProps) {
    const [open, setOpen] = useState(false)

    const isSandbox = SANDBOX_TOOLS.has(toolName)
    const isPortTool = toolName === 'sandbox_expose_port' || toolName === 'sandbox_unexpose_port' || toolName === 'sandbox_list_ports'
    const isSpawn = SPAWN_TOOLS.has(toolName)
    const isMemory = MEMORY_TOOLS.has(toolName)

    const statusIndicator =
        status === 'running' ? (
            <span className="inline-block w-1.5 h-1.5 rounded-full bg-blue-400 animate-pulse" />
        ) : status === 'failed' || toolSuccess === false ? (
            <span className="inline-block w-1.5 h-1.5 rounded-full bg-red-400" />
        ) : (
            <span className="inline-block w-1.5 h-1.5 rounded-full bg-green-400/70" />
        )

    const toolIcon = isSandbox ? (
        <Terminal className="w-3 h-3 text-white/25" />
    ) : isSpawn ? (
        <GitBranch className="w-3 h-3 text-white/25" />
    ) : isMemory ? (
        <Database className="w-3 h-3 text-white/25" />
    ) : null

    const formattedArgs = useMemo(() => {
        if (!toolArgs) return null
        try {
            return JSON.stringify(JSON.parse(toolArgs), null, 2)
        } catch {
            return toolArgs
        }
    }, [toolArgs])

    const formattedResult = useMemo(() => {
        if (!toolResult) return null
        try {
            return JSON.stringify(JSON.parse(toolResult), null, 2)
        } catch {
            return toolResult
        }
    }, [toolResult])

    return (
        <Collapsible open={open} onOpenChange={setOpen}>
            <CollapsibleTrigger asChild>
                <button
                    type="button"
                    className="flex items-center gap-2 w-full px-3 py-1.5 rounded-md bg-brand-main-800/40 hover:bg-brand-main-800/60 transition-colors text-left"
                >
                    {statusIndicator}
                    {toolIcon}
                    <span className="text-xs font-mono text-white/40">{SANDBOX_TOOL_LABELS[toolName] ?? toolName}</span>
                    {toolDurationMs != null && toolDurationMs > 0 && (
                        <span className="text-[10px] text-white/20 ml-auto">{toolDurationMs}ms</span>
                    )}
                    {open ? (
                        <ChevronDown className="w-3 h-3 text-white/25" />
                    ) : (
                        <ChevronRight className="w-3 h-3 text-white/25" />
                    )}
                </button>
            </CollapsibleTrigger>
            {!open && isSandbox && toolResult && (
                <SandboxPreview result={toolResult} />
            )}
            {isSandbox && sandboxId && (
                <SandboxBanner
                    sandboxId={sandboxId}
                    sandboxExitCode={sandboxExitCode}
                    sandboxDurationMs={sandboxDurationMs}
                    sandboxParentDurationMs={sandboxParentDurationMs}
                    sessionId={sessionId}
                    status={status}
                />
            )}
            <CollapsibleContent>
                <div className="mt-1 rounded-md bg-brand-main-900/40 border border-brand-main-800/20 p-3 space-y-3 text-xs">
                    {/* Arguments */}
                    {toolArgs && (
                        isPortTool ? <PortArgs args={toolArgs} toolName={toolName} /> :
                        isSandbox ? <SandboxArgs args={toolArgs} toolName={toolName} /> :
                        isSpawn ? <SpawnArgs args={toolArgs} /> :
                        isMemory ? <MemoryArgs args={toolArgs} /> :
                        <GenericJson text={formattedArgs!} />
                    )}

                    {/* Result */}
                    {toolResult && (
                        isPortTool ? <PortResult result={toolResult} /> :
                        isSandbox ? <SandboxResult result={toolResult} /> :
                        isSpawn ? <SpawnResult result={toolResult} /> :
                        isMemory ? <MemoryResult result={toolResult} /> :
                        <GenericJson text={formattedResult!} label="Result" />
                    )}
                </div>
            </CollapsibleContent>
        </Collapsible>
    )
}
