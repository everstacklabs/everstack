import type { ComponentType } from 'react'
import { Link, useLocation } from '@tanstack/react-router'
import { cn } from '@/lib/utils'

export function DetailSections({ sections }: {
  sections: { id: string; title: string; component: ComponentType }[]
}) {
  const hash = useLocation({ select: (location) => location.hash })
  const selected = sections.find((section) => section.id === hash) ?? sections[0]
  const Panel = selected.component
  return (
    <div className="flex min-h-0 flex-1 flex-col md:flex-row">
      <nav aria-label="Settings sections" className="flex shrink-0 gap-1 overflow-x-auto border-b border-[var(--es-edge)] p-2 md:w-40 md:flex-col md:border-b-0 md:border-r">
        {sections.map(({ id, title }) => (
          <Link id={`section-link-${id}`} key={id} to="." hash={id} aria-current={selected.id === id ? 'location' : undefined}
            className={cn('whitespace-nowrap rounded-md px-3 py-2 text-sm hover:bg-[var(--es-hover)]',
              selected.id === id ? 'bg-[var(--es-press)] font-medium text-brand-main-50' : 'text-brand-main-300')}>
            {title}
          </Link>
        ))}
      </nav>
      <section id={selected.id} aria-labelledby={`section-link-${selected.id}`} className="min-h-0 min-w-0 flex-1 overflow-auto">
        <Panel />
      </section>
    </div>
  )
}
