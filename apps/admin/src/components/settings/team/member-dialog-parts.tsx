import type { ReactNode } from 'react'
import { Segmented } from '@everstack/ui/rows'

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
      <Segmented
        label="Role"
        value={value}
        options={options.map(({ key, label }) => ({ value: key, label }))}
        onChange={onChange}
        disabled={disabled}
      />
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
