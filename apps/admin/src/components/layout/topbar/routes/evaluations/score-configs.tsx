import { useState } from 'react'
import { useCreateScoreConfig, useBuiltinMetrics } from '@/hooks/evaluations/use-score-configs'
import type { BuiltinMetric } from '@/server/datasets'
import { Button, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { Sparkles } from 'lucide-react'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'

const {
    Input,
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    Sheet,
    SheetContent,
    SheetHeader,
    SheetTitle,
    SheetBody,
    Textarea,
} = ui

function BuiltinMetricButton() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)
    const { data: builtinMetrics } = useBuiltinMetrics()
    const createMutation = useCreateScoreConfig()

    const [builtinDialogOpen, setBuiltinDialogOpen] = useState(false)
    const [createDialogOpen, setCreateDialogOpen] = useState(false)
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')
    const [minValue, setMinValue] = useState('')
    const [maxValue, setMaxValue] = useState('')
    const [evalPrompt, setEvalPrompt] = useState('')
    const [evalModel, setEvalModel] = useState('')

    if (gate.isBlocked) return null

    const handleSelectMetric = (metric: BuiltinMetric) => {
        setName(metric.name)
        setDescription(metric.description)
        setMinValue(String(metric.minValue))
        setMaxValue(String(metric.maxValue))
        setEvalPrompt(metric.evalPrompt)
        setEvalModel('')
        setBuiltinDialogOpen(false)
        setCreateDialogOpen(true)
    }

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await createMutation.mutateAsync({
                name,
                dataType: 'llm_judge',
                description: description || undefined,
                minValue: minValue ? Number(minValue) : undefined,
                maxValue: maxValue ? Number(maxValue) : undefined,
                evalPrompt: evalPrompt || undefined,
                evalModel: evalModel || undefined,
            })
            setCreateDialogOpen(false)
            toast.success('Score config created from built-in metric')
        } catch {
            toast.error('Failed to create score config')
        }
    }

    const categoryBadge = (category: string) => {
        const map: Record<string, string> = {
            rag: 'bg-blue-500/15 text-blue-300 light:text-blue-600',
            safety: 'bg-red-500/15 text-red-300 light:text-red-600',
        }
        return (
            <span className={`shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium ${map[category] ?? 'bg-white/10 light:bg-black/10 text-white/45 light:text-black/45'} light:text-black/45`}>
                {category}
            </span>
        )
    }

    return (
        <>
            <Button variant="outline" onClick={() => setBuiltinDialogOpen(true)}>
                <Sparkles className="size-4 mr-1.5" />
                Add Built-in Metric
            </Button>

            <Sheet open={builtinDialogOpen} onOpenChange={setBuiltinDialogOpen}>
                <SheetContent side="right" className="min-w-[600px]">
                    <SheetHeader className='flex-col'>
                        <SheetTitle>Built-in Evaluation Metrics</SheetTitle>
                    </SheetHeader>
                    <SheetBody>
                        <div className="grid grid-cols-1 gap-3 pr-1 py-4">
                            {builtinMetrics?.map((metric) => (
                                <button
                                    key={metric.key}
                                    type="button"
                                    onClick={() => handleSelectMetric(metric)}
                                    className="flex flex-col gap-1.5 rounded-lg border border-brand-main-700 bg-brand-main-900/40 p-4 text-left transition-colors hover:border-brand-secondary-500/50 hover:bg-brand-main-900/60"
                                >
                                    <div className="flex items-center gap-2">
                                        <span className="text-sm font-medium text-white light:text-brand-main-50">{metric.name}</span>
                                        {categoryBadge(metric.category)}
                                    </div>
                                    <p className="text-xs text-brand-main-100 line-clamp-2">{metric.description}</p>
                                </button>
                            ))}
                        </div>
                    </SheetBody>
                </SheetContent>
            </Sheet>

            <Sheet open={createDialogOpen} onOpenChange={setCreateDialogOpen}>
                <SheetContent side="right" className="min-w-[480px] scrollbar-macos">
                    <SheetHeader>
                        <SheetTitle>Add Built-in Metric</SheetTitle>
                    </SheetHeader>
                    <SheetBody>
                        <form onSubmit={handleCreate} className="space-y-4 py-4">
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Name</Label>
                                <Input
                                    value={name}
                                    onChange={(e) => setName(e.target.value)}
                                    required
                                    className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                />
                            </div>
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Description</Label>
                                <Input
                                    value={description}
                                    onChange={(e) => setDescription(e.target.value)}
                                    className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                />
                            </div>
                            <div className="grid grid-cols-2 gap-4">
                                <div className="space-y-2">
                                    <Label className="text-white light:text-brand-main-50 font-medium">Min Value</Label>
                                    <Input
                                        type="number"
                                        value={minValue}
                                        onChange={(e) => setMinValue(e.target.value)}
                                        className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                    />
                                </div>
                                <div className="space-y-2">
                                    <Label className="text-white light:text-brand-main-50 font-medium">Max Value</Label>
                                    <Input
                                        type="number"
                                        value={maxValue}
                                        onChange={(e) => setMaxValue(e.target.value)}
                                        className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                    />
                                </div>
                            </div>
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Eval Prompt</Label>
                                <Textarea
                                    value={evalPrompt}
                                    onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) => setEvalPrompt(e.target.value)}
                                    rows={6}
                                    className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 text-xs"
                                />
                                <p className="text-xs text-white/40 light:text-black/40">
                                    Available variables: {'{{input}}'}, {'{{output}}'}, {'{{expected_output}}'}, {'{{context}}'}
                                </p>
                            </div>
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Eval Model</Label>
                                <Input
                                    placeholder="e.g., gpt-4o, claude-sonnet-4-20250514 (leave empty to auto-detect)"
                                    value={evalModel}
                                    onChange={(e) => setEvalModel(e.target.value)}
                                    className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                />
                            </div>
                            <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                                <Button type="button" variant="outline" onClick={() => setCreateDialogOpen(false)}>
                                    Cancel
                                </Button>
                                <Button type="submit" disabled={createMutation.isPending}>
                                    {createMutation.isPending ? 'Creating...' : 'Create Config'}
                                </Button>
                            </div>
                        </form>
                    </SheetBody>
                </SheetContent>
            </Sheet>
        </>
    )
}

function NewScoreConfigButton() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)
    const createMutation = useCreateScoreConfig()

    const [dialogOpen, setDialogOpen] = useState(false)
    const [name, setName] = useState('')
    const [dataType, setDataType] = useState('numeric')
    const [description, setDescription] = useState('')
    const [minValue, setMinValue] = useState('')
    const [maxValue, setMaxValue] = useState('')
    const [evalPrompt, setEvalPrompt] = useState('')
    const [scorerCode, setScorerCode] = useState('')
    const [scorerLanguage, setScorerLanguage] = useState('python')
    const [useSandbox, setUseSandbox] = useState(false)

    if (gate.isBlocked) return null

    const resetForm = () => {
        setName('')
        setDataType('numeric')
        setDescription('')
        setMinValue('')
        setMaxValue('')
        setEvalPrompt('')
        setScorerCode('')
        setScorerLanguage('python')
        setUseSandbox(false)
    }

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await createMutation.mutateAsync({
                name,
                dataType,
                description: description || undefined,
                minValue: minValue ? Number(minValue) : undefined,
                maxValue: maxValue ? Number(maxValue) : undefined,
                evalPrompt: evalPrompt || undefined,
                scorerCode: scorerCode || undefined,
                scorerLanguage: dataType === 'code_scorer' ? scorerLanguage : undefined,
                useSandbox: useSandbox || undefined,
            })
            setDialogOpen(false)
            resetForm()
            toast.success('Score config created')
        } catch {
            toast.error('Failed to create score config')
        }
    }

    return (
        <>
            <Button variant="default" onClick={() => setDialogOpen(true)}>
                New Score Config
            </Button>

            <Sheet open={dialogOpen} onOpenChange={setDialogOpen}>
                <SheetContent side="right" className="min-w-[480px]">
                    <SheetHeader>
                        <SheetTitle>Create Score Configuration</SheetTitle>

                    </SheetHeader>

                    <SheetBody>
                        {createMutation.error && (
                            <div className="rounded-lg border border-red-500/20 bg-red-500/10 p-3 text-sm text-red-400 light:text-red-600">
                                {(createMutation.error as Error).message}
                            </div>
                        )}

                        <form onSubmit={handleCreate} className="space-y-4 py-4">
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Name</Label>
                                <Input
                                    placeholder="e.g., Relevance, Correctness, Helpfulness"
                                    value={name}
                                    onChange={(e) => setName(e.target.value)}
                                    required
                                    className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                />
                            </div>
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Data Type</Label>
                                <Select value={dataType} onValueChange={setDataType}>
                                    <SelectTrigger className="w-full bg-brand-main-900/60 border-brand-main-600 text-zinc-200 light:text-zinc-800 h-8 text-sm">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className="bg-brand-main-900 border-brand-main-600 text-zinc-200 light:text-zinc-800">
                                        <SelectItem value="numeric">Numeric</SelectItem>
                                        <SelectItem value="boolean">Boolean</SelectItem>
                                        <SelectItem value="categorical">Categorical</SelectItem>
                                        <SelectItem value="llm_judge">LLM Judge</SelectItem>
                                        <SelectItem value="code_scorer">Code Scorer</SelectItem>
                                    </SelectContent>
                                </Select>
                            </div>
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Description</Label>
                                <Input
                                    placeholder="What does this score measure?"
                                    value={description}
                                    onChange={(e) => setDescription(e.target.value)}
                                    className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                />
                            </div>
                            {dataType === 'numeric' && (
                                <div className="grid grid-cols-2 gap-4">
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Min Value</Label>
                                        <Input
                                            type="number"
                                            placeholder="0"
                                            value={minValue}
                                            onChange={(e) => setMinValue(e.target.value)}
                                            className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                        />
                                    </div>
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Max Value</Label>
                                        <Input
                                            type="number"
                                            placeholder="1"
                                            value={maxValue}
                                            onChange={(e) => setMaxValue(e.target.value)}
                                            className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                        />
                                    </div>
                                </div>
                            )}
                            {dataType === 'llm_judge' && (
                                <div className="space-y-2">
                                    <Label className="text-white light:text-brand-main-50 font-medium">Eval Prompt</Label>
                                    <Textarea
                                        placeholder="You are an expert evaluator. Score the following response on a scale of 0-1 for relevance..."
                                        value={evalPrompt}
                                        onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) => setEvalPrompt(e.target.value)}
                                        rows={4}
                                        className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                    />
                                </div>
                            )}
                            {dataType === 'code_scorer' && (
                                <>
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Language</Label>
                                        <Select value={scorerLanguage} onValueChange={setScorerLanguage}>
                                            <SelectTrigger className="w-full bg-brand-main-900/60 border-brand-main-600 text-zinc-200 light:text-zinc-800 h-8 text-sm">
                                                <SelectValue />
                                            </SelectTrigger>
                                            <SelectContent className="bg-brand-main-900 border-brand-main-600 text-zinc-200 light:text-zinc-800">
                                                <SelectItem value="python">Python</SelectItem>
                                                <SelectItem value="javascript">JavaScript</SelectItem>
                                                <SelectItem value="typescript">TypeScript</SelectItem>
                                            </SelectContent>
                                        </Select>
                                    </div>
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Scorer Code</Label>
                                        <Textarea
                                            placeholder={scorerLanguage === 'python'
                                                ? 'import json, sys\ndata = json.load(sys.stdin)\nprint(json.dumps({"score": 1.0, "reason": "..."}))'
                                                : 'const data = JSON.parse(require("fs").readFileSync(0, "utf8"));\nconsole.log(JSON.stringify({score: 1.0, reason: "..."}));'
                                            }
                                            value={scorerCode}
                                            onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) => setScorerCode(e.target.value)}
                                            rows={8}
                                            className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 text-sm font-mono"
                                        />
                                        <p className="text-xs text-white/40 light:text-black/40">
                                            Script receives {'{input, output, expected_output, context, metadata}'} on stdin.
                                            Write {'{"score": <number>, "reason": "..."}'} to stdout.
                                        </p>
                                    </div>
                                </>
                            )}
                            {(dataType === 'llm_judge' || dataType === 'code_scorer') && (
                                <div className="flex items-center gap-2">
                                    <input
                                        type="checkbox"
                                        id="topbar-use-sandbox"
                                        checked={useSandbox}
                                        onChange={(e) => setUseSandbox(e.target.checked)}
                                        className="rounded border-brand-main-600 bg-brand-main-900"
                                    />
                                    <Label htmlFor="topbar-use-sandbox" className="text-white light:text-brand-main-50 font-medium text-sm cursor-pointer">
                                        Run in sandbox
                                    </Label>
                                    <span className="text-xs text-white/40 light:text-black/40">Isolated container</span>
                                </div>
                            )}
                            <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                                <Button type="button" variant="outline" onClick={() => setDialogOpen(false)}>
                                    Cancel
                                </Button>
                                <Button type="submit" disabled={createMutation.isPending}>
                                    {createMutation.isPending ? 'Creating...' : 'Create Config'}
                                </Button>
                            </div>
                        </form>
                    </SheetBody>
                </SheetContent>
            </Sheet>
        </>
    )
}

export const EvaluationsScoreConfigsActions: ActionGroup[] = [
    {
        title: 'Score Configs',
        actions: [
            {
                type: 'custom',
                key: 'builtin-metric',
                label: 'Add Built-in Metric',
                component: BuiltinMetricButton,
            },
            {
                type: 'custom',
                key: 'new-score-config',
                label: 'New Score Config',
                component: NewScoreConfigButton,
            },
        ],
    },
]
