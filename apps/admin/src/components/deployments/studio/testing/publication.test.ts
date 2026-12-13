import { create } from '@everstack/client'
import { WorkflowSchema } from '@everstack/proto/everstack/workflows/v1/workflows_pb'
import { beforeEach, describe, expect, it } from 'vitest'
import { useStudioStore } from '@/stores/studio-store'
import { fromWorkflow, openWorkflow, publicationState } from '../utils/publication'

function version(name = 'Triage', nodeDesign = 'compact', number = 4) {
    return create(WorkflowSchema, {
        id: 'wf', tenantId: 'team', enabled: true, version: number,
        name, description: 'Steps for ' + name,
        viewport: { x: 0, y: 12, zoom: 1, nodeDesign },
        nodes: [
            { id: 'input', type: 'start', label: 'Start', position: { x: 10, y: 20 }, config: { variables: { old: 1, region: 'US' } } },
            { id: 'reply', type: 'response', label: 'Reply', position: { x: 10, y: 220 }, config: { template: 'Done' } },
        ],
        edges: [{ id: 'go', source: 'input', target: 'reply', sourceHandle: 'out', targetHandle: 'in' }],
    })
}

const studio = useStudioStore.getState

describe('Draft and published workflow versions', () => {
    beforeEach(() => { studio().reset() })

    it('recovers a saved layout draft on reload and cancels to the published layout and name', () => {
        const draft = version('Work in progress', 'cards')
        draft.nodes[0].position!.x = 70
        studio().setWorkflowData(openWorkflow(draft, version()))
        expect(studio().enabled).toBe(false)
        expect(studio().viewport.nodeDesign).toBe('cards')
        expect(studio().publishedSnapshot?.name).toBe('Triage')
        studio().selectNode('reply')
        studio().cancelDraftChanges()
        expect(studio().name).toBe('Triage')
        expect(studio().nodes[0].position.x).toBe(10)
        expect(studio().selectedNodeId).toBeNull()
        expect(studio().viewport.nodeDesign).toBe('compact')
        expect(studio().enabled).toBe(true)
    })

    it('treats camera movement, field order and the legacy vertical default as the same publication', () => {
        const view = version('Triage', '')
        view.viewport!.zoom = 0.25
        view.nodes[0].config = { variables: { region: 'US', old: 1 } }
        expect(openWorkflow(view, version()).publishedSnapshot).toBeNull()
        view.nodes[1].position!.x += 1
        expect(openWorkflow(view, version()).publishedSnapshot).toBeTruthy()
    })

    it('never borrows a snapshot from another tenant, workflow, version or unpublished state', () => {
        for (const mismatch of [{ id: 'other' }, { tenantId: 'other' }, { version: 3 }, { enabled: false }]) {
            const live = { ...version(), ...mismatch }
            expect(openWorkflow(version('Local'), live).publishedSnapshot).toBeUndefined()
        }
        expect(openWorkflow({ ...version('Local'), enabled: false }, version()).enabled).toBe(false)
    })

    it('restores an older graph as a draft with a single reversible history entry', () => {
        studio().setWorkflowData(openWorkflow(version(), version()))
        studio().restoreVersion(fromWorkflow(version('Earlier', 'flow', 2)))
        expect(studio()).toMatchObject({ name: 'Earlier', version: 4, enabled: false, viewport: { nodeDesign: 'flow' } })
        expect(studio().publishedSnapshot?.version).toBe(4)
        studio().undo()
        expect(studio()).toMatchObject({ name: 'Triage', enabled: true, publishedSnapshot: null })
        studio().redo()
        expect(studio()).toMatchObject({ name: 'Earlier', description: 'Steps for Earlier', enabled: false })
        expect(studio().publishedSnapshot?.name).toBe('Triage')
        studio().setWorkflowData(openWorkflow({ ...version(), enabled: false }))
        studio().restoreVersion(fromWorkflow(version('Earlier', 'flow', 2)))
        expect(studio()).toMatchObject({ enabled: false, publishedSnapshot: null, version: 4 })
    })

    it('keeps changes made while publishing and discards them only on explicit cancel', () => {
        const submitted = fromWorkflow(version())
        studio().setWorkflowData(openWorkflow({ ...version(), enabled: false }))
        studio().setName('Later')
        useStudioStore.setState(publicationState(studio(), submitted))
        expect(studio().name).toBe('Later')
        expect(studio().publishedSnapshot).toEqual(submitted)
        studio().cancelDraftChanges()
        studio().setName('Another title')
        expect(studio().publishedSnapshot?.name).toBe('Triage')
    })
})
