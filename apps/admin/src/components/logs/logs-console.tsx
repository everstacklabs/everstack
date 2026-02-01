import { type RequestLog, type FunctionExecution } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { Iconify, Loader2, ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { useState, useRef, useEffect } from 'react'
import { cn } from '@everstack/utils/functions/cn'
import { Check, ExternalLink } from 'lucide-react'
import { NavigationButtons } from '../common/navigation-buttons'
import { Route } from '@/routes/observability/logs'
import { useKeyboardKeys } from '@/hooks/use-keyboard-key'
import { useNavigate } from '@tanstack/react-router'
import { useVirtualizer } from '@tanstack/react-virtual'
import {
	safeBigIntToNumber,
	formatTimeHHMMSS,
	truncateText,
	formatLatencyCompact,
	formatTokenBreakdown,
	formatCostCompact,
	getStatusIcon,
} from '@/utils/trace-formatters'
import { ProviderDisplay } from '../providers/provider-icon'
import dayjs from 'dayjs'
import { ChatType, getChatTypeLabel } from '@/lib/chat-type'
import { capitalize } from '@everstack/utils/functions/capitalize'
import { JsonViewer } from '@/ui/json-viewer'

// Try to parse JSON from a string, returns null if not valid JSON
function tryParseJson(str: string): Record<string, unknown> | null {
	try {
		const parsed = JSON.parse(str)
		if (typeof parsed === 'object' && parsed !== null) {
			return parsed as Record<string, unknown>
		}
		return null
	} catch {
		return null
	}
}

const { Sheet, SheetHeader, SheetBody, SheetContent, SheetTitle, Badge, Button, Tooltip, TooltipProvider, Collapsible, CollapsibleTrigger, CollapsibleContent } = ui

// Format cost in USD
function formatCost(cost: number): string {
	return `$${cost.toFixed(4)}`
}

// Format tokens with comma separators
function formatTokens(tokens: number | bigint): string {
	const num = typeof tokens === 'bigint' ? safeBigIntToNumber(tokens) : tokens
	return num.toLocaleString()
}

// Format latency for detail sheet
function formatLatency(ms: number | bigint): string {
	const num = typeof ms === 'bigint' ? safeBigIntToNumber(ms) : ms
	if (num < 1000) return `${num}ms`
	return `${(num / 1000).toFixed(2)}s`
}

// Format streaming metrics for display
function formatTtft(ttftMs: bigint | number): string {
	const num = typeof ttftMs === 'bigint' ? safeBigIntToNumber(ttftMs) : ttftMs
	if (num < 1000) return `${num}ms`
	return `${(num / 1000).toFixed(1)}s`
}

function formatTokensPerSec(tps: number): string {
	if (tps === 0) return '-'
	if (tps < 1) return `${tps.toFixed(2)} t/s`
	if (tps < 100) return `${tps.toFixed(1)} t/s`
	return `${Math.round(tps)} t/s`
}

interface LogLineProps {
	log: RequestLog
	isSelected: boolean
	onClick: () => void
	rowRef: (el: HTMLDivElement | null) => void
	onHover: (event: React.MouseEvent<HTMLDivElement>) => void
	onHoverEnd: () => void
}

const LogLine = ({ log, isSelected, onClick, rowRef, onHover, onHoverEnd }: LogLineProps) => {
	const timestamp = formatTimeHHMMSS(log.timestamp)
	const provider = capitalize(log.provider) || 'N/A'
	const commandType = log.commandType || 'N/A'
	const model = truncateText(log.servedModel || log.model || 'N/A', 28)
	const latency = log.status === 'error' ? 'ERR' : formatLatencyCompact(log.latencyMs)
	const tokenBreakdown = formatTokenBreakdown(log.promptTokens, log.completionTokens)
	const cost = formatCostCompact(log.cost)
	const status = getStatusIcon(log.status)
	const statusColor = log.status === 'success' ? 'text-emerald-400' : log.status === 'error' ? 'text-rose-400' : 'text-yellow-400'
	const correlationId = truncateText(log.correlationId, 8)
	const preview = truncateText(log.requestText || log.responseText || '', 35)

	// Streaming metrics
	const hasStreamingMetrics = log.stream && log.streamingMetrics && (safeBigIntToNumber(log.streamingMetrics.ttftMs) > 0 || log.streamingMetrics.chunkCount > 0)
	const ttft = hasStreamingMetrics ? formatTtft(log.streamingMetrics!.ttftMs) : null
	const tokensPerSec = hasStreamingMetrics ? formatTokensPerSec(log.streamingMetrics!.tokensPerSecond) : null

	// Get command type label
	const getCommandTypeLabel = (type: string): string => {
		const labels: Record<string, string> = {
			'ChatCompletion': 'CHAT',
			'ChatStreaming': 'CHAT STREAM',
			'Embeddings': 'EMBED',
			'ProcessEmbedding': 'EMBED',
			'Completion': 'COMP',
		}
		return labels[type] || type.substring(0, 5).toUpperCase()
	}

	return (
		<div
			ref={rowRef}
			className={cn(
				'text-sm px-4 py-1 pb-2 cursor-pointer hover:bg-brand-main-800/50 transition-colors border-b border-white/5 flex items-center w-full',
				isSelected && 'bg-brand-secondary-500/20'
			)}
			onClick={onClick}
			onMouseEnter={onHover}
			onMouseLeave={onHoverEnd}
		>
			<span className='text-brand-main-100 text-xs flex-shrink-0'>{timestamp}</span>
			<span className={cn(statusColor, 'ml-4 font-semibold text-xs flex-shrink-0')}>{status}</span>
			<Badge variant='secondary' className='ml-4 text-[10px] px-1 py-[2px] flex-shrink-0'>
				{getCommandTypeLabel(commandType)}
			</Badge>
			{log.fallbackOccurred && <Badge variant='warning' className='ml-4 text-[10px] px-1 py-[2px] flex-shrink-0'>FALLBACK</Badge>}
			<span className='ml-4 inline-flex items-center bg-brand-main-800/50 border border-brand-main-500 rounded px-1 py-[2px] gap-2 flex-shrink-0' style={{ minWidth: '65px' }}>
				<span className='size-4 flex items-center justify-center'>
					<ProviderDisplay isActive={log.status === 'success'} providerName={log.provider || 'N/A'} />
				</span>
				<span className='text-brand-main-100 text-xs'>{provider}</span>
			</span>
			<span className='text-brand-main-100 ml-4 text-xs inline-block flex-shrink-0'>{model}</span>
			<span className='text-brand-main-100 ml-4 inline-block text-right text-xs flex-shrink-0'>{latency}</span>
			<span className='text-brand-main-100 ml-4 inline-block text-right text-xs flex-shrink-0'>{tokenBreakdown}</span>
			<span className='text-brand-main-100 ml-4 inline-block text-right text-xs flex-shrink-0'>{cost}</span>
			{/* Streaming performance indicators */}
			{hasStreamingMetrics && (
				<>
					<span className='text-brand-main-100 ml-4 text-xs flex-shrink-0' title='Time to first token'>{ttft} TTFT</span>
					<span className='text-brand-main-100 ml-2 text-xs flex-shrink-0' title='Tokens per second'>{tokensPerSec}</span>
				</>
			)}
			<span className='text-brand-main-100 ml-4 text-xs flex-shrink-0' style={{ minWidth: '65px' }}>{correlationId}</span>
			{preview && <span className='text-brand-main-100 ml-4 italic text-xs flex-shrink-0'>"{preview}"</span>}
		</div>
	)
}

export const LogsConsole = ({
	pageLogs,
	isLoading,
	selectedLogId: selectedLogIdProp,
	hasInstanceData,
	isLiveMode,
	fetchNextPage,
	isFetchingMore,
}: {
	pageLogs: RequestLog[]
	isLoading?: boolean
	isLiveMode?: boolean
	selectedLogId?: string
	hasInstanceData?: boolean
	fetchNextPage?: () => void
	hasMore?: boolean
	isFetchingMore?: boolean
}) => {
	const navigate = Route.useNavigate()
	const navigateToTraces = useNavigate()
	const selectedLogId = selectedLogIdProp || null
	const isExpanded = !!selectedLogId
	const [isCopied, setIsCopied] = useState(false)
	const [hoveredLog, setHoveredLog] = useState<RequestLog | null>(null)
	const [tooltipPosition, setTooltipPosition] = useState({ top: 0, left: 0 })

	// Refs for virtualization and scrolling
	const parentRef = useRef<HTMLDivElement>(null)
	const rowRefs = useRef<Map<string, HTMLDivElement | null>>(new Map())

	// Find the current log from pageLogs
	const currentLog = selectedLogId
		? pageLogs.find(log => log.correlationId === selectedLogId) ?? null
		: null

	// Navigation helpers
	const currentIndex = selectedLogId
		? pageLogs.findIndex(log => log.correlationId === selectedLogId)
		: -1

	const canGoPrevious = currentIndex > 0
	const canGoNext = currentIndex >= 0 && currentIndex < pageLogs.length - 1

	const handlePrevious = () => {
		if (canGoPrevious) {
			navigate({
				search: (prev) => ({
					...prev,
					log: pageLogs[currentIndex - 1].correlationId
				})
			})
		}
	}

	const handleNext = () => {
		if (canGoNext) {
			navigate({
				search: (prev) => ({
					...prev,
					log: pageLogs[currentIndex + 1].correlationId
				})
			})
		}
	}

	const handleSheetClose = () => {
		navigate({
			search: (prev) => ({
				...prev,
				log: undefined
			})
		})
	}

	const handleRowClick = (log: RequestLog) => {
		navigate({
			search: (prev) => ({
				...prev,
				log: log.correlationId
			})
		})
	}

	const handleCopy = async (text: string) => {
		await copyToClipboard(text)
		toast.success(`Log ID copied to clipboard`)
		setIsCopied(true)
		setTimeout(() => setIsCopied(false), 2000)
	}

	const handleViewTrace = () => {
		if (currentLog?.correlationId) {
			const logStart = currentLog.firstTimestamp
				? new Date(currentLog.firstTimestamp)
				: currentLog.timestamp
					? new Date((typeof currentLog.timestamp.seconds === 'bigint' ? safeBigIntToNumber(currentLog.timestamp.seconds) : Number(currentLog.timestamp.seconds)) * 1000)
					: new Date()

			const logEnd = currentLog.timestamp
				? new Date((typeof currentLog.timestamp.seconds === 'bigint' ? safeBigIntToNumber(currentLog.timestamp.seconds) : Number(currentLog.timestamp.seconds)) * 1000)
				: new Date()

			const bufferMs = 5 * 60 * 1000
			const from = new Date(logStart.getTime() - bufferMs).toISOString()
			const to = new Date(logEnd.getTime() + bufferMs).toISOString()

			navigateToTraces({
				to: '/observability/traces',
				search: {
					live: 'false',
					range: 'custom',
					from,
					to,
					correlationId: currentLog.correlationId
				}
			})
		}
	}

	// Keyboard navigation
	useKeyboardKeys(
		['ArrowUp', 'ArrowDown'],
		(key) => {
			if (key === 'ArrowUp') {
				handlePrevious()
			} else if (key === 'ArrowDown') {
				handleNext()
			}
		},
		{
			enabled: isExpanded,
			preventDefault: true
		}
	)

	// Scroll selected log into view when it changes
	useEffect(() => {
		if (selectedLogId && rowRefs.current.has(selectedLogId)) {
			const rowElement = rowRefs.current.get(selectedLogId)
			if (rowElement) {
				rowElement.scrollIntoView({
					behavior: 'smooth',
					block: 'nearest',
				})
			}
		}
	}, [selectedLogId])

	// Virtualization setup
	const rowVirtualizer = useVirtualizer({
		count: pageLogs.length,
		getScrollElement: () => parentRef.current,
		estimateSize: () => 41, // Single line height with increased padding
		overscan: 10,
	})

	// Infinite scroll detection
	const virtualItems = rowVirtualizer.getVirtualItems()
	const lastItem = virtualItems[virtualItems.length - 1]

	useEffect(() => {
		if (!lastItem) return
		if (lastItem.index >= pageLogs.length - 1 && fetchNextPage && !isFetchingMore) {
			fetchNextPage()
		}
	}, [lastItem, pageLogs.length, fetchNextPage, isFetchingMore])

	// Update tooltip position when hovering
	const handleLogHover = (log: RequestLog | null, event?: React.MouseEvent<HTMLDivElement>) => {
		if (log && event) {
			const rect = event.currentTarget.getBoundingClientRect()
			const parentRect = parentRef.current?.getBoundingClientRect()
			if (parentRect) {
				// Position the tooltip 320px to the left of the logs area
				// Using fixed positioning to escape overflow-hidden
				let top = rect.top

				// Estimate tooltip height based on content
				// Base height ~300px, can vary based on content
				const estimatedTooltipHeight = 270
				const viewportHeight = window.innerHeight
				const padding = 16 // Bottom padding from viewport edge

				// Check if tooltip would overflow below viewport
				if (top + estimatedTooltipHeight > viewportHeight - padding) {
					// Reposition to stay within viewport
					top = Math.max(padding, viewportHeight - estimatedTooltipHeight - padding)
				}

				setTooltipPosition({
					top,
					left: parentRect.left - 320
				})
			}
		}
		setHoveredLog(log)
	}

	return (
		<div className='flex-1 flex flex-col overflow-hidden'>
			{/* Empty state or log lines */}
			{pageLogs.length === 0 ? (
				<div className='flex-1 flex items-center justify-center'>
					{hasInstanceData === false && pageLogs.length === 0 && !isLoading ? (
						<div className='flex flex-col items-center justify-center h-full space-y-3 text-center px-4'>
							<Iconify.Icon icon="tabler:database-off" className='size-12 text-brand-main-100' />
							<div className='space-y-1'>
								<div className='text-brand-main-100 font-semibold'>Welcome to Everstack Logs</div>
								<div className='text-brand-main-100 text-xs max-w-md'>
									Start sending requests through your gateway to see logs appear here in real-time.
								</div>
							</div>
						</div>
					) : pageLogs.length === 0 ? (
						isLiveMode ? (
							!isLoading ? (
								<div className='flex items-center justify-center h-full space-x-2'>
									<Loader2 className='w-4 h-4 animate-spin text-brand-main-100' />
									<span className='text-brand-main-100 text-sm'>Listening for logs...</span>
								</div>
							) : (
								<div className='flex items-center justify-center h-full space-x-2'>
									<Loader2 className='w-4 h-4 animate-spin text-brand-main-300' />
									<span className='text-brand-main-100 text-sm'>Loading logs...</span>
								</div>
							)
						) : (
							isLoading ? (
								<div className='flex items-center justify-center h-full space-x-2'>
									<Loader2 className='w-4 h-4 animate-spin text-brand-main-300' />
									<span className='text-brand-main-100 text-sm'>Loading logs...</span>
								</div>
							) : (
								<div className='flex items-center justify-center h-full space-x-2'>
									<span className='text-brand-main-300'>No logs found for this time range.</span>
								</div>
							)
						)
					) : null}
				</div>
			) : (
				<div className='relative flex flex-1 overflow-hidden'>
					{/* Tooltip panel - positioned fixed to escape overflow-hidden */}
					{hoveredLog && (
						<div
							className='fixed w-[280px] transition-all duration-100 z-50'
							style={{ top: `${tooltipPosition.top}px`, left: `${tooltipPosition.left + 35}px` }}
						>
							{
								isLoading ? (
									<div className='fixed w-[280px] transition-all duration-100 z-50'>
										<Loader2 className='w-4 h-4 animate-spin text-brand-main-100' />
										<span className='text-brand-main-100 text-sm'>Loading...</span>
									</div>
								) : null
							}
							<div className='bg-brand-main-600 border border-white/5 rounded shadow-lg p-1 text-xs space-y-1.5'>
								<div className='flex gap-3 border-b border-white/10 pb-1'>
									<span className='text-brand-main-100 w-20 flex-shrink-0'>Timestamp:</span>
									<span className='text-brand-main-100 break-words font-mono'>{formatTimeHHMMSS(hoveredLog.timestamp)}</span>
								</div>
								<div className='flex items-center gap-3'>
									<span className='text-brand-main-100 w-20 flex-shrink-0'>Provider:</span>
									<div className='size-3.5 flex items-center justify-center -mr-2'>
										<ProviderDisplay isActive={hoveredLog.status === 'success'} providerName={hoveredLog.provider || 'N/A'} />
									</div>
									<span className='text-brand-main-100 break-words'>{hoveredLog.provider?.toUpperCase() || 'N/A'}</span>
								</div>
								<div className='flex gap-3'>
									<span className='text-brand-main-100 w-20 flex-shrink-0'>Model:</span>
									<span className='text-brand-main-100 break-words'>{hoveredLog.servedModel || hoveredLog.model || 'N/A'}</span>
								</div>
								<div className='flex gap-3'>
									<span className='text-brand-main-100 w-20 flex-shrink-0'>Type:</span>
									<span className='text-brand-main-100 break-words'>{hoveredLog.commandType || 'N/A'}</span>
								</div>
								<div className='flex gap-3'>
									<span className='text-brand-main-100 w-20 flex-shrink-0'>Status:</span>
									<span className={cn(
										hoveredLog.status === 'success' ? 'text-emerald-400' :
											hoveredLog.status === 'error' ? 'text-rose-400' :
												'text-yellow-400'
									)}>
										{hoveredLog.status.toUpperCase()}
									</span>
								</div>
								<div className='flex gap-3'>
									<span className='text-brand-main-100 w-20 flex-shrink-0'>Latency:</span>
									<span className='text-brand-main-100 break-words font-mono'>{formatLatencyCompact(hoveredLog.latencyMs)}</span>
								</div>
								<div className='flex gap-3'>
									<span className='text-brand-main-100 w-20 flex-shrink-0'>Tokens:</span>
									<span className='text-brand-main-100 break-words font-mono'>
										{formatTokens(hoveredLog.promptTokens)} in / {formatTokens(hoveredLog.completionTokens)} out
									</span>
								</div>
								<div className='flex gap-3'>
									<span className='text-brand-main-100 w-20 flex-shrink-0'>Cost:</span>
									<span className='text-brand-main-100 break-words font-mono'>{formatCostCompact(hoveredLog.cost)}</span>
								</div>
								{hoveredLog.fallbackOccurred && (
									<div className='flex gap-3'>
										<span className='text-brand-main-100 w-20 flex-shrink-0'>Fallback:</span>
										<span className='text-yellow-400'>YES</span>
									</div>
								)}
								<div className='flex gap-3 border-t border-white/10 pt-1.5'>
									<span className='text-brand-main-100 w-20 flex-shrink-0'>ID:</span>
									<span className='text-brand-main-100 text-[10px] break-all font-mono'>{hoveredLog.correlationId}</span>
								</div>
								{(hoveredLog.requestText || hoveredLog.responseText) && (
									<div className='flex gap-3 pt-1'>
										<span className='text-brand-main-100 w-20 flex-shrink-0'>Preview:</span>
										<span className='text-brand-main-100 italic break-words line-clamp-2'>"{truncateText(hoveredLog.requestText || hoveredLog.responseText || '', 35)}"</span>
									</div>
								)}
								<div className='text-brand-main-100 text-[10px] pt-2 border-t border-white/10 text-center'>
									Click to view full details
								</div>
							</div>
						</div>
					)}

					{/* Logs scrollable area - takes remaining space */}
					<div ref={parentRef} className='flex-1 overflow-auto scrollbar-macos'>
						<div style={{ minWidth: '1200px' }}>
							<div
								style={{
									height: `${rowVirtualizer.getTotalSize()}px`,
									position: 'relative',
								}}
							>
								{rowVirtualizer.getVirtualItems().map((virtualRow) => {
									const log = pageLogs[virtualRow.index]
									return (
										<div
											key={log.correlationId}
											className='py-1'
											style={{
												position: 'absolute',
												top: 0,
												left: 0,
												right: 0,
												height: `${virtualRow.size}px`,
												transform: `translateY(${virtualRow.start}px)`,
											}}
										>
											<LogLine
												log={log}
												isSelected={log.correlationId === selectedLogId}
												onClick={() => handleRowClick(log)}
												onHover={(e) => handleLogHover(log, e)}
												onHoverEnd={() => handleLogHover(null)}
												rowRef={(el) => {
													if (el) {
														rowRefs.current.set(log.correlationId, el)
													} else {
														rowRefs.current.delete(log.correlationId)
													}
												}}
											/>
										</div>
									)
								})}
							</div>
							{isFetchingMore && (
								<div className='flex items-center justify-center py-4 space-x-2'>
									<Loader2 className='w-4 h-4 animate-spin text-brand-main-100' />
									<span className='text-brand-main-100 text-sm'>Loading more...</span>
								</div>
							)}
						</div>
					</div>
				</div>
			)}

			{/* Detail Sheet - Reused from LogsTable */}
			<Sheet open={isExpanded} onOpenChange={handleSheetClose}>
				<SheetContent side='right' className='min-w-1/2 max-h-[100vh] overflow-y-auto scrollbar-macos'>
					<SheetHeader className='w-full'>
						<div className='flex items-center justify-between w-full'>
							<SheetTitle className='w-full'>
								<TooltipProvider>
									{currentLog && (
										<div className='flex items-center justify-between w-full'>
											<div className='flex items-center justify-start py-2.5 text-sm text-brand-main-100-semibold'>
												<div className='flex items-center gap-2 mr-2'>
													<NavigationButtons
														canGoPrevious={canGoPrevious}
														canGoNext={canGoNext}
														onPrevious={handlePrevious}
														onNext={handleNext}
														previousLabel='Previous Log'
														nextLabel='Next Log'
														iconClassName='size-3'
													/>
												</div>
												{currentLog?.correlationId && (
													<Tooltip content={
														<div className='flex items-center gap-2 px-2 py-1'>
															<span className='text-brand-main-100 text-xs'>Copy Log ID</span>
														</div>
													}>
														<div className='flex items-center gap-2'>
															<Badge variant='secondary' className='text-xs rounded-sm py-1.5 cursor-pointer' onClick={() => handleCopy(currentLog.correlationId)}>
																<span className='text-brand-main-100 text-xs'>{currentLog.correlationId}</span>
															</Badge>
															{isCopied && (
																<Check className='size-3 text-green-500' />
															)}
														</div>
													</Tooltip>
												)}
											</div>
											<Tooltip content={
												<div className='flex items-center gap-2 px-2 py-1'>
													<span className='text-brand-main-100 text-xs'>View Full Trace</span>
												</div>
											}>
												{currentLog?.correlationId && (
													<Button
														variant='secondary'
														size='sm'
														onClick={handleViewTrace}
														className='flex items-center gap-2 mr-2'
													>
														<ExternalLink className='size-3' />
													</Button>
												)}
											</Tooltip>
										</div>
									)}
								</TooltipProvider>
							</SheetTitle>
						</div>
					</SheetHeader>
					<SheetBody>
						{currentLog && (
							<div className='space-y-4 mt-4'>
								{/* Status Section */}
								<div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
									<h3 className='text-sm font-semibold text-brand-main-100'>Request Details</h3>
									<div className='grid grid-cols-3 gap-3 text-sm'>
										<div className='space-y-1'>
											<div className='text-brand-main-100 text-xs'>Provider</div>
											<div className='border border-white/10 rounded-sm px-2 py-1 flex items-center gap-2 w-fit'>
												<div className='size-4 flex items-center justify-center'>
													<ProviderDisplay isActive={currentLog.status === 'success'} providerName={currentLog.provider || 'UNKNOWN'} />
												</div>
												<div className='text-brand-main-100 text-xs'>
													{currentLog.provider.toUpperCase() || 'UNKNOWN'}
												</div>
											</div>
										</div>
										<div className='space-y-1'>
											<div className='text-brand-main-100 text-xs'>Model</div>
											<div className='text-brand-main-100 text-xs'>
												{currentLog.model || 'UNKNOWN'}
											</div>
										</div>
										<div className='space-y-1'>
											<div className='text-brand-main-100 text-xs'>Type</div>
											<Badge variant='chatType'>
												{(() => {
													if (currentLog.stream && currentLog.commandType === 'ChatCompletion') {
														return getChatTypeLabel(ChatType.CHAT_STREAMING).label
													}
													return getChatTypeLabel(currentLog.commandType as ChatType).label
												})()}
											</Badge>
										</div>
										<div className='space-y-1'>
											<div className='text-brand-main-100 text-xs'>Status</div>
											<Badge variant={currentLog.status === 'success' ? 'success' : currentLog.status === 'error' ? 'error' : 'warning'}>
												{currentLog.status.toUpperCase()}
											</Badge>
										</div>
										<div className='space-y-1'>
											<div className='text-brand-main-100 text-xs'>Cost</div>
											<div className='text-brand-main-100 text-sm font-bold'>
												{formatCost(currentLog.cost)}
											</div>
										</div>
										<div className='space-y-1'>
											<div className='text-brand-main-100 text-xs'>Severity</div>
											<div className={cn(currentLog.severity === 'error' ? 'text-red-400' : currentLog.severity === 'warn' ? 'text-yellow-400' : 'text-brand-main-100')}>
												{currentLog.severity || 'N/A'}
											</div>
										</div>
									</div>
								</div>

								{/* Timings Section */}
								<div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
									<h3 className='text-sm font-semibold text-brand-main-100'>Timings</h3>
									<div className='grid grid-cols-3 gap-3 text-sm'>
										<div className='space-y-1'>
											<div className='text-brand-main-100 text-xs'>Start</div>
											<div className='text-brand-main-100 text-xs'>
												{dayjs(currentLog.firstTimestamp).format('YYYY-MM-DD HH:mm:ss') || 'N/A'}
											</div>
										</div>
										<div className='space-y-1'>
											<div className='text-brand-main-100 text-xs'>End</div>
											<div className='text-brand-main-100 text-xs'>
												{currentLog.timestamp ?
													dayjs(new Date((typeof currentLog.timestamp.seconds === 'bigint' ? safeBigIntToNumber(currentLog.timestamp.seconds) : Number(currentLog.timestamp.seconds)) * 1000).toISOString()).format('YYYY-MM-DD HH:mm:ss')
													: 'N/A'}
											</div>
										</div>
										<div className='space-y-1'>
											<div className='text-brand-main-100 text-xs'>Latency</div>
											<div className='text-brand-main-100 font-mono'>{formatLatency(currentLog.latencyMs)}</div>
										</div>
									</div>
								</div>

								{/* Streaming Performance Section */}
								{currentLog.stream && currentLog.streamingMetrics && (safeBigIntToNumber(currentLog.streamingMetrics.ttftMs) > 0 || currentLog.streamingMetrics.chunkCount > 0) && (
									<div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
										<h3 className='text-sm font-semibold text-brand-main-100'>Streaming Performance</h3>
										<div className='grid grid-cols-3 gap-3 text-sm'>
											<div className='space-y-1'>
												<div className='text-brand-main-100 text-xs'>Time to First Token</div>
												<div className='text-brand-main-100 font-semibold'>
													{formatTtft(currentLog.streamingMetrics.ttftMs)}
												</div>
											</div>
											<div className='space-y-1'>
												<div className='text-brand-main-100 text-xs'>Tokens/Second</div>
												<div className='text-brand-main-100 font-semibold'>
													{formatTokensPerSec(currentLog.streamingMetrics.tokensPerSecond)}
												</div>
											</div>
											<div className='space-y-1'>
												<div className='text-brand-main-100 text-xs'>Chunk Count</div>
												<div className='text-brand-main-100 font-mono'>
													{currentLog.streamingMetrics.chunkCount}
												</div>
											</div>
											<div className='space-y-1'>
												<div className='text-brand-main-100 text-xs'>Avg Chunk Latency</div>
												<div className='text-brand-main-100 font-mono'>
													{currentLog.streamingMetrics.avgChunkLatencyMs > 0
														? `${currentLog.streamingMetrics.avgChunkLatencyMs.toFixed(1)}ms`
														: '-'}
												</div>
											</div>
											<div className='space-y-1'>
												<div className='text-brand-main-100 text-xs'>Max Chunk Latency</div>
												<div className={cn(
													'font-mono',
													safeBigIntToNumber(currentLog.streamingMetrics.maxChunkLatencyMs) > 500
														? 'text-yellow-400'
														: 'text-brand-main-100'
												)}>
													{safeBigIntToNumber(currentLog.streamingMetrics.maxChunkLatencyMs) > 0
														? `${safeBigIntToNumber(currentLog.streamingMetrics.maxChunkLatencyMs)}ms`
														: '-'}
												</div>
											</div>
											<div className='space-y-1'>
												<div className='text-brand-main-100 text-xs'>Stream Duration</div>
												<div className='text-brand-main-100 font-mono'>
													{safeBigIntToNumber(currentLog.streamingMetrics.streamDurationMs) > 0
														? formatLatency(currentLog.streamingMetrics.streamDurationMs)
														: '-'}
												</div>
											</div>
										</div>
										{/* Partial response captured on error */}
										{currentLog.status === 'error' && currentLog.streamingMetrics.partialResponseOnError && (
											<div className='mt-3'>
												<div className='text-brand-main-100 text-xs mb-1'>Partial Response Before Error</div>
												<div className='text-yellow-400/80 text-sm bg-yellow-500/10 p-2 rounded border border-yellow-500/20 whitespace-pre-wrap max-h-[100px] overflow-y-auto scrollbar-macos'>
													{currentLog.streamingMetrics.partialResponseOnError}
												</div>
											</div>
										)}
									</div>
								)}

								{/* Token Usage Section */}
								{currentLog.totalTokens > 0 && (
									<div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
										<h3 className='text-sm font-semibold text-brand-main-100'>Token Usage</h3>
										<div className='grid grid-cols-3 gap-3 text-sm'>
											<div>
												<div className='text-brand-main-100 text-xs'>Input</div>
												<div className='text-brand-main-100 font-mono'>{formatTokens(currentLog.promptTokens)}</div>
											</div>
											<div>
												<div className='text-brand-main-100 text-xs'>Output</div>
												<div className='text-brand-main-100 font-mono'>{formatTokens(currentLog.completionTokens)}</div>
											</div>
											<div className='space-y-1'>
												<div className='text-brand-main-100 text-xs'>Total Tokens</div>
												<div className='text-brand-main-100 font-mono'>
													{currentLog.totalTokens > 0 ? formatTokens(currentLog.totalTokens) : 'N/A'}
												</div>
											</div>
										</div>
									</div>
								)}

								{/* Request Journey - Multi-Model Fallback Tracking */}
								{currentLog.attemptedModels && currentLog.attemptedModels.length > 0 && (
									<div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
										<h3 className='text-sm font-semibold text-brand-main-100'>Request Journey</h3>
										<div className='space-y-2'>
											<div className='space-y-1.5'>
												<div className='flex items-center gap-2 text-xs'>
													<span className='text-brand-main-100 min-w-[80px]'>Models Tried:</span>
													<span className='text-brand-main-100'>
														{new Set(currentLog.attemptedModels).size} unique model{new Set(currentLog.attemptedModels).size !== 1 ? 's' : ''}
													</span>
												</div>
												<div className='flex items-center gap-2 text-xs'>
													<span className='text-brand-main-100 min-w-[80px]'>Total Attempts:</span>
													<span className='text-brand-main-100'>{currentLog.attemptCount || 0} (includes retries)</span>
												</div>
											</div>
											<div className='space-y-2'>
												<div className='text-xs text-brand-main-100 mb-1.5'>Model Attempts (chronological):</div>
												{currentLog.attemptedModels.map((model, idx) => (
													<div key={idx} className='flex items-center gap-2 text-xs bg-white/5 p-2 rounded border border-white/10'>
														<Badge variant='default' className='text-[10px] px-1.5 py-0 min-w-[35px] text-center'>
															#{idx + 1}
														</Badge>
														<span className='text-brand-main-100 flex-1'>{model}</span>
														{idx === currentLog.attemptedModels.length - 1 && (
															<Badge
																variant={currentLog.status === 'success' ? 'success' : currentLog.status === 'error' ? 'error' : 'warning'}
																className='text-[10px] px-1.5 py-0'
															>
																{currentLog.status === 'success' ? 'SERVED' : currentLog.status === 'error' ? 'FAILED' : 'PENDING'}
															</Badge>
														)}
														{idx < currentLog.attemptedModels.length - 1 && (
															<Badge variant='warning' className='text-[10px] px-1.5 py-0'>
																PENDING
															</Badge>
														)}
													</div>
												))}
											</div>
										</div>
									</div>
								)}

								{/* Function Executions Section */}
								{currentLog.functionExecutions && currentLog.functionExecutions.length > 0 && (
									<div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
										<h3 className='text-sm font-semibold text-brand-main-100'>Function Executions</h3>
										<div className='space-y-2'>
											{currentLog.functionExecutions.map((exec: FunctionExecution, idx: number) => (
												<Collapsible key={idx}>
													<div className='bg-white/5 rounded border border-white/10'>
														<CollapsibleTrigger className='w-full'>
															<div className='flex items-center justify-between p-3 cursor-pointer hover:bg-white/5'>
																<div className='flex items-center gap-2'>
																	<Badge
																		variant={exec.success ? 'success' : 'error'}
																		className='text-[10px] px-1.5 py-0'
																	>
																		{exec.executionMode?.toUpperCase() || 'COLD'}
																	</Badge>
																	<span className='text-sm text-brand-main-100 font-mono'>
																		{exec.functionName || exec.functionId}
																	</span>
																</div>
																<div className='flex items-center gap-3 text-xs text-brand-main-100'>
																	<span>{exec.runtime}</span>
																	<span>{typeof exec.durationMs === 'bigint' ? safeBigIntToNumber(exec.durationMs) : exec.durationMs}ms</span>
																	<Iconify.Icon icon="tabler:chevron-down" className='size-4' />
																</div>
															</div>
														</CollapsibleTrigger>
														<CollapsibleContent>
															<div className='px-3 pb-3 space-y-3 border-t border-white/10'>
																{/* Execution Details */}
																<div className='grid grid-cols-4 gap-2 pt-3 text-xs'>
																	<div>
																		<div className='text-brand-main-100/50'>Backend</div>
																		<div className='text-brand-main-100'>{exec.backend || 'docker'}</div>
																	</div>
																	<div>
																		<div className='text-brand-main-100/50'>Runtime</div>
																		<div className='text-brand-main-100'>{exec.runtime}</div>
																	</div>
																	<div>
																		<div className='text-brand-main-100/50'>Duration</div>
																		<div className='text-brand-main-100 font-mono'>{typeof exec.durationMs === 'bigint' ? safeBigIntToNumber(exec.durationMs) : exec.durationMs}ms</div>
																	</div>
																	<div>
																		<div className='text-brand-main-100/50'>Status</div>
																		<Badge variant={exec.success ? 'success' : 'error'} className='text-[10px]'>
																			{exec.success ? 'SUCCESS' : 'FAILED'}
																		</Badge>
																	</div>
																</div>

																{/* Error if present */}
																{exec.error && (
																	<div>
																		<div className='text-xs text-red-400 mb-1'>Error ({exec.errorType || 'unknown'})</div>
																		<pre className='text-xs text-red-300 bg-red-500/10 p-2 rounded overflow-x-auto'>
																			{exec.error}
																		</pre>
																	</div>
																)}

																{/* Stdout */}
																{exec.stdout && (
																	<div>
																		<div className='text-xs text-brand-main-100/50 mb-1'>Output (stdout)</div>
																		{(() => {
																			const parsedJson = tryParseJson(exec.stdout)
																			if (parsedJson) {
																				return (
																					<div className='bg-white/5 p-2 rounded overflow-x-auto max-h-48 overflow-y-auto scrollbar-macos'>
																						<JsonViewer data={parsedJson} collapsed={false} showControls={true} />
																					</div>
																				)
																			}
																			return (
																				<pre className='text-xs text-brand-main-100 bg-white/5 p-2 rounded overflow-x-auto max-h-32'>
																					{exec.stdout}
																				</pre>
																			)
																		})()}
																	</div>
																)}

																{/* Stderr */}
																{exec.stderr && (
																	<div>
																		<div className='text-xs text-yellow-400 mb-1'>Stderr</div>
																		{(() => {
																			const parsedJson = tryParseJson(exec.stderr)
																			if (parsedJson) {
																				return (
																					<div className='bg-yellow-500/10 p-2 rounded overflow-x-auto max-h-48 overflow-y-auto scrollbar-macos'>
																						<JsonViewer data={parsedJson} collapsed={false} showControls={true} />
																					</div>
																				)
																			}
																			return (
																				<pre className='text-xs text-yellow-300 bg-yellow-500/10 p-2 rounded overflow-x-auto max-h-32'>
																					{exec.stderr}
																				</pre>
																			)
																		})()}
																	</div>
																)}
															</div>
														</CollapsibleContent>
													</div>
												</Collapsible>
											))}
										</div>
									</div>
								)}

								{/* Trace Information */}
								{(currentLog.traceId || currentLog.correlationId) && (
									<div className='space-y-2 border-b border-dotted border-white/10 pb-4'>
										<div className='flex items-center justify-between'>
											<h3 className='text-sm font-semibold text-brand-main-100'>Trace Information</h3>
										</div>
										<div className='space-y-2 text-sm'>
											{currentLog.traceId && (
												<div>
													<div className='text-brand-main-100 text-xs'>Trace ID</div>
													<div className='text-brand-main-100 text-xs break-all'>{currentLog.traceId}</div>
												</div>
											)}
											{currentLog.spanId && (
												<div>
													<div className='text-brand-main-100 text-xs'>Span ID</div>
													<div className='text-brand-main-100 text-xs break-all'>{currentLog.spanId}</div>
												</div>
											)}
											{currentLog.correlationId && (
												<div>
													<div className='text-brand-main-100 text-xs'>Correlation ID</div>
													<div className='text-brand-main-100 text-xs break-all'>{currentLog.correlationId}</div>
												</div>
											)}
										</div>
									</div>
								)}

								{/* Request Input */}
								{currentLog.requestText && (
									<div className='space-y-2'>
										<h3 className='text-sm font-semibold text-brand-main-100'>
											{currentLog.commandType === 'Embeddings' || currentLog.commandType === 'ProcessEmbedding'
												? 'Input Text'
												: 'User Message'}
										</h3>
										<div className='text-sm text-brand-main-100 bg-white/5 p-3 rounded border border-white/10 whitespace-pre-wrap'>
											{currentLog.requestText}
										</div>
									</div>
								)}

								{/* Response / Error */}
								{currentLog.responseText && (
									<div className='space-y-2'>
										<h3 className='text-sm font-semibold text-brand-main-100'>
											{currentLog.status === 'error'
												? 'Error'
												: (currentLog.commandType === 'Embeddings' || currentLog.commandType === 'ProcessEmbedding'
													? 'Embedding Output'
													: 'Chat Response')}
										</h3>
										<div className={`text-sm prose prose-invert max-w-none w-full whitespace-pre-wrap p-3 max-h-[200px] overflow-y-auto scrollbar-macos rounded border ${currentLog.status === 'error'
											? 'text-red-400 bg-red-500/10 border-red-500/20'
											: 'text-brand-main-100 bg-white/5 border-white/10'
											}`}>
											{currentLog.responseText}
										</div>
									</div>
								)}
							</div>
						)}
					</SheetBody>
				</SheetContent>
			</Sheet>
		</div>
	)
}
