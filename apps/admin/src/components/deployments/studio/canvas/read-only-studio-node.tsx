import { memo } from 'react'
import type { NodeProps } from '@xyflow/react'
import type { StudioNode } from '../types'
import { NodeFace } from './node-face'

function ReadOnlyStudioNode({ id, data }: NodeProps<StudioNode>) {
    return <NodeFace id={id} data={data} selected={false} />
}

export default memo(ReadOnlyStudioNode)
