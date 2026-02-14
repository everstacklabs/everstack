import { useState, useRef, useEffect } from 'react'
import { Icon } from '@iconify/react'
import Markdown from 'react-markdown'
import { useExecutionStore, type StudioTab } from '@/stores/execution-store'
import { useAnimatedText } from '@/hooks/use-animated-text'
import { ExecutionTimeline } from './execution-timeline'
import { ExecutionHistory } from './execution-history'
import { ExecutionDetail } from './execution-detail'
import { NodeExecutionDetails } from './node-execution-details'

interface ChatPanelContentProps {
    layout: 'right' | 'bottom'
}

const PROSE_CLASSES = 'prose prose-sm prose-invert max-w-none prose-p:my-1 prose-headings:my-2 prose-ul:my-1 prose-ol:my-1 prose-li:my-0 prose-pre:my-2 prose-pre:bg-brand-main-950 prose-pre:border prose-pre:border-brand-main-700 prose-code:text-brand-secondary-300 prose-code:before:content-none prose-code:after:content-none prose-strong:text-white prose-a:text-brand-secondary-400'

const TAB_ICONS: Record<StudioTab, string> = {
    chat: 'lucide:message-square',
    trace: 'lucide:activity',
    nodes: 'lucide:layers',
    runs: 'lucide:history',
}

const TAB_LABELS: Record<StudioTab, string> = {
    chat: 'Chat',
    trace: 'Trace',
    nodes: 'Nodes',
    runs: 'Runs',
}

export function ChatPanelContent({ layout }: ChatPanelContentProps) {
    const [input, setInput] = useState('')
    const [showHeaders, setShowHeaders] = useState(false)
    const messagesEndRef = useRef<HTMLDivElement>(null)

    const tab = useExecutionStore((s) => s.activeTab)
    const setTab = useExecutionStore((s) => s.setActiveTab)
    const messages = useExecutionStore((s) => s.messages)
    const metadata = useExecutionStore((s) => s.metadata)
    const isExecuting = useExecutionStore((s) => s.isExecuting)
    const rawStreamingContent = useExecutionStore((s) => s.streamingContent)
    const streamingContent = useAnimatedText(rawStreamingContent, isExecuting)
    const executionError = useExecutionStore((s) => s.executionError)
    const closeTestPanel = useExecutionStore((s) => s.closeTestPanel)
    const sendMessage = useExecutionStore((s) => s.sendMessage)
    const setMetadata = useExecutionStore((s) => s.setMetadata)
    const clearMessages = useExecutionStore((s) => s.clearMessages)
    const selectedExecutionId = useExecutionStore((s) => s.selectedExecutionId)
    const togglePanelPosition = useExecutionStore((s) => s.togglePanelPosition)
    const panelPosition = useExecutionStore((s) => s.panelPosition)
    const cancelExecution = useExecutionStore((s) => s.cancelExecution)

    const headerCount = Object.keys(metadata).filter((k) => k.trim()).length

    // Auto-scroll to bottom
    useEffect(() => {
        messagesEndRef.current?.scrollIntoView({ behavior: 'smooth' })
    }, [messages, streamingContent, executionError])

    const handleSend = () => {
        const trimmed = input.trim()
        if (!trimmed) return
        sendMessage(trimmed)
        setInput('')
    }

    const handleKeyDown = (e: React.KeyboardEvent) => {
        if (e.key === 'Enter' && !e.shiftKey) {
            e.preventDefault()
            handleSend()
        }
    }

    const updateHeader = (oldKey: string, newKey: string, newValue: string) => {
        const updated = { ...metadata }
        if (oldKey !== newKey) {
            delete updated[oldKey]
        }
        updated[newKey] = newValue
        setMetadata(updated)
    }

    const addHeader = () => {
        let key = ''
        let i = 0
        while (key in metadata) {
            i++
            key = `header-${i}`
        }
        setMetadata({ ...metadata, [key]: '' })
    }

    const removeHeader = (key: string) => {
        const updated = { ...metadata }
        delete updated[key]
        setMetadata(updated)
    }


    // Bottom layout: vertical icon sidebar + content
    if (layout === 'bottom') {
    }

}

function renderHeaders(
    metadata: Record<string, string>,
    updateHeader: (oldKey: string, newKey: string, newValue: string) => void,
    addHeader: () => void,
    removeHeader: (key: string) => void,
) {
    return (
        <div className="space-y-2 px-3 pb-3">
            <p className="text-[10px] text-brand-main-500">
                Key-value pairs sent as request metadata. Use this to provide API keys or auth tokens for the Auth node.
            </p>
            {Object.entries(metadata).map(([key, value]) => (
                <div key={key} className="flex gap-1.5 items-center">
                    <input
                        value={key}
                        onChange={(e) => updateHeader(key, e.target.value, value)}
                        placeholder="Key"
                        className="flex-1 rounded border border-brand-main-600 bg-brand-main-800 px-2 py-1 text-xs text-white placeholder-brand-main-500 focus:border-brand-secondary-500 focus:outline-none"
                    />
                    <input
                        value={value}
                        onChange={(e) => updateHeader(key, key, e.target.value)}
                        placeholder="Value"
                        type={key.toLowerCase().includes('key') || key.toLowerCase().includes('auth') || key.toLowerCase().includes('token') || key.toLowerCase().includes('secret') ? 'password' : 'text'}
                        className="flex-1 rounded border border-brand-main-600 bg-brand-main-800 px-2 py-1 text-xs text-white placeholder-brand-main-500 focus:border-brand-secondary-500 focus:outline-none"
                    />
                    <button
                        onClick={() => removeHeader(key)}
                        className="p-0.5 text-brand-main-500 hover:text-red-400 transition-colors"
                    >
                        <Icon icon="lucide:x" className="h-3 w-3" />
                    </button>
                </div>
            ))}
            <button
                onClick={addHeader}
                className="flex items-center gap-1 text-[11px] text-brand-secondary-400 hover:text-brand-secondary-300 transition-colors"
            >
                <Icon icon="lucide:plus" className="h-3 w-3" />
                Add header
            </button>
        </div>
    )
}
