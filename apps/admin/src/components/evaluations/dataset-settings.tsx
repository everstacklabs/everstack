import { useState } from 'react'
import { Button, Input } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import type { Dataset } from '@/server/datasets'
import {
  useCreateDatasetVersion,
  useUpdateDataset,
} from '@/hooks/evaluations/use-datasets'
import {
  EvaluationField,
  evaluationErrorClass,
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
  evaluationSheetFooterClass,
} from './evaluation-form'
import { fieldClass, fieldHint } from './definition-fields'
import { countLabel } from './outcomes'

const {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetBody,
  SheetFooter,
  Textarea,
} = ui

export function DatasetSettings({
  dataset,
  mode,
  onClose,
}: {
  dataset: Dataset
  mode: 'version' | 'settings'
  onClose: (versionId?: string) => void
}) {
  const freeze = mode === 'version'
  const [name, setName] = useState(freeze ? '' : dataset.name)
  const [note, setNote] = useState(freeze ? '' : dataset.description)
  const [tags, setTags] = useState(
    Array.isArray(dataset.metadata?.tags)
      ? dataset.metadata.tags.join(', ')
      : '',
  )
  const create = useCreateDatasetVersion()
  const edit = useUpdateDataset()
  const busy = edit.isPending || create.isPending
  const error = edit.error || create.error
  const submit = () => {
    if (freeze) {
      create.mutate(
        { datasetId: dataset.id, label: name.trim(), note: note.trim() },
        { onSuccess: (v) => onClose(v.id) },
      )
    } else {
      edit.mutate(
        {
          id: dataset.id,
          name: name.trim(),
          description: note.trim(),
          metadata: {
            ...dataset.metadata,
            tags: Array.from(
              new Set(
                tags
                  .split(',')
                  .map((t) => t.trim())
                  .filter(Boolean),
              ),
            ),
          },
        },
        { onSuccess: () => onClose() },
      )
    }
  }
  return (
    <Sheet
      open
      onOpenChange={(open) => {
        if (!busy && !open) onClose()
      }}
    >
      <SheetContent
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-md`}
      >
        <SheetHeader>
          <SheetTitle>{freeze ? 'Save a version' : 'Edit dataset'}</SheetTitle>
          <ui.SheetDescription className="sr-only">
            {freeze
              ? 'Capture the current examples in a reusable version.'
              : 'Update the dataset name and description.'}
          </ui.SheetDescription>
        </SheetHeader>
        <SheetBody className={evaluationSheetBodyClass}>
          {freeze && (
            <p className={fieldHint}>
              Save {countLabel(dataset.itemCount, 'example')} as a fixed set for
              future runs. New changes will only affect the current dataset.
            </p>
          )}
          <EvaluationField
            htmlFor="dataset-change-name"
            label={freeze ? 'Label (optional)' : 'Name'}
          >
            <Input
              id="dataset-change-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              className={fieldClass}
              placeholder={freeze ? 'Before the prompt update' : 'Dataset name'}
            />
          </EvaluationField>
          <EvaluationField
            htmlFor="dataset-change-details"
            label={freeze ? 'Version note' : 'Description'}
          >
            <Textarea
              id="dataset-change-details"
              value={note}
              onChange={(e) => setNote(e.target.value)}
              rows={4}
              placeholder={
                freeze
                  ? 'What should this version test?'
                  : 'What do these examples cover?'
              }
            />
          </EvaluationField>
          {!freeze && (
            <EvaluationField htmlFor="dataset-tags" label="Tags">
              <Input
                id="dataset-tags"
                className={fieldClass}
                placeholder="Support, refunds"
                value={tags}
                onChange={(e) => setTags(e.target.value)}
              />
              <p className={fieldHint}>Separate tags with commas.</p>
            </EvaluationField>
          )}
          {error && (
            <div role="alert" className={evaluationErrorClass}>
              {error.message}
            </div>
          )}
        </SheetBody>
        <SheetFooter className={evaluationSheetFooterClass}>
          <Button variant="outline" disabled={busy} onClick={() => onClose()}>
            Cancel
          </Button>
          <Button disabled={busy || (!freeze && !name.trim())} onClick={submit}>
            {busy ? 'Saving…' : freeze ? 'Save version' : 'Save changes'}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
