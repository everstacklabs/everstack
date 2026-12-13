import { replayBlock } from '@/lib/replay-privacy'
import { useMemo, useRef, useState } from 'react'
import { Button, Input } from '@everstack/ui/components'
import { Check, ChevronRight, CircleAlert, Copy, FileJson, ListChecks, Pin, Play, Plus, Square, Trash2, X } from 'lucide-react'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'
import { useExecutionStore } from '@/stores/execution-store'
import { useStudioStore } from '@/stores/studio-store'
import { caption, control, hint, small } from '../config-panel/fields'
import { Assertions, NodeOptions } from './assertions'
import { MAX_CASES, newCase, toolCase, validateCase, type RunResult } from './cases'
import { inspectGraph } from './diagnostics'
import { PinsEditor } from './pins'
import { SuiteFiles } from './suite-files'

const summary = 'flex cursor-pointer list-none items-center gap-2 py-2 text-xs font-medium text-brand-main-200 [&::-webkit-details-marker]:hidden [&>svg:first-child]:open:rotate-90'

export function TestWorkbench() {
    const nodes = useStudioStore((s) => s.nodes)
    const edges = useStudioStore((s) => s.edges)
    const select = useStudioStore((s) => s.selectNode)
    const session = useStudioStore((s) => s.sessionVariables)
    const suite = useExecutionStore((s) => s.suite)
    const index = useExecutionStore((s) => s.selectedCase)
    const results = useExecutionStore((s) => s.results)
    const run = useExecutionStore((s) => s.run)
    const running = useExecutionStore((s) => s.isExecuting)
    const cancel = useExecutionStore((s) => s.cancelExecution)
    const runningId = useExecutionStore((s) => s.runningCase)
    const executionError = useExecutionStore((s) => s.executionError)
    const live = useExecutionStore((s) => s.live)
    const pins = useExecutionStore((s) => s.pinnedOutputs)
    const edit = useExecutionStore((s) => s.editCase)
    const selectCase = useExecutionStore((s) => s.selectCase)
    const report = useRef<HTMLDivElement>(null)
    const [pin, setPin] = useState('')
    const pinDetails = useRef<HTMLDetailsElement>(null)
    const [inputError, setInputError] = useState('')
    const test = suite[index]
    const issues = useMemo(() => inspectGraph(nodes, edges, test.through, pins, live), [nodes, edges, test.through, pins, live])
    const result = results[test.id]
    const tool = nodes.find((n) => n.id === test.through && n.data.nodeType === 'agentTool')
    const done = Object.keys(results).length
    const passed = Object.values(results).filter((r) => r.success).length
    const current = suite.find((c) => c.id === runningId)
    let validation = ''
    try { validateCase(test, nodes, edges) } catch (e) { validation = e instanceof Error ? e.message : 'Invalid test' }
    function duplicate() {
        const next = { ...test, id: newCase(1).id, name: test.name + ' copy' }
        useExecutionStore.setState({ suite: [...suite, next] })
        selectCase(suite.length)
    }
    function remove() {
        const next = { ...results }
        delete next[test.id]
        useExecutionStore.setState({ results: next, suite: suite.filter((_, i) => i !== index), selectedCase: Math.max(index - 1, 0) })
        selectCase(Math.max(index - 1, 0))
    }
    return <div className="@container flex h-full min-h-0 flex-col">
        <div className="min-h-0 flex-1 overflow-y-auto">
            <fieldset disabled={running} className="min-w-0 px-4 py-3">
                <div className="flex min-w-0 items-center gap-1 es-rule-b pb-2.5">
                    <select className={cn(control, 'flex-1 truncate')} aria-label="Select case" value={index}
                        onChange={(e) => { setInputError(''); selectCase(Number(e.target.value)) }}>
                        {suite.map((c, i) => <option key={c.id} value={i}>{results[c.id] ? results[c.id].success ? 'Pass · ' : 'Fail · ' : ''}{c.name || 'Untitled case'}</option>)}
                    </select>
                    <QuietIconButton label="New case" disabled={suite.length >= MAX_CASES} icon={<Plus className="size-4" />} onClick={() => useExecutionStore.getState().addCase()} />
                    <QuietIconButton label="Duplicate case" disabled={suite.length >= MAX_CASES} icon={<Copy className="size-3.5" />} onClick={duplicate} />
                    <QuietIconButton label="Delete case" disabled={suite.length === 1} icon={<Trash2 className="size-3.5" />} onClick={remove} />
                </div>
                <div className="grid min-w-0 gap-x-5 @2xl:grid-cols-2">
                    <section className="min-w-0 space-y-3 py-3">
                        <div className="grid min-w-0 gap-2 @sm:grid-cols-2">
                            <label className="min-w-0 space-y-1.5">
                                <span className={caption}>Case name</span>
                                <Input className="h-8 min-w-0 text-[13px]" value={test.name} onChange={(e) => edit({ name: e.target.value })} />
                            </label>
                            <label className="min-w-0 space-y-1.5">
                                <span className={caption}>Run through</span>
                                <select aria-label="Run through" className={cn(control, 'block h-8 truncate py-0')} value={test.through} onChange={(e) => {
                                    const through = e.target.value
                                    const toolInputs = toolCase(nodes.find((n) => n.id === through))
                                    if (tool || toolInputs !== undefined) useExecutionStore.getState().setLive(false)
                                    edit({ through, toolInputs })
                                }}>
                                    <NodeOptions nodes={nodes} empty="Entire workflow" selected={test.through} />
                                </select>
                            </label>
                        </div>
                        <div className="space-y-1">
                            <div className="flex items-center justify-between">
                                <label htmlFor="test-case-input" className={caption}>Input</label>
                                <button type="button" className={small} disabled={!test.input} onClick={() => {
                                    try {
                                        edit({ input: JSON.stringify(JSON.parse(test.input), null, 2) })
                                        setInputError('')
                                    } catch { setInputError('This input is plain text. You can run it as written.') }
                                }}><FileJson aria-hidden />Format JSON</button>
                            </div>
                            <textarea id="test-case-input" aria-label="Case input" className={cn(control, 'block min-h-20 resize-y font-mono text-xs leading-5')} rows={5}
                                value={test.input} placeholder={'Enter a message or JSON\n{"order":{"total":125}}'} spellCheck={false}
                                onChange={(e) => { edit({ input: e.target.value }); setInputError('') }} />
                            {inputError && <p className={hint}>{inputError}</p>}
                        </div>
                        {tool && <div className="space-y-1.5">
                            <div className="flex items-center justify-between gap-1">
                                <label htmlFor="test-tool-input" className={caption}>Tool inputs</label>
                                <button type="button" className={small} onClick={() => edit({ toolInputs: toolCase(tool) })}><FileJson aria-hidden />Reset fields</button>
                            </div>
                            <textarea id="test-tool-input" aria-label="Tool inputs" className={cn(control, 'block resize-y font-mono text-xs')} spellCheck={false}
                                rows={4} value={test.toolInputs ?? ''} onChange={(e) => edit({ toolInputs: e.target.value })} />
                            <p className={hint}>Supply the arguments a model would choose. Upstream steps run first, then just this tool. The parent agent and its pin are skipped.</p>
                        </div>}
                        <details>
                            <summary className={summary}><ChevronRight className="size-3.5" />Case variables{test.variables !== '{}' && ' · custom'}</summary>
                            <textarea rows={4} className={cn(control, 'block resize-y font-mono text-xs')} aria-label="Case variables" value={test.variables} onChange={(e) => edit({ variables: e.target.value })} />
                            <p className={hint}>A JSON object overrides workflow defaults and {Object.keys(session).length} session values for this case.</p>
                        </details>
                    </section>
                    <div className="min-w-0 border-t border-[var(--es-edge)] py-3 @2xl:border-t-0">
                        <Assertions through={test.through} value={test.assertions} onChange={(assertions) => edit({ assertions })} />
                        {validation && <p role="alert" className="mt-2 break-words text-xs text-danger">{validation}</p>}
                    </div>
                </div>
                <div className="divide-y divide-[var(--es-edge)] border-y border-[var(--es-edge)]">
                    <details ref={pinDetails} className="open:pb-3">
                        <summary className={summary}><ChevronRight className="size-3.5" />Pinned outputs · {Object.keys(pins).length}<Pin aria-hidden className="ml-auto size-3.5 text-brand-main-400" /></summary>
                        <PinsEditor key={pin} id={pin} select={setPin} />
                    </details>
                    <details className="open:pb-3">
                        <summary className={summary}><ChevronRight className="size-3.5" />Import and export<ListChecks aria-hidden className="ml-auto size-3.5 text-brand-main-400" /></summary>
                        <SuiteFiles />
                    </details>
                </div>
                {!!issues.length && <details className="mt-1" open={issues.length <= 2 && !result}>
                    <summary className={summary}><ChevronRight className="size-3.5" /><CircleAlert className="size-3.5 text-warning" />Review {issues.length} {issues.length === 1 ? 'item' : 'items'}</summary>
                    {issues.map((finding, i) => {
                        const node = nodes.find((n) => n.id === finding.nodeId)
                        return <button key={i} type="button" className="flex w-full gap-1.5 rounded px-1 py-1.5 text-left text-xs leading-5 text-brand-main-300 hover:bg-[var(--es-press)]"
                            onClick={() => {
                                if (node && finding.kind === 'pin' && pinDetails.current) {
                                    setPin(node.id)
                                    pinDetails.current.open = true
                                    pinDetails.current.scrollIntoView({ block: 'nearest' })
                                } else if (node) select(node.id)
                            }}>
                            <span>{node && <strong className="font-medium text-brand-main-100">{node.data.label} · </strong>}{finding.message}</span>
                        </button>
                    })}
                </details>}
            </fieldset>
            {!!done && suite.length > 1 && <div className="flex flex-wrap items-center gap-1.5 px-4 pb-3">
                <span className={hint}>{passed} of {done} passed</span>
                {suite.map((c, i) => results[c.id] && <button key={c.id} type="button" {...replayBlock} title={c.name} disabled={running}
                    className={cn(small, 'border border-[var(--es-edge)] tabular-nums', results[c.id].success ? 'text-success' : 'text-danger')}
                    onClick={() => selectCase(i)}>{i + 1}</button>)}
            </div>}
            {result && <div ref={report}><Report result={result} /></div>}
            {!result && !running && executionError && <p role="alert" className="break-words px-4 pb-3 text-xs text-danger">{executionError}</p>}
        </div>
        <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-[var(--es-edge)] px-4 py-2.5">
            {running ? <>
                <span role="status" className={cn(hint, 'min-w-0 flex-1 truncate')}>Running {current?.name || 'workflow'}…</span>
                <Button size="sm" variant="outline" onClick={cancel}><Square className="size-3.5" />Stop</Button>
            </> : <>
                {result ? <button type="button" className={cn(small, result.success ? 'text-success' : 'text-danger')}
                    onClick={() => report.current?.scrollIntoView({ block: 'nearest' })}>
                    {result.success ? <Check aria-hidden /> : <CircleAlert aria-hidden />}{suite.length > 1 ? passed + '/' + done : result.duration + ' ms'} · View result
                </button> : <span className={hint}>{suite.length} {suite.length === 1 ? 'case' : 'cases'} · {live ? 'Live' : 'Isolated'}</span>}
                <div className="flex gap-1.5">
                    {suite.length > 1 && <Button variant="outline" size="sm" disabled={!nodes.length} onClick={() => run(suite)}>Run all</Button>}
                    <Button size="sm" disabled={!!validation || !nodes.length} onClick={() => run([test])}><Play className="size-3.5" />Run case</Button>
                </div>
            </>}
        </div>
    </div>
}

function Report({ result }: { result: RunResult }) {
    function show(tab: 'trace' | 'nodes') {
        const state = useExecutionStore.getState()
        if (state.isExecuting) return
        state.selectCase(state.selectedCase)
        state.setActiveTab(tab)
    }
    return <section className="space-y-2 border-t border-[var(--es-edge)] px-4 py-3" aria-label="Test result">
        <div className="flex items-center justify-between gap-1.5">
            <span role="status" className={cn('text-[13px] font-medium', result.success ? 'text-success' : 'text-danger')}>{result.success ? 'Passed' : 'Failed'}{result.recovered && ' · recovered error'}</span>
            <span className={hint}>{result.steps} steps · {result.duration} ms · {result.live ? 'Live' : 'Isolated'}</span>
        </div>
        {result.error && <p className={cn('break-words text-xs leading-5', result.success ? 'text-brand-main-200' : 'text-danger')}>{result.error}</p>}
        {result.checks.map((c, i) => <div key={i} className="flex items-start gap-1.5 break-all text-xs leading-5 text-brand-main-200">
            {c.pass ? <Check className="mt-0.5 size-3.5 shrink-0 text-success" /> : <X className="mt-0.5 size-3.5 shrink-0 text-danger" />}
            <div>{c.label}{!c.pass && <p className="text-brand-main-400">Received {c.actual || '(empty)'}</p>}</div>
        </div>)}
        {result.response && <pre className="max-h-52 overflow-auto whitespace-pre-wrap break-all rounded-md bg-brand-main-950 p-2.5 font-mono text-xs leading-5 text-brand-main-100">{result.response}</pre>}
        {result.discarded > 0 && <p className={hint}>{result.discarded} pending state writes discarded</p>}
        {result.trace ? <div className="flex gap-1">
            <button type="button" className={small} onClick={() => show('nodes')}>Case outputs</button>
            <button type="button" className={small} onClick={() => show('trace')}>Case trace</button>
        </div> : <p className={hint}>This trace exceeded the session history limit. Run the case again to inspect live events.</p>}
    </section>
}
