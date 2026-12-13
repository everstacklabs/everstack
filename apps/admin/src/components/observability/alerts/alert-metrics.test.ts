import { describe, expect, it } from 'vitest'
import {
    aggregationsFor,
    defaultAggregation,
    describeMetric,
    parseScoreMetric,
    scoreKind,
    scoreMetricKey,
} from './alert-metrics'

describe('score metrics', () => {
    it('round-trips a key whose score name has dots', () => {
        const parsed = parseScoreMetric('score.rate_true.task_completion.finished')
        expect(parsed).toEqual({ aggregation: 'rate_true', name: 'task_completion.finished' })
        expect(scoreMetricKey(parsed!)).toBe('score.rate_true.task_completion.finished')
    })

    it('rejects keys the evaluator would refuse', () => {
        expect(parseScoreMetric('score.avg')).toBeNull()
        expect(parseScoreMetric('score.avg.')).toBeNull()
        expect(parseScoreMetric('score.median.x')).toBeNull()
        expect(parseScoreMetric('error_rate')).toBeNull()
    })

    it('trims the name it writes', () => {
        expect(scoreMetricKey({ aggregation: 'avg', name: '  helpfulness ' })).toBe('score.avg.helpfulness')
    })

    it('offers the aggregations that fit the score', () => {
        expect(aggregationsFor('BOOLEAN').map(a => a.value)).toEqual(['rate_true', 'rate_false', 'count'])
        expect(aggregationsFor('NUMERIC').map(a => a.value)).toEqual(['avg', 'min', 'max', 'count'])
        expect(aggregationsFor('CATEGORICAL').map(a => a.value)).toEqual(['count'])
        expect(aggregationsFor(undefined)).toHaveLength(6)
        expect(defaultAggregation('BOOLEAN')).toBe('rate_true')
        expect(defaultAggregation(undefined)).toBe('avg')
    })

    it('reads stored data types loosely', () => {
        expect(scoreKind('BOOLEAN')).toBe('BOOLEAN')
        expect(scoreKind('numeric')).toBe('NUMERIC')
        expect(scoreKind('')).toBeUndefined()
    })
})

describe('describeMetric', () => {
    it('words a score metric with its unit', () => {
        expect(describeMetric('score.rate_false.policy.compliant')).toEqual({ label: 'share false of policy.compliant', unit: '0–1 ratio' })
    })

    it('words gateway metrics, including ones only built-ins use', () => {
        expect(describeMetric('p95_latency_ms')).toEqual({ label: 'p95 latency', unit: 'ms' })
        expect(describeMetric('hourly_cost')).toEqual({ label: 'window cost', unit: 'USD' })
    })

    it('falls back to the raw key', () => {
        expect(describeMetric('eval.regression')).toEqual({ label: 'eval.regression', unit: '' })
    })
})
