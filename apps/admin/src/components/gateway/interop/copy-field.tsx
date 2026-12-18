import { useState } from 'react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'

const { Button, CodeBlock, CodeBlockBody, CodeBlockContent, CodeBlockCopyButton, CodeBlockItem } = ui
const CODE_THEMES = { light: 'github-light', dark: 'catppuccin-mocha' }

async function copyText(value: string): Promise<boolean> {
    try {
        await navigator.clipboard.writeText(value)
        return true
    } catch {
        toast.error('Could not copy to the clipboard')
        return false
    }
}

/** A single-line value with a copy button. */
export function CopyField({
    value,
    label,
    onCopy,
    ariaLabel,
    wrap,
}: {
    value: string
    label?: string
    onCopy?: () => void
    ariaLabel?: string
    /** Show the whole value on several lines instead of truncating it. */
    wrap?: boolean
}) {
    const [copied, setCopied] = useState(false)
    return (
        <div className="flex items-center gap-2">
            <code className={`min-w-0 flex-1 ${wrap ? 'wrap-anywhere' : 'truncate'} rounded bg-brand-main-800/40 px-3 py-1.5 text-[13px] border border-brand-main-600/40 text-brand-main-100`}>
                {value}
            </code>
            <Button
                variant="outline"
                aria-label={ariaLabel}
                onClick={async () => {
                    if (await copyText(value)) {
                        onCopy?.()
                        setCopied(true)
                        setTimeout(() => setCopied(false), 1500)
                    }
                }}
            >
                {copied ? 'Copied' : (label ?? 'Copy')}
            </Button>
        </div>
    )
}

/** A multi-line, Shiki-highlighted code block with a copy button - matches the
 *  deployment detail / onboarding code blocks. */
export function CodeBox({
    code,
    language = 'bash',
    onCopy,
    copyLabel = 'Copy code',
}: {
    code: string
    language?: string
    onCopy?: () => void
    copyLabel?: string
}) {
    const data = [{ language, filename: `snippet.${language === 'bash' ? 'sh' : language}`, code }]
    return (
        <CodeBlock data={data} value={language} className="@container/snippet h-auto min-w-0 rounded-md border border-[var(--es-edge)] bg-brand-main-950">
            <CodeBlockBody>
                {(item) => (
                    <CodeBlockItem
                        key={item.language}
                        value={item.language}
                        className="relative bg-brand-main-950 text-[13px] leading-5 @min-[38rem]/snippet:[&_.line:first-child]:pr-14 @max-[38rem]/snippet:[&_code]:grid-cols-[minmax(0,1fr)] @max-[38rem]/snippet:[&_.line]:whitespace-pre-wrap @max-[38rem]/snippet:[&_.line]:wrap-anywhere @max-[38rem]/snippet:[&_.line]:before:hidden"
                    >
                        <div className="flex items-center justify-between gap-2 border-b border-[var(--es-edge)] py-1 pr-1 pl-4 @min-[38rem]/snippet:absolute @min-[38rem]/snippet:top-2 @min-[38rem]/snippet:right-2 @min-[38rem]/snippet:z-10 @min-[38rem]/snippet:border-0 @min-[38rem]/snippet:p-0">
                            <span className="font-mono text-xs text-brand-main-300 uppercase @min-[38rem]/snippet:hidden">{language}</span>
                            <CodeBlockCopyButton aria-label={copyLabel} size="sm" onCopy={onCopy} onError={() => toast.error('Could not copy to the clipboard')} />
                        </div>
                        <CodeBlockContent
                            language={language}
                            themes={CODE_THEMES}
                            className="!bg-brand-main-950 [&_.shiki]:!bg-transparent [&_pre]:!bg-transparent"
                        >
                            {item.code}
                        </CodeBlockContent>
                    </CodeBlockItem>
                )}
            </CodeBlockBody>
        </CodeBlock>
    )
}
