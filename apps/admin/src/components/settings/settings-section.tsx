import type { ReactNode } from 'react'
import { Icon } from '@iconify/react'

/** Titled card used to group related controls on a settings page. */
export function SettingsSection({
  icon,
  title,
  description,
  children,
  footer,
}: {
  icon: string
  title: string
  description: string
  children: ReactNode
  footer?: ReactNode
}) {
  return (
    <section className="overflow-hidden rounded-md border border-brand-main-600/85 bg-brand-main-900/55 shadow-sm light:border-brand-main-700 light:bg-white light:shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
      <div className="flex items-start gap-2.5 border-b border-brand-main-600/70 px-4 py-3 light:border-brand-main-700">
        <div className="flex size-7 shrink-0 items-center justify-center rounded border border-brand-secondary-500/25 bg-brand-secondary-500/10 light:border-brand-secondary-300 light:bg-brand-secondary-100">
          <Icon
            icon={icon}
            className="size-3.5 text-brand-secondary-300 light:text-brand-secondary-800"
          />
        </div>
        <div className="min-w-0">
          <h3 className="text-[13px] font-medium text-white light:text-brand-main-50">
            {title}
          </h3>
          <p className="mt-0.5 text-[11px] leading-4 text-white/45 light:text-black/55">
            {description}
          </p>
        </div>
      </div>
      <div className="space-y-3 p-4">{children}</div>
      {footer && (
        <div className="flex justify-end border-t border-brand-main-600/70 bg-brand-main-900/35 px-4 py-3 light:border-brand-main-700 light:bg-brand-main-900">
          {footer}
        </div>
      )}
    </section>
  )
}
