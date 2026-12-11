import { Plus, X } from 'lucide-react'
import {
    usePlaygroundStore,
    type ComposerMessage,
    type PlaygroundRole,
} from '@/stores/playground-store'
import { ui } from '@everstack/ui'
import { QUIET_BUTTON, QUIET_ICON_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@everstack/utils/functions/cn'

const { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } = ui

const ROLES: PlaygroundRole[] = ['system', 'user', 'assistant']

const ROLE_LABELS: Record<PlaygroundRole, string> = {
    system: 'System',
    user: 'User',
    assistant: 'Assistant',
}

const rolePlaceholders: Record<PlaygroundRole, string> = {
    system: 'Set the behavior of the model (optional)',
    user: 'What should the model do? Use {{input}} to insert each row.',
    assistant: 'Prior assistant turn (for multi-turn context)',
}

function MessageRow({ variantId, message }: { variantId: string; message: ComposerMessage }) {
    const setMessageText = usePlaygroundStore((s) => s.setMessageText)
    const setMessageRole = usePlaygroundStore((s) => s.setMessageRole)
    const removeMessage = usePlaygroundStore((s) => s.removeMessage)

    return (
        <div className="group border-b border-[var(--es-edge)] py-3 last:border-b-0">
            <div className="mb-2 flex items-center justify-between">
                <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                        <button
                            type="button"
                            className="inline-flex h-6 items-center rounded-[5px] bg-[var(--es-control-bg)] px-2 text-xs font-medium text-brand-main-200 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)] outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] data-[state=open]:text-brand-main-50"
                        >
                            {ROLE_LABELS[message.role]}
                        </button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="start" className="min-w-32">
                        {ROLES.map((role) => (
                            <DropdownMenuItem
                                key={role}
                                className="text-[13px]"
                                onSelect={() => setMessageRole(variantId, message.id, role)}
                            >
                                {ROLE_LABELS[role]}
                            </DropdownMenuItem>
                        ))}
                    </DropdownMenuContent>
                </DropdownMenu>
                <button
                    type="button"
                    onClick={() => removeMessage(variantId, message.id)}
                    className={cn(
                        QUIET_ICON_BUTTON,
                        'size-6 opacity-0 group-hover:opacity-100 focus-visible:opacity-100',
                    )}
                    aria-label="Remove message"
                >
                    <X className="size-3.5" />
                </button>
            </div>
            <textarea
                value={message.text}
                onChange={(e) => setMessageText(variantId, message.id, e.target.value)}
                placeholder={rolePlaceholders[message.role]}
                rows={message.role === 'system' ? 3 : 4}
                className="w-full resize-y bg-transparent text-[13px] leading-relaxed text-brand-main-50 outline-none placeholder:text-brand-main-450"
            />
        </div>
    )
}

/**
 * Editable conversation for a single task column: a list of role-tagged
 * messages owned by that variant. Lives in the persisted playground store.
 */
export function MessageComposer({ variantId }: { variantId: string }) {
    const messages = usePlaygroundStore(
        (s) => s.variants.find((v) => v.id === variantId)?.messages ?? EMPTY_MESSAGES,
    )
    const addMessage = usePlaygroundStore((s) => s.addMessage)

    return (
        <div className="flex flex-col gap-1">
            {messages.map((m) => (
                <MessageRow key={m.id} variantId={variantId} message={m} />
            ))}
            <button type="button" onClick={() => addMessage(variantId)} className={cn(QUIET_BUTTON, '-ml-2 self-start')}>
                <Plus aria-hidden /> Message
            </button>
        </div>
    )
}

const EMPTY_MESSAGES: ComposerMessage[] = []
