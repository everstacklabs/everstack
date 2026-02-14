import { useState, useEffect, useCallback, type ReactNode } from 'react'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { Check, Copy } from 'lucide-react'
import type { BundledLanguage } from 'shiki'

export const PROSE_CLASSES =
    'prose prose-sm prose-invert max-w-none prose-p:my-1 prose-headings:my-2 prose-ul:my-1 prose-ol:my-1 prose-li:my-0 prose-pre:my-0 prose-pre:bg-transparent prose-pre:border-0 prose-pre:p-0 prose-code:before:content-none prose-code:after:content-none prose-strong:text-white prose-a:text-brand-secondary-400'

// ── Shiki singleton ──────────────────────────────────────────────────────────

type Highlighter = Awaited<ReturnType<typeof import('shiki')['createHighlighter']>>

let highlighterPromise: Promise<Highlighter> | null = null
const loadedLangs = new Set<string>()

function getHighlighter(): Promise<Highlighter> {
    if (!highlighterPromise) {
        highlighterPromise = import('shiki').then((mod) =>
            mod.createHighlighter({
                themes: ['catppuccin-mocha'],
                langs: [],
            }),
        )
    }
    return highlighterPromise
}

// ── useShikiHighlight hook ───────────────────────────────────────────────────

function useShikiHighlight(code: string, language: string, enabled: boolean) {
    const [html, setHtml] = useState<string | null>(null)

    useEffect(() => {
        if (!enabled || !code) {
            setHtml(null)
            return
        }

        let cancelled = false

        ;(async () => {
            try {
                const highlighter = await getHighlighter()

                // Load the language grammar on demand
                const lang = language.toLowerCase() as BundledLanguage
                if (!loadedLangs.has(lang)) {
                    try {
                        await highlighter.loadLanguage(lang)
                        loadedLangs.add(lang)
                    } catch {
                        // Unknown language — fall back to plaintext
                        if (!loadedLangs.has('plaintext')) {
                            try {
                                await highlighter.loadLanguage('plaintext' as BundledLanguage)
                            } catch {
                                // plaintext might not need explicit loading
                            }
                            loadedLangs.add('plaintext')
                        }
                    }
                }

                if (cancelled) return

                const result = highlighter.codeToHtml(code, {
                    lang: loadedLangs.has(lang) ? lang : 'plaintext',
                    theme: 'catppuccin-mocha',
                })
                if (!cancelled) setHtml(result)
            } catch {
                // Highlighting failed — keep null to show fallback
            }
        })()

        return () => {
            cancelled = true
        }
    }, [code, language, enabled])

    return html
}

// ── CopyButton ───────────────────────────────────────────────────────────────

function CopyButton({ text }: { text: string }) {
    const [copied, setCopied] = useState(false)


    return (
        <button
            type="button"
            onClick={handleCopy}
            className="flex items-center gap-1 px-2 py-1 rounded text-[11px] text-white/40 hover:text-white/70 hover:bg-white/5 transition-colors"
            title="Copy code"
        >
            {copied ? (
                <Check className="w-3.5 h-3.5 text-green-400" />
            ) : (
                <Copy className="w-3.5 h-3.5" />
            )}
        </button>
    )
}

// ── HighlightedCodeBlock ─────────────────────────────────────────────────────

function HighlightedCodeBlock({
    code,
    language,
    enabled,
}: {
    code: string
    language: string
    enabled: boolean
}) {
    const highlighted = useShikiHighlight(code, language, enabled)

    return (
        <div className="group rounded-lg border border-brand-main-700 overflow-hidden my-2">
            {/* Header */}
            <div className="flex items-center justify-between px-3 py-1.5 bg-brand-main-900 border-b border-brand-main-700">
                <span className="text-[11px] font-mono text-white/40">
                    {language || 'text'}
                </span>
                <div className="opacity-0 group-hover:opacity-100 transition-opacity">
                    <CopyButton text={code} />
                </div>
            </div>
            {/* Body */}
            <div className="bg-brand-main-950 overflow-x-auto text-sm [&_pre]:!bg-transparent [&_pre]:!m-0 [&_pre]:p-3 [&_code]:!bg-transparent">
                {highlighted ? (
                    <div dangerouslySetInnerHTML={{ __html: highlighted }} />
                ) : (
                    <pre className="p-3 !m-0">
                        <code className="text-white/80">{code}</code>
                    </pre>
                )}
            </div>
        </div>
    )
}

// ── Custom renderers ─────────────────────────────────────────────────────────

function PreRenderer({
    children,
    isStreaming,
}: {
    children?: ReactNode
    node?: unknown
    isStreaming?: boolean
} & Record<string, unknown>) {
    // react-markdown renders <pre><code className="language-xxx">...</code></pre>
    // Extract the code element's props to get language and text
    if (
        children &&
        typeof children === 'object' &&
        'props' in (children as any)
    ) {
        const codeEl = children as React.ReactElement<{
            className?: string
            children?: ReactNode
        }>
        const className = codeEl.props?.className ?? ''
        const match = /language-(\w+)/.exec(className)
        const language = match ? match[1] : ''
        const code = extractText(codeEl.props?.children)

        return (
            <HighlightedCodeBlock
                code={code}
                language={language}
                enabled={!isStreaming}
            />
        )
    }

    // Fallback: render default <pre>
    return <pre className="p-3 bg-brand-main-950 rounded-lg border border-brand-main-700 overflow-x-auto my-2">{children}</pre>
}

function CodeRenderer(props: React.HTMLAttributes<HTMLElement> & { node?: unknown }) {
    const { children, className, node: _, ...rest } = props

    // Block code (has language-*) is handled by PreRenderer — pass through
    if (className && /language-/.test(className)) {
        return (
            <code className={className} {...rest}>
                {children}
            </code>
        )
    }

    // Inline code pill
    return (
        <code className="bg-brand-main-800 text-brand-secondary-300 rounded px-1.5 py-0.5 text-[13px]">
            {children}
        </code>
    )
}

/** Recursively extract text content from React children */
function extractText(node: ReactNode): string {
    if (typeof node === 'string') return node
    if (typeof node === 'number') return String(node)
    if (Array.isArray(node)) return node.map(extractText).join('')
    if (node && typeof node === 'object' && 'props' in node) {
        return extractText((node as React.ReactElement<{ children?: ReactNode }>).props.children)
    }
    return ''
}

// ── AgentMarkdown ────────────────────────────────────────────────────────────

interface AgentMarkdownProps {
    children: string
    isStreaming?: boolean
    className?: string
}

export function AgentMarkdown({
    children,
    isStreaming = false,
    className,
}: AgentMarkdownProps) {
    return (
        <div className={`${PROSE_CLASSES}${isStreaming ? ' streaming-cursor' : ''}${className ? ` ${className}` : ''}`}>
            <Markdown
                remarkPlugins={[remarkGfm]}
                components={{
                    pre: (props) => <PreRenderer {...props} isStreaming={isStreaming} />,
                    code: CodeRenderer,
                    a: ({ node: _, ...props }) => (
                        <a {...props} target="_blank" rel="noopener noreferrer" />
                    ),
                }}
            >
                {children}
            </Markdown>
        </div>
    )
}
