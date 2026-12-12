import { useState } from 'react'
import { ui } from '@everstack/ui'
import { ArrowUpRight, CloudOff, RefreshCw } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'

const { Button } = ui

/** The gateway settings that turn memory on (cmd/config/gateway, features). */
export const MEMORY_CONFIG = `features:
  enable_memory: true
  memory:
    backend: pgvector`

/**
 * The gateway has memory off: every memory call answers "memory backend not
 * configured". Not an empty list and not an outage, so the page names the
 * settings to change. Turning memory on happens in the gateway's config and
 * needs a restart; there is no switch for it in the console.
 */
export function MemoryOff({ onCheckAgain, checking }: { onCheckAgain: () => void; checking: boolean }) {
    const [copied, setCopied] = useState(false)
    const copy = () => {
        void navigator.clipboard?.writeText(MEMORY_CONFIG).then(() => {
            setCopied(true)
            setTimeout(() => setCopied(false), 1500)
        })
    }
    return (
        <section className="px-4 py-6">
            <CloudOff className="size-5 text-brand-main-300" aria-hidden />
            <h2 className="mt-3 text-[15px] font-medium text-brand-main-50">Memory is turned off on this gateway</h2>
            <p className="mt-1 max-w-xl text-[13px] text-brand-main-300">
                Configure a vector store and an embedding model before enabling memory. For pgvector, set these gateway settings and
                restart the gateway.
            </p>
            <pre className="mt-3 w-fit rounded-lg bg-[var(--es-hover)] px-3.5 py-3 font-mono text-xs leading-5 text-brand-main-100 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
                {MEMORY_CONFIG}
            </pre>
            <div className="mt-3 flex flex-wrap items-center gap-2">
                <Button variant="outline" className="h-7 gap-1.5 px-2.5 text-xs" onClick={onCheckAgain} disabled={checking}>
                    <RefreshCw className={cn('size-3.5', checking && 'animate-spin')} aria-hidden />
                    {checking ? 'Checking...' : 'Check again'}
                </Button>
                <button type="button" onClick={copy} className="h-7 rounded-md px-2 text-xs text-brand-main-200 hover:bg-[var(--es-hover)] hover:text-brand-main-50">
                    {copied ? 'Copied' : 'Copy config'}
                </button>
                <a
                    href="https://docs.everstack.ai/getting-started/memory/overview/"
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs text-brand-main-200 hover:bg-[var(--es-hover)] hover:text-brand-main-50"
                >
                    Read the docs
                    <ArrowUpRight className="size-3.5" aria-hidden />
                </a>
            </div>
            <p className="mt-4 max-w-xl text-xs text-brand-main-400">
                With pgvector, the extension and the embeddings table are added to your Postgres database when memory is turned on.
                Qdrant, Pinecone and Weaviate are set with the same backend key. Embeddings also need an embedding provider the
                gateway can reach.
            </p>
        </section>
    )
}
