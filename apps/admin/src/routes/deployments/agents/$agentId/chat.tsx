import { useState, useCallback, useMemo, useEffect, useRef } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { Sparkles, ArrowUp, Paperclip, ImageIcon } from 'lucide-react'
import { create } from '@everstack/client'
import { useAgent, useSession_ } from '@/hooks/deployments/use-agents'
import { useAgentChatSession } from '@/hooks/deployments/use-agent-chat-session'
import { useAgentSessionStore } from '@/stores/agent-session-store'
import { SessionStatus, AgentSessionSchema } from '@everstack/proto/everstack/agents/v1/agents_pb'
import { SessionTimeline } from '@/components/deployments/agents/session-timeline'
import { MentionComposerInput, type MentionComposerInputHandle } from '@/components/deployments/agents/mention-composer-input'
import { Button } from '@everstack/ui/components'

export const Route = createFileRoute('/deployments/agents/$agentId/chat')({
    component: ChatRoute,
})

function ChatRoute() {
    const { agentId } = Route.useParams()
    const { data: agent } = useAgent(agentId)

    if (!agent) return null

    return <ChatView agentId={agentId} agentName={agent.name} primarySessionId={agent.primarySessionId} />
}

function ChatView({ agentId, agentName, primarySessionId }: { agentId: string; agentName: string; primarySessionId?: string }) {
    const {
        sessionId,
        startSession,
        sendMessage,
        isStreaming,
        resetSessionPointer,
    } = useAgentChatSession(agentId, primarySessionId)

    const [userInput, setUserInput] = useState('')
    const composerRef = useRef<MentionComposerInputHandle>(null)
    const fileInputRef = useRef<HTMLInputElement>(null)

    // Load the real session from DB (if sessionId is set).
    const { data: session, isLoading: isSessionLoading, isError: isSessionError, error: sessionError } = useSession_(sessionId ?? '')

    // Check if the store has events for this session (handles CQRS lag).
    const storeEntry = useAgentSessionStore((s) => sessionId ? s.sessions[sessionId] : undefined)
    const hasStoreEvents = (storeEntry?.events?.length ?? 0) > 0

    // Reset pointer if session is truly not found (not just CQRS lag).
    useEffect(() => {
        if (!sessionId || !isSessionError || isStreaming) return
        if (hasStoreEvents) return
        const errorText = String(sessionError?.message ?? '').toLowerCase()
        const isNotFound =
            errorText.includes('not found') ||
            errorText.includes('404') ||
            errorText.includes('unknown session')
        if (!isNotFound) return
        resetSessionPointer()
    }, [sessionId, isSessionError, isStreaming, hasStoreEvents, resetSessionPointer, sessionError?.message])

    // Stub session pattern: keep SessionTimeline mounted while DB catches up.
    const effectiveSession = useMemo(() => {
        if (session) return session
        if (!sessionId) return null
        if (hasStoreEvents || isStreaming || isSessionLoading) {
            return create(AgentSessionSchema, {
                id: sessionId,
                status: SessionStatus.RUNNING,
                agentId,
                tenantId: '',
                turns: [],
                turnCount: 0,
                totalTokens: 0,
            })
        }
        return null
    }, [session, sessionId, isSessionLoading, isStreaming, hasStoreEvents])

    const handleSend = useCallback(async () => {
        const text = userInput.trim()
        if (!text) return
        setUserInput('')

        if (effectiveSession) {
            await sendMessage(text)
        } else {
            await startSession(text)
        }
    }, [userInput, effectiveSession, sendMessage, startSession])

    const handleKeyDown = useCallback(
        (e: React.KeyboardEvent) => {
            if (e.key === 'Enter' && !e.shiftKey) {
                e.preventDefault()
                handleSend()
            }
        },
        [handleSend],
    )

    const handleInputChange = useCallback((value: string, _cursor: number) => {
        setUserInput(value)
    }, [])

    // Render session timeline when we have an effective session
    if (effectiveSession) {
        return (
            <div className="flex flex-col h-full w-full">
                <div className="flex-1 overflow-hidden">
                    <SessionTimeline session={effectiveSession} hideStatusBar />
                </div>
            </div>
        )
    }

    // Empty state — no session yet, full composer
    return (
        <div className="flex flex-col h-full">
            <div className="flex-1 flex flex-col items-center justify-center text-brand-main-300">
                <Sparkles className="w-8 h-8 mb-3 text-brand-secondary-500/30" />
                <p className="text-sm">Message {agentName}...</p>
            </div>
            <div className="shrink-0 border-t border-brand-main-800/30">
                <div className="max-w-3xl mx-auto px-4 py-3">
                    <div className="relative rounded border border-brand-main-600 bg-brand-main-950 focus-within:ring-1 focus-within:ring-brand-secondary-500 transition-colors">
                        <MentionComposerInput
                            ref={composerRef}
                            value={userInput}
                            onValueCursorChange={handleInputChange}
                            onKeyDown={handleKeyDown}
                            placeholder={`Message ${agentName}... (type @ for files or subagents)`}
                        />
                        <div className="flex items-center justify-between px-2 pb-2">
                            <div className="flex items-center gap-0.5">
                                <input
                                    ref={fileInputRef}
                                    type="file"
                                    multiple
                                    className="hidden"
                                />
                                <Button
                                    size="xs"
                                    variant="transparent"
                                    title="Attach files"
                                    onClick={() => fileInputRef.current?.click()}
                                    className="rounded-sm text-white/35 hover:text-white/60 hover:bg-brand-main-800/50 transition-colors"
                                >
                                    <Paperclip className="w-4 h-4" />
                                </Button>
                                <Button
                                    size="xs"
                                    variant="transparent"
                                    title="Attach images"
                                    onClick={() => {
                                        const input = document.createElement('input')
                                        input.type = 'file'
                                        input.accept = 'image/*'
                                        input.multiple = true
                                        input.click()
                                    }}
                                    className="rounded-sm text-white/35 hover:text-white/60 hover:bg-brand-main-800/50 transition-colors"
                                >
                                    <ImageIcon className="w-4 h-4" />
                                </Button>
                            </div>
                            <div className="flex items-center gap-2">
                                {userInput.trim() && (
                                    <span className="text-[11px] text-brand-main-300 font-light hidden sm:flex items-center gap-1 select-none">
                                        <kbd className="bg-white/10 px-1.5 py-0.5 rounded text-[10px] font-mono opacity-50">&crarr;</kbd>
                                        to send &middot;
                                        <kbd className="bg-white/10 px-1.5 py-0.5 rounded text-[10px] font-mono opacity-50">&uArr;&crarr;</kbd>
                                        for newline
                                    </span>
                                )}
                                {userInput.trim() && (
                                    <Button
                                        size="xs"
                                        variant="default"
                                        type="button"
                                        onClick={handleSend}
                                        disabled={isStreaming}
                                    >
                                        <ArrowUp className="w-4 h-4" />
                                    </Button>
                                )}
                            </div>
                        </div>
                    </div>
                </div>
            </div>
        </div>
    )
}
