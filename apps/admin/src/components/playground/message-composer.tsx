import { useRef } from 'react'
import { Plus, X } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import {
  usePlaygroundStore,
  type ComposerMessage,
  type PlaygroundRole,
} from '@/stores/playground-store'
import {
  TemplateTextarea,
  templateVariableClass,
} from '@/components/evaluations/template-textarea'

// Shared by the plain and the highlighted textarea, so the highlight layer
// wraps exactly like the text the user types.
const messageText = 'px-3 py-2 text-sm leading-relaxed'

const placeholders = {
  system: 'Describe how the model should respond (optional)',
  user: 'Write a message or insert a variable…',
  assistant: 'Add a previous response for context…',
}

function MessageRow({
  variantId,
  message,
  removable,
  templating,
}: {
  variantId: string
  message: ComposerMessage
  removable: boolean
  templating: boolean
}) {
  const ref = useRef<HTMLTextAreaElement>(null)
  const { setMessageText, setMessageRole, removeMessage } = usePlaygroundStore()
  const insert = (variable: string) => {
    const el = ref.current!
    const start = el.selectionStart
    setMessageText(
      variantId,
      message.id,
      el.value.slice(0, start) + variable + el.value.slice(el.selectionEnd),
    )
    requestAnimationFrame(() => {
      el.focus()
      el.setSelectionRange(start + variable.length, start + variable.length)
    })
  }
  const label =
    message.role === 'system'
      ? 'System message'
      : message.role === 'assistant'
        ? 'Assistant message'
        : 'User message'
  return (
    <div className="rounded-lg border border-brand-main-600 bg-brand-main-900/60 transition-colors focus-within:border-[var(--es-edge-strong)]">
      <div className="flex items-center gap-2 px-3 pt-2 text-xs text-brand-main-100">
        <select
          aria-label="Message role"
          className="mr-auto cursor-pointer bg-transparent font-medium text-brand-main-50"
          value={message.role}
          onChange={(e) =>
            setMessageRole(
              variantId,
              message.id,
              e.target.value as PlaygroundRole,
            )
          }
        >
          <option value="system">System</option>
          <option value="user">User</option>
          <option value="assistant">Assistant</option>
        </select>
        {templating &&
          ['{{input}}', '{{expected}}'].map((variable) => (
            <button
              type="button"
              className={`${templateVariableClass} px-1 py-0.5 text-[11px] transition-colors hover:bg-[var(--es-press)]`}
              key={variable}
              title="Insert variable"
              onClick={() => insert(variable)}
            >
              {variable}
            </button>
          ))}
        {removable && (
          <button
            className="p-1 hover:text-danger"
            aria-label="Remove message"
            onClick={() => removeMessage(variantId, message.id)}
          >
            <X className="size-3.5" />
          </button>
        )}
      </div>
      {templating ? (
        <TemplateTextarea
          ref={ref}
          aria-label={label}
          value={message.text}
          onChange={(e) =>
            setMessageText(variantId, message.id, e.target.value)
          }
          placeholder={placeholders[message.role]}
          rows={message.role === 'system' ? 3 : 5}
          textClassName={messageText}
          className="min-h-16 resize-y placeholder:text-brand-main-200"
        />
      ) : (
        <textarea
          ref={ref}
          aria-label={label}
          value={message.text}
          onChange={(e) =>
            setMessageText(variantId, message.id, e.target.value)
          }
          placeholder={placeholders[message.role]}
          rows={message.role === 'system' ? 3 : 5}
          className={`${messageText} block min-h-16 w-full resize-y bg-transparent text-brand-main-50 outline-none placeholder:text-brand-main-200`}
        />
      )}
    </div>
  )
}

export function MessageComposer({ variantId }: { variantId: string }) {
  const task = usePlaygroundStore((s) =>
    s.variants.find((v) => v.id === variantId),
  )
  const addMessage = usePlaygroundStore((s) => s.addMessage)
  if (!task) return null
  return (
    <div className="flex flex-col gap-3">
      {task.messages.map((message) => (
        <MessageRow
          key={message.id}
          variantId={variantId}
          message={message}
          removable={task.messages.length > 1}
          templating={task.templating !== 'none'}
        />
      ))}
      <Button
        size="xs"
        variant="transparent"
        className="self-start text-brand-main-100"
        onClick={() => addMessage(variantId)}
      >
        <Plus className="size-3.5" />
        Add message
      </Button>
    </div>
  )
}
