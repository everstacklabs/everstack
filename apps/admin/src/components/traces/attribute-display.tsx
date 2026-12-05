/**
 * Smart attribute display component
 * Renders attributes with type-aware formatting
 */

import { useId, useState, type ReactNode } from 'react'
import { replayBlock } from '@/lib/replay-privacy'
import { ui } from '@everstack/ui'
import { Check, ChevronDown, ChevronRight, Copy, ExternalLink } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { toast } from '@everstack/ui/components'
import {
  formatAttributeName,
  detectAttributeType,
  getGroupDescription,
  sortAttributeKeys,
} from '@/utils/attribute-formatter'
import { formatNumber } from '@/utils/trace-formatters'
import {
  Chip,
  KeyValueTree,
  PANE_ROW_CLASS,
  PANE_SECTION_CLASS,
  PANE_SECTION_HEADER_CLASS,
  PANE_SECTION_HEADER_OPEN_CLASS,
  parseJsonString,
} from './trace-detail-sections'
import { statusTint } from './trace-viz'
import {
  ConversationView,
  hasStructuredConversation,
} from './conversation-view'
import dayjs from 'dayjs'

const { Badge, Tooltip } = ui

function isStructuredValue(
  value: unknown,
): value is Record<string, unknown> | unknown[] {
  return value !== null && typeof value === 'object'
}

function stringifyAttributeValue(value: unknown): string {
  if (value === null || value === undefined) return ''
  if (typeof value === 'string') return value
  if (
    typeof value === 'number' ||
    typeof value === 'boolean' ||
    typeof value === 'bigint'
  ) {
    return String(value)
  }
  try {
    return JSON.stringify(value)
  } catch {
    return String(value)
  }
}

interface AttributeDisplayProps {
  attrKey: string
  value: unknown
  className?: string
}

export function AttributeDisplay({
  attrKey,
  value,
  className,
}: AttributeDisplayProps) {
  const [copied, setCopied] = useState(false)
  const valueText = stringifyAttributeValue(value)
  const type = isStructuredValue(value)
    ? 'json'
    : detectAttributeType(valueText)
  const formattedName = formatAttributeName(attrKey)
  const isConversationPayload =
    type === 'json' && hasStructuredConversation(valueText)

  const handleCopy = async () => {
    await copyToClipboard(valueText)
    toast.success('Copied to clipboard')
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }

  const renderValue = () => {
    switch (type) {
      case 'json': {
        if (isConversationPayload) {
          return (
            <div className="max-h-[34rem] overflow-auto rounded-[8px] bg-[var(--es-raised-bg)] py-1 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
              <ConversationView rawData={valueText} />
            </div>
          )
        }

        // A string that holds JSON renders as the tree it encodes, marked "parsed".
        const parsedFromString = isStructuredValue(value) ? undefined : parseJsonString(valueText)
        const parsed = isStructuredValue(value) ? value : parsedFromString
        if (parsed) {
          return (
            <div className="min-w-0">
              {parsedFromString && <Chip className="mb-1.5 h-4 px-1 text-[10.5px]">parsed</Chip>}
              <KeyValueTree data={parsed} openDepth={1} />
            </div>
          )
        }
        return (
          <pre className="rounded-[7px] bg-[var(--es-control-bg)] px-2.5 py-1.5 font-mono text-[12px] whitespace-pre-wrap break-words text-brand-main-50">
            {valueText}
          </pre>
        )
      }

      case 'url':
        return (
          <a
            {...replayBlock}
            href={valueText}
            target="_blank"
            rel="noopener noreferrer"
            className="flex items-center gap-1 text-xs break-all text-brand-main-50 underline-offset-2 hover:underline"
          >
            {valueText}
            <ExternalLink className="w-3 h-3 flex-shrink-0" />
          </a>
        )

      case 'boolean':
        return <span className="font-mono text-xs text-brand-main-50">{valueText === 'true' ? 'true' : 'false'}</span>

      case 'number':
        return (
          <span className="text-xs text-brand-main-50 light:text-black">
            {formatNumber(Number(valueText))}
          </span>
        )

      case 'timestamp': {
        const date = new Date(Number(valueText))
        return (
          <div className="flex flex-col gap-0.5">
            <span className="text-xs text-brand-main-50 light:text-black">
              {dayjs(date).format('MMM D, YYYY HH:mm:ss')}
            </span>
            <span className="text-[10px] text-brand-main-50 light:text-black">
              {dayjs(date).fromNow()}
            </span>
          </div>
        )
      }

      case 'uuid':
        return (
          <span
            className={cn(
              'text-xs break-all',
              statusTint.neutral.text,
            )}
          >
            {valueText}
          </span>
        )

      case 'hash':
        return (
          <Tooltip content={valueText}>
            <span className={cn('text-xs ', statusTint.neutral.text)}>
              {valueText.slice(0, 16)}...
            </span>
          </Tooltip>
        )

      case 'string':
      default:
        return (
          <span className="text-xs text-brand-main-50 whitespace-pre-wrap break-words light:text-black">
            {valueText}
          </span>
        )
    }
  }

  // Inline value types (everything except JSON) sit on the same row as the key
  // for a tight, scannable two-column layout. JSON spans the full width below.
  const isBlock = type === 'json' || isConversationPayload

  return (
    <div data-slot="trace-details-attr-row" className={cn('group', PANE_ROW_CLASS, className)}>
      {/* Key column: formatted name over the raw dotted key. */}
      <div className="min-w-0">
        <div className="truncate text-xs font-medium text-brand-main-100">
          {formattedName}
        </div>
        <div className="truncate font-mono text-[10.5px] text-brand-main-400">
          {attrKey}
        </div>
      </div>

      {/* Value column with a copy affordance that appears on hover. */}
      <div
        className={cn(
          'flex min-w-0 items-start gap-2',
          isBlock && 'col-span-2 mt-1',
        )}
      >
        <div className="min-w-0 flex-1">{renderValue()}</div>
        <button
          onClick={handleCopy}
          className="shrink-0 rounded p-0.5 text-brand-main-400 opacity-0 transition-opacity group-hover:opacity-100 hover:text-brand-main-50 focus-visible:opacity-100"
          title="Copy value"
          aria-label="Copy value"
        >
          {copied ? (
            <Check className={cn('h-3 w-3', statusTint.success.text)} />
          ) : (
            <Copy className="h-3 w-3" />
          )}
        </button>
      </div>
    </div>
  )
}

/**
 * One attribute group in the span pane: the same frame and 36px header as
 * the Metrics and Input/Output sections. Collapsed, it is just its header.
 */
function AttributeSection({
  name,
  count,
  description,
  open,
  onToggle,
  children,
}: {
  name: string
  count: number
  description?: string
  open: boolean
  onToggle: () => void
  children: ReactNode
}) {
  const bodyId = useId()
  const Chevron = open ? ChevronDown : ChevronRight
  return (
    <section data-slot="attr-section" className={PANE_SECTION_CLASS}>
      <button
        type="button"
        data-slot="attr-section-header"
        aria-expanded={open}
        aria-controls={bodyId}
        onClick={onToggle}
        className={cn(
          PANE_SECTION_HEADER_CLASS,
          'group rounded-[9px] text-left outline-none',
          open && cn('rounded-b-none', PANE_SECTION_HEADER_OPEN_CLASS),
          'focus-visible:shadow-[inset_0_0_0_1px_var(--es-focus)]',
        )}
      >
        <b className="shrink-0 text-[12.5px] font-medium text-brand-main-50">{name}</b>
        <span className="shrink-0 text-[11.5px] tabular-nums text-brand-main-450">{count}</span>
        {description && (
          <span className="min-w-0 flex-1 truncate text-[11.5px] text-brand-main-450">{description}</span>
        )}
        <Chevron
          className="ml-auto size-3.5 shrink-0 text-brand-main-400 group-hover:text-brand-main-50"
          aria-hidden
        />
      </button>
      {open && (
        <div id={bodyId} data-slot="attr-section-body">
          {children}
        </div>
      )}
    </section>
  )
}

/** Groups open on first view; the rest start collapsed. */
const DEFAULT_OPEN_GROUPS = ['LLM', 'Gen AI', 'HTTP', 'General', 'Error', 'Exception']

/**
 * The span's attribute groups as a stack of sections, 8px apart. While a
 * filter is active every matching group is forced open so hits are visible.
 */
export function AttributeSectionList({
  groups,
  forceOpen,
}: {
  groups: ReadonlyArray<readonly [string, ReadonlyArray<readonly [string, unknown]>]>
  forceOpen: boolean
}) {
  const [openGroups, setOpenGroups] = useState<ReadonlySet<string>>(() => new Set(DEFAULT_OPEN_GROUPS))
  const toggle = (name: string) =>
    setOpenGroups((prev) => {
      const next = new Set(prev)
      if (next.has(name)) next.delete(name)
      else next.add(name)
      return next
    })

  return (
    <div data-slot="attr-section-list" className="flex flex-col gap-2">
      {groups.map(([groupName, entries]) => {
        const keys = sortAttributeKeys(entries.map(([k]) => k))
        const byKey = Object.fromEntries(entries)
        return (
          <AttributeSection
            key={groupName}
            name={groupName}
            count={entries.length}
            description={getGroupDescription(groupName) || undefined}
            open={forceOpen || openGroups.has(groupName)}
            onToggle={() => {
              // A filter holds every group open, as the accordion did.
              if (!forceOpen) toggle(groupName)
            }}
          >
            {keys.map((key) => (
              <AttributeDisplay key={key} attrKey={key} value={byKey[key]} />
            ))}
          </AttributeSection>
        )
      })}
    </div>
  )
}

interface AttributeGroupDisplayProps {
  groupName: string
  attributes: Record<string, unknown>
  description?: string
  defaultExpanded?: boolean
}

export function AttributeGroupDisplay({
  groupName,
  attributes,
  description,
  defaultExpanded = true,
}: AttributeGroupDisplayProps) {
  const [isExpanded, setIsExpanded] = useState(defaultExpanded)

  if (Object.keys(attributes).length === 0) {
    return null
  }

  return (
    <div className="border border-brand-main-500 rounded-lg overflow-hidden">
      {/* Group header */}
      <button
        onClick={() => setIsExpanded(!isExpanded)}
        className="w-full flex items-center justify-between p-3 bg-brand-main-600/20 hover:bg-brand-main-600/30 transition-colors"
      >
        <div className="flex flex-col items-start gap-1">
          <div className="flex items-center gap-2">
            <span className="text-sm font-medium text-brand-main-50 light:text-black">
              {groupName}
            </span>
            <Badge
              variant="outline"
              className="text-[10px] py-0 px-1.5 bg-brand-main-600/20 text-brand-main-50 border-brand-main-500 light:text-black"
            >
              {Object.keys(attributes).length}
            </Badge>
          </div>
          {description && (
            <span className="text-xs text-brand-main-50 light:text-black">
              {description}
            </span>
          )}
        </div>
        <div
          className={cn(
            'transition-transform',
            isExpanded ? 'rotate-180' : 'rotate-0',
          )}
        >
          <svg
            className="w-4 h-4 text-brand-main-50 light:text-black"
            fill="none"
            stroke="currentColor"
            viewBox="0 0 24 24"
          >
            <path
              strokeLinecap="round"
              strokeLinejoin="round"
              strokeWidth={2}
              d="M19 9l-7 7-7-7"
            />
          </svg>
        </div>
      </button>

      {/* Group content */}
      {isExpanded && (
        <div className="p-3 bg-brand-main-600/10">
          {Object.entries(attributes).map(([key, value]) => (
            <AttributeDisplay key={key} attrKey={key} value={value} />
          ))}
        </div>
      )}
    </div>
  )
}
