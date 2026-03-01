import { useState, useEffect, useCallback, useMemo, type ReactNode } from 'react'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { Check, Copy } from 'lucide-react'
import type { BundledLanguage } from 'shiki'

// Shared base: no Tailwind Typography plugin — we control ALL spacing via custom renderers.
const BASE_CLASSES =
    'max-w-none text-sm text-white/80 [&_strong]:text-white [&_a]:text-brand-secondary-400 [&_a]:underline [&_a]:underline-offset-2 [&_a]:decoration-brand-secondary-400/30 hover:[&_a]:decoration-brand-secondary-400/60 [&_code]:before:content-none [&_code]:after:content-none [&_img]:rounded-lg [&_img]:border [&_img]:border-brand-main-700'

const COMPACT_PROSE_CLASSES = `${BASE_CLASSES} leading-snug`
const CHAT_PROSE_CLASSES = `${BASE_CLASSES} leading-normal`

const FENCED_CODE_BLOCK_REGEX = /(```[\s\S]*?```|~~~[\s\S]*?~~~)/g

function normalizeChatTextSegment(segment: string): string {
    let normalized = segment
        // Normalize trailing spaces and tame runaway blank lines.
        .replace(/[ \t]+\n/g, '\n')
        .replace(/\n{3,}/g, '\n\n')
        // Keep headings and list blocks visually tight in chat.
        .replace(/\n{2,}(?=\s*#{1,6}\s)/g, '\n')
        .replace(/(#{1,6}[^\n]*)\n{2,}/g, '$1\n')
        .replace(/\n{2,}(?=\s*(?:[-*+]|\d+\.)\s)/g, '\n')
        .replace(/((?:[-*+]|\d+\.)\s[^\n]*)\n{2,}/g, '$1\n')
        .replace(/\n{2,}(?=\s*(?:---+|\*\*\*+|___+)\s*$)/gm, '\n')

    // Avoid preserving large trailing whitespace-only blocks at the end.
    normalized = normalized.replace(/\n{3,}$/g, '\n\n')
    return normalized
}

function normalizeChatMarkdown(markdown: string): string {
    if (!markdown) return markdown

    const normalizedLineEndings = markdown.replace(/\r\n?/g, '\n')
    const segments = normalizedLineEndings.split(FENCED_CODE_BLOCK_REGEX)

    return segments
        .map((segment, index) => {
            // Odd segments are fenced code blocks; keep them verbatim.
            if (index % 2 === 1) return segment
            return normalizeChatTextSegment(segment)
        })
        .join('')
}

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

            ; (async () => {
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

function PRenderer({
    children,
    node: _,
    variant = 'compact',
    ...props
}: React.HTMLAttributes<HTMLParagraphElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    // Some model outputs include whitespace-only paragraph blocks that create visual gaps.
    const text = extractText(children).replace(/\u00a0/g, ' ').trim()
    if (!text) return null

    return (
        <p className={variant === 'chat' ? 'my-0.5 leading-normal' : 'my-0 leading-snug'} {...props}>
            {children}
        </p>
    )
}

// ── Table renderers ──────────────────────────────────────────────────────────

function TableRenderer({
    children,
    node: _,
    variant = 'compact',
    ...props
}: React.HTMLAttributes<HTMLTableElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    return (
        <div className={variant === 'chat' ? 'my-1.5 overflow-x-auto rounded-lg border border-brand-main-700' : 'my-1 overflow-x-auto rounded-lg border border-brand-main-700'}>
            <table className="min-w-full divide-y divide-brand-main-700 text-sm" {...props}>
                {children}
            </table>
        </div>
    )
}

function TheadRenderer({ children, node: _, ...props }: React.HTMLAttributes<HTMLTableSectionElement> & { node?: unknown }) {
    return (
        <thead className="bg-brand-main-900/80" {...props}>
            {children}
        </thead>
    )
}

function TbodyRenderer({ children, node: _, ...props }: React.HTMLAttributes<HTMLTableSectionElement> & { node?: unknown }) {
    return (
        <tbody className="divide-y divide-brand-main-700/50 bg-brand-main-950/50" {...props}>
            {children}
        </tbody>
    )
}

function TrRenderer({ children, node: _, ...props }: React.HTMLAttributes<HTMLTableRowElement> & { node?: unknown }) {
    return (
        <tr className="transition-colors hover:bg-brand-main-800/30" {...props}>
            {children}
        </tr>
    )
}

function ThRenderer({ children, node: _, ...props }: React.ThHTMLAttributes<HTMLTableCellElement> & { node?: unknown }) {
    return (
        <th className="px-3 py-2 text-left text-xs font-semibold text-white/70 whitespace-nowrap" {...props}>
            {children}
        </th>
    )
}

function TdRenderer({ children, node: _, ...props }: React.TdHTMLAttributes<HTMLTableCellElement> & { node?: unknown }) {
    return (
        <td className="px-3 py-2 text-sm text-white/60" {...props}>
            {children}
        </td>
    )
}

// ── Blockquote renderer ──────────────────────────────────────────────────────

function BlockquoteRenderer({
    children,
    node: _,
    variant = 'compact',
    ...props
}: React.HTMLAttributes<HTMLQuoteElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    return (
        <blockquote
            className={variant === 'chat'
                ? 'my-1.5 border-l-2 border-brand-secondary-500/40 pl-3 text-white/70 italic [&>p]:my-0.5'
                : 'my-0.5 border-l-2 border-brand-secondary-500/40 pl-4 text-white/60 italic [&>p]:my-0'}
            {...props}
        >
            {children}
        </blockquote>
    )
}

// ── Horizontal rule renderer ─────────────────────────────────────────────────

function HrRenderer({
    node: _,
    variant = 'compact',
    ...props
}: React.HTMLAttributes<HTMLHRElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    if (variant === 'chat') {
        return <hr className="my-0.5 border-brand-main-800/70" {...props} />
    }
    return <hr className="my-1 border-brand-main-700/50" {...props} />
}

// ── Heading renderers ────────────────────────────────────────────────────────

function H1Renderer({
    children,
    node: _,
    variant = 'compact',
    ...props
}: React.HTMLAttributes<HTMLHeadingElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    return (
        <h1
            className={variant === 'chat'
                ? 'text-lg font-bold text-white mt-1.5 mb-0.5'
                : 'text-lg font-bold text-white mt-1.5 mb-0.5 pb-0.5 border-b border-brand-main-700/40'}
            {...props}
        >
            {children}
        </h1>
    )
}

function H2Renderer({
    children,
    node: _,
    variant = 'compact',
    ...props
}: React.HTMLAttributes<HTMLHeadingElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    return (
        <h2
            className={variant === 'chat'
                ? 'text-base font-semibold text-white mt-1.5 mb-0.5'
                : 'text-base font-semibold text-white mt-1.5 mb-0.5 pb-0.5 border-b border-brand-main-700/30'}
            {...props}
        >
            {children}
        </h2>
    )
}

function H3Renderer({
    children,
    node: _,
    variant = 'compact',
    ...props
}: React.HTMLAttributes<HTMLHeadingElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    return (
        <h3 className={variant === 'chat' ? 'text-sm font-semibold text-white mt-1 mb-0.5' : 'text-sm font-semibold text-white mt-1 mb-0'} {...props}>
            {children}
        </h3>
    )
}

function H4Renderer({
    children,
    node: _,
    variant = 'compact',
    ...props
}: React.HTMLAttributes<HTMLHeadingElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    return (
        <h4 className={variant === 'chat' ? 'text-sm font-medium text-white/90 mt-1 mb-0.5' : 'text-sm font-medium text-white/90 mt-1 mb-0'} {...props}>
            {children}
        </h4>
    )
}

// ── List renderers ───────────────────────────────────────────────────────────

function UlRenderer({
    children,
    node: _,
    variant = 'compact',
    ...props
}: React.HTMLAttributes<HTMLUListElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    return (
        <ul
            className={variant === 'chat'
                ? 'my-0.5 ml-1 space-y-0 list-disc list-outside pl-5 marker:text-white/35'
                : 'my-0 ml-1 space-y-0 list-disc list-outside pl-4 marker:text-white/25'}
            {...props}
        >
            {children}
        </ul>
    )
}

function OlRenderer({
    children,
    node: _,
    variant = 'compact',
    ...props
}: React.OlHTMLAttributes<HTMLOListElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    return (
        <ol
            className={variant === 'chat'
                ? 'my-0.5 ml-1 space-y-0 list-decimal list-outside pl-5 marker:text-white/50'
                : 'my-0 ml-1 space-y-0 list-decimal list-outside pl-4 marker:text-white/40'}
            {...props}
        >
            {children}
        </ol>
    )
}

function LiRenderer({
    children,
    node: _,
    variant = 'compact',
    ...props
}: React.LiHTMLAttributes<HTMLLIElement> & { node?: unknown; variant?: 'compact' | 'chat' }) {
    return (
        <li
            className={variant === 'chat'
                ? 'text-white/85 leading-normal pl-1 [&>p]:my-0'
                : 'text-white/80 leading-normal pl-1 [&>p]:my-0'}
            {...props}
        >
            {children}
        </li>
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
    variant?: 'compact' | 'chat'
}

export function AgentMarkdown({
    children,
    isStreaming = false,
    className,
    variant = 'compact',
}: AgentMarkdownProps) {
    const proseClasses = variant === 'chat' ? CHAT_PROSE_CLASSES : COMPACT_PROSE_CLASSES
    const renderedContent = useMemo(
        () => (variant === 'chat' ? normalizeChatMarkdown(children) : children),
        [children, variant],
    )
    return (
        <div className={`${proseClasses}${isStreaming ? ' streaming-cursor' : ''}${className ? ` ${className}` : ''}`}>
            <Markdown
                remarkPlugins={[remarkGfm]}
                components={{
                    p: (props) => <PRenderer {...props} variant={variant} />,
                    pre: (props) => <PreRenderer {...props} isStreaming={isStreaming} />,
                    code: CodeRenderer,
                    a: ({ node: _, children, href, ...props }) => {
                        // Render image links as inline images with a click-to-open link
                        if (href && /\.(png|jpe?g|gif|webp|svg|bmp|ico)(\?|$)/i.test(href)) {
                            return (
                                <a href={href} target="_blank" rel="noopener noreferrer" className="block my-1.5 no-underline" {...props}>
                                    <img
                                        src={href}
                                        alt={typeof children === 'string' ? children : ''}
                                        className="max-w-[320px] max-h-[240px] rounded-lg border border-brand-main-700 object-contain"
                                        loading="lazy"
                                    />
                                </a>
                            )
                        }
                        return (
                            <a href={href} target="_blank" rel="noopener noreferrer" {...props}>{children}</a>
                        )
                    },
                    // Tables
                    table: (props) => <TableRenderer {...props} variant={variant} />,
                    thead: TheadRenderer,
                    tbody: TbodyRenderer,
                    tr: TrRenderer,
                    th: ThRenderer,
                    td: TdRenderer,
                    // Block elements
                    blockquote: (props) => <BlockquoteRenderer {...props} variant={variant} />,
                    hr: (props) => <HrRenderer {...props} variant={variant} />,
                    // Headings
                    h1: (props) => <H1Renderer {...props} variant={variant} />,
                    h2: (props) => <H2Renderer {...props} variant={variant} />,
                    h3: (props) => <H3Renderer {...props} variant={variant} />,
                    h4: (props) => <H4Renderer {...props} variant={variant} />,
                    // Lists
                    ul: (props) => <UlRenderer {...props} variant={variant} />,
                    ol: (props) => <OlRenderer {...props} variant={variant} />,
                    li: (props) => <LiRenderer {...props} variant={variant} />,
                }}
            >
                {renderedContent}
            </Markdown>
        </div>
    )
}
