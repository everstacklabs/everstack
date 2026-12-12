import { useState } from 'react'
import { ui } from '@everstack/ui'
import { ChevronDown, Copy, Check } from 'lucide-react'
import { PageViews } from '@/components/layout/shell/page-views'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { changeSelection, visibleModels, type ModelFilter, type ModelOption } from './model-selection'
import type { ModelMetadata } from '@everstack/proto/everstack/providers/providers_pb'

const { Input, Button, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui
const tokens = new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 2 })
const price = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 5 })
const link =
  'text-xs font-medium text-brand-main-200 hover:text-brand-main-50 hover:underline disabled:opacity-50 disabled:no-underline'
const muted = 'text-xs text-brand-main-300'

type Props = {
  options: ModelOption[]
  selected: Set<string>
  onSelect: (value: Set<string>) => void
  defaultModel: string
  onDefault: (id: string) => void
  onCopy: (id: string) => void
  onDiscover?: () => void
  onParameters: (id: string) => void
  variantFor: (model: ModelMetadata) => string
  onVariant: (model: ModelMetadata, value: string) => void
  query: string
  setQuery: (query: string) => void
  loadError: boolean
  retry: () => void
}

export function ProviderModels({
  options,
  selected,
  onSelect,
  defaultModel,
  onDefault,
  onCopy,
  onDiscover,
  onParameters,
  variantFor,
  onVariant,
  query,
  setQuery,
  loadError,
  retry,
}: Props) {
  const [filter, setFilter] = useState<ModelFilter>('all')
  const [expanded, setExpanded] = useState('')
  const visible = visibleModels(options, query, filter, selected)
  const allSelected = visible.every((m) => selected.has(m.id))
  const recent = options.filter((m) => m.metadata?.freshness === 'new').length
  const clear = () => {
    setFilter('all')
    setQuery('')
  }
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="es-rule-b flex flex-wrap items-center gap-2 px-4 py-3">
        <Input
          type="search"
          aria-label="Search models"
          placeholder="Search models…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          className="h-8 min-w-40 flex-1"
        />
        <PageViews<ModelFilter>
          label="Model filters"
          value={filter}
          onChange={setFilter}
          tabs={[
            { key: 'all', label: 'All', count: options.length },
            { key: 'selected', label: 'Selected', count: selected.size },
            { key: 'new', label: 'New', count: recent },
          ]}
        />
      </div>
      <div className="es-rule-b flex flex-wrap items-center gap-3 px-4 py-2">
        <span className={muted}>
          {visible.length} {visible.length === 1 ? 'model' : 'models'} shown
        </span>
        <span className="ml-auto" />
        {onDiscover && (
          <button type="button" className={link} onClick={onDiscover}>
            Discover models
          </button>
        )}
        {visible.length > 0 && (
          <button
            type="button"
            className={link}
            onClick={() =>
              onSelect(
                changeSelection(
                  selected,
                  visible.map((m) => m.id),
                  !allSelected,
                ),
              )
            }
          >
            {allSelected ? 'Deselect shown' : 'Select shown'}
          </button>
        )}
      </div>
      <div className="min-h-0 flex-1 overflow-auto" key={filter + ':' + query}>
        {loadError && (
          <p className="es-rule-b px-4 py-3 text-sm" role="alert">
            Custom models unavailable.{' '}
            <button className={link} onClick={retry}>
              Try again
            </button>
          </p>
        )}
        {!visible.length && (
          <ListEmpty
            icon="lucide:search"
            title={
              query
                ? 'No matching models'
                : filter === 'selected'
                  ? 'No models selected'
                  : filter === 'new'
                    ? 'No new models'
                    : 'No models yet'
            }
            action={
              query || filter !== 'all' ? (
                <Button variant="outline" onClick={clear}>
                  Show all models
                </Button>
              ) : undefined
            }
          >
            {options.length === 0 && onDiscover ? 'Use Discover models to add a model from this provider.' : null}
          </ListEmpty>
        )}
        {visible.map(({ id, label, metadata: m, custom }) => {
          const chosen = selected.has(id)
          const open = expanded === id
          const activeVariant = m && m.variants.find((v) => v.id === variantFor(m))
          const tag = custom
            ? 'Custom'
            : !m
              ? 'Saved ID'
              : m.status === 'deprecated'
                ? 'Deprecated'
                : m.freshness === 'new'
                  ? 'New'
                  : m.status !== 'stable'
                    ? m.status
                    : ''
          const details = [
            ...(m?.capabilities ?? []).map((v) => v.replaceAll('_', ' ')),
            ...(m?.structuredOutput ? ['structured output'] : []),
          ]
          return (
            <div className="es-rule-b" key={id}>
              <div className="flex items-center gap-2 px-4 py-3 hover:bg-[var(--es-hover)]">
                <label className="flex min-w-0 flex-1 cursor-pointer items-center gap-3">
                  <input
                    type="checkbox"
                    className="size-4 shrink-0 cursor-pointer rounded border border-[var(--es-edge)] accent-brand-secondary-400"
                    checked={chosen}
                    onChange={(e) => onSelect(changeSelection(selected, [id], e.target.checked))}
                  />
                  <span className="min-w-0">
                    <span className="flex items-baseline gap-2">
                      <span className="truncate text-sm font-medium text-brand-main-50">{label}</span>
                      {tag && <span className="shrink-0 text-[11px] font-medium text-brand-main-300">{tag}</span>}
                    </span>
                    <span className="mt-0.5 block truncate font-mono text-xs text-brand-main-300">{id}</span>
                    {chosen && activeVariant && <span className={muted}>{activeVariant.displayName}</span>}
                  </span>
                </label>
                {m && m.maxTokens > 0 && (
                  <span className="hidden text-xs tabular-nums text-brand-main-300 sm:inline">
                    {tokens.format(m.maxTokens)} context
                  </span>
                )}
                {chosen &&
                  (id === defaultModel ? (
                    <span className="inline-flex items-center gap-1 px-1 text-xs text-brand-main-100">
                      <Check className="size-3.5" />
                      Default
                    </span>
                  ) : (
                    <button type="button" className={link} onClick={() => onDefault(id)}>
                      Make default
                    </button>
                  ))}
                <QuietIconButton
                  label="Model details"
                  aria-expanded={open}
                  icon={<ChevronDown className={open ? 'size-4 rotate-180' : 'size-4'} />}
                  onClick={() => setExpanded(open ? '' : id)}
                />
              </div>
              {open && (
                <div className="space-y-3 bg-[var(--es-hover)] px-4 py-3 text-xs text-brand-main-200 sm:pl-11">
                  <div className="flex items-center gap-2">
                    <code className="min-w-0 break-all">{id}</code>
                    <QuietIconButton
                      label="Copy model ID"
                      icon={<Copy className="size-3.5" />}
                      onClick={() => onCopy(id)}
                    />
                  </div>
                  {m && (
                    <>
                      <div className="flex flex-wrap gap-x-4 gap-y-1">
                        {m.maxTokens > 0 && <span>{m.maxTokens.toLocaleString()} context</span>}
                        {m.maxOutputTokens > 0 && <span>{m.maxOutputTokens.toLocaleString()} max output</span>}
                        {m.inputModalities.length > 0 && <span>Accepts {m.inputModalities.join(', ')}</span>}
                      </div>
                      {details.length > 0 && <p className="first-letter:uppercase">{details.join(' · ')}</p>}
                      {(m.inputCostPer1k > 0 || m.outputCostPer1k > 0) && (
                        <p>
                          Base rates per million tokens · {price.format(m.inputCostPer1k * 1000)} input ·{' '}
                          {price.format(m.outputCostPer1k * 1000)} output
                        </p>
                      )}
                      {chosen && m.variants.length > 0 && (
                        <div className="flex items-center gap-3">
                          Variant
                          <Select value={variantFor(m)} onValueChange={(v) => onVariant(m, v)}>
                            <SelectTrigger aria-label="Model variant" className="h-8 min-w-0 max-w-56">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectItem value="__default__">Provider default</SelectItem>
                              {m.variants.map((v) => (
                                <SelectItem key={v.id} value={v.id}>
                                  {v.displayName}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>
                      )}
                      {chosen && m.parameters.length > 0 && (
                        <button className={link} type="button" onClick={() => onParameters(id)}>
                          Edit parameters →
                        </button>
                      )}
                    </>
                  )}
                </div>
              )}
            </div>
          )
        })}
      </div>
    </div>
  )
}
