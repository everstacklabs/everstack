import { ListEmpty } from '@/components/layout/shell/list-empty'
import { useMemo, useState } from 'react'
import { cn } from '@/lib/utils'
import { ChevronDown, Check, Plug, SearchX } from 'lucide-react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import { getProviderAsset, formatProviderName } from './provider-icon'

function ProviderLogo({ provider, className }: { provider: string; className?: string }) {
  const asset = getProviderAsset(provider)
  if (asset.type === 'image') {
    return (
      <img
        src={asset.value}
        alt={provider}
        className={cn('object-contain', asset.light && 'brightness-0 invert light:invert-0', className)}
      />
    )
  }
  return <Iconify.Icon icon={asset.value} className={className} />
}

const {
  Popover,
  PopoverTrigger,
  PopoverContent,
  Command,
  CommandInput,
  CommandList,
  CommandEmpty,
  CommandGroup,
  CommandItem,
} = ui

// Same Command (cmdk) and look as the ⌘K palette, so it gets arrows, Enter
// and type-to-filter: a plain search line, quiet provider headings with the
// logo once, 32px rows with a soft highlight and a check on the current one.
const GROUP =
  'p-0 pb-1 [&_[cmdk-group-heading]]:flex [&_[cmdk-group-heading]]:items-center [&_[cmdk-group-heading]]:gap-2 [&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:text-xs [&_[cmdk-group-heading]]:font-normal [&_[cmdk-group-heading]]:text-brand-main-400'
const ITEM =
  'h-8 gap-2 rounded-md px-2.5 py-0 text-sm text-brand-main-100 data-[selected=true]:bg-[var(--es-press)] data-[selected=true]:text-brand-main-50'

interface ModelPickerProps {
  value: string
  onChange: (model: string) => void
  /** chip: the home composer's quiet picker (COMPOSER_CHIP in home-layout). */
  variant?: 'default' | 'compact' | 'chip'
  className?: string
  placeholder?: string
}

export function ModelPicker({
  value,
  onChange,
  variant = 'default',
  className,
  placeholder = 'Select model',
}: ModelPickerProps) {
  const [open, setOpen] = useState(false)
  const { data: providers, isLoading, isError } = useGatewayModels()

  const currentProvider = useMemo(() => {
    if (!providers || !value) return ''
    for (const p of providers) {
      if (p.models.includes(value)) return p.provider
    }
    return ''
  }, [providers, value])

  const displayName = value
    ? value.length > 24 ? value.slice(0, 22) + '...' : value
    : placeholder

  const isCompact = variant === 'compact'
  const failed = isError && !providers
  const noProviders = !isLoading && !failed && (providers?.length ?? 0) === 0

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          className={cn(
            'flex min-w-0 max-w-full items-center gap-1.5 font-medium outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
            variant === 'chip'
              ? 'h-7 rounded-md px-2 text-xs text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-50 data-[state=open]:bg-[var(--es-hover)] data-[state=open]:text-brand-main-50'
              : isCompact
              ? 'h-7 rounded px-2 text-[11px] border border-brand-main-700/70 bg-brand-main-900/55 text-white/70 light:text-black/70 hover:text-white/90 light:hover:text-black/90 hover:border-brand-main-600'
              : 'rounded px-3 py-1.5 text-xs border border-brand-main-600 bg-brand-main-900/50 text-white/70 light:text-black/70 hover:text-white light:hover:text-brand-main-50 hover:bg-brand-main-800',
            className,
          )}
        >
          {currentProvider && <ProviderLogo provider={currentProvider} className="size-3.5 shrink-0" />}
          <span className="min-w-0 truncate max-w-[120px]">{displayName}</span>
          <ChevronDown className={cn('size-3 shrink-0 transition-transform', open && 'rotate-180')} />
        </button>
      </PopoverTrigger>
      <PopoverContent
        side="top"
        align="end"
        sideOffset={6}
        className="es-floating w-72 max-w-[calc(100vw-1rem)] overflow-hidden rounded-xl border-0 p-0 text-brand-main-50"
      >
        <Command className="rounded-none bg-transparent text-brand-main-50 [&_[data-slot=command-input-wrapper]]:h-10 [&_[data-slot=command-input-wrapper]]:gap-2 [&_[data-slot=command-input-wrapper]]:border-[var(--es-edge)] [&_[data-slot=command-input-wrapper]]:px-3 [&_[data-slot=command-input-wrapper]>svg]:size-3.5 [&_[data-slot=command-input-wrapper]>svg]:text-brand-main-400 [&_[data-slot=command-input-wrapper]>svg]:opacity-100">
          {!noProviders && !failed && (
            <CommandInput
              placeholder="Search models"
              className="h-10 py-0 text-sm placeholder:text-brand-main-400"
            />
          )}
          <CommandList className="max-h-72 scroll-py-1 px-1 py-1">
            {isLoading ? (
              <p className="py-6 text-center text-sm text-brand-main-400">Loading models…</p>
            ) : failed ? (
              <p className="py-6 text-center text-sm text-brand-main-400">Couldn't load models</p>
            ) : noProviders ? (
              <ListEmpty compact icon={Plug} title="No providers connected" action={<Link to="/vault/llm-providers" onClick={() => setOpen(false)} className="text-xs font-medium text-brand-main-50 underline underline-offset-4">Connect a provider</Link>}>
                Connect a provider to select a model.
              </ListEmpty>
            ) : (
              <CommandEmpty className="py-0">
                <ListEmpty compact icon={SearchX} title="No matching models">
                Try a different model name.
              </ListEmpty>
              </CommandEmpty>
            )}
            {(providers ?? []).map((group) => (
              <CommandGroup
                key={group.provider}
                className={GROUP}
                heading={
                  <>
                    <ProviderLogo provider={group.provider} className="size-3.5 shrink-0" />
                    {formatProviderName(group.provider)}
                  </>
                }
              >
                {group.models.map((model) => (
                  <CommandItem
                    key={model}
                    value={`${group.provider}/${model}`}
                    keywords={[model, formatProviderName(group.provider)]}
                    onSelect={() => {
                      onChange(model)
                      setOpen(false)
                    }}
                    className={ITEM}
                  >
                    <span className="min-w-0 flex-1 truncate">{model}</span>
                    {model === value && (
                      <Check className="size-3.5 shrink-0 text-brand-main-50" />
                    )}
                  </CommandItem>
                ))}
              </CommandGroup>
            ))}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
