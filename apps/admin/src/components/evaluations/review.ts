import type { ScoreConfig } from '@/server/datasets'
import type {
  AnnotationQueueItem,
  ReviewValue,
  ReviewEntry,
} from '@/server/annotations'

export type GradeDraft = { value?: ReviewValue; reason?: string }
export type GradeBook = Record<string, GradeDraft>

export function gradeKind(config: ScoreConfig) {
  const kind = (
    config.outputType ||
    (config.choiceScores?.length ? 'choice' : config.dataType)
  ).toLowerCase()
  if (kind === 'boolean') return 'boolean'
  if (kind === 'categorical' || kind === 'choice') return 'categorical'
  return 'numeric'
}

export function labelsFor(config: ScoreConfig) {
  return Array.from(
    new Set([
      ...Object.values(config.categories ?? {}).filter(
        (v): v is string => typeof v === 'string' && !!v.trim(),
      ),
      ...(config.choiceScores ?? []).map((c) => c.choice).filter(Boolean),
    ]),
  )
}

export function previousGrades(item: AnnotationQueueItem): GradeBook {
  return Object.fromEntries(
    item.scores.map((g) => {
      const raw = g.value?.kind.value
      const value =
        typeof raw === 'boolean' ||
        typeof raw === 'number' ||
        typeof raw === 'string'
          ? raw
          : undefined
      return [g.scoreConfigId, { value, reason: g.reason }]
    }),
  )
}

export function gradeEntry(
  config: ScoreConfig,
  draft?: GradeDraft,
): ReviewEntry | undefined {
  const value = draft?.value
  if (value === undefined || value === '') return
  const reason = draft?.reason?.trim()
  const entry = { scoreConfigId: config.id, reason }
  switch (gradeKind(config)) {
    case 'boolean':
      return typeof value === 'boolean' ? { ...entry, value } : undefined
    case 'categorical': {
      const labels = labelsFor(config)
      if (
        typeof value !== 'string' ||
        !value.trim() ||
        (labels.length > 0 && !labels.includes(value.trim())) ||
        (!labels.length && config.outputType === 'choice')
      )
        return
      return { ...entry, value: value.trim() }
    }
    case 'numeric': {
      if (
        typeof value === 'boolean' ||
        (typeof value === 'string' && !value.trim())
      )
        return
      const n = Number(value)
      if (
        !Number.isFinite(n) ||
        (config.minValue !== undefined && n < config.minValue) ||
        (config.maxValue !== undefined && n > config.maxValue)
      )
        return
      return { ...entry, value: n }
    }
  }
}

export function shortcuts(
  config: ScoreConfig,
): { label: string; value: ReviewValue; key?: string }[] {
  switch (gradeKind(config)) {
    case 'boolean':
      return [
        { label: 'Yes', value: true, key: 'y' },
        { label: 'No', value: false, key: 'n' },
      ]
    case 'categorical':
      return labelsFor(config).map((label, i) => ({
        label,
        value: label,
        key: i < 9 ? String(i + 1) : undefined,
      }))
    case 'numeric': {
      const min = config.minValue,
        max = config.maxValue
      if (min === undefined || max === undefined || max <= min) return []
      const divisions =
        Number.isInteger(max - min) && max - min <= 5 ? max - min : 4
      return Array.from({ length: divisions + 1 }, (_, i) => {
        const value =
          i === 0
            ? min
            : i === divisions
              ? max
              : Number((min + ((max - min) * i) / divisions).toPrecision(8))
        return {
          label: String(value),
          value,
          key:
            value >= 0 && value <= 9 && Number.isInteger(value)
              ? String(value)
              : undefined,
        }
      })
    }
  }
}

export function gradeLabel(value?: ReviewValue) {
  return value === false
    ? 'No'
    : value === true
      ? 'Yes'
      : value === undefined
        ? ''
        : String(value)
}
