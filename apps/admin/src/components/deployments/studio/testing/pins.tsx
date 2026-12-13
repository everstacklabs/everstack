import { useState } from 'react'
import { Pin, PinOff, Plus } from 'lucide-react'
import type { JsonObject } from '@everstack/client'
import { Button, toast } from '@everstack/ui/components'
import { useExecutionStore, type ExecutionEvent } from '@/stores/execution-store'
import { useStudioStore } from '@/stores/studio-store'
import { Choice, control, hint, small } from '../config-panel/fields'
import { pinnable } from '../node-registry'
import { parseObject, stepOutput } from './cases'

export function setPin(id: string, value?: JsonObject) {
    useExecutionStore.getState().setPin(id, value)
}

export function exampleOutput(type: string): JsonObject {
    switch (type) {
        case 'provider': case 'agent': return { content: 'Example response' }
        case 'httpRequest': case 'webhook': return { status_code: 200, body: '{"items":[]}' }
        case 'mcpTool': return { result: {}, content: '{}' }
        case 'agentTool': return { result: 'Example tool response' }
        case 'function': return { result: {} }
        case 'subWorkflow': return { content: 'Example', result: 'Example', items: ['Example'], count: 1 }
        case 'memory': return { results: [], results_text: '' }
        case 'stt': return { text: 'Example transcript' }
        case 'tts': case 'voiceClone': return { audio: '', format: 'mp3' }
        default: return {}
    }
}

export function PinsEditor({ id, select }: { id: string; select: (id: string) => void }) {
    const nodes = useStudioStore((s) => s.nodes)
    const pins = useExecutionStore((s) => s.pinnedOutputs)
    const events = useExecutionStore((s) => s.events)
    const choices = nodes.filter((n) => pinnable.has(n.data.nodeType))
    const node = choices.find((n) => n.id === id)
    const last = stepOutput(events.find((e) => e.type === 'node.completed' && e.nodeId === id))
    const [text, setText] = useState(() => JSON.stringify(pins[id] ?? last ?? exampleOutput(node?.data.nodeType ?? ''), null, 2))
    const [error, setError] = useState('')
    return <div className="space-y-2 pt-2">
        <p className={hint}>A pin replaces this step for every case and chat test, including live tests. Published runs ignore pins.</p>
        {Object.keys(pins).map((key) => <div key={key} className="flex items-center justify-between gap-2">
            <button type="button" className={small} onClick={() => select(key)}><Pin aria-hidden />{nodes.find((n) => n.id === key)?.data.label ?? 'Deleted step'}</button>
            <button type="button" className={small} onClick={() => { setPin(key); if (id === key) select('') }}><PinOff aria-hidden />Unpin</button>
        </div>)}
        {!choices.length ? <p className={hint}>This workflow has no steps that accept pins.</p> : <>
            <Choice label="Mock a step" value={id} onChange={select}>
                <option value="">Choose a step</option>
                {choices.map((n) => <option key={n.id} value={n.id}>{n.data.label}</option>)}
            </Choice>
            {node?.data.nodeType === 'agentTool' && <p className={hint}>Tool pins apply to direct tests and calls from a live agent. Pin the agent to skip its model and tools in a workflow run.</p>}
            {node && <>
                <textarea className={control + ' font-mono text-xs'} rows={5} spellCheck={false}
                    value={text} aria-label="Pinned output JSON" onChange={(e) => setText(e.target.value)} />
                {error && <p role="alert" className="text-xs text-danger">{error}</p>}
                <div className="flex justify-end gap-2">
                    {last && <button type="button" className={small} onClick={() => setText(JSON.stringify(last, null, 2))}>Load last output</button>}
                    <Button size="sm" variant="outline" onClick={() => {
                        try {
                            const parsed = parseObject(text)
                            if (new TextEncoder().encode(JSON.stringify(parsed)).length > 256 << 10) throw new Error('Use up to 256 KiB')
                            if (['provider', 'agent'].includes(node.data.nodeType) && typeof parsed.content !== 'string') throw new Error('Include a content string')
                            setPin(id, parsed)
                            select('')
                        } catch (e) { setError(e instanceof Error ? e.message : 'Invalid JSON') }
                    }}><Pin className="size-3.5" />Pin output</Button>
                </div>
            </>}
        </>}
    </div>
}

export function OutputInspector({ event }: { event: ExecutionEvent }) {
    const pins = useExecutionStore((s) => s.pinnedOutputs)
    const running = useExecutionStore((s) => s.isExecuting)
    const node = useStudioStore((s) => s.nodes.find((n) => n.id === event.nodeId))
    const output = stepOutput(event)
    if (!output || !node) return null
    return <div className="space-y-1 border-b border-[var(--es-edge)] px-3 py-2">
        <div className="flex flex-wrap items-center gap-1">
            <span className="mr-auto text-xs text-brand-main-200">Output</span>
            {pinnable.has(node.data.nodeType) && <button type="button" disabled={running} className={small}
                onClick={() => setPin(node.id, pins[node.id] ? undefined : output)}>
                {pins[node.id] ? <><PinOff aria-hidden />Unpin</> : <><Pin aria-hidden />Pin</>}
            </button>}
            <button type="button" disabled={running} className={small} onClick={() => {
                const s = useExecutionStore.getState()
                const test = s.suite[s.selectedCase]
                const field = Object.keys(output)[0]
                if (!field || test.assertions.length >= 50) return
                s.editCase({ assertions: [...test.assertions, { kind: 'field', nodeId: event.nodeId, path: field, expected: JSON.stringify(output[field]) }] })
                s.setActiveTab('tests')
                toast.success('Added a check for ' + field)
            }} hidden={!Object.keys(output).length}><Plus aria-hidden />Check field</button>
        </div>
        <pre className="max-h-60 overflow-auto whitespace-pre-wrap break-all rounded bg-brand-main-950 p-2 text-xs leading-5 text-brand-main-100">{JSON.stringify(output, null, 2)}</pre>
    </div>
}
