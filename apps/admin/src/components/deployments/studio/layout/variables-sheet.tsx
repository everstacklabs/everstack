import { replayBlock } from '@/lib/replay-privacy'
import { useState } from 'react'
import { BookOpen, Braces, Check, Download, FileUp, Plug, Plus, Trash2 } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button, Input, Textarea, toast } from '@everstack/ui/components'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { useStudioStore } from '@/stores/studio-store'
import { getApiBaseUrl } from '@/lib/api-url'
import { getActiveOrgId } from '@/lib/active-org'
import { cn } from '@/lib/utils'
import { MAX_AGENT_ATTACHMENTS } from '../utils/agent-bindings'
import { workflowStart } from '../utils/draft'
import { readSkillMarkdown, skillConsumers, validateSkills, writeSkillMarkdown } from '../utils/skills'
import { caption, Choice, Fields, hint, small } from '../config-panel/fields'
import type { StartConfig, WorkflowSkill } from '../types'

const { Sheet, SheetContent, SheetHeader, SheetTitle } = ui

export function VariablesSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
    const tab = useStudioStore((s) => s.resourceTab)
    const select = useStudioStore((s) => s.openResources)
    const start = useStudioStore((s) => workflowStart(s.nodes))
    const session = useStudioStore((s) => s.sessionVariables)
    const updateSession = useStudioStore((s) => s.updateSessionVariables)
    const config = start?.data.config as StartConfig | undefined
    function update(patch: Partial<StartConfig>) {
        if (start && config) useStudioStore.getState().updateNodeConfig(start.id, { ...config, ...patch })
    }
    return <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent side="right" aria-describedby={undefined} className="w-full gap-0 overflow-y-auto sm:max-w-[460px]">
            <SheetHeader><SheetTitle>Workflow resources</SheetTitle></SheetHeader>
            <div className="mx-5 flex gap-4 es-rule-b">
                {(['variables', 'skills'] as const).map((id) => {
                    const Icon = id === 'variables' ? Braces : BookOpen
                    return <button type="button" key={id} aria-pressed={id === tab} onClick={() => select(id)}
                        className={cn('flex items-center gap-1.5 border-b-2 border-transparent py-2 text-[13px] text-brand-main-400', tab === id && 'border-brand-main-50 text-brand-main-50')}>
                        <Icon aria-hidden className="size-3.5" />{id === 'variables' ? 'Variables' : 'Skills'}
                    </button>
                })}
            </div>
            <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto p-5">
                {!start ? <div className="space-y-3">
                    <p className={hint}>Add Start to store variables and skills with this workflow.</p>
                    <Button size="sm" onClick={() => useStudioStore.getState().addNode('start', { x: 0, y: 0 })}><Plus />Add Start</Button>
                </div> : tab === 'variables' ? <>
                    <section className="space-y-2">
                        <Fields plain variables label="Workflow defaults" value={config?.variables ?? {}} onChange={(variables) => update({ variables })} />
                        <p className={hint}>Saved with each workflow version. Use <code>{'{{$var.region}}'}</code> in a step. Anyone with access to this workflow can read defaults. Keep secrets out of them.</p>
                    </section>
                    <section className="space-y-2 border-t border-[var(--es-edge)] pt-4">
                        <Fields plain variables label="Test overrides" value={session} onChange={updateSession} />
                        <p className={hint}>Only used in this editor session. Case variables take precedence over these values.</p>
                        {!!Object.keys(session).length && <button type="button" className={small} onClick={() => updateSession({})}>Clear overrides</button>}
                    </section>
                </> : <SkillsEditor skills={config?.skills ?? []} onAssigned={() => onOpenChange(false)} />}
            </div>
        </SheetContent>
    </Sheet>
}

const empty: WorkflowSkill = { name: '', description: '', content: '' }

function downloadSkill(skill: WorkflowSkill) {
    const url = URL.createObjectURL(new Blob([writeSkillMarkdown(skill)], { type: 'text/markdown' }))
    const link = document.createElement('a')
    link.href = url
    link.download = 'SKILL.md'
    link.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
}

function SkillsEditor({ skills, onAssigned }: { skills: WorkflowSkill[]; onAssigned: () => void }) {
    const nodes = useStudioStore((s) => s.nodes)
    const edges = useStudioStore((s) => s.edges)
    const updateSkills = useStudioStore((s) => s.updateSkills)
    const connect = useStudioStore((s) => s.connectResource)
    const [assigning, setAssigning] = useState<string>()
    const [draft, setDraft] = useState<WorkflowSkill>()
    const [original, setOriginal] = useState<string>()
    const [spec, setSpec] = useState('')
    const [resolving, setResolving] = useState(false)
    const [resolved, setResolved] = useState<WorkflowSkill[]>([])
    const [error, setError] = useState('')
    const consumers = (name: string) => skillConsumers(name, nodes, edges)
    const agents = nodes.filter((n) => n.data.nodeType === 'agent')
    const edit = (skill: WorkflowSkill, key?: string) => {
        setAssigning(undefined)
        setOriginal(key)
        setDraft(skill)
        setError('')
    }
    const read = async (file: File) => {
        try {
            if (file.size > 64 * 1024) throw new Error('Choose a Markdown file up to 64 KiB')
            edit(readSkillMarkdown(await file.text()))
        } catch (e) {
            setError(e instanceof Error ? e.message : 'Could not read this skill')
        }
    }
    async function resolve() {
        setResolving(true)
        setError('')
        setResolved([])
        try {
            const headers = new Headers({ 'Content-Type': 'application/json' })
            const orgId = getActiveOrgId()
            if (orgId) headers.set('x-org-id', orgId)
            const res = await fetch(`${getApiBaseUrl()}/v1/agents/skills/resolve`, {
                method: 'POST', credentials: 'include', headers,
                body: JSON.stringify({ spec: spec.trim() }),
            })
            const data = await res.json()
            if (!res.ok) throw new Error(data.error || 'Could not resolve the skill')
            const found: WorkflowSkill[] = []
            for (const skill of data.skills ?? []) {
                if (typeof skill.name === 'string' && typeof skill.content === 'string') {
                    found.push({
                        name: skill.name, description: typeof skill.description === 'string' ? skill.description : '',
                        content: skill.content, source: typeof skill.source === 'string' ? skill.source : undefined,
                    })
                }
            }
            if (!found.length) throw new Error('No skills found')
            setResolved(found)
        } catch (e) {
            setError(e instanceof Error ? e.message : 'Could not resolve the skill')
        } finally { setResolving(false) }
    }
    if (draft) {
        const used = original ? consumers(original) : []
        return <div className="space-y-4">
            <label className="block space-y-1.5">
                <span className={caption}>Skill name</span>
                <Input value={draft.name} placeholder="triage-request" onChange={(e) => setDraft({ ...draft, name: e.target.value })} />
            </label>
            {!!used.length && <p className={hint}>Renaming updates connections to {used.map((n) => n.data.label).join(', ')}. Check any mentions in prompts and instructions separately.</p>}
            <label className="block space-y-1.5">
                <span className={caption}>When to use it</span>
                <Textarea rows={2} value={draft.description} onChange={(e) => setDraft({ ...draft, description: e.target.value })} placeholder="Use when routing an incoming support request." />
            </label>
            <label className="block space-y-1.5">
                <span className={caption}>Instructions</span>
                <Textarea rows={12} className="min-h-52 font-mono text-xs leading-relaxed" value={draft.content} onChange={(e) => setDraft({ ...draft, content: e.target.value })} />
            </label>
            <p className={hint}>Review imported instructions before saving. The agent can load them on demand. Skill files and scripts are excluded.</p>
            {error && <p role="alert" className="text-xs text-danger">{error}</p>}
            <div className="flex items-center justify-end gap-2">
                <Button size="sm" variant="outline" onClick={() => { setDraft(undefined); setError('') }}>Cancel</Button>
                <Button size="sm" onClick={() => {
                    const next = original ? skills.map((s) => s.name === original ? draft : s) : [...skills, draft]
                    const problem = validateSkills(next)
                    if (problem) { setError(problem); return }
                    updateSkills(next, original && original !== draft.name ? { from: original, to: draft.name } : undefined)
                    setDraft(undefined)
                    setError('')
                    toast.success('Skill saved to workflow')
                }}><Check className="size-3.5" />Save skill</Button>
            </div>
        </div>
    }
    return <>
        <div className="space-y-3">
            <p className={hint}>Store reusable instructions with this version. Connect a skill to the agents that need it.</p>
            <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" onClick={() => edit(empty)}><Plus className="size-3.5" />New skill</Button>
                <label className={cn(small, 'cursor-pointer focus-within:ring-2 focus-within:ring-[var(--es-focus)]')}>
                    <FileUp aria-hidden />Import SKILL.md
                    <input className="sr-only" type="file" accept=".md,text/markdown,text/plain" onChange={(e) => {
                        const file = e.target.files?.[0]
                        if (file) void read(file)
                        e.target.value = ''
                    }} />
                </label>
            </div>
            {skills.map((skill) => {
                const used = consumers(skill.name)
                const available = agents.filter((agent) => !used.includes(agent) &&
                    edges.filter((e) => e.source === agent.id && e.sourceHandle === 'ai:skill').length < MAX_AGENT_ATTACHMENTS)
                return <div key={skill.name} className="space-y-2 py-2 es-rule-b">
                    <div className="flex items-center gap-1">
                        <button type="button" className="min-w-0 flex-1 space-y-1 text-left" onClick={() => edit(skill, skill.name)}>
                            <span className="block truncate font-mono text-[13px] text-brand-main-50">{skill.name}</span>
                            <span className={cn(hint, 'line-clamp-2')}>{skill.description || skill.content}</span>
                            <span className="block truncate text-xs text-brand-main-300">{used.length ? 'Used by ' + used.map((n) => n.data.label).join(', ') : 'Unassigned'}</span>
                        </button>
                        <QuietIconButton {...replayBlock} label={'Connect ' + skill.name} disabled={!available.length}
                            tooltip={!agents.length ? 'Add an agent first' : !available.length ? 'No more available agents' : 'Connect to an agent'}
                            icon={<Plug className="size-3.5" />} onClick={() => setAssigning(assigning === skill.name ? undefined : skill.name)} />
                        <QuietIconButton {...replayBlock} label={'Download ' + skill.name} tooltip="Download SKILL.md"
                            icon={<Download className="size-3.5" />} onClick={() => downloadSkill(skill)} />
                        <QuietIconButton {...replayBlock} label={'Remove ' + skill.name} disabled={!!used.length} tooltip={used.length ? 'Detach this skill from agents first' : 'Remove skill'}
                            icon={<Trash2 className="size-3.5" />} onClick={() => updateSkills(skills.filter((s) => s.name !== skill.name))} />
                    </div>
                    {assigning === skill.name && !!available.length && <Choice label="Connect to agent" value="" onChange={(id) => {
                        if (!id) return
                        connect(id, 'ai:skill', { skill: skill.name })
                        onAssigned()
                    }}>
                        <option value="">Choose an agent</option>
                        {available.map((a) => <option key={a.id} value={a.id}>{a.data.label}{agents.some((b) => a !== b && a.data.label === b.data.label) && ' · ' + a.id}</option>)}
                    </Choice>}
                </div>
            })}
        </div>
        <section className="space-y-2">
            <span className={caption}>Import from the skill registry</span>
            <div className="flex gap-1.5">
                <Input aria-label="Skill source" placeholder="owner/repository" value={spec} onChange={(e) => setSpec(e.target.value)} />
                <Button size="sm" disabled={!spec.trim() || resolving} variant="outline" onClick={resolve}>{resolving ? 'Finding…' : 'Find skills'}</Button>
            </div>
            {resolved.map((s, index) => <button key={index} type="button" className={cn(small, 'w-full justify-start')} onClick={() => edit(s)}>Review {s.name}</button>)}
        </section>
        {error && <p role="alert" className="text-xs text-danger">{error}</p>}
    </>
}
