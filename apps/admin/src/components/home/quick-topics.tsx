import { Link } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'

// The shortcuts under the assistant composer. Each one does something real:
// a topic the assistant has tools for drops a starter prompt into the
// composer, ready to send; every other topic opens that part of the product.
// The assistant manages agents only, so only Agents is a prompt. Give a topic
// a prompt here once the assistant has the tools to act on it.
const QUICK_TOPICS = [
  {
    label: 'Agents',
    icon: 'lucide:bot',
    prompt: 'List my agents and what each one does.',
  },
  {
    label: 'Observability',
    icon: 'lucide:telescope',
    to: '/observability/traces',
  },
  { label: 'Gateway', icon: 'lucide:route', to: '/gateway' },
  { label: 'Evaluations', icon: 'lucide:flask-conical', to: '/evaluations' },
  { label: 'Vault', icon: 'lucide:key-round', to: '/vault/api-keys' },
  { label: 'Sandbox', icon: 'lucide:box', to: '/deployments/sandboxes' },
] as const

// Icons match the sidebar's Products. One row on desktop: navigation is
// plain chips, so no arrow is needed to tell them from the prompt.
const PILL =
  'es-control inline-flex h-7 items-center gap-1.5 rounded-full px-2.5 text-xs font-medium text-brand-main-300 transition-colors hover:text-brand-main-50 focus-visible:outline-2 focus-visible:outline-offset-0 focus-visible:outline-brand-secondary-500/50'

export function QuickTopics({
  onPrompt,
}: {
  // Puts a starter prompt in the composer and focuses it.
  onPrompt: (prompt: string) => void
}) {
  return (
    <div className="flex flex-wrap items-center justify-center gap-1.5">
      {QUICK_TOPICS.map((topic) =>
        'prompt' in topic ? (
          <button
            key={topic.label}
            type="button"
            onClick={() => onPrompt(topic.prompt)}
            className={PILL}
          >
            <Iconify.Icon icon={topic.icon} className="size-3.5 text-brand-main-400" />
            {topic.label}
          </button>
        ) : (
          <Link
            key={topic.label}
            to={topic.to}
            className={PILL}
          >
            <Iconify.Icon icon={topic.icon} className="size-3.5 text-brand-main-400" />
            {topic.label}
          </Link>
        ),
      )}
    </div>
  )
}
