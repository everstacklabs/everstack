import { useState } from 'react'
import { cn } from '@/lib/utils'
import { ChevronDown } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { COMPOSER_CHIP } from './home-layout'

const {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} = ui

export interface ContextOption {
  id: string
  label: string
  icon: string
  description: string
}

const CONTEXT_OPTIONS: ContextOption[] = [
  { id: 'auto', label: 'Auto', icon: 'lucide:sparkles', description: 'AI decides which tools to use' },
  { id: 'agents', label: 'Agents', icon: 'lucide:bot', description: 'Create, list, configure agents' },
  { id: 'observability', label: 'Observability', icon: 'hugeicons:telescope-02', description: 'Query traces, logs, metrics' },
  { id: 'gateway', label: 'Gateway', icon: 'mingcute:route-line', description: 'Routing config, rate limits' },
  { id: 'evaluations', label: 'Evaluations', icon: 'lucide:flask-conical', description: 'Datasets, runs, scores' },
  { id: 'vault', label: 'Vault', icon: 'stash:vault', description: 'API keys, providers' },
]

interface ContextSelectorProps {
  value: string
  onChange: (value: string) => void
}

export function ContextSelector({ value, onChange }: ContextSelectorProps) {
  const [open, setOpen] = useState(false)
  const selected = CONTEXT_OPTIONS.find((o) => o.id === value) ?? CONTEXT_OPTIONS[0]

  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild>
        <button type="button" className={COMPOSER_CHIP}>
          <Iconify.Icon icon={selected.icon} className="size-3.5" />
          {selected.label}
          <ChevronDown className={cn('size-3 transition-transform', open && 'rotate-180')} />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent side="top" align="start" className="w-40 p-1">
        <DropdownMenuRadioGroup value={selected.id} onValueChange={onChange}>
          {CONTEXT_OPTIONS.map((option) => (
            <DropdownMenuRadioItem key={option.id} value={option.id} className="gap-2.5 text-xs">
              <Iconify.Icon icon={option.icon} className="size-4 shrink-0 text-brand-main-400" />
              {option.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
