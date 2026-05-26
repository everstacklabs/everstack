/**
 * Smart attribute display component
 * Renders attributes with type-aware formatting
 */

import { useState } from 'react'
import { ui } from '@everstacklabs/ui'
import { Check, Copy, ExternalLink, CheckCircle, XCircle } from 'lucide-react'
import { cn } from '@everstacklabs/utils/functions/cn'
import { copyToClipboard } from '@everstacklabs/utils/functions/clipboard'
import { toast } from '@everstacklabs/ui/components'
import {
  formatAttributeName,
  detectAttributeType,
  type AttributeType,
} from '@/utils/attribute-formatter'
import { safeJsonParse, formatNumber } from '@/utils/trace-formatters'
import { JsonViewer } from '@/ui/json-viewer'
import dayjs from 'dayjs'

const { Badge, Tooltip } = ui

interface AttributeDisplayProps {
  attrKey: string
  value: string
  className?: string
}

export function AttributeDisplay({ attrKey, value, className }: AttributeDisplayProps) {
  const [copied, setCopied] = useState(false)
  const type = detectAttributeType(value)
  const formattedName = formatAttributeName(attrKey)

  const handleCopy = async () => {
    await copyToClipboard(value)
    toast.success('Copied to clipboard')
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }

  const renderValue = () => {
    switch (type) {
      case 'json': {
        const parsed = safeJsonParse<any>(value, null)
        if (parsed) {
          return (
            <div className="max-w-full overflow-x-auto">
              <JsonViewer data={parsed} />
            </div>
          )
        }
        return <pre className="text-xs font-mono text-white/90 whitespace-pre-wrap break-words">{value}</pre>
      }

      case 'url':
        return (
          <a
            href={value}
            target="_blank"
            rel="noopener noreferrer"
            className="text-xs text-sky-400 hover:text-sky-300 underline flex items-center gap-1 break-all"
          >
            {value}
            <ExternalLink className="w-3 h-3 flex-shrink-0" />
          </a>
        )

      case 'boolean': {
        const isTrue = value === 'true'
        return (
          <div className="flex items-center gap-2">
            {isTrue ? (
              <>
                <CheckCircle className="w-4 h-4 text-emerald-400" />
                <span className="text-xs text-emerald-400">True</span>
              </>
            ) : (
              <>
                <XCircle className="w-4 h-4 text-rose-400" />
                <span className="text-xs text-rose-400">False</span>
              </>
            )}
          </div>
        )
      }

      case 'number':
        return (
          <span className="text-xs font-mono text-white/90">
            {formatNumber(Number(value))}
          </span>
        )

      case 'timestamp': {
        const date = new Date(Number(value))
        return (
          <div className="flex flex-col gap-0.5">
            <span className="text-xs font-mono text-white/90">
              {dayjs(date).format('MMM D, YYYY HH:mm:ss')}
            </span>
            <span className="text-[10px] text-white/40">
              {dayjs(date).fromNow()}
            </span>
          </div>
        )
      }

      case 'uuid':
        return (
          <span className="text-xs font-mono text-violet-400 break-all">
            {value}
          </span>
        )

      case 'hash':
        return (
          <Tooltip content={value}>
            <span className="text-xs font-mono text-amber-400">
              {value.slice(0, 16)}...
            </span>
          </Tooltip>
        )

      case 'string':
      default:
        return (
          <span className="text-xs text-white/90 whitespace-pre-wrap break-words">
            {value}
          </span>
        )
    }
  }

  const getTypeBadge = (type: AttributeType) => {
    const badges: Record<AttributeType, { color: string; label: string }> = {
      json: { color: 'bg-violet-500/10 text-violet-400 border-violet-500/30', label: 'JSON' },
      url: { color: 'bg-sky-500/10 text-sky-400 border-sky-500/30', label: 'URL' },
      boolean: { color: 'bg-emerald-500/10 text-emerald-400 border-emerald-500/30', label: 'Bool' },
      number: { color: 'bg-amber-500/10 text-amber-400 border-amber-500/30', label: 'Number' },
      timestamp: { color: 'bg-blue-500/10 text-blue-400 border-blue-500/30', label: 'Time' },
      uuid: { color: 'bg-violet-500/10 text-violet-400 border-violet-500/30', label: 'UUID' },
      hash: { color: 'bg-amber-500/10 text-amber-400 border-amber-500/30', label: 'Hash' },
      string: { color: 'bg-zinc-500/10 text-zinc-400 border-zinc-500/30', label: 'Text' },
    }

    const badge = badges[type]
    return (
      <Badge variant="outline" className={cn('text-[10px] py-0 px-1.5', badge.color)}>
        {badge.label}
      </Badge>
    )
  }

  return (
    <div className={cn(
      'flex flex-col gap-2 py-3 border-b border-brand-main-500/30 last:border-0',
      className
    )}>
      {/* Header with name, type badge, and copy button */}
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <span className="text-xs font-medium text-white/70">{formattedName}</span>
          {getTypeBadge(type)}
        </div>
        <button
          onClick={handleCopy}
          className="flex items-center gap-1 px-2 py-1 rounded hover:bg-brand-main-500/20 transition-colors"
          title="Copy value"
        >
          {copied ? (
            <Check className="w-3 h-3 text-emerald-400" />
          ) : (
            <Copy className="w-3 h-3 text-white/40 hover:text-white/70" />
          )}
        </button>
      </div>

      {/* Value */}
      <div className="pl-0">
        {renderValue()}
      </div>

      {/* Raw key for reference */}
      <div className="text-[10px] text-white/30 font-mono">
        {attrKey}
      </div>
    </div>
  )
}

interface AttributeGroupDisplayProps {
  groupName: string
  attributes: Record<string, string>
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
            <span className="text-sm font-medium text-white/90">{groupName}</span>
            <Badge variant="outline" className="text-[10px] py-0 px-1.5 bg-brand-main-600/20 text-white/50 border-brand-main-500">
              {Object.keys(attributes).length}
            </Badge>
          </div>
          {description && (
            <span className="text-xs text-white/40">{description}</span>
          )}
        </div>
        <div className={cn(
          'transition-transform',
          isExpanded ? 'rotate-180' : 'rotate-0'
        )}>
          <svg className="w-4 h-4 text-white/70" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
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
