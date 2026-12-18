import { Plus, Trash2 } from 'lucide-react'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { useStudioStore } from '@/stores/studio-store'
import { caption, control, hint, small } from '../config-panel/fields'
import { getNodeHandles } from '../node-registry'
import type { StudioNode } from '../types'
import { acceptsNode, checks, checksConnector, needsExpected, needsNode, needsPath, newCheck, type Assertion } from './cases'

export function NodeOptions({ nodes: all, empty, selected, kind, through }: { through?: string; nodes: StudioNode[]; empty: string; selected: string; kind?: Assertion['kind'] }) {
    const edges = useStudioStore((s) => s.edges)
    const nodes = all.filter((n) => acceptsNode(n, edges, kind, through))
    return <>
        <option value="">{empty}</option>
        {nodes.map((node) => <option key={node.id} value={node.id}>{node.data.nodeType === 'agentTool' && !kind ? 'Tool · ' : ''}{node.data.label}{nodes.some((n) => n.id !== node.id && n.data.label === node.data.label) ? ' · ' + node.id.slice(-6) : ''}</option>)}
        {selected && !nodes.some((n) => n.id === selected) && <option value={selected}>Missing or disconnected step</option>}
    </>
}

export function Assertions({ value, onChange, through }: { through: string; value: Assertion[]; onChange: (checks: Assertion[]) => void }) {
    const nodes = useStudioStore((s) => s.nodes)
    function update(index: number, patch: Partial<Assertion>) {
        onChange(value.map((a, i) => i === index ? { ...a, ...patch } : a))
    }
    return <section className="space-y-2">
        <div className="flex items-center justify-between">
            <span className={caption}>Checks{value.length ? ' · ' + value.length : ''}</span>
            <button className={small} type="button" disabled={value.length >= 50} onClick={() => onChange([...value, newCheck()])}><Plus aria-hidden />Add check</button>
        </div>
        {!value.length && <p className={hint}>This case passes when the run finishes successfully.</p>}
        {value.map((a, index) => {
            const node = nodes.find((n) => n.id === a.nodeId)
            const handles = node && getNodeHandles(node.data.nodeType, node.data.config).filter((h) => h.type === 'source')
            return <div key={index} className="space-y-1.5 border-l-2 border-[var(--es-edge-strong)] pl-2.5">
                <div className="flex items-center gap-1">
                    <select aria-label="Check type" className={control} value={a.kind} onChange={(e) => update(index, newCheck(e.target.value as Assertion['kind']))}>
                        {Object.entries(checks).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
                    </select>
                    <QuietIconButton label="Remove check" icon={<Trash2 className="size-3.5" />} onClick={() => onChange(value.filter((_, i) => i !== index))} />
                </div>
                {needsNode(a.kind) && <select aria-label="Step to check" className={control} value={a.nodeId}
                    onChange={(e) => update(index, { nodeId: e.target.value, ...(a.kind === 'branch' ? { expected: '' } : {}) })}>
                    <NodeOptions nodes={nodes} empty={checksConnector(a.kind) ? 'Choose a connected node' : 'Choose a step'} kind={a.kind} through={through} selected={a.nodeId} />
                </select>}
                {needsPath(a.kind) && <input aria-label="Output field path" className={control + ' font-mono text-xs'} placeholder="items[0].status" value={a.path} onChange={(e) => update(index, { path: e.target.value })} />}
                {a.kind === 'branch' ? <select aria-label="Expected branch" value={a.expected} className={control} onChange={(e) => update(index, { expected: e.target.value })}>
                    <option value="">Choose an output</option>
                    {handles?.map((h) => <option key={h.id} value={h.id}>{h.label || h.id}</option>)}
                </select> : needsExpected(a.kind) && <textarea aria-label="Expected value" rows={a.kind === 'json' ? 3 : 1}
                    className={control + ' block resize-y font-mono text-xs'} value={a.expected} onChange={(e) => update(index, { expected: e.target.value })}
                    placeholder={a.kind === 'field' || a.kind === 'json' ? 'JSON such as true, 42 or "paid"' : a.kind === 'duration' ? '5000' : 'Expected text'} />}
            </div>
        })}
    </section>
}
