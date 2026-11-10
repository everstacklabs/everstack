import type { ReactNode, Ref } from 'react'
import { ui } from '@everstack/ui'
import { BotLogo } from './bot-logo'

const { Sheet, SheetBody, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } = ui

/** The side panel every bot flow opens in: the bot's mark and a title that
 *  stay put, one scrolling body, and the actions pinned at the bottom. */
export function BotSheet({
    open,
    onOpenChange,
    kind,
    title,
    description,
    bodyRef,
    footer,
    children,
}: {
    open: boolean
    onOpenChange: (open: boolean) => void
    /** Shows this kind's mark beside the title. */
    kind?: string
    title: string
    description?: string
    /** The scrolling element, for callers that need to scroll it. */
    bodyRef?: Ref<HTMLDivElement>
    footer: ReactNode
    children: ReactNode
}) {
    return (
        <Sheet open={open} onOpenChange={onOpenChange}>
            <SheetContent className="flex w-full flex-col gap-0 border-l-brand-main-500 bg-brand-main-900 sm:max-w-2xl">
                <SheetHeader className="min-w-0 items-center gap-3 py-3 pl-2">
                    {kind && <BotLogo kind={kind} size="md" />}
                    <div className="min-w-0">
                        <SheetTitle className="truncate text-base font-semibold text-white light:text-brand-main-50">
                            {title}
                        </SheetTitle>
                        {description && (
                            <SheetDescription className="mt-0.5 text-xs leading-5 text-white/60 light:text-black/60">
                                {description}
                            </SheetDescription>
                        )}
                    </div>
                </SheetHeader>
                <SheetBody ref={bodyRef} className="scrollbar-macos min-w-0 overflow-x-hidden px-5 py-5">
                    {children}
                </SheetBody>
                <SheetFooter className="px-5 py-3">{footer}</SheetFooter>
            </SheetContent>
        </Sheet>
    )
}

/** The row of actions at the bottom of a bot sheet, with an optional error
 *  above it so a failure is visible wherever the body is scrolled. */
export function BotSheetActions({ error, children }: { error?: ReactNode; children: ReactNode }) {
    return (
        <>
            {error && (
                <p role="alert" className="text-sm text-danger">
                    {error}
                </p>
            )}
            <div className="flex justify-end gap-2">{children}</div>
        </>
    )
}
