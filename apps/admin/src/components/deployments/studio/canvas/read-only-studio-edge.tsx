import { useContext } from 'react'
import { BaseEdge, getBezierPath, getSmoothStepPath, type EdgeProps } from '@xyflow/react'
import type { CallStatus } from '../testing/agent-trace'
import { agentPort } from '../utils/agent-bindings'
import { DesignContext } from './node-appearance'
import { useVersionDiffContext } from './version-diff-context'

export function edgePath(props: EdgeProps, horizontal: boolean) {
    return horizontal || agentPort(props.sourceHandleId) ? getBezierPath({ ...props, curvature: .32 }) :
        getSmoothStepPath({ ...props, borderRadius: 16 })
}

export function ReadOnlyStudioEdge(props: EdgeProps & {
    hovered?: boolean
    traversed?: boolean
    connection?: CallStatus
}) {
    const { id, sourceHandleId, markerEnd, style, hovered, traversed, connection } = props
    const port = agentPort(sourceHandleId)
    const flow = useContext(DesignContext) === 'flow'
    const diff = useVersionDiffContext()
    const changed = diff.activeVersion !== null && diff.edgeIds.has(id)
    const [path] = edgePath(props, flow)
    const stroke = changed ? 'var(--color-warning-solid)'
        : connection === 'running' ? 'var(--color-info-solid)'
        : connection === 'failed' ? 'var(--color-danger-solid)'
        : traversed ? sourceHandleId === 'error' ? 'var(--color-warning-solid)' : 'var(--color-success-solid)'
        : hovered ? 'var(--color-brand-main-100)' : 'color-mix(in srgb, var(--color-brand-main-50) 38%, var(--color-brand-main-900))'
    return <BaseEdge path={path} markerEnd={port ? undefined : markerEnd} interactionWidth={22}
        style={{
            ...style, stroke, strokeLinecap: 'round',
            strokeWidth: changed || hovered || traversed ? 2 : port ? 1.4 : 1.65,
            strokeDasharray: port ? '4 4' : undefined,
            strokeOpacity: port && !hovered && !traversed ? .86 : 1,
        }} />
}
