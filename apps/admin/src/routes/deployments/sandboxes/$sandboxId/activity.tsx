import { createFileRoute } from '@tanstack/react-router'
import { CronsTab, EventsTab, WebhooksTab } from '@/components/deployments/sandbox'

const sections = [
  { id: 'events', title: 'Events', component: EventsTab },
  { id: 'crons', title: 'Cron jobs', component: CronsTab },
  { id: 'webhooks', title: 'Webhooks', component: WebhooksTab },
]

function SandboxActivity() {
  return (
    <div className="min-h-0 flex-1 overflow-auto">
      {sections.map(({ id, title, component: Panel }) => (
        <section id={id} key={id} aria-labelledby={`heading-${id}`}>
          <h2 id={`heading-${id}`} className="px-4 pt-5 pb-2 text-sm font-semibold">{title}</h2>
          <div className="h-80 min-w-0 overflow-auto border-b border-[var(--es-edge)]"><Panel /></div>
        </section>
      ))}
    </div>
  )
}

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId/activity')({ component: SandboxActivity })
