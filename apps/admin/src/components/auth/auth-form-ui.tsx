import { useEffect, useRef } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import { Icon } from '@iconify/react'
import { ui } from '@everstack/ui'
import { cn } from '@/lib/utils'

const { Button, Input, Label } = ui

/**
 * Shared parts for every auth page: heading, notice, field and actions.
 * Pages compose these inside `AuthLayout` so type, spacing and colour stay
 * the same from page to page, and match the cloud console's auth pages.
 *
 * Nothing here reads the router or the auth hooks: the parts only draw.
 */

/** Link colour on auth pages: ink text, underline on hover. */
export const authLinkClass = 'font-medium text-brand-main-50 underline-offset-4 hover:underline'

/**
 * Inputs are 16px below `md` so iOS Safari does not zoom the page when a
 * field takes focus. It has to be a fixed 16px: compact density shrinks the
 * `text-base` token to 14px, which would bring the zoom back.
 */
const authInputClass = 'h-10 max-md:text-[16px] md:text-sm aria-invalid:border-danger-solid'

interface AuthHeadingProps {
    title: string
    description?: ReactNode
    /** An icon tile shown above the title, for single-purpose screens. */
    badge?: ReactNode
}

export function AuthHeading({ title, description, badge }: AuthHeadingProps) {
    return (
        <div>
            {badge ? <div className="mb-4">{badge}</div> : null}
            <h1 className="font-head text-2xl font-semibold leading-tight tracking-tight text-white light:text-brand-main-50">
                {title}
            </h1>
            {description ? <p className="mt-2 text-sm leading-6 text-brand-main-200">{description}</p> : null}
        </div>
    )
}

export type AuthBadgeTone = 'neutral' | 'danger'

const badgeToneClass: Record<AuthBadgeTone, string> = {
    neutral: 'border-brand-main-600 bg-brand-main-800 text-brand-main-100',
    danger: 'border-danger-border bg-danger-surface text-danger',
}

/** The square icon above the heading on single-purpose screens. */
export function AuthBadgeIcon({ icon, tone = 'neutral' }: { icon: string; tone?: AuthBadgeTone }) {
    return (
        <span
            className={`inline-flex size-10 items-center justify-center rounded-md border ${badgeToneClass[tone]}`}
        >
            <Icon icon={icon} className="size-5" aria-hidden="true" />
        </span>
    )
}

/** Emphasis inside a heading lede, for an email address or a name. */
export function AuthStrong({ children, ...props }: ComponentProps<'strong'>) {
    return (
        <strong {...props} className="font-medium text-brand-main-50">
            {children}
        </strong>
    )
}

export type AuthNoticeTone = 'error' | 'warning' | 'neutral'

const noticeToneClass: Record<AuthNoticeTone, string> = {
    error: 'border-danger-border bg-danger-surface text-danger',
    warning: 'border-warning-border bg-warning-surface text-warning',
    neutral: 'border-brand-main-600 bg-brand-main-800 text-brand-main-100',
}

const noticeIcon: Record<AuthNoticeTone, string> = {
    error: 'lucide:circle-alert',
    warning: 'lucide:triangle-alert',
    neutral: 'lucide:circle-check',
}

/**
 * A boxed message. Errors and warnings are alerts so screen readers announce
 * them at once; neutral notices are polite status messages. Extra props
 * (such as the replay mask) land on the box.
 */
export function AuthNotice({
    tone,
    icon,
    children,
    focusOnShow = false,
    ...props
}: {
    tone: AuthNoticeTone
    /** Overrides the tone's icon. */
    icon?: string
    children: ReactNode
    /**
     * Moves focus here when the notice appears. Set it for notices that
     * report a failed submit, so keyboard and screen reader users land on
     * the error.
     */
    focusOnShow?: boolean
} & Omit<ComponentProps<'div'>, 'children' | 'role' | 'className'>) {
    const ref = useRef<HTMLDivElement>(null)
    useEffect(() => {
        if (focusOnShow) ref.current?.focus()
    }, [focusOnShow])
    return (
        <div
            {...props}
            ref={ref}
            role={tone === 'neutral' ? 'status' : 'alert'}
            tabIndex={focusOnShow ? -1 : undefined}
            className={`flex items-start gap-2.5 rounded-lg border px-3.5 py-3 text-sm leading-5 outline-none ${noticeToneClass[tone]}`}
        >
            <Icon icon={icon ?? noticeIcon[tone]} className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <div className="min-w-0">{children}</div>
        </div>
    )
}

type AuthFieldProps = Omit<ComponentProps<'input'>, 'id'> & {
    id: string
    label: ReactNode
    hint?: string
    error?: ReactNode
}

/**
 * Label, input, and either a hint or an error under it. The error replaces
 * the hint, marks the input invalid and is what the input describes. Errors
 * only appear after a submit, so the input takes focus when one does.
 */
export function AuthField({ id, label, hint, error, className, ...inputProps }: AuthFieldProps) {
    const describedBy = error ? `${id}-error` : hint ? `${id}-hint` : undefined
    const inputRef = useRef<HTMLInputElement>(null)
    const hasError = Boolean(error)
    useEffect(() => {
        if (hasError) inputRef.current?.focus()
    }, [hasError])
    return (
        <div className="grid gap-2">
            <Label htmlFor={id}>{label}</Label>
            <Input
                ref={inputRef}
                id={id}
                aria-invalid={error ? true : undefined}
                aria-describedby={describedBy}
                className={cn(authInputClass, className)}
                {...inputProps}
            />
            {error ? (
                <div id={`${id}-error`} role="alert" className="grid gap-1 text-sm">
                    {error}
                </div>
            ) : hint ? (
                <p id={`${id}-hint`} className="text-xs text-brand-main-200">
                    {hint}
                </p>
            ) : null}
        </div>
    )
}

/** The danger line under a field. */
export function AuthFieldError({ children, ...props }: ComponentProps<'p'>) {
    return (
        <p {...props} className="text-danger">
            {children}
        </p>
    )
}

/** Spinner shown inside a button while its action runs. */
export function AuthSpinner() {
    return (
        <Icon
            icon="lucide:loader-circle"
            className="size-4 animate-spin motion-reduce:animate-none"
            aria-hidden="true"
        />
    )
}

/** A centred secondary line under a form: a switch or a way back. */
export function AuthAlt({ children }: { children: ReactNode }) {
    return <p className="text-center text-sm text-brand-main-200">{children}</p>
}

/** A text-styled button for `AuthAlt`, drawn like an auth link. */
export function AuthTextButton({ children, onClick }: { children: ReactNode; onClick: () => void }) {
    return (
        <Button
            type="button"
            variant="link"
            onClick={onClick}
            className={cn('h-auto p-0 text-sm has-[>svg]:px-0 active:scale-100', authLinkClass)}
        >
            {children}
        </Button>
    )
}

/** Stacked full-width buttons. */
export function AuthActions({ children }: { children: ReactNode }) {
    return <div className="grid gap-2">{children}</div>
}
