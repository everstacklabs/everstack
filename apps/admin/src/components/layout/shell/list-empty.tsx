/**
 * An empty list, said in the list's place: the list's mark, what is missing,
 * one line on why it matters, and the one action that fills it. First built
 * for Alerts; every admin list uses it so empty pages read the same.
 *
 * It sits where the rows would, full width, never in a card of its own.
 */
import type { ReactNode } from 'react'
import { RuleIcon } from '@everstack/ui/rows'

// List density may tighten rows, but empty pages keep the same spacing.
export const LIST_EMPTY_CLASS = 'grid justify-items-center px-6 py-16 text-center [--spacing:0.25rem]'

export function ListEmpty({
  icon,
  title,
  children,
  action,
}: {
  /** An Iconify name, the same mark the list's rows lead with. */
  icon: string
  title: string
  children?: ReactNode
  action?: ReactNode
}) {
}
