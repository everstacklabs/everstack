import { useId, useRef, useState, type ClipboardEvent, type KeyboardEvent } from 'react'
import { Iconify } from '@everstack/ui/icons'
import { MUTED_TEXT_CLASS } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { MAX_EMAIL_RECIPIENTS, addAddresses, type AddResult } from '@/lib/alert-email-addresses'

/** Why the last entry was not added, in words for the line under the field. */
export function addressProblem(result: Pick<AddResult, 'invalid' | 'overflow'>, max = MAX_EMAIL_RECIPIENTS): string | null {
    if (result.invalid.length === 1) return `"${result.invalid[0]}" is not an email address.`
    if (result.invalid.length > 1) return `${result.invalid.length} entries are not email addresses: ${result.invalid.join(', ')}.`
    if (result.overflow.length > 0) return `An email target can have at most ${max} addresses.`
    return null
}

type EmailAddressInputProps = {
    id?: string
    addresses: string[]
    onChange: (addresses: string[]) => void
    /** Text typed but not yet turned into an address; the form adds it on save. */
    draft: string
    onDraftChange: (draft: string) => void
    max?: number
    disabled?: boolean
}

/**
 * Addresses as removable chips. Enter, comma, space, a paste or leaving
 * the field turns the typed text into chips; anything that is not an
 * address stays in the field with a note under it.
 */
export function EmailAddressInput({
    id,
    addresses,
    onChange,
    draft,
    onDraftChange,
    max = MAX_EMAIL_RECIPIENTS,
    disabled,
}: EmailAddressInputProps) {
    const inputRef = useRef<HTMLInputElement>(null)
    const fallbackId = useId()
    const inputId = id ?? fallbackId
    const noteId = `${inputId}-note`
    const [problem, setProblem] = useState<string | null>(null)
    const full = addresses.length >= max

    const commit = (text: string) => {
        if (!text.trim()) {
            onDraftChange('')
            return
        }
        const result = addAddresses(addresses, text, max)
        if (result.addresses.length !== addresses.length) onChange(result.addresses)
        // Keep what could not be added in the field so it can be fixed.
        onDraftChange(result.invalid.join(', '))
        setProblem(addressProblem(result, max))
    }

    const remove = (index: number) => {
        onChange(addresses.filter((_, i) => i !== index))
        setProblem(null)
        inputRef.current?.focus()
    }

    const handleKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
        if (e.key === 'Enter' || e.key === ',' || e.key === ';' || (e.key === ' ' && draft.trim())) {
            e.preventDefault()
            commit(draft)
            return
        }
        if (e.key === 'Backspace' && draft === '' && addresses.length > 0) {
            e.preventDefault()
            onChange(addresses.slice(0, -1))
            setProblem(null)
        }
    }

    const handlePaste = (e: ClipboardEvent<HTMLInputElement>) => {
        const text = e.clipboardData.getData('text')
        if (!/[\s,;]/.test(text.trim())) return
        e.preventDefault()
        commit(`${draft} ${text}`)
    }

    return (
        <div className="space-y-1.5">
            <div
                onClick={() => inputRef.current?.focus()}
                className={cn(
                    'flex min-h-8 w-full cursor-text flex-wrap items-center gap-1 rounded-md border border-brand-main-500 bg-brand-main-700 px-1.5 py-1 text-sm transition-colors',
                    'focus-within:border-brand-main-400 focus-within:ring-2 focus-within:ring-brand-secondary-500/30',
                    problem && 'border-danger-border',
                    disabled && 'pointer-events-none opacity-60',
                )}
            >
                {addresses.map((address, index) => (
                    <span
                        key={address}
                        className="inline-flex max-w-full items-center gap-1 rounded bg-white/[0.08] py-0.5 pr-0.5 pl-1.5 text-xs text-brand-main-50 light:bg-black/[0.06]"
                    >
                        <span className="truncate">{address}</span>
                        <button
                            type="button"
                            onClick={(e) => {
                                e.stopPropagation()
                                remove(index)
                            }}
                            className="grid size-4 shrink-0 place-items-center rounded text-brand-main-300 outline-none hover:bg-white/10 hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-brand-secondary-500/50 light:hover:bg-black/10"
                        >
                            <span className="sr-only">Remove {address}</span>
                            <Iconify.Icon icon="lucide:x" className="size-3" />
                        </button>
                    </span>
                ))}
                <input
                    ref={inputRef}
                    id={inputId}
                    type="text"
                    inputMode="email"
                    autoComplete="off"
                    autoCapitalize="off"
                    spellCheck={false}
                    value={draft}
                    disabled={disabled}
                    onChange={(e) => {
                        onDraftChange(e.target.value)
                        if (problem) setProblem(null)
                    }}
                    onKeyDown={handleKeyDown}
                    onPaste={handlePaste}
                    onBlur={() => commit(draft)}
                    placeholder={addresses.length === 0 ? 'oncall@company.com' : full ? '' : 'Add another'}
                    aria-describedby={noteId}
                    aria-invalid={problem ? true : undefined}
                    className="h-6 min-w-[10ch] flex-1 bg-transparent px-1 text-sm text-white outline-none placeholder:text-white/30 light:text-brand-main-50 light:placeholder:text-black/30"
                />
            </div>
            <p id={noteId} aria-live="polite" className={cn('text-xs', problem ? 'text-danger' : MUTED_TEXT_CLASS)}>
                {problem ?? (
                    <>
                        Separate addresses with a comma or Enter.{' '}
                        <span className="font-mono tabular-nums">
                            {addresses.length}/{max}
                        </span>
                    </>
                )}
            </p>
        </div>
    )
}
