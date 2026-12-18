import { ListEmpty } from '@/components/layout/shell/list-empty'
import { useId, useState } from 'react'
import { ChevronRight, SearchX, Wrench } from 'lucide-react'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import { CodeBox } from '@/components/gateway/interop/copy-field'
import { ListError } from '@/components/layout/shell/list-error'
import { ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { SlidingTabsList, SlidingTabsTrigger } from '@everstack/ui/rows'
import { useMyAccess } from '@/hooks/auth/use-my-access'
import { MCP_WRITE_TOOLS, useMcpToolSettings, useSetMcpTool, type InstanceMcpTool } from '@/hooks/gateway/use-interop'
import { buildMcpToolCall } from '@/lib/interop/client-config'
import { replayMask } from '@/lib/replay-privacy'

const { Button, Dialog, DialogContent, DialogDescription, DialogTitle, Switch, Tabs, TabsContent } = ui

function ToolDetails({ tool }: { tool: InstanceMcpTool }) {
    return (
        <Tabs defaultValue="call" className="min-w-0 pb-3 pl-6">
            <SlidingTabsList aria-label={`${tool.name} details`}>
                <SlidingTabsTrigger value="call">Example call</SlidingTabsTrigger>
                <SlidingTabsTrigger value="schema">Input schema</SlidingTabsTrigger>
            </SlidingTabsList>
            <TabsContent value="call" className="min-w-0 space-y-2">
                <p className="text-xs leading-5 text-brand-main-300">
                    Send this JSON body to the instance MCP endpoint with your bearer token.
                    {tool.inputSchema.required?.length ? ' Replace any values in angle brackets first.' : ''}
                </p>
                <CodeBox language="json" code={buildMcpToolCall(tool)} copyLabel={`Copy ${tool.name} call`} />
            </TabsContent>
            <TabsContent value="schema" className="min-w-0">
                <CodeBox language="json" code={JSON.stringify(tool.inputSchema, null, 2)} copyLabel={`Copy ${tool.name} input schema`} />
            </TabsContent>
        </Tabs>
    )
}

function ToolRow({ tool, enabled, disabled, onChange }: {
    tool: InstanceMcpTool
    enabled: boolean
    disabled: boolean
    onChange: (enabled: boolean) => void
}) {
    const [open, setOpen] = useState(false)
    const detailsId = useId()
    return (
        <li className="border-b border-[var(--es-edge)] last:border-0">
            <div className="flex items-center gap-3">
                <button
                    type="button"
                    aria-expanded={open}
                    aria-controls={open ? detailsId : undefined}
                    aria-label={`${tool.name} call and schema`}
                    onClick={() => setOpen(!open)}
                    className="group flex min-w-0 flex-1 items-start gap-2 rounded-md py-3 text-left outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                >
                    <ChevronRight aria-hidden className="mt-0.5 size-4 shrink-0 text-brand-main-400 transition-transform group-hover:text-brand-main-50 group-aria-expanded:rotate-90" />
                    <span className="grid min-w-0 flex-1 gap-x-3 gap-y-0.5 @min-[48rem]:grid-cols-[13rem_1fr]">
                        <code className="text-[13px] leading-5 wrap-anywhere text-brand-main-50">{tool.name}</code>
                        <span className="text-[13px] leading-5 text-brand-main-300">{tool.description}</span>
                    </span>
                </button>
                {tool.requires_full_key && !tool.requires_write_tools && (
                    <span className="max-w-24 text-xs text-brand-main-300">Requires a full key</span>
                )}
                <Switch aria-label={`Expose ${tool.name}`} checked={enabled} disabled={disabled} onCheckedChange={onChange} />
            </div>
            {open && <div id={detailsId}><ToolDetails tool={tool} /></div>}
        </li>
    )
}

export function InstanceMcpTools() {
    const settings = useMcpToolSettings()
    const update = useSetMcpTool()
    const access = useMyAccess()
    const [search, setSearch] = useState('')
    const [confirmWrites, setConfirmWrites] = useState(false)
    const { data } = settings

    if (settings.isError) {
        return <ListError title="Could not load instance tools" error={settings.error} onRetry={settings.refetch} retrying={settings.isFetching} />
    }
    if (!data) return <SkelRows count={4} label="Loading instance tools" lead="none" lines={1} trail="icon" flush />
    if (!data.catalog) {
        return <p role="status" className="text-[13px] text-brand-main-300">Update the gateway to view and manage its instance MCP tools here.</p>
    }

    const canWrite = access.data && (!access.data.enforced || access.data.permissions.includes('mcp.write'))
    const disabled = !canWrite || update.isPending
    const gate = data.write_tools_enabled
    const configured = (tool: InstanceMcpTool) => data.tools[tool.name] !== false
    const enabled = (tool: InstanceMcpTool) => configured(tool) && (!tool.requires_write_tools || gate === true)
    const query = search.trim().toLowerCase()
    const visible = data.catalog.filter((t) => t.name.toLowerCase().includes(query) || t.description.toLowerCase().includes(query))
    const standard = visible.filter((t) => !t.requires_write_tools)
    const gated = visible.filter((t) => t.requires_write_tools)
    const restored = data.catalog.filter((t) => t.requires_write_tools && configured(t))
    const unknown = gate === undefined && restored.length > 0
    const changeGate = (enabled: boolean) => update.mutate({ tool: MCP_WRITE_TOOLS, enabled })
    const rows = (tools: InstanceMcpTool[]) => (
        <ul>
            {tools.map((tool) => (
                <ToolRow
                    key={tool.name}
                    tool={tool}
                    enabled={enabled(tool)}
                    disabled={disabled || (!!tool.requires_write_tools && !gate)}
                    onChange={(enabled) => update.mutate({ tool: tool.name, enabled })}
                />
            ))}
        </ul>
    )

    return (
        <section className="@container">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-sm font-medium text-brand-main-50">
                    Exposed tools
                    <span className="ml-2 text-xs font-normal text-brand-main-400 tabular-nums">
                        {unknown ? `${data.catalog.length} tools · status incomplete` : `${data.catalog.filter(enabled).length} of ${data.catalog.length} enabled`}
                    </span>
                </h2>
                <div {...replayMask} className="@max-[30rem]:w-full">
                    <ToolbarSearch
                        label="Search instance tools"
                        placeholder="Search instance tools"
                        value={search}
                        onChange={setSearch}
                        className="w-48 bg-[var(--es-hover)] text-brand-main-300 @max-[30rem]:w-full [&_input]:placeholder:text-brand-main-300"
                    />
                </div>
            </div>
            <p className="mt-1 border-b border-[var(--es-edge)] pb-3 text-[13px] leading-5 text-brand-main-300">
                Open a tool to see its call and input schema. Turning it off blocks calls from all clients on this instance.
                {!canWrite && !access.isPending && ' You have read-only access here.'}
            </p>
            {standard.length > 0 && rows(standard)}
            {!visible.length && (
                <div role="status">
                    {query ? (
                        <ListEmpty compact icon={SearchX} title="No matching tools">
                            Try another tool name or clear the search.
                        </ListEmpty>
                    ) : (
                        <ListEmpty compact icon={Wrench} title="No MCP tools available">
                            Tools appear here when the instance registers them.
                        </ListEmpty>
                    )}
                </div>
            )}
            {gated.length > 0 && (
                <div className="mt-4">
                    <div className="flex items-center justify-between gap-3 rounded-md bg-[var(--es-hover)] px-3 py-2.5">
                        <div className="space-y-1">
                            <h3 className="text-[13px] font-medium text-brand-main-50">Agent and sandbox changes</h3>
                            <p className="text-xs leading-5 text-brand-main-300">
                                These tools require an API key with permissions set to All. Creating sandboxes can incur charges.
                                {gate === false && ' Turning this on restores your individual tool settings.'}
                                {gate === undefined && ' Access status is unavailable. Retry to check these tools.'}
                            </p>
                        </div>
                        {gate === undefined ? (
                            <Button variant="outline" disabled={settings.isFetching} onClick={() => void settings.refetch()}>Retry status</Button>
                        ) : (
                            <Switch
                                aria-label="Allow agent and sandbox changes"
                                checked={gate}
                                disabled={disabled}
                                onCheckedChange={(on) => on ? setConfirmWrites(true) : changeGate(false)}
                            />
                        )}
                    </div>
                    {rows(gated)}
                </div>
            )}
            <Dialog open={confirmWrites} onOpenChange={setConfirmWrites}>
                <DialogContent>
                    <DialogTitle>Allow agent and sandbox changes?</DialogTitle>
                    <DialogDescription>
                        {restored.length
                            ? 'Clients with a full API key will be able to call the tools listed below. This can include running commands and creating billable sandboxes.'
                            : 'All individual tools are off. They will stay off until you enable them separately.'}
                    </DialogDescription>
                    {restored.length > 0 && (
                        <ul className="space-y-1 font-mono text-[13px] text-brand-main-100">
                            {restored.map((t) => <li key={t.name}>{t.name}</li>)}
                        </ul>
                    )}
                    <div className="flex justify-end gap-2">
                        <Button variant="outline" onClick={() => setConfirmWrites(false)}>Cancel</Button>
                        <Button disabled={disabled} onClick={() => { setConfirmWrites(false); changeGate(true) }}>Allow changes</Button>
                    </div>
                </DialogContent>
            </Dialog>
        </section>
    )
}
