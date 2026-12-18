import { nodeTone } from '../canvas/node-appearance'
import { arrangeGraph } from '../utils/arrange'
import { designFor } from '../utils/node-geometry'
import { useMemo } from 'react'
import { ArrowUpRight, Plus } from 'lucide-react'
import { useStudioStore } from '@/stores/studio-store'
import { NODE_REGISTRY } from '../node-registry'
import { starters, type Starter } from '../starters'

export function StarterChooser() {
    const empty = useStudioStore((s) => !s.workflowId && !s.nodes.length)
    return empty ? <Options /> : null
}

function Options() {
    const examples = useMemo(starters, [])
    function choose(example?: Starter) {
        const state = useStudioStore.getState()
        if (state.workflowId || state.nodes.length) return
        if (example) {
            state.pushHistory()
            useStudioStore.setState({
                name: state.name === 'Untitled Workflow' ? example.name : state.name,
                description: state.description || example.summary,
                nodes: arrangeGraph(example.nodes, example.edges, designFor(state.viewport.nodeDesign)) ?? example.nodes, edges: example.edges, future: [], starterId: example.id,
                selectedNodeId: null, isConfigPanelOpen: false, pendingEdgeInsertId: null,
            })
        } else {
            state.addNode('start', { x: 0, y: 0 })
        }
    }
    return <div className="@container pointer-events-none absolute inset-0 flex items-start justify-center overflow-y-auto px-4 pb-16 pt-16 lg:pt-[clamp(36px,10vh,120px)]">
        <section aria-label="Workflow examples" className="pointer-events-auto w-full max-w-[620px] overflow-hidden rounded-xl border border-[var(--es-edge-strong)] bg-brand-main-800 es-raised">
            <header className="flex flex-wrap items-center justify-between gap-2 px-4 py-4 es-rule-b">
                <div>
                    <h2 className="text-sm font-medium text-brand-main-50">Start a workflow</h2>
                    <p className="mt-1 text-xs text-brand-main-400">Each example includes isolated tests.</p>
                </div>
                <button type="button" className="inline-flex h-7 items-center gap-1 rounded-md border border-[var(--es-edge-strong)] px-2 text-xs text-brand-main-100 hover:bg-[var(--es-press)]" onClick={() => choose()}>
                    <Plus aria-hidden className="size-3.5" />From scratch
                </button>
            </header>
            <div className="grid gap-px bg-[var(--es-edge)] @min-[490px]:grid-cols-2">
                {examples.map((item) => {
                    const { Icon } = NODE_REGISTRY[item.icon]
                    return <button type="button" key={item.id} onClick={() => choose(item)}
                        className="group flex min-w-0 gap-2.5 bg-brand-main-800 p-4 text-left hover:bg-brand-main-700 focus-visible:ring-inset">
                        <Icon aria-hidden className="mt-0.5 size-4 shrink-0" style={{ color: nodeTone(item.icon) }} />
                        <span className="min-w-0 flex-1">
                            <span className="flex items-center justify-between gap-2 text-[13px] font-medium text-brand-main-100">
                                {item.name}<ArrowUpRight aria-hidden className="size-3.5 text-brand-main-400 group-hover:text-brand-main-100" />
                            </span>
                            <span className="mt-1 block text-xs leading-5 text-brand-main-300">{item.summary}</span>
                        </span>
                    </button>
                })}
            </div>
        </section>
    </div>
}
