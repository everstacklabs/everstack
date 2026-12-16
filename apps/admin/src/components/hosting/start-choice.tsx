import type { ReactNode } from 'react'
import { ChevronRight } from 'lucide-react'

export function StartChoice({ icon, title, detail, hint, select, disabled }: {
  icon: ReactNode; title: string; detail: string; hint?: ReactNode; select?: () => void; disabled?: string
}) {
  return (
    <button type="button" className="start-choice" disabled={!select || !!disabled} onClick={select}>
      <span aria-hidden>{icon}</span>
      <span className="grid min-w-0 flex-1">
        <span className="truncate">{title}</span>
        <span className="start-meta truncate">{detail}</span>
      </span>
      {disabled || !select ? <span className="start-meta">{disabled || 'Coming soon'}</span>
        : hint ?? <ChevronRight size={15} aria-hidden />}
    </button>
  )
}
