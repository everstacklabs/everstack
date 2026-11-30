import { useEffect, useState, type FormEvent } from 'react'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { cleanErrorMessage, isFeatureGateError } from '@/lib/feature-gate-error'
import { evaluationInputClass, evaluationTextareaClass } from '@/components/evaluations/evaluation-form'
import {
  MAX_DASHBOARD_DESCRIPTION,
  MAX_DASHBOARD_NAME,
  runeLength,
  validateDashboardDescription,
  validateDashboardName,
} from './widget-rules'

const {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  Textarea,
} = ui

/** Opens the upgrade page the gate names; the same targets as FeatureGateBanner. */
export function openUpgrade(url: string) {
  if (url.startsWith('http')) window.open(url, '_blank', 'noopener,noreferrer')
  else window.location.assign(url)
}

export const ENTERPRISE_NOTE = 'Custom dashboards are an Enterprise feature.'

/**
 * A plan refusal gets the upgrade prompt, not the raw message. Other server
 * errors name the widget ("widget 3: ..."); show them as they are. Returns
 * whether it was a plan refusal, so a dialog can close instead of inviting a
 * retry that cannot succeed.
 */
export function toastDashboardError(err: unknown, action: string, upgradeUrl: string): boolean {
  if (isFeatureGateError(err)) {
    toast.error(ENTERPRISE_NOTE, {
      action: { label: 'See plans', onClick: () => openUpgrade(upgradeUrl) },
    })
    return true
  }
  toast.error(`Could not ${action}`, { description: cleanErrorMessage(err) })
  return false
}

/** Name and description form, used to create, save a tab as, and rename. */
export function DashboardDetailsDialog({
  open,
  onOpenChange,
  heading,
  description: helpText,
  submitLabel,
  initialName = '',
  initialDescription = '',
  pending,
  onSubmit,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  heading: string
  description: string
  submitLabel: string
  initialName?: string
  initialDescription?: string
  pending: boolean
  onSubmit: (values: { name: string; description: string }) => void
}) {
  const [name, setName] = useState(initialName)
  const [description, setDescription] = useState(initialDescription)
  const [touched, setTouched] = useState(false)

  useEffect(() => {
    if (open) {
      setName(initialName)
      setDescription(initialDescription)
      setTouched(false)
    }
  }, [open, initialName, initialDescription])

  const nameError = validateDashboardName(name)
  const descriptionError = validateDashboardDescription(description)

  const submit = (e: FormEvent) => {
    e.preventDefault()
    setTouched(true)
    if (nameError || descriptionError) return
    onSubmit({ name: name.trim(), description: description.trim() })
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !pending && onOpenChange(next)}>
      <DialogContent className="w-[520px] border-brand-main-600 bg-brand-main-900 text-white light:text-brand-main-50">
        <form onSubmit={submit} className="space-y-4">
          <DialogHeader>
            <DialogTitle>{heading}</DialogTitle>
            <DialogDescription className="text-xs text-white/50 light:text-black/50">
              {helpText}
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-1.5">
            <Label htmlFor="dashboard-name" className="text-brand-main-200">
              Name
            </Label>
            <Input
              id="dashboard-name"
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Checkout latency"
              className={evaluationInputClass}
            />
            <FieldHint
              error={touched || runeLength(name) > MAX_DASHBOARD_NAME ? nameError : null}
              count={runeLength(name.trim())}
              max={MAX_DASHBOARD_NAME}
            />
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="dashboard-description" className="text-brand-main-200">
              Description
            </Label>
            <Textarea
              id="dashboard-description"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="Optional"
              rows={3}
              className={evaluationTextareaClass}
            />
            <FieldHint
              error={descriptionError}
              count={runeLength(description.trim())}
              max={MAX_DASHBOARD_DESCRIPTION}
            />
          </div>

          <DialogFooter>
            <Button type="button" variant="ghost" disabled={pending} onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={pending || (touched && (!!nameError || !!descriptionError))}>
              {pending ? 'Saving...' : submitLabel}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function FieldHint({ error, count, max }: { error: string | null; count: number; max: number }) {
  return (
    <div className="flex items-center justify-between gap-2 text-xs">
      <span className="text-danger">{error ?? ''}</span>
      <span className={count > max ? 'text-danger' : 'text-white/35 light:text-black/35'}>
        {count}/{max}
      </span>
    </div>
  )
}

/** A yes/no confirmation; destructive actions get the danger button. */
export function ConfirmDialog({
  open,
  onOpenChange,
  heading,
  body,
  confirmLabel,
  pendingLabel,
  pending = false,
  destructive = false,
  onConfirm,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  heading: string
  body: React.ReactNode
  confirmLabel: string
  pendingLabel?: string
  pending?: boolean
  destructive?: boolean
  onConfirm: () => void
}) {
  return (
    <AlertDialog open={open} onOpenChange={(next) => !pending && onOpenChange(next)}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{heading}</AlertDialogTitle>
          <AlertDialogDescription>{body}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>Cancel</AlertDialogCancel>
          <AlertDialogAction
            onClick={(e) => {
              // Keep the dialog open until the caller closes it, so a failed
              // request leaves the choice on screen.
              e.preventDefault()
              onConfirm()
            }}
            className={destructive ? 'bg-danger-solid hover:bg-danger-solid/90' : undefined}
            disabled={pending}
          >
            {pending ? (pendingLabel ?? confirmLabel) : confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
