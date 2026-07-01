import { Route } from '@/routes/observability/traces'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { Filter, X } from 'lucide-react'
import { useState } from 'react'
import { ClassificationRulesManager } from './classification-rules-manager'
import { SemanticMappingsManager } from './semantic-mappings-manager'
import { CustomColumnManager } from './custom-column-manager'
import { TraceListSettings } from './trace-list-settings'

const { Badge, Button } = ui

export function TraceFilterBar() {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()
    const [expanded, setExpanded] = useState(false)

    const activeFilters = [
        search.statusCode && { key: 'statusCode', label: `Status: ${search.statusCode}` },
        search.userId && { key: 'userId', label: `User: ${search.userId}` },
        search.sessionId && { key: 'sessionId', label: `Session: ${search.sessionId}` },
        search.threadId && { key: 'threadId', label: `Thread: ${search.threadId}` },
        search.environment && { key: 'environment', label: `Env: ${search.environment}` },
        search.tags && { key: 'tags', label: `Tags: ${search.tags}` },
        search.metadata && { key: 'metadata', label: `Metadata: ${search.metadata}` },
        search.minCost && { key: 'minCost', label: `Cost >= $${search.minCost}` },
        search.maxCost && { key: 'maxCost', label: `Cost <= $${search.maxCost}` },
        search.minDuration && { key: 'minDuration', label: `Duration >= ${search.minDuration}ms` },
        search.maxDuration && { key: 'maxDuration', label: `Duration <= ${search.maxDuration}ms` },
    ].filter(Boolean) as { key: string; label: string }[]

    const clearFilter = (key: string) => {
        navigate({
            search: (prev) => ({ ...prev, [key]: undefined }),
            replace: true,
        })
    }

    const clearAll = () => {
        navigate({
            search: (prev) => ({
                ...prev,
                statusCode: undefined,
                userId: undefined,
                sessionId: undefined,
                threadId: undefined,
                environment: undefined,
                tags: undefined,
                metadata: undefined,
                minCost: undefined,
                maxCost: undefined,
                minDuration: undefined,
                maxDuration: undefined,
            }),
            replace: true,
        })
    }

    const setFilter = (key: string, value: string) => {
        navigate({
            search: (prev) => ({ ...prev, [key]: value || undefined }),
            replace: true,
        })
    }

    return (
        <div className="border-b border-brand-main-600 bg-brand-main-950">
            <div className="flex items-center gap-2 px-2.5 py-1.5">
                <Button
                    variant="ghost"
                    className={cn(
                        'h-7 text-xs gap-1.5',
                        expanded || activeFilters.length > 0
                            ? 'text-brand-secondary-500'
                            : 'text-zinc-400 hover:text-zinc-200'
                    )}
                    onClick={() => setExpanded(!expanded)}
                >
                    <Filter className="h-3 w-3" />
                    Filters
                    {activeFilters.length > 0 && (
                        <Badge className="h-4 px-1 text-[10px] bg-brand-secondary-500/20 text-brand-secondary-500 border-brand-secondary-500/30">
                            {activeFilters.length}
                        </Badge>
                    )}
                </Button>

                {activeFilters.length > 0 && (
                    <>
                        <div className="h-4 w-px bg-brand-main-600" />
                        <div className="flex items-center gap-1 flex-wrap">
                            {activeFilters.map(({ key, label }) => (
                                <Badge
                                    key={key}
                                    variant="outline"
                                    className="h-5 text-[10px] px-1.5 gap-1 text-zinc-300 border-brand-main-500 bg-brand-main-700/50"
                                >
                                    {label}
                                    <button
                                        type="button"
                                        onClick={() => clearFilter(key)}
                                        className="text-zinc-500 hover:text-zinc-300"
                                    >
                                        <X className="h-2.5 w-2.5" />
                                    </button>
                                </Badge>
                            ))}
                            <button
                                type="button"
                                onClick={clearAll}
                                className="text-[10px] text-zinc-500 hover:text-zinc-300 ml-1"
                            >
                                Clear all
                            </button>
                        </div>
                    </>
                )}

                {/* View controls, on the right of the same toolbar row. */}
                <div className="ml-auto flex items-center gap-2">
                    <ClassificationRulesManager />
                    <SemanticMappingsManager />
                    <CustomColumnManager />
                    <TraceListSettings />
                </div>
            </div>

            {expanded && (
                <div className="px-4 pb-3 pt-1 grid grid-cols-4 gap-2">
                    <div>
                        <label className="text-[10px] text-zinc-400 mb-1 block">Status</label>
                        <select
                            value={search.statusCode || ''}
                            onChange={(e) => setFilter('statusCode', e.target.value)}
                            className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                        >
                            <option value="">All</option>
                            <option value="OK">OK</option>
                            <option value="ERROR">Error</option>
                        </select>
                    </div>
                    <div>
                        <label className="text-[10px] text-zinc-400 mb-1 block">User ID</label>
                        <input
                            type="text"
                            value={search.userId || ''}
                            onChange={(e) => setFilter('userId', e.target.value)}
                            placeholder="Filter by user..."
                            className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                        />
                    </div>
                    <div>
                        <label className="text-[10px] text-zinc-400 mb-1 block">Session ID</label>
                        <input
                            type="text"
                            value={search.sessionId || ''}
                            onChange={(e) => setFilter('sessionId', e.target.value)}
                            placeholder="Filter by session..."
                            className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                        />
                    </div>
                    <div>
                        <label className="text-[10px] text-zinc-400 mb-1 block">Thread ID</label>
                        <input
                            type="text"
                            value={search.threadId || ''}
                            onChange={(e) => setFilter('threadId', e.target.value)}
                            placeholder="Filter by thread..."
                            className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                        />
                    </div>
                    <div>
                        <label className="text-[10px] text-zinc-400 mb-1 block">Environment</label>
                        <input
                            type="text"
                            value={search.environment || ''}
                            onChange={(e) => setFilter('environment', e.target.value)}
                            placeholder="e.g., production"
                            className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                        />
                    </div>
                    <div>
                        <label className="text-[10px] text-zinc-400 mb-1 block">Tags</label>
                        <TagsChipInput
                            value={search.tags || ''}
                            onChange={(next) => setFilter('tags', next)}
                        />
                    </div>
                    <div className="col-span-2">
                        <label className="text-[10px] text-zinc-400 mb-1 block">
                            Metadata <span className="text-zinc-500">(key=value, all must match)</span>
                        </label>
                        <TagsChipInput
                            value={search.metadata || ''}
                            onChange={(next) => setFilter('metadata', next)}
                        />
                    </div>
                    <div>
                        <label className="text-[10px] text-zinc-400 mb-1 block">Min Cost ($)</label>
                        <input
                            type="number"
                            step="any"
                            value={search.minCost || ''}
                            onChange={(e) => setFilter('minCost', e.target.value)}
                            placeholder="0.00"
                            className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                        />
                    </div>
                    <div>
                        <label className="text-[10px] text-zinc-400 mb-1 block">Max Cost ($)</label>
                        <input
                            type="number"
                            step="any"
                            value={search.maxCost || ''}
                            onChange={(e) => setFilter('maxCost', e.target.value)}
                            placeholder="10.00"
                            className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                        />
                    </div>
                    <div>
                        <label className="text-[10px] text-zinc-400 mb-1 block">Duration (ms)</label>
                        <div className="flex gap-1">
                            <input
                                type="number"
                                step="any"
                                value={search.minDuration || ''}
                                onChange={(e) => setFilter('minDuration', e.target.value)}
                                placeholder="Min"
                                className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                            />
                            <input
                                type="number"
                                step="any"
                                value={search.maxDuration || ''}
                                onChange={(e) => setFilter('maxDuration', e.target.value)}
                                placeholder="Max"
                                className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1.5 border border-brand-main-500 focus:border-brand-secondary-500 outline-none"
                            />
                        </div>
                    </div>
                </div>
            )}
        </div>
    )
}

function TagsChipInput({ value, onChange }: { value: string; onChange: (v: string) => void }) {
    const tags = value ? value.split(',').map((t) => t.trim()).filter(Boolean) : []
    const [draft, setDraft] = useState('')

    const commitDraft = () => {
        const t = draft.trim()
        if (!t) return
        if (tags.includes(t)) {
            setDraft('')
            return
        }
        onChange([...tags, t].join(','))
        setDraft('')
    }

    const removeTag = (tag: string) => {
        const next = tags.filter((t) => t !== tag)
        onChange(next.join(','))
    }

    return (
        <div className="w-full bg-brand-main-700 text-xs text-zinc-200 rounded px-2 py-1 border border-brand-main-500 focus-within:border-brand-secondary-500 flex flex-wrap items-center gap-1 min-h-[28px]">
            {tags.map((tag) => (
                <span
                    key={tag}
                    className="inline-flex items-center gap-1 bg-brand-secondary-500/15 border border-brand-secondary-500/30 text-brand-secondary-300 rounded px-1.5 py-0.5 text-[10px]"
                >
                    {tag}
                    <button
                        type="button"
                        onClick={() => removeTag(tag)}
                        className="text-brand-secondary-300/60 hover:text-brand-secondary-200"
                        aria-label={`Remove ${tag}`}
                    >
                        <X className="h-2.5 w-2.5" />
                    </button>
                </span>
            ))}
            <input
                type="text"
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ',') {
                        e.preventDefault()
                        commitDraft()
                    } else if (e.key === 'Backspace' && !draft && tags.length > 0) {
                        e.preventDefault()
                        removeTag(tags[tags.length - 1])
                    }
                }}
                onBlur={commitDraft}
                placeholder={tags.length === 0 ? 'Add tag…' : ''}
                className="flex-1 min-w-[60px] bg-transparent outline-none text-zinc-200 placeholder:text-zinc-500"
            />
        </div>
    )
}
