import { createFileRoute, Link } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { z } from 'zod'
import { ui } from '@everstacklabs/ui'
import { GitCompare, Loader2, Play, RotateCcw } from 'lucide-react'
import { cn } from '@everstacklabs/utils/functions/cn'
import { listGatewayModels } from '@/server/gateway'
import {
    deltaText,
    streamChatCompletion,
    type PlaygroundMessage,
} from '@/server/playground'

const { Card, CardContent, CardHeader, CardTitle, Button, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

const playgroundSearchSchema = z.object({
    model: z.string().optional(),
    system: z.string().optional(),
    user: z.string().optional(),
    temperature: z.string().optional(),
    fromTrace: z.string().optional(),
    fromSpan: z.string().optional(),
})

export const Route = createFileRoute('/evaluations/playground')({
    component: EvaluationsPlaygroundPage,
    validateSearch: playgroundSearchSchema,
})

function EvaluationsPlaygroundPage() {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()

    const [model, setModel] = useState(search.model ?? '')
    const [systemPrompt, setSystemPrompt] = useState(search.system ?? '')
    const [userPrompt, setUserPrompt] = useState(search.user ?? '')
    const [temperature, setTemperature] = useState(
        search.temperature ? Number(search.temperature) : 0.7,
    )
    const [streaming, setStreaming] = useState(false)
    const [response, setResponse] = useState('')
    const [error, setError] = useState<string | null>(null)
    const [lastTraceId, setLastTraceId] = useState<string | null>(null)
    const abortRef = useRef<AbortController | null>(null)

    const { data: providerModels } = useQuery({
        queryKey: ['gateway-models'],
        queryFn: listGatewayModels,
        staleTime: 60_000,
    })

    // Sync URL params into local state on first mount only — after that, the
    // form is the source of truth.
    const syncedRef = useRef(false)
    useEffect(() => {
        if (syncedRef.current) return
        syncedRef.current = true
        if (search.model) setModel(search.model)
        if (search.system) setSystemPrompt(search.system)
        if (search.user) setUserPrompt(search.user)
        if (search.temperature) setTemperature(Number(search.temperature))
    }, [search.model, search.system, search.user, search.temperature])

    const modelOptions = (providerModels ?? []).flatMap((p) =>
        p.models.map((m) => `@${p.provider}/${m}`),
    )

    const run = async () => {
        setError(null)
        setResponse('')
        setLastTraceId(null)
        setStreaming(true)
        const ctrl = new AbortController()
        abortRef.current = ctrl
        try {
            const messages: PlaygroundMessage[] = []
            if (systemPrompt.trim()) messages.push({ role: 'system', text: systemPrompt })
            if (userPrompt.trim()) messages.push({ role: 'user', text: userPrompt })
            if (messages.length === 0) {
                setError('Add a user prompt before running.')
                setStreaming(false)
                return
            }
            const metadata: Record<string, string> = {
                'everstack.source': 'playground',
            }
            if (search.fromTrace) metadata['compare_with'] = search.fromTrace
            if (search.fromSpan) metadata['parent_observation_id'] = search.fromSpan
            for await (const chunk of streamChatCompletion(
                {
                    model,
                    messages,
                    temperature,
                    metadata,
                },
                { signal: ctrl.signal },
            )) {
                if (!lastTraceId && (chunk as any).id) setLastTraceId((chunk as any).id)
                const piece = deltaText(chunk)
                if (piece) setResponse((r) => r + piece)
            }
        } catch (e: any) {
            if (e?.name !== 'AbortError') {
                setError(e?.message ?? String(e))
            }
        } finally {
            setStreaming(false)
            abortRef.current = null
        }
    }

    const stop = () => {
        abortRef.current?.abort()
    }

    const reset = () => {
        setResponse('')
        setError(null)
        setLastTraceId(null)
    }

    return (
        <div className="flex flex-col h-full w-full overflow-hidden p-4 gap-3">
            {search.fromTrace && (
                <div className="rounded border border-brand-secondary-500/30 bg-brand-secondary-500/5 px-3 py-2 text-xs text-white/80 flex items-center justify-between">
                    <span>
                        Re-running from trace{' '}
                        <span className="font-mono text-brand-secondary-300">
                            {search.fromTrace.slice(0, 12)}…
                        </span>
                    </span>
                    <Link
                        to="/observability/traces/compare"
                        search={{
                            a: search.fromTrace,
                            ...(lastTraceId ? { b: lastTraceId } : {}),
                        }}
                        className="inline-flex items-center gap-1 text-brand-secondary-300 hover:text-brand-secondary-200"
                    >
                        <GitCompare className="h-3 w-3" />
                        Compare with original
                    </Link>
                </div>
            )}

            <div className="grid grid-cols-3 gap-3 flex-1 min-h-0">
                {/* Form */}
                <Card className="border-brand-main-500 bg-brand-main-900/40 overflow-hidden flex flex-col">
                    <CardHeader className="!pb-2">
                        <CardTitle className="text-white text-sm">Request</CardTitle>
                    </CardHeader>
                    <CardContent className="flex-1 overflow-auto space-y-2.5">
                        <div className="space-y-1">
                            <label className="text-[10px] text-white/40 uppercase tracking-wide">Model</label>
                            {modelOptions.length > 0 ? (
                                <Select value={model} onValueChange={setModel}>
                                    <SelectTrigger className="h-8 bg-brand-main-700/60 border-brand-main-500 text-xs">
                                        <SelectValue placeholder="Pick a model" />
                                    </SelectTrigger>
                                    <SelectContent className="bg-brand-main-900 border-brand-main-500">
                                        {modelOptions.map((m) => (
                                            <SelectItem key={m} value={m} className="text-xs text-white/80">
                                                {m}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            ) : (
                                <input
                                    type="text"
                                    value={model}
                                    onChange={(e) => setModel(e.target.value)}
                                    placeholder="@openai/gpt-4o-mini"
                                    className="w-full bg-brand-main-700/60 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none font-mono"
                                />
                            )}
                        </div>
                        <div className="space-y-1">
                            <label className="text-[10px] text-white/40 uppercase tracking-wide">
                                Temperature ({temperature.toFixed(2)})
                            </label>
                            <input
                                type="range"
                                min={0}
                                max={2}
                                step={0.05}
                                value={temperature}
                                onChange={(e) => setTemperature(Number(e.target.value))}
                                className="w-full accent-brand-secondary-500"
                            />
                        </div>
                        <div className="space-y-1">
                            <label className="text-[10px] text-white/40 uppercase tracking-wide">System</label>
                            <textarea
                                value={systemPrompt}
                                onChange={(e) => setSystemPrompt(e.target.value)}
                                placeholder="Optional system instructions"
                                rows={4}
                                className="w-full bg-brand-main-700/60 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none font-mono resize-y"
                            />
                        </div>
                        <div className="space-y-1">
                            <label className="text-[10px] text-white/40 uppercase tracking-wide">User</label>
                            <textarea
                                value={userPrompt}
                                onChange={(e) => setUserPrompt(e.target.value)}
                                placeholder="What should the model do?"
                                rows={8}
                                className="w-full bg-brand-main-700/60 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none font-mono resize-y"
                            />
                        </div>
                    </CardContent>
                    <div className="border-t border-brand-main-700 p-2 flex items-center gap-2">
                        {streaming ? (
                            <Button size="sm" onClick={stop} variant="ghost" className="text-rose-400">
                                <Loader2 className="h-3 w-3 mr-1 animate-spin" /> Stop
                            </Button>
                        ) : (
                            <Button size="sm" onClick={run} disabled={!model.trim() || !userPrompt.trim()}>
                                <Play className="h-3 w-3 mr-1" /> Run
                            </Button>
                        )}
                        <Button size="sm" variant="ghost" onClick={reset} disabled={streaming}>
                            <RotateCcw className="h-3 w-3" />
                        </Button>
                        <Button
                            size="sm"
                            variant="ghost"
                            onClick={() =>
                                navigate({
                                    search: () => ({
                                        model,
                                        system: systemPrompt || undefined,
                                        user: userPrompt || undefined,
                                        temperature: String(temperature),
                                        fromTrace: search.fromTrace,
                                        fromSpan: search.fromSpan,
                                    }),
                                    replace: true,
                                })
                            }
                            className="ml-auto text-[10px] text-white/40"
                        >
                            Update URL
                        </Button>
                    </div>
                </Card>

                {/* Response */}
                <Card className="border-brand-main-500 bg-brand-main-900/40 col-span-2 overflow-hidden flex flex-col">
                    <CardHeader className="!pb-2 flex flex-row items-center justify-between">
                        <CardTitle className="text-white text-sm">Response</CardTitle>
                        <div className="flex items-center gap-2 text-[10px]">
                            {streaming && (
                                <span className="inline-flex items-center gap-1 text-brand-secondary-300">
                                    <span className="inline-block w-1.5 h-1.5 rounded-full bg-brand-secondary-400 animate-pulse" />
                                    streaming
                                </span>
                            )}
                            {lastTraceId && (
                                <Link
                                    to="/observability/traces"
                                    search={(p: any) => ({ ...p, trace: lastTraceId })}
                                    className="text-white/40 hover:text-white font-mono"
                                >
                                    trace {lastTraceId.slice(0, 8)}…
                                </Link>
                            )}
                        </div>
                    </CardHeader>
                    <CardContent className="flex-1 overflow-auto font-mono text-xs">
                        {error ? (
                            <pre className="whitespace-pre-wrap text-rose-300 text-xs">{error}</pre>
                        ) : response ? (
                            <pre className={cn('whitespace-pre-wrap text-zinc-100 leading-relaxed')}>
                                {response}
                                {streaming && (
                                    <span className="inline-block w-1.5 h-3 bg-brand-secondary-400/70 ml-px align-middle animate-pulse" />
                                )}
                            </pre>
                        ) : (
                            <div className="text-white/30 text-xs">Run a prompt to see the response.</div>
                        )}
                    </CardContent>
                </Card>
            </div>
        </div>
    )
}
