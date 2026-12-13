import type { ReactNode } from 'react'
import { cn } from '@everstack/utils/functions/cn'

export type RoleKey = 'admin' | 'member' | 'viewer'

/** What each role can do, in the words the picker shows. */
export type RoleOption = { key: RoleKey; label: string; detail: string }

/** Roles on this instance. Mirrors the coarse matrix in admin-core authz. */
export const INSTANCE_ROLES: RoleOption[] = [
  { key: 'admin', label: 'Admin', detail: 'Everything, including who has access to this instance.' },
  { key: 'member', label: 'Member', detail: 'Views, creates and edits resources. Cannot delete them.' },
  { key: 'viewer', label: 'Viewer', detail: 'Views resources without changing anything.' },
]

/** Roles in the organization. Admins reach every instance. */
export const ORG_ROLES: RoleOption[] = [
  { key: 'admin', label: 'Admin', detail: 'Reaches every instance and manages members.' },
  { key: 'member', label: 'Member', detail: 'Joins the organization. Add them to instances afterwards.' },
  { key: 'viewer', label: 'Viewer', detail: 'Joins the organization with read-only access.' },
]

/** A labelled block inside a member dialog. */
export function DialogField({ label, htmlFor, children }: { label: ReactNode; htmlFor?: string; children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <label htmlFor={htmlFor} className="block text-xs text-brand-main-200">
        {label}
      </label>
      {children}
    </div>
  )
}

/** Three roles side by side; the chosen one's meaning shows underneath. */
export function RolePicker({
  options,
  value,
  onChange,
  disabled,
}: {
  options: RoleOption[]
  value: RoleKey
  onChange: (role: RoleKey) => void
  disabled?: boolean
}) {
  const chosen = options.find((option) => option.key === value) ?? options[0]
  return (
    <div className="space-y-1.5">
      <div role="radiogroup" aria-label="Role" className="grid grid-cols-3 gap-1 rounded-md bg-[var(--es-control-bg)] p-0.5 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
        {options.map((option) => {
          const active = option.key === value
          return (
            <button
              key={option.key}
              type="button"
              role="radio"
              aria-checked={active}
              disabled={disabled}
              onClick={() => onChange(option.key)}
              className={cn(
                'min-h-7 rounded px-1 py-1 text-xs text-brand-main-300 outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:opacity-50',
                active && 'bg-[var(--es-press)] font-medium text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]',
              )}
            >
              {option.label}
            </button>
          )
        })}
      </div>
      <p className="text-xs text-brand-main-400">{chosen.detail}</p>
    </div>
  )
}

/** A failed request, said once at the top of the form. */
export function DialogError({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="rounded-md border border-danger-border bg-danger-surface px-3 py-2 text-sm text-danger">
      {children}
    </p>
  )
}
