import { ui } from '@everstack/ui'
import {
  AlignLeft,
  Braces,
  Equal,
  FileCheck2,
  FileJson,
  Languages,
  ListOrdered,
  type LucideIcon,
  MessageSquareOff,
  Quote,
  Regex,
  Ruler,
  ShieldAlert,
  SpellCheck,
  TextSearch,
  Wrench,
} from 'lucide-react'
import type { BuiltinMetric } from '@/server/datasets'
import {
  EvaluationField,
  evaluationInputClass,
  evaluationSelectContentClass,
  evaluationSelectTriggerClass,
} from './evaluation-form'

const {
  Input,
  Select,
  SelectTrigger,
  SelectContent,
  SelectItem,
  SelectValue,
  Switch,
} = ui

type Params = Record<string, string | boolean>
type Field = {
  name: string
  label: string
  hint?: string
  type?: 'number' | 'checkbox' | 'schema'
}
const FIELDS: Record<string, Field[]> = {
  builtin_contains: [
    { name: 'needle', label: 'Required text', hint: 'Canberra' },
    {
      name: 'case_insensitive',
      label: 'Ignore capitalization',
      type: 'checkbox',
    },
  ],
  builtin_regex_match: [
    { name: 'pattern', label: 'Regular expression', hint: '^[A-Z]{2}[0-9]+$' },
  ],
  builtin_length_budget: [
    {
      name: 'max_chars',
      label: 'Maximum characters',
      type: 'number',
      hint: '280',
    },
  ],
  builtin_format_adherence: [
    { name: 'prefix', label: 'Starts with' },
    { name: 'suffix', label: 'Ends with' },
  ],
  builtin_language_match: [
    {
      name: 'allowed_chars',
      label: 'Allowed character class',
      hint: 'Use the default ASCII check',
    },
  ],
  builtin_schema_conformance: [
    {
      name: 'schema',
      label: 'JSON shape',
      type: 'schema',
      hint: '{"type":"object","required":["answer"]}',
    },
  ],
  builtin_tool_correctness: [
    { name: 'ordered', label: 'Require tools in order', type: 'checkbox' },
  ],
}

export function readBuiltinParams(source?: string): Params {
  try {
    const parsed = JSON.parse(source || '{}')
    return Object.fromEntries(
      Object.entries(parsed).map(([key, value]) => [
        key,
        typeof value === 'boolean'
          ? value
          : typeof value === 'object'
            ? JSON.stringify(value, null, 2)
            : String(value),
      ]),
    )
  } catch {
    return {}
  }
}

export function encodeBuiltinParams(key: string, params: Params): string {
  const output: Record<string, unknown> = {}
  for (const { name, type } of FIELDS[key] ?? []) {
    const value = params[name]
    if (value === undefined || value === '') continue
    if (type === 'schema') {
      try {
        output[name] = JSON.parse(String(value))
      } catch {
        throw new Error(
          'Enter a valid JSON shape with a type or required fields.',
        )
      }
    } else output[name] = type === 'number' ? Number(value) : value
  }
  return JSON.stringify(output)
}

// One mark per check, so the list scans by shape as well as by name.
const CHECK_ICONS: Record<string, LucideIcon> = {
  builtin_exact_match: Equal,
  builtin_contains: TextSearch,
  builtin_regex_match: Regex,
  builtin_json_validity: FileJson,
  builtin_schema_conformance: Braces,
  builtin_levenshtein: SpellCheck,
  builtin_length_budget: Ruler,
  builtin_no_refusal: MessageSquareOff,
  builtin_format_adherence: AlignLeft,
  builtin_pii_leak_regex: ShieldAlert,
  builtin_citation_presence: Quote,
  builtin_language_match: Languages,
  builtin_tool_correctness: Wrench,
  builtin_tool_correctness_ordered: ListOrdered,
}

function CheckLabel({ metric }: { metric: BuiltinMetric }) {
  const Icon = CHECK_ICONS[metric.dataType.toLowerCase()] ?? FileCheck2
  return (
    <span className="flex min-w-0 items-center gap-2">
      <Icon aria-hidden className="size-4 shrink-0 text-brand-main-300" />
      <span className="truncate">{metric.name}</span>
    </span>
  )
}

export function BuiltinSettings({
  metrics,
  value,
  params,
  onSelect,
  onChange,
}: {
  metrics: BuiltinMetric[]
  value: string
  params: Params
  onSelect: (item: BuiltinMetric) => void
  onChange: (params: Params) => void
}) {
  const current = metrics.find((m) => m.dataType.toLowerCase() === value)
  return (
    <>
      <EvaluationField label="Check">
        <Select
          value={value}
          onValueChange={(key) => {
            const item = metrics.find((m) => m.dataType.toLowerCase() === key)
            if (item) onSelect(item)
          }}
        >
          <SelectTrigger className={evaluationSelectTriggerClass}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent className={evaluationSelectContentClass}>
            {metrics.map((m) => (
              <SelectItem key={m.key} value={m.dataType.toLowerCase()}>
                <CheckLabel metric={m} />
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </EvaluationField>
      <p className="text-xs text-brand-main-400">{current?.description}</p>
      {(FIELDS[value] ?? []).map(({ name, label, type, hint }) => {
        const id = `check-${name}`
        const change = (v: string | boolean) =>
          onChange({ ...params, [name]: v })
        const text = String(params[name] ?? '')
        if (type === 'checkbox')
          return (
            <label
              key={name}
              className="flex items-center gap-2 text-xs text-brand-main-200"
            >
              <Switch
                checked={params[name] === true}
                onCheckedChange={change}
              />
              {label}
            </label>
          )
        return (
          <EvaluationField key={name} label={label} htmlFor={id}>
            {type === 'schema' ? (
              <textarea
                id={id}
                value={text}
                placeholder={hint}
                onChange={(event) => change(event.target.value)}
                className={`${evaluationInputClass} min-h-32 resize-y font-mono`}
              />
            ) : (
              <Input
                id={id}
                type={type ?? 'text'}
                min={type === 'number' ? 1 : undefined}
                placeholder={hint}
                value={text}
                onChange={(event) => change(event.target.value)}
                className={evaluationInputClass}
              />
            )}
          </EvaluationField>
        )
      })}
    </>
  )
}
