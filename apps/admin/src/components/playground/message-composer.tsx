import { ui } from '@everstack/ui'
import { Plus, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import {
    usePlaygroundStore,
    type ComposerMessage,
    type PlaygroundRole,
} from '@/stores/playground-store'

const { Button, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } = ui

const ROLES: PlaygroundRole[] = ['system', 'user', 'assistant']

const roleStyles: Record<PlaygroundRole, string> = {
    system: 'text-amber-300/90 border-amber-400/30 bg-amber-400/5',
    user: 'text-brand-secondary-300 border-brand-secondary-500/30 bg-brand-secondary-500/5',
    assistant: 'text-emerald-300/90 border-emerald-400/30 bg-emerald-400/5',
}

const rolePlaceholders: Record<PlaygroundRole, string> = {
    system: 'Set the behavior of the model (optional)',
    user: 'What should the model do?',
    assistant: 'Prior assistant turn (for multi-turn context)',
}

function MessageRow({ message }: { message: ComposerMessage }) {
    const setMessageText = usePlaygroundStore((s) => s.setMessageText)
    const setMessageRole = usePlaygroundStore((s) => s.setMessageRole)
    const removeMessage = usePlaygroundStore((s) => s.removeMessage)

    return (
        <div className="group rounded border border-brand-main-600 bg-brand-main-800/40 focus-within:border-brand-secondary-500/50 transition-colors">
            <div className="flex items-center justify-between px-2 pt-1.5">
                <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                        <button
                            type="button"
                            className={cn(
                                'rounded border px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide transition-colors',
                                roleStyles[message.role],
                            )}
                        >
                            {message.role}
                        </button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent
                        align="start"
                        className="bg-brand-main-900 border-brand-main-500 min-w-[8rem]"
                    >
                        {ROLES.map((role) => (
                            <DropdownMenuItem
                                key={role}
                                className="text-xs text-white/80 capitalize light:text-black/80"
                                onSelect={() => setMessageRole(message.id, role)}
                            >
                                {role}
                            </DropdownMenuItem>
                        ))}
                    </DropdownMenuContent>
                </DropdownMenu>
                <button
                    type="button"
                    onClick={() => removeMessage(message.id)}
                    className="p-0.5 rounded text-white/0 group-hover:text-white/40 hover:!text-rose-400 transition-colors light:text-black/0 light:group-hover:text-black/40"
                    title="Remove message"
                >
                    <X className="h-3 w-3" />
                </button>
            </div>
            <textarea
                value={message.text}
                onChange={(e) => setMessageText(message.id, e.target.value)}
                placeholder={rolePlaceholders[message.role]}
                rows={message.role === 'system' ? 3 : 4}
                className="w-full bg-transparent text-xs text-zinc-200 px-2 py-1.5 outline-none font-mono resize-y placeholder:text-white/25 light:placeholder:text-black/25"
            />
        </div>
    )
}

/**
 * Editable conversation: a list of role-tagged messages shared by every
 * variant column. Lives in the persisted playground store.
 */
export function MessageComposer() {
    const messages = usePlaygroundStore((s) => s.messages)
    const addMessage = usePlaygroundStore((s) => s.addMessage)

    return (
        <div className="flex flex-col gap-2">
            {messages.map((m) => (
                <MessageRow key={m.id} message={m} />
            ))}
            <Button
                size="sm"
                variant="ghost"
                onClick={addMessage}
                className="self-start text-xs text-white/50 hover:text-white light:text-black/50 light:hover:text-brand-main-50"
            >
                <Plus className="h-3 w-3 mr-1" /> Message
            </Button>
        </div>
    )
}
