// @vitest-environment jsdom
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { AddToDatasetDialog } from './add-to-dataset-dialog'

const data = vi.hoisted(() => ({ create: vi.fn(), add: vi.fn() }))

vi.mock('@/hooks/evaluations/use-datasets', () => ({
  useDatasets: () => ({ data: [], isLoading: false }),
  useCreateDataset: () => ({ mutateAsync: data.create }),
  useCreateDatasetItem: () => ({ mutateAsync: data.add }),
}))
vi.mock('@/hooks/evaluations/use-evaluation-org', () => ({
  useOrganizationId: () => 'organization',
}))
vi.mock('@/components/billing/plan-limit-notice', () => ({
  PlanLimitNotice: () => null,
}))
// Monaco needs a layout engine. The field still passes the JSON edited here
// through the same preview, validation and submission paths.
vi.mock('@/components/deployments/functions/json-editor', () => ({
  JSONEditor: ({
    value,
    label,
    onChange,
  }: {
    value: string
    label: string
    onChange: (s: string) => void
  }) => (
    <textarea
      aria-label="JSON"
      data-field={label}
      value={value}
      onChange={(e) => onChange(e.target.value)}
    />
  ),
}))

const example = {
  input: { messages: [{ role: 'user', content: 'Can I cancel?' }] },
  expectedOutput: { role: 'assistant', content: 'Ask our team.' },
  metadata: { model: 'support' },
  sourceTraceId: 'trace-1',
  sourceObservationId: 'span-1',
}
const button = (name: string) =>
  screen.getByRole('button', { name }) as HTMLButtonElement
const nameSet = () =>
  fireEvent.change(screen.getByLabelText('Dataset name'), {
    target: { value: 'Cancellations' },
  })
beforeEach(() => {
  vi.stubGlobal('matchMedia', () => ({ matches: false }))
  data.create.mockResolvedValue({ dataset: { id: 'dataset-1' } })
  data.add.mockResolvedValue({})
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.resetAllMocks()
})

it('retains the dataset after a failed first write, without silently setting a reference', async () => {
  data.add.mockRejectedValueOnce(new Error('Example rejected.'))
  const close = vi.fn()
  render(<AddToDatasetDialog open onOpenChange={close} payload={example} />)
  nameSet()
  expect(screen.getByText('Ask our team.')).toBeTruthy()
  fireEvent.click(button('Create and add'))
  await screen.findByText('Example rejected.')
  expect(close).not.toHaveBeenCalled()
  fireEvent.click(button('Add example'))
  await waitFor(() => expect(close).toHaveBeenCalledWith(false))
  expect(data.create).toHaveBeenCalledTimes(1)
  expect(data.add).toHaveBeenCalledTimes(2)
  for (const [request] of data.add.mock.calls)
    expect(request).toEqual({
      ...example,
      datasetId: 'dataset-1',
      expectedOutput: undefined,
    })
})

it('uses the corrected answer only when selected and keeps edits during another model response', async () => {
  const close = vi.fn()
  const { rerender } = render(
    <AddToDatasetDialog open onOpenChange={close} payload={example} />,
  )
  nameSet()
  fireEvent.click(
    screen.getByRole('checkbox', { name: 'Use this answer as the reference' }),
  )
  fireEvent.click(screen.getAllByRole('button', { name: 'Edit JSON' })[1])
  const edit = screen.getByRole('textbox', { name: 'JSON' })
  fireEvent.change(edit, { target: { value: '{bad' } })
  expect(button('Create and add').disabled).toBe(true)
  const answer = { content: 'Yes, using Billing.' }
  fireEvent.change(edit, { target: { value: JSON.stringify(answer) } })
  rerender(
    <AddToDatasetDialog open onOpenChange={close} payload={{ ...example }} />,
  )
  fireEvent.click(button('Create and add'))
  await waitFor(() => expect(close).toHaveBeenCalledWith(false))
  expect(data.add).toHaveBeenCalledWith({
    ...example,
    expectedOutput: answer,
    datasetId: 'dataset-1',
  })
})

it('keeps answer and metadata inside the input when building scorer test cases', async () => {
  const close = vi.fn()
  render(<AddToDatasetDialog open onOpenChange={close} payload={example} />)
  nameSet()
  fireEvent.click(screen.getByRole('tab', { name: 'Scorer input' }))
  expect(
    screen.queryByRole('checkbox', {
      name: 'Use this answer as the reference',
    }),
  ).toBeNull()
  fireEvent.click(button('Create and add'))
  await waitFor(() => expect(close).toHaveBeenCalledWith(false))
  expect(data.add).toHaveBeenCalledWith({
    datasetId: 'dataset-1',
    sourceTraceId: 'trace-1',
    sourceObservationId: 'span-1',
    input: {
      input: example.input,
      expected: example.expectedOutput,
      metadata: example.metadata,
    },
    metadata: undefined,
    expectedOutput: undefined,
  })
})
