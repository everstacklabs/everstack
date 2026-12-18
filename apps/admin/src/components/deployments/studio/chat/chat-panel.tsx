import { TestWorkbench } from '../testing/test-workbench'
import { TestMetadata, TestMode } from '../testing/test-controls'
import { SlidingMark } from '@/components/layout/shell/sliding-tabs'
import { useState, useRef, useEffect } from 'react'
import { CircleAlert, CirclePlay, Download, MessageSquare, PanelBottom, PanelRight, Pause, Play, Send, Square, Trash2, X } from 'lucide-react'
import Markdown from 'react-markdown'
import { useExecutionStore, type StudioTab } from '@/stores/execution-store'
import { useAnimatedText } from '@/hooks/use-animated-text'
import { ExecutionTimeline } from './execution-timeline'
import { ExecutionHistory } from './execution-history'
import { ExecutionDetail } from './execution-detail'
import { NodeExecutionDetails } from './node-execution-details'
import { BrowserRunPanel } from './browser-run-panel'
import { WorkflowTriggers } from './workflow-triggers'
import { useStudioStore } from '@/stores/studio-store'
import { ui } from '@everstack/ui'

const { Button } = ui

interface ChatPanelContentProps {
  layout: 'right' | 'bottom'
}

// In light mode, re-point the prose-invert palette vars at theme-aware tokens so
// inverted prose renders dark text (dark mode untouched: the vars keep their defaults).
const PROSE_CLASSES =
  'prose prose-sm prose-invert max-w-none prose-p:my-1 prose-headings:my-2 prose-ul:my-1 prose-ol:my-1 prose-li:my-0 prose-pre:my-2 prose-pre:bg-brand-main-950 prose-pre:border prose-pre:border-brand-main-700 prose-code:text-brand-main-50 prose-code:before:content-none prose-code:after:content-none prose-strong:text-white light:prose-strong:text-brand-main-50 prose-a:text-brand-main-50 light:[--tw-prose-invert-body:var(--color-brand-main-100)] light:[--tw-prose-invert-headings:var(--color-brand-main-50)] light:[--tw-prose-invert-bold:var(--color-brand-main-50)] light:[--tw-prose-invert-bullets:var(--color-brand-main-300)] light:[--tw-prose-invert-counters:var(--color-brand-main-300)] light:[--tw-prose-invert-quotes:var(--color-brand-main-100)] light:[--tw-prose-invert-hr:var(--color-brand-main-700)]'

const TAB_LABELS: Record<StudioTab, string> = {
  tests: 'Tests',
  chat: 'Chat',
  browser: 'Browser',
  trace: 'Trace',
  nodes: 'Nodes',
  runs: 'Runs',
  triggers: 'Triggers',
}

function ChatAudioPlayer({
  audio,
  contentType,
}: {
  audio: string
  contentType?: string
}) {
  const [playing, setPlaying] = useState(false)
  const [currentTime, setCurrentTime] = useState(0)
  const [duration, setDuration] = useState(0)
  const audioRef = useRef<HTMLAudioElement | null>(null)
  const blobUrlRef = useRef<string | null>(null)

  const ensureAudio = () => {
    if (audioRef.current) return audioRef.current
    const mime = contentType || 'audio/wav'
    const blob = new Blob(
      [Uint8Array.from(atob(audio), (c) => c.charCodeAt(0))],
      { type: mime },
    )
    const url = URL.createObjectURL(blob)
    blobUrlRef.current = url
    const el = new Audio(url)
    audioRef.current = el
    el.onloadedmetadata = () => {
      if (Number.isFinite(el.duration)) setDuration(el.duration)
    }
    el.ontimeupdate = () => setCurrentTime(el.currentTime)
    el.onended = () => {
      setPlaying(false)
      setCurrentTime(0)
    }
    return el
  }

  const Playback = playing ? Pause : Play
  const toggle = () => {
    const el = ensureAudio()
    if (playing) {
      el.pause()
      setPlaying(false)
    } else {
      el.play().then(() => setPlaying(true))
    }
  }

  const handleSeek = (e: React.ChangeEvent<HTMLInputElement>) => {
    const time = parseFloat(e.target.value)
    setCurrentTime(time)
    if (audioRef.current) audioRef.current.currentTime = time
  }

  const handleDownload = () => {
    const mime = contentType || 'audio/wav'
    const ext = mime.includes('wav')
      ? 'wav'
      : mime.includes('mpeg')
        ? 'mp3'
        : 'audio'
    const blob = new Blob(
      [Uint8Array.from(atob(audio), (c) => c.charCodeAt(0))],
      { type: mime },
    )
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `voice-output.${ext}`
    a.click()
    URL.revokeObjectURL(url)
  }

  const fmt = (s: number) => {
    const m = Math.floor(s / 60)
    const sec = Math.floor(s % 60)
    return `${m}:${sec.toString().padStart(2, '0')}`
  }

  return (
    <div className="flex items-center gap-2.5 py-1 min-w-[240px]">
      <button
        type="button"
        onClick={toggle}
        className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-brand-main-700 hover:bg-brand-main-600 transition-colors"
      >
        <Playback aria-hidden
          className="h-3.5 w-3.5 text-white light:text-brand-main-50"
        />
      </button>
      <div className="flex-1 min-w-0 space-y-1">
        <input
          type="range"
          min={0}
          max={duration || 1}
          step={0.1}
          value={currentTime}
          onChange={handleSeek}
          className="w-full h-1.5 rounded-full appearance-none cursor-pointer bg-brand-main-700 accent-success [&::-webkit-slider-thumb]:appearance-none [&::-webkit-slider-thumb]:h-3 [&::-webkit-slider-thumb]:w-3 [&::-webkit-slider-thumb]:rounded-full [&::-webkit-slider-thumb]:bg-success-solid"
        />
        <div className="flex items-center justify-between">
          <span className="text-[10px] text-white/40 light:text-black/40">
            {fmt(currentTime)}
            {duration > 0 ? ` / ${fmt(duration)}` : ''}
          </span>
          <span className="text-[10px] text-white/40 light:text-black/40">
            {contentType || 'audio/wav'}
          </span>
        </div>
      </div>
      <button
        type="button"
        onClick={handleDownload}
        className="flex h-7 w-7 shrink-0 items-center justify-center rounded hover:bg-brand-main-700 transition-colors"
        title="Download audio"
      >
        <Download aria-hidden
          className="h-3.5 w-3.5 text-white/50 light:text-black/50 hover:text-white light:hover:text-brand-main-50"
        />
      </button>
    </div>
  )
}

export function ChatPanelContent({ layout }: ChatPanelContentProps) {
  const [input, setInput] = useState('')
  const messagesEndRef = useRef<HTMLDivElement>(null)
  const tabRowRef = useRef<HTMLDivElement>(null)

  const tab = useExecutionStore((s) => s.activeTab)
  const setTab = useExecutionStore((s) => s.setActiveTab)
  const messages = useExecutionStore((s) => s.messages)
  const events = useExecutionStore((s) => s.events)
  const tenantId = useStudioStore((s) => s.tenantId)
  const isExecuting = useExecutionStore((s) => s.isExecuting)
  const rawStreamingContent = useExecutionStore((s) => s.streamingContent)
  const streamingContent = useAnimatedText(rawStreamingContent, isExecuting)
  const executionError = useExecutionStore((s) => s.executionError)
  const closeTestPanel = useExecutionStore((s) => s.closeTestPanel)
  const sendMessage = useExecutionStore((s) => s.sendMessage)
  const clearMessages = useExecutionStore((s) => s.clearMessages)
  const selectedExecutionId = useExecutionStore((s) => s.selectedExecutionId)
  const togglePanelPosition = useExecutionStore((s) => s.togglePanelPosition)
  const panelPosition = useExecutionStore((s) => s.panelPosition)
  const Dock = panelPosition === 'right' ? PanelBottom : PanelRight
  const cancelExecution = useExecutionStore((s) => s.cancelExecution)


  // Auto-scroll to bottom
  useEffect(() => {
    messagesEndRef.current?.scrollIntoView({ behavior: 'smooth' })
  }, [messages, streamingContent, executionError])

  const handleSend = () => {
    const trimmed = input.trim()
    if (!trimmed || isExecuting) return
    sendMessage(trimmed)
    setInput('')
  }

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault()
      handleSend()
    }
  }

  const tabContent = (
    <>
      {tab === 'tests' ? <TestWorkbench /> : tab === 'chat' ? (
        <div className="flex flex-col gap-3 p-4">
          {messages.length === 0 && !isExecuting && (
            <div className="flex flex-col items-center justify-center py-12 text-brand-main-400">
              <MessageSquare aria-hidden
                className="h-10 w-10 mb-3 opacity-40"
              />
              <p className="text-sm">Send a message to test your workflow</p>
              <p className="text-xs mt-1 opacity-60">
                Each turn includes this conversation. Use Tests for independent examples.
              </p>
            </div>
          )}

          {messages.map((msg, idx) => (
            <div
              key={idx}
              className={`flex ${msg.role === 'user' ? 'justify-end' : 'justify-start'}`}
            >
              <div
                className={`max-w-[85%] rounded-lg px-3 py-2 text-sm ${
                  msg.role === 'user'
                    ? 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
                    : 'bg-brand-main-800 text-brand-main-100'
                }`}
              >
                {msg.role === 'user' ? (
                  <pre className="whitespace-pre-wrap font-sans">
                    {msg.content}
                  </pre>
                ) : msg.audio ? (
                  <ChatAudioPlayer
                    audio={msg.audio}
                    contentType={msg.audioContentType}
                  />
                ) : (
                  <div className={PROSE_CLASSES}>
                    <Markdown>{msg.content}</Markdown>
                  </div>
                )}
              </div>
            </div>
          ))}

          {isExecuting && streamingContent && (
            <div className="flex justify-start">
              <div className="max-w-[85%] rounded-lg bg-brand-main-800 px-3 py-2 text-sm text-brand-main-100">
                <div className={PROSE_CLASSES}>
                  <Markdown>{streamingContent}</Markdown>
                </div>
                <span className="inline-block w-[1.5px] h-4 bg-brand-main-50 animate-pulse ml-0.5" />
              </div>
            </div>
          )}

          {isExecuting && !streamingContent && (
            <div className="flex justify-start">
              <div className="rounded-lg bg-brand-main-800 px-3 py-2">
                <div className="flex items-center gap-1.5">
                  <div
                    className="h-1.5 w-1.5 rounded-full bg-brand-main-400 animate-bounce"
                    style={{ animationDelay: '0ms' }}
                  />
                  <div
                    className="h-1.5 w-1.5 rounded-full bg-brand-main-400 animate-bounce"
                    style={{ animationDelay: '150ms' }}
                  />
                  <div
                    className="h-1.5 w-1.5 rounded-full bg-brand-main-400 animate-bounce"
                    style={{ animationDelay: '300ms' }}
                  />
                </div>
              </div>
            </div>
          )}

          {executionError && !isExecuting && (
            <div className="flex justify-start">
              <div className="max-w-[85%] rounded-lg border border-danger-border bg-danger-surface px-3 py-2 text-sm text-danger">
                <div className="flex items-start gap-2">
                  <CircleAlert aria-hidden
                    className="mt-0.5 h-4 w-4 flex-shrink-0"
                  />
                  <pre className="whitespace-pre-wrap font-sans">
                    {executionError}
                  </pre>
                </div>
              </div>
            </div>
          )}

          <div ref={messagesEndRef} />
        </div>
      ) : tab === 'browser' ? (
        <BrowserRunPanel events={events} tenantId={tenantId} />
      ) : tab === 'trace' ? (
        <ExecutionTimeline />
      ) : tab === 'nodes' ? (
        <NodeExecutionDetails />
      ) : tab === 'triggers' ? (
        <WorkflowTriggers />
      ) : selectedExecutionId ? (
        <ExecutionDetail />
      ) : (
        <ExecutionHistory />
      )}
    </>
  )

  return (
    <div data-layout={layout} className="flex min-h-0 min-w-0 flex-col h-full bg-brand-main-900">
      {/* Header */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-1 border-b border-[var(--es-edge)] px-3 py-2">
        <div className="flex items-center gap-2">
          <CirclePlay aria-hidden
            className="h-4 w-4 text-brand-main-300"
          />
          <span className="text-sm font-medium text-white light:text-brand-main-50">
            {tab === 'triggers' ? 'Workflow triggers' : tab === 'runs' ? 'Workflow runs' : 'Test workflow'}
          </span>
        </div>
        <div className="flex items-center gap-1">
          {tab !== 'triggers' && tab !== 'runs' && <>
            <TestMode />
            <TestMetadata />
          </>}
          <button hidden={tab !== 'chat'} disabled={isExecuting}
            onClick={clearMessages}
            className="rounded p-1 text-brand-main-400 hover:bg-brand-main-800 hover:text-white light:hover:text-brand-main-50 transition-colors"
            title="Clear messages"
          >
            <Trash2 aria-hidden className="h-3.5 w-3.5" />
          </button>
          <button
            onClick={togglePanelPosition}
            className="max-lg:hidden rounded p-1 text-brand-main-400 hover:bg-brand-main-800 hover:text-white light:hover:text-brand-main-50 transition-colors"
            title={
              panelPosition === 'right'
                ? 'Move panel to bottom'
                : 'Move panel to right'
            }
          >
            <Dock aria-hidden className="h-3.5 w-3.5"
            />
          </button>
          <button
            aria-label="Close test panel"
            onClick={closeTestPanel}
            className="rounded p-1 text-brand-main-400 hover:bg-brand-main-800 hover:text-white light:hover:text-brand-main-50 transition-colors"
            title="Close"
          >
            <X aria-hidden className="h-4 w-4" />
          </button>
        </div>
      </div>

      {/* Tab selector */}
      <div className="shrink-0 overflow-x-auto border-b border-[var(--es-edge)]">
      <div ref={tabRowRef} className="relative flex min-w-max">
        {(Object.keys(TAB_LABELS) as StudioTab[]).map(
          (t) => (
            <button
              key={t}
              data-tab-on={tab === t || undefined}
              aria-pressed={t === tab}
              onClick={() => setTab(t)}
              className={`relative grow px-2.5 py-2 text-xs font-medium transition-colors ${
                tab === t
                  ? 'text-brand-main-50'
                  : 'text-brand-main-400 hover:text-brand-main-200'
              }`}
            >
              {TAB_LABELS[t]}
            </button>
          ),
        )}
        <SlidingMark rowRef={tabRowRef} watch={tab} variant="underline" className="bottom-0 bg-brand-main-50" />
      </div>

      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">{tabContent}</div>

      {tab === 'chat' && (
        <>
          {/* Input area */}
          <div className="border-t border-brand-main-700 p-3">
            <div className="flex items-end gap-2">
              <textarea
                value={input}
                onChange={(e) => setInput(e.target.value)}
                onKeyDown={handleKeyDown}
                placeholder={isExecuting ? 'Executing...' : 'Type a message...'}
                disabled={isExecuting}
                rows={1}
                className="flex-1 resize-none rounded-lg border border-brand-main-600 bg-brand-main-800 px-3 py-2 text-sm text-white light:text-brand-main-50 placeholder-brand-main-400 focus:border-brand-main-300 focus:outline-none focus:ring-1 focus:ring-[var(--es-focus)] disabled:opacity-50"
                style={{ maxHeight: '120px' }}
              />
              {isExecuting ? (
                <button
                  onClick={cancelExecution}
                  className="flex h-9 w-9 items-center justify-center rounded-lg bg-danger-solid text-white hover:bg-danger-solid/90 transition-colors flex-shrink-0"
                  title="Stop execution"
                >
                  <Square aria-hidden className="h-4 w-4" />
                </button>
              ) : (
                <Button
                  size="icon"
                  aria-label="Send message"
                  onClick={handleSend}
                  disabled={!input.trim()}
                  className="h-9 w-9 rounded-lg flex-shrink-0"
                >
                  <Send aria-hidden className="h-4 w-4" />
                </Button>
              )}
            </div>
          </div>
        </>
      )}
    </div>
  )
}
