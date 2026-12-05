/**
 * Everything about one request log, opened by clicking its line. Read top
 * down: what ran and how it ended, the headline numbers, the error if there
 * was one, then the conversation, the timing, the attempts and functions,
 * and the identifiers. Responses render as markdown, with the raw text a
 * toggle away. ↑/↓ or J/K step through the list.
 */
import { SlidingMark } from '@/components/layout/shell/sliding-tabs'
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { useNavigate } from '@tanstack/react-router'
import dayjs from 'dayjs'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { ArrowUpRight, Check, ChevronDown, ChevronRight, ChevronUp, CircleCheck, CircleX, Clock, Copy, X } from 'lucide-react'
import { type RequestLog, type FunctionExecution } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { capitalize } from '@everstack/utils/functions/capitalize'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { JsonViewer } from '@/ui/json-viewer'
import { ProviderDisplay } from '../providers/provider-icon'
import { MARKDOWN_COMPONENTS } from '../traces/markdown-code'
import { QUIET_ICON_BUTTON } from '../traces/saved-views'

const { Sheet, SheetContent, SheetTitle, SheetDescription, Button, Collapsible, CollapsibleTrigger, CollapsibleContent, Tooltip, TooltipProvider } = ui

const REMARK_PLUGINS = [remarkGfm]

const num = (v: number | bigint | undefined) => (typeof v === 'bigint' ? safeBigIntToNumber(v) : Number(v ?? 0))

function tryParseJson(str: string): Record<string, unknown> | null {
	try {
		const parsed = JSON.parse(str)
		return typeof parsed === 'object' && parsed !== null ? (parsed as Record<string, unknown>) : null
	} catch {
		return null
	}
}

function seconds(ms: number) {
	if (ms < 1000) return `${Math.round(ms)}ms`
	return `${(ms / 1000).toFixed(ms < 10_000 ? 2 : 1)}s`
}

function bytes(n: number) {
	if (n < 1024) return `${n} B`
	if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
	return `${(n / 1024 / 1024).toFixed(1)} MB`
}

function typeLabel(log: RequestLog) {
	const t = log.commandType
	if (t === 'ChatCompletion' || t === 'ChatStreaming') return log.stream || t === 'ChatStreaming' ? 'Chat stream' : 'Chat'
	if (t === 'Embeddings' || t === 'ProcessEmbedding') return 'Embeddings'
	return t || 'Request'
}

const PROVIDER_NAMES: Record<string, string> = {
	openai: 'OpenAI',
	'azure-openai': 'Azure OpenAI',
	azure: 'Azure',
	xai: 'xAI',
	deepseek: 'DeepSeek',
	openrouter: 'OpenRouter',
	togetherai: 'Together AI',
	ollama: 'Ollama',
}
const providerName = (p: string) => PROVIDER_NAMES[p.toLowerCase()] ?? capitalize(p)

const isEmbedding = (log: RequestLog) => log.commandType === 'Embeddings' || log.commandType === 'ProcessEmbedding'

/** End of the request: the log's own timestamp. */
function endMs(log: RequestLog) {
	return log.timestamp ? num(log.timestamp.seconds) * 1000 + Math.floor((log.timestamp.nanos ?? 0) / 1e6) : 0
}

/** Start of the request: the first record's time, else end minus latency. */
function startMs(log: RequestLog) {
	const first = log.firstTimestamp ? dayjs(log.firstTimestamp) : null
	if (first?.isValid()) return first.valueOf()
	const end = endMs(log)
	return end ? end - num(log.latencyMs) : 0
}

function CopyButton({ text, label, className }: { text: string; label: string; className?: string }) {
	const [done, setDone] = useState(false)
	return (
		<button
			type='button'
			aria-label={label}
			onClick={async (e) => {
				e.stopPropagation()
				try {
					await navigator.clipboard.writeText(text)
					setDone(true)
					setTimeout(() => setDone(false), 1500)
				} catch {
					// clipboard unavailable outside secure contexts
				}
			}}
			className={cn(QUIET_ICON_BUTTON, 'size-6', className)}
		>
			{done ? <Check className='size-3.5 text-success' /> : <Copy className='size-3.5' />}
		</button>
	)
}

function Section({ title, aside, children }: { title: string; aside?: ReactNode; children: ReactNode }) {
	return (
		<section>
			<h3 className='mb-2.5 flex items-center gap-2 text-xs font-medium text-brand-main-400'>
				{title}
				{aside && <span className='ml-auto font-normal text-brand-main-450'>{aside}</span>}
			</h3>
			{children}
		</section>
	)
}

const BOX = 'overflow-hidden rounded-[10px] shadow-[0_0_0_0.5px_var(--es-edge-strong)]'

/** Long content folds to `max` px with a fade and a "show all" link. */
function Fold({ children, max, more }: { children: ReactNode; max: number; more: string }) {
	const ref = useRef<HTMLDivElement>(null)
	const [tall, setTall] = useState(false)
	const [open, setOpen] = useState(false)
	useLayoutEffect(() => {
		const el = ref.current
		if (el) setTall(el.scrollHeight > max + 24)
	}, [children, max])
	const folded = tall && !open
	return (
		<>
			<div
				ref={ref}
				className={cn('relative', folded && 'overflow-hidden')}
				style={folded ? { maxHeight: max } : undefined}
			>
				{children}
				{folded && (
					<div aria-hidden className='pointer-events-none absolute inset-x-0 bottom-0 h-10 bg-gradient-to-b from-transparent to-[var(--es-sheet-bg)]' />
				)}
			</div>
			{tall && (
				<button
					type='button'
					onClick={() => setOpen(!open)}
					className='px-3 pb-2.5 text-xs text-brand-secondary-300 hover:text-brand-secondary-200'
				>
					{open ? 'Show less' : more}
				</button>
			)}
		</>
	)
}

function Message({
	role,
	meta,
	text,
	markdown,
	tone,
}: {
	role: string
	meta?: string
	text: string
	markdown?: boolean
	tone?: 'partial'
}) {
	const [raw, setRaw] = useState(false)
	const formatRef = useRef<HTMLSpanElement>(null)
	const rendered = markdown && !raw
	return (
		<div className={BOX}>
			<div
				className={cn(
					'flex h-8 items-center gap-2 border-b border-[var(--es-edge)] bg-white/[0.02] pr-1.5 pl-3 text-xs text-brand-main-400 light:bg-black/[0.02]',
					tone === 'partial' && 'text-warning',
				)}
			>
				{role}
				{meta && <span className='text-brand-main-450'>· {meta}</span>}
				<span className='ml-auto flex items-center gap-1'>
					{markdown && (
						<span ref={formatRef} role='group' aria-label='Format' className='relative inline-flex rounded-md bg-[var(--es-control-bg)] p-0.5 text-[11.5px]'>
							<SlidingMark rowRef={formatRef} watch={raw} variant='pill' className='rounded bg-[var(--es-press)]' />
							{(['Rendered', 'Raw'] as const).map((m) => {
								const on = (m === 'Raw') === raw
								return (
									<button
										key={m}
										type='button'
										aria-pressed={on}
										data-tab-on={on || undefined}
										onClick={() => setRaw(m === 'Raw')}
										className={cn(
											'relative rounded px-1.5 py-px transition-colors',
											on ? 'text-brand-main-50' : 'text-brand-main-400 hover:text-brand-main-50',
										)}
									>
										{m}
									</button>
								)
							})}
						</span>
					)}
					<CopyButton text={text} label={`Copy ${role.toLowerCase()}`} />
				</span>
			</div>
			<Fold max={rendered ? 260 : 200} more='Show full text'>
				{rendered ? (
					<div className='prose prose-sm prose-invert max-w-none px-3 pt-2.5 pb-3 text-[13.5px] break-words text-brand-main-200 light:prose-neutral prose-headings:text-brand-main-50 prose-strong:text-brand-main-50 prose-code:before:content-none prose-code:after:content-none prose-code:rounded prose-code:bg-[var(--es-control-bg)] prose-code:px-1 prose-code:py-px prose-code:text-[12px] prose-code:font-normal prose-code:text-brand-main-200 prose-thead:border-[var(--es-edge-strong)] prose-tr:border-[var(--es-edge)] prose-table:my-2 prose-table:text-[12.5px] prose-th:font-medium prose-th:text-brand-main-400 prose-td:py-1.5'>
						<Markdown remarkPlugins={REMARK_PLUGINS} components={MARKDOWN_COMPONENTS}>
							{text}
						</Markdown>
					</div>
				) : (
					<div className='px-3 pt-2.5 pb-3 text-[13.5px] leading-normal break-words whitespace-pre-wrap text-brand-main-200'>
						{text}
					</div>
				)}
			</Fold>
		</div>
	)
}

function Kv({ items }: { items: { label: string; value: ReactNode; warn?: boolean }[] }) {
	return (
		<div className='grid' style={{ gridTemplateColumns: `repeat(${items.length}, minmax(0, 1fr))` }}>
			{items.map((it, i) => (
				<div key={it.label} className={cn('min-w-0', i > 0 && 'border-l border-[var(--es-edge)] pl-3')}>
					<div className='truncate text-[11.5px] text-brand-main-400'>{it.label}</div>
					<div className={cn('mt-0.5 truncate text-[13px] tabular-nums', it.warn ? 'text-warning' : 'text-brand-main-50')}>
						{it.value}
					</div>
				</div>
			))}
		</div>
	)
}

function Timing({ log, attempts }: { log: RequestLog; attempts: number }) {
	const latency = num(log.latencyMs)
	const start = startMs(log)
	const end = endMs(log)
	const m = log.streamingMetrics
	const ttft = m ? num(m.ttftMs) : 0
	const fmt = (ms: number) => (ms ? `${dayjs(ms).format('HH:mm:ss')}.${Math.floor((ms % 1000) / 100)}` : '–')

	if (!log.stream || !m || ttft <= 0) {
		return (
			<Kv
				items={[
					{ label: 'Started', value: start ? dayjs(start).format('MMM D, HH:mm:ss') : '–' },
					{ label: 'Finished', value: end ? dayjs(end).format('MMM D, HH:mm:ss') : '–' },
					{ label: 'Latency', value: seconds(latency) },
				]}
			/>
		)
	}

	const streamMs = num(m.streamDurationMs) > 0 ? num(m.streamDurationMs) : Math.max(0, latency - ttft)
	const total = Math.max(1, ttft + streamMs)
	const waitPct = Math.min(88, Math.max(12, (ttft / total) * 100))
	const failed = log.status === 'error'
	const maxGap = num(m.maxChunkLatencyMs)

	return (
		<>
			<div className='flex h-7 overflow-hidden rounded-[7px] text-xs shadow-[0_0_0_0.5px_var(--es-edge-strong)]'>
				<div
					className='flex min-w-0 items-center bg-[repeating-linear-gradient(-45deg,rgb(255_255_255/0.035)_0_6px,rgb(255_255_255/0.065)_6px_12px)] px-2.5 text-brand-main-200 light:bg-[repeating-linear-gradient(-45deg,rgb(0_0_0/0.03)_0_6px,rgb(0_0_0/0.06)_6px_12px)]'
					style={{ width: `${waitPct}%` }}
				>
					<span className='truncate'>
						{attempts > 1 ? `Before first token, across ${attempts} attempts` : 'Waiting for first token'} · {seconds(ttft)}
					</span>
				</div>
				<div
					className={cn(
						'flex min-w-0 flex-1 items-center bg-brand-secondary-500/35 px-2.5 text-brand-main-50 shadow-[inset_1.5px_0_0_var(--color-brand-secondary-200)]',
						failed && 'bg-gradient-to-r from-brand-secondary-500/35 to-danger-surface',
					)}
				>
					<span className='truncate'>Streaming · {seconds(streamMs)}</span>
				</div>
			</div>
			<div className='mt-1.5 flex justify-between text-[11.5px] text-brand-main-450 tabular-nums'>
				<span>{fmt(start)}</span>
				<span>first token +{seconds(ttft)}</span>
				<span>{fmt(end)}</span>
			</div>
			<div className='mt-3'>
				<Kv
					items={[
						{ label: 'Time to first token', value: seconds(ttft) },
						{ label: 'Chunks', value: m.chunkCount ? m.chunkCount.toLocaleString() : '–' },
						{ label: 'Avg gap between chunks', value: m.avgChunkLatencyMs > 0 ? `${m.avgChunkLatencyMs.toFixed(1)}ms` : '–' },
						{ label: 'Longest gap', value: maxGap > 0 ? `${maxGap}ms` : '–', warn: maxGap > 500 },
					]}
				/>
			</div>
		</>
	)
}

function Attempts({ log }: { log: RequestLog }) {
	const models = log.attemptedModels
	return (
		<ol className='flex flex-col'>
			{models.map((model, i) => {
				const last = i === models.length - 1
				const failed = !last || log.status === 'error'
				const outcome = !last
					? models[i + 1] === model
						? 'failed, retried'
						: 'failed, fell back'
					: log.status === 'success'
						? 'served'
						: log.status === 'error'
							? log.streamingMetrics?.partialResponseOnError
								? 'failed mid-stream'
								: 'failed'
							: 'in progress'
				return (
					<li key={`${model}-${i}`} className='relative flex h-[34px] items-center gap-2.5 text-[13px]'>
						{i > 0 && <span aria-hidden className='absolute -top-[7px] left-[9.5px] h-3.5 w-px bg-[var(--es-edge-strong)]' />}
						<span
							className={cn(
								'relative grid size-5 place-items-center rounded-full text-[11px] tabular-nums',
								failed ? 'bg-danger-surface text-danger' : 'bg-success-surface text-success',
							)}
						>
							{i + 1}
						</span>
						<span
							className={cn(
								'min-w-0 truncate font-mono text-[12.5px]',
								last ? 'text-brand-main-50' : 'text-brand-main-400 line-through decoration-danger-solid/50',
							)}
						>
							{model}
						</span>
						<span className={cn('ml-auto shrink-0 text-xs', last && failed ? 'text-danger' : 'text-brand-main-450')}>{outcome}</span>
					</li>
				)
			})}
		</ol>
	)
}

function Output({ label, text, tone }: { label: string; text: string; tone?: 'warn' }) {
	const json = tryParseJson(text)
	return (
		<div>
			<div className={cn('mb-1 text-xs', tone === 'warn' ? 'text-warning' : 'text-brand-main-400')}>{label}</div>
			{json ? (
				<div className='max-h-48 overflow-auto rounded-md bg-[var(--es-control-bg)] p-2 scrollbar-macos'>
					<JsonViewer data={json} collapsed={false} showControls={true} />
				</div>
			) : (
				<pre
					className={cn(
						'max-h-32 overflow-auto rounded-md px-2.5 py-2 font-mono text-xs whitespace-pre-wrap scrollbar-macos',
						tone === 'warn' ? 'bg-warning-surface text-warning' : 'bg-[var(--es-control-bg)] text-brand-main-200',
					)}
				>
					{text}
				</pre>
			)}
		</div>
	)
}

function Functions({ items }: { items: FunctionExecution[] }) {
	return (
		<div className={BOX}>
			{items.map((exec, i) => (
				<Collapsible key={i} defaultOpen={!exec.success && !!exec.error} className='group/fn not-first:border-t not-first:border-[var(--es-edge)]'>
					<CollapsibleTrigger className='flex h-10 w-full items-center gap-2.5 pr-3 pl-3 text-left text-[13px] hover:bg-[var(--es-hover)]'>
						<ChevronRight className='size-3.5 shrink-0 text-brand-main-450 transition-transform group-data-[state=open]/fn:rotate-90' />
						<span aria-hidden className={cn('size-[7px] shrink-0 rounded-full', exec.success ? 'bg-success-solid' : 'bg-danger-solid')} />
						<span className='min-w-0 truncate font-mono text-[12.5px] text-brand-main-50'>{exec.functionName || exec.functionId}</span>
						<span className='ml-auto flex shrink-0 items-center gap-3 text-xs text-brand-main-400 tabular-nums'>
							{exec.runtime && <span>{exec.runtime}</span>}
							{exec.executionMode && <span>{exec.executionMode}</span>}
							<span>{num(exec.durationMs)}ms</span>
						</span>
					</CollapsibleTrigger>
					<CollapsibleContent>
						<div className='flex flex-col gap-3 border-t border-[var(--es-edge)] px-3 pt-2.5 pb-3'>
							{exec.backend && <div className='text-xs text-brand-main-400'>Backend: {exec.backend}</div>}
							{exec.error && (
								<div>
									<div className='mb-1 text-xs text-brand-main-400'>Error · {exec.errorType || 'runtime'}</div>
									<pre className='max-h-24 overflow-auto rounded-md bg-danger-surface px-2.5 py-2 font-mono text-xs whitespace-pre-wrap text-danger scrollbar-macos'>
										{exec.error}
									</pre>
								</div>
							)}
							{exec.stdout && <Output label='Output' text={exec.stdout} />}
							{exec.stderr && <Output label='Stderr' text={exec.stderr} tone='warn' />}
							{!exec.error && !exec.stdout && !exec.stderr && <div className='text-xs text-brand-main-450'>No output.</div>}
						</div>
					</CollapsibleContent>
				</Collapsible>
			))}
		</div>
	)
}

function Details({ log }: { log: RequestLog }) {
	const rows: { label: string; value: string; mono?: boolean; tone?: string }[] = []
	if (log.severity)
		rows.push({
			label: 'Severity',
			value: log.severity,
			tone: log.severity === 'error' ? 'text-danger' : log.severity === 'warn' ? 'text-warning' : undefined,
		})
	if (log.traceId) rows.push({ label: 'Trace ID', value: log.traceId, mono: true })
	if (log.spanId) rows.push({ label: 'Span ID', value: log.spanId, mono: true })
	if (log.tenantId) rows.push({ label: 'Tenant ID', value: log.tenantId, mono: true })
	if (rows.length === 0) return null
	return (
		<Section title='Details'>
			<div className={BOX}>
				{rows.map((r) => (
					<div
						key={r.label}
						className='group/id grid h-[34px] grid-cols-[120px_minmax(0,1fr)_28px] items-center pr-1.5 pl-3 text-[12.5px] not-first:border-t not-first:border-[var(--es-edge)] hover:bg-white/[0.03]'
					>
						<span className='text-brand-main-400'>{r.label}</span>
						<span className={cn('truncate', r.mono ? 'font-mono text-xs text-brand-main-200' : 'text-brand-main-50', r.tone)}>{r.value}</span>
						{r.mono ? (
							<CopyButton
								text={r.value}
								label={`Copy ${r.label}`}
								className='opacity-0 group-hover/id:opacity-100 focus-visible:opacity-100'
							/>
						) : (
							<span />
						)}
					</div>
				))}
			</div>
		</Section>
	)
}

interface LogDetailSheetProps {
	log: RequestLog | null
	open: boolean
	onClose: () => void
	onPrevious: () => void
	onNext: () => void
	canGoPrevious: boolean
	canGoNext: boolean
}

export function LogDetailSheet({ log, open, onClose, onPrevious, onNext, canGoPrevious, canGoNext }: LogDetailSheetProps) {
	const navigate = useNavigate()

	const viewTrace = () => {
		if (!log) return
		if (log.traceId) {
			navigate({ to: '/observability/traces', search: { live: 'false', trace: log.traceId } as never })
			return
		}
		if (log.correlationId) {
			const buffer = 5 * 60 * 1000
			navigate({
				to: '/observability/traces',
				search: {
					live: 'false',
					range: 'custom',
					from: new Date((startMs(log) || Date.now()) - buffer).toISOString(),
					to: new Date((endMs(log) || Date.now()) + buffer).toISOString(),
					correlationId: log.correlationId,
				} as never,
			})
		}
	}

	return (
		<Sheet open={open} onOpenChange={(o) => !o && onClose()}>
			<SheetContent
				side='right'
				// Don't land on (and tooltip) the first button; keys still work.
				onOpenAutoFocus={(e) => e.preventDefault()}
				className='w-full gap-0 border-l-0 bg-[var(--es-sheet-bg)] p-0 [--es-sheet-bg:var(--color-brand-main-900)] shadow-[-0.5px_0_0_var(--es-edge-strong),-24px_0_60px_-20px_rgb(0_0_0/0.6)] sm:max-w-[760px] light:[--es-sheet-bg:var(--color-brand-main-950)]'
			>
				<TooltipProvider>
					<div className='flex h-12 shrink-0 items-center gap-1.5 border-b border-[var(--es-edge)] pr-3 pl-3.5'>
						<Tooltip content='Previous log'>
							<Button variant='outline' size='icon' className='size-7' disabled={!canGoPrevious} onClick={onPrevious} aria-label='Previous log'>
								<ChevronUp className='size-4' />
							</Button>
						</Tooltip>
						<Tooltip content='Next log'>
							<Button variant='outline' size='icon' className='size-7' disabled={!canGoNext} onClick={onNext} aria-label='Next log'>
								<ChevronDown className='size-4' />
							</Button>
						</Tooltip>
						<span className='ml-1.5 hidden items-center gap-1 text-[11.5px] text-brand-main-450 sm:flex'>
							<kbd className='grid h-[17px] place-items-center rounded px-1 font-mono text-[10.5px] shadow-[0_0_0_0.5px_var(--es-edge-strong)]'>J</kbd>
							<kbd className='grid h-[17px] place-items-center rounded px-1 font-mono text-[10.5px] shadow-[0_0_0_0.5px_var(--es-edge-strong)]'>K</kbd>
							to move
						</span>
						<span className='flex-1' />
						{log && (log.traceId || log.correlationId) && (
							<Button variant='outline' size='sm' className='h-7 gap-1 text-[12.5px]' onClick={viewTrace}>
								Open trace
								<ArrowUpRight className='size-3.5' />
							</Button>
						)}
						<button type='button' aria-label='Close' onClick={onClose} className={QUIET_ICON_BUTTON}>
							<X className='size-4' />
						</button>
					</div>

					{log ? (
						<LogBody key={log.correlationId} log={log} />
					) : (
						<SheetTitle className='sr-only'>Log details</SheetTitle>
					)}
				</TooltipProvider>
			</SheetContent>
		</Sheet>
	)
}

function LogBody({ log }: { log: RequestLog }) {
	const status = log.status === 'success' ? 'success' : log.status === 'error' ? 'error' : 'pending'
	const model = log.servedModel || log.model || 'Unknown model'
	const attempts = log.attemptedModels ?? []
	const attemptCount = Math.max(log.attemptCount || 0, attempts.length)
	const m = log.streamingMetrics
	const tps = log.stream && m ? m.tokensPerSecond : 0
	const response = log.responseText?.trim() ?? ''
	const request = log.requestText?.trim() ?? ''
	const partial = m?.partialResponseOnError?.trim() ?? ''
	const isError = status === 'error'
	const start = startMs(log)
	const end = endMs(log)
	const embed = isEmbedding(log)

	const stats: { label: string; value: ReactNode }[] = [
		{ label: 'Latency', value: seconds(num(log.latencyMs)) },
		{ label: 'Cost', value: `$${log.cost.toFixed(4)}` },
	]
	if (num(log.totalTokens) > 0)
		stats.push({
			label: 'Tokens',
			value: (
				<>
					{num(log.totalTokens).toLocaleString()}{' '}
					<small className='text-xs font-normal text-brand-main-400'>
						{num(log.promptTokens).toLocaleString()} in · {num(log.completionTokens).toLocaleString()} out
					</small>
				</>
			),
		})
	if (attempts.length > 1)
		stats.push({
			label: 'Attempts',
			value: (
				<>
					{attemptCount}{' '}
					<small className='text-xs font-normal text-brand-main-400'>
						{new Set(attempts).size} {new Set(attempts).size === 1 ? 'model' : 'models'}
					</small>
				</>
			),
		})
	else if (tps > 0)
		stats.push({
			label: 'Speed',
			value: (
				<>
					{tps < 100 ? tps.toFixed(1) : Math.round(tps)} <small className='text-xs font-normal text-brand-main-400'>tok/s</small>
				</>
			),
		})

	return (
		<div className='flex-1 overflow-y-auto scrollbar-macos'>
			<div className='flex flex-col gap-[22px] px-6 pt-5 pb-7'>
				<header>
					<div className='flex min-w-0 items-center gap-2.5'>
						<span
							className={cn(
								'inline-flex h-[22px] shrink-0 items-center gap-1.5 rounded-md pr-2 pl-1.5 text-xs font-medium',
								status === 'success' && 'bg-success-surface text-success',
								status === 'error' && 'bg-danger-surface text-danger',
								status === 'pending' && 'bg-warning-surface text-warning',
							)}
						>
							{status === 'success' ? <CircleCheck className='size-3.5' /> : status === 'error' ? <CircleX className='size-3.5' /> : <Clock className='size-3.5' />}
							{status === 'success' ? 'Success' : status === 'error' ? 'Error' : 'Pending'}
						</span>
						<SheetTitle className='min-w-0 truncate text-lg font-semibold tracking-tight text-brand-main-50'>{model}</SheetTitle>
						{log.provider && (
							<span className='flex shrink-0 items-center gap-1.5 text-[13px] text-brand-main-400'>
								<ProviderDisplay providerName={log.provider} isActive={false} useImage={true} size='sm' />
								{providerName(log.provider)}
							</span>
						)}
						{log.fallbackOccurred && (
							<span className='shrink-0 rounded-md bg-warning-surface px-1.5 py-0.5 text-xs font-medium text-warning'>fallback</span>
						)}
					</div>
					<SheetDescription asChild>
						<div className='mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-[12.5px] text-brand-main-400 tabular-nums'>
							<span>{typeLabel(log)}</span>
							{(start || end) && (
								<>
									<span aria-hidden className='size-[3px] rounded-full bg-brand-main-450' />
									<span>
										{dayjs(start || end).format('MMM D, HH:mm:ss')}
										{start && end && end - start >= 1000 && ` → ${dayjs(end).format(dayjs(end).isSame(start, 'day') ? 'HH:mm:ss' : 'MMM D, HH:mm:ss')}`}
									</span>
								</>
							)}
							{log.correlationId && (
								<>
									<span aria-hidden className='size-[3px] rounded-full bg-brand-main-450' />
									<span className='flex min-w-0 items-center gap-0.5 font-mono text-[11.5px]'>
										<span className='truncate'>{log.correlationId}</span>
										<CopyButton text={log.correlationId} label='Copy correlation ID' className='size-5' />
									</span>
								</>
							)}
						</div>
					</SheetDescription>
				</header>

				<div className={cn(BOX, 'grid')} style={{ gridTemplateColumns: `repeat(${stats.length}, minmax(0, 1fr))` }}>
					{stats.map((s, i) => (
						<div key={s.label} className={cn('min-w-0 px-3.5 py-2.5', i > 0 && 'border-l border-[var(--es-edge)]')}>
							<div className='text-[11.5px] text-brand-main-400'>{s.label}</div>
							<div className='mt-0.5 truncate text-[15px] font-medium text-brand-main-50 tabular-nums'>{s.value}</div>
						</div>
					))}
				</div>

				{isError && response && (
					<div className='overflow-hidden rounded-[10px] shadow-[0_0_0_0.5px_color-mix(in_srgb,var(--color-danger-solid)_45%,transparent)]'>
						<div className='flex h-8 items-center gap-1.5 bg-danger-surface pr-1.5 pl-3 text-xs text-danger'>
							<CircleX className='size-3.5' />
							Error
							<span className='ml-auto'>
								<CopyButton text={response} label='Copy error' className='text-danger hover:text-danger' />
							</span>
						</div>
						<Fold max={160} more='Show full error'>
							<div className='px-3 pt-2.5 pb-3 font-mono text-[12.5px] leading-normal break-words whitespace-pre-wrap text-danger'>{response}</div>
						</Fold>
					</div>
				)}

				{attempts.length > 1 && (
					<Section title='Attempts' aside={log.requestedModel ? `requested ${log.requestedModel}` : undefined}>
						<Attempts log={log} />
					</Section>
				)}

				{(request || (!isError && response) || partial) && (
					<Section title={embed ? 'Input and output' : 'Conversation'}>
						<div className='flex flex-col gap-2'>
							{request && <Message role={embed ? 'Input' : 'User'} text={request} />}
							{!isError && response && (
								<Message
									role={embed ? 'Output' : 'Assistant'}
									meta={num(log.completionTokens) > 0 ? `${num(log.completionTokens).toLocaleString()} tokens` : undefined}
									text={response}
									markdown={!embed}
								/>
							)}
							{isError && partial && <Message role='Partial response before the error' text={partial} tone='partial' markdown />}
						</div>
					</Section>
				)}

				<Section title='Timing'>
					<Timing log={log} attempts={attempts.length} />
				</Section>

				{log.functionExecutions?.length > 0 && (
					<Section title='Functions'>
						<Functions items={log.functionExecutions} />
					</Section>
				)}

				<Details log={log} />

				{log.payload && (
					<Collapsible className='group/raw overflow-hidden rounded-[10px] shadow-[0_0_0_0.5px_var(--es-edge-strong)]'>
						<CollapsibleTrigger className='flex h-[38px] w-full items-center gap-2 px-3 text-left text-[13px] text-brand-main-200 hover:bg-[var(--es-hover)]'>
							<ChevronRight className='size-3.5 text-brand-main-450 transition-transform group-data-[state=open]/raw:rotate-90' />
							Raw payload
							<span className='ml-auto text-xs text-brand-main-450'>
								{tryParseJson(log.payload) ? 'JSON · ' : ''}
								{bytes(new Blob([log.payload]).size)}
							</span>
						</CollapsibleTrigger>
						<CollapsibleContent>
							<div className='max-h-80 overflow-auto border-t border-[var(--es-edge)] p-2.5 scrollbar-macos'>
								{(() => {
									const parsed = tryParseJson(log.payload)
									return parsed ? (
										<JsonViewer data={parsed} collapsed={true} showControls={true} />
									) : (
										<pre className='font-mono text-xs whitespace-pre-wrap text-brand-main-200'>{log.payload}</pre>
									)
								})()}
							</div>
						</CollapsibleContent>
					</Collapsible>
				)}
			</div>
		</div>
	)
}
