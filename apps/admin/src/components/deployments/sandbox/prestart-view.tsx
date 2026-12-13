/**
 * The screen for a sandbox that is not running: what it will start as on the
 * left, what Start does on the right, one button underneath. No pretend
 * terminal.
 *
 * Two callers fill it: a stopped sandbox (console-state.tsx) and a sandbox
 * that does not exist yet (the draft on /deployments/sandboxes/start). The
 * view only lays the words out; each caller decides what is true.
 */
import type { ReactNode } from 'react'

export interface PrestartRow {
  label: string
  value: ReactNode
  /** A quieter second line under the value. */
  detail?: ReactNode
}

export interface PrestartStep {
  title: string
  detail?: ReactNode
}

export function PrestartView({
  title,
  lead,
  rowsLabel,
  rows,
  stepsLabel,
  steps,
  action,
  note,
  notice,
  footer,
}: {
  title: string
  lead: ReactNode
  /** "It will start as". */
  rowsLabel: string
  rows: PrestartRow[]
  /** "What Start does". */
  stepsLabel: string
  steps: PrestartStep[]
  /** The Start button, or whatever stands in for it. */
  action: ReactNode
  /** A short line beside the action. */
  note?: ReactNode
  /** Something the reader must deal with first, above the action. */
  notice?: ReactNode
  /** The status sentence under the page. */
  footer?: ReactNode
}) {
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="min-h-0 flex-1 overflow-auto bg-[var(--term-bg)]">
        <div className="max-w-5xl wrap-anywhere px-4 py-7 sm:px-14 sm:py-14">
          <h2 className="font-head text-2xl font-semibold tracking-tight text-brand-main-50">{title}</h2>
          <p className="mt-1.5 max-w-2xl text-base text-brand-main-400">{lead}</p>

          <div className="mt-9 grid grid-cols-1 gap-x-14 gap-y-10 lg:grid-cols-2">
            <section aria-labelledby="prestart-rows">
              <h3 id="prestart-rows" className="mb-2.5 text-xs font-medium text-brand-main-400">
                {rowsLabel}
              </h3>
              <dl>
                {rows.map((row) => (
                  <div
                    key={row.label}
                    className="grid grid-cols-[6rem_minmax(0,1fr)] gap-3 border-b border-[var(--es-edge)] py-2.5 text-sm"
                  >
                    <dt className="text-brand-main-450">{row.label}</dt>
                    <dd className="flex min-w-0 flex-col gap-px text-brand-main-50">
                      <span className="min-w-0 break-words">{row.value}</span>
                      {row.detail && <span className="min-w-0 break-words text-brand-main-450">{row.detail}</span>}
                    </dd>
                  </div>
                ))}
              </dl>
            </section>

            <section aria-labelledby="prestart-steps">
              <h3 id="prestart-steps" className="mb-2.5 text-xs font-medium text-brand-main-400">
                {stepsLabel}
              </h3>
              <ol className="flex flex-col gap-4">
                {steps.map((step, index) => (
                  <li key={step.title} className="flex gap-3.5">
                    <span
                      aria-hidden
                      className="grid size-6 shrink-0 place-items-center rounded-full border border-[var(--es-edge-strong)] font-mono text-xs font-medium text-brand-main-200"
                    >
                      {index + 1}
                    </span>
                    <div className="min-w-0">
                      <b className="block text-base font-medium text-brand-main-50">{step.title}</b>
                      {step.detail && <span className="mt-0.5 block text-sm text-brand-main-400">{step.detail}</span>}
                    </div>
                  </li>
                ))}
              </ol>
            </section>
          </div>

          {notice && <div className="mt-10">{notice}</div>}
          <div className={`flex flex-wrap items-center gap-3.5 [&>button]:h-auto [&>button]:max-w-full [&>button]:whitespace-normal ${notice ? 'mt-4' : 'mt-10'}`}>
            {action}
            {note && <span className="text-sm text-brand-main-400">{note}</span>}
          </div>
        </div>
      </div>
      {footer}
    </div>
  )
}
