import type { ReactNode } from "react";
import { Check, ui, type LucideIcon } from "@everstack/ui";

const { Switch } = ui;

export const POLICY_HEADING = "text-white light:text-brand-main-50";
export const POLICY_MUTED = "text-white/50 light:text-black/55";

/** Scrolling page container shared by the organization and instance pages. */
export function PolicyPageShell({ children }: { children: ReactNode }) {
  return (
    <div className="flex h-full min-h-0 w-full flex-1 flex-col">
      <div className="mx-auto flex w-full max-w-6xl flex-1 flex-col gap-8 overflow-y-auto px-4 py-6 sm:px-6 lg:px-8">
        {children}
      </div>
    </div>
  );
}

/**
 * A settings group: what the group is on the left, its sections on the
 * right. On narrow screens the description stacks above the sections.
 * Without a description, `info` (for example an info tooltip) sits beside
 * the title instead.
 */
export function PolicyGroup({
  icon: GroupIcon,
  title,
  description,
  info,
  children,
}: {
  icon: LucideIcon;
  title: string;
  description?: string;
  /** Shown beside the title, for example an info tooltip. */
  info?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="grid grid-cols-1 gap-x-10 gap-y-5 lg:grid-cols-[15rem_minmax(0,1fr)]">
      <header>
        <div className="flex items-center gap-1.5">
          <h2
            className={`flex items-center gap-2 text-base font-medium ${POLICY_HEADING}`}
          >
            <GroupIcon
              className={`size-4 shrink-0 ${POLICY_MUTED}`}
              aria-hidden
            />
            {title}
          </h2>
          {info}
        </div>
        {description && (
          <p className={`mt-2 text-sm leading-6 ${POLICY_MUTED}`}>
            {description}
          </p>
        )}
      </header>
      <div className="flex min-w-0 flex-col gap-8">{children}</div>
    </section>
  );
}

/** One policy inside a group: a heading, what it does, and its rows. */
export function PolicySection({
  title,
  description,
  info,
  children,
  footer,
}: {
  title: string;
  description?: ReactNode;
  /** Shown beside the title, for example an info tooltip. */
  info?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
}) {
  return (
    <div className="min-w-0">
      <div className="flex items-center gap-1.5">
        <h3 className={`text-sm font-medium ${POLICY_HEADING}`}>{title}</h3>
        {info}
      </div>
      {description && (
        <p className={`mt-1 max-w-3xl text-sm leading-6 ${POLICY_MUTED}`}>
          {description}
        </p>
      )}
      <div className="mt-3 flex flex-col gap-3">{children}</div>
      {footer && <div className="mt-3">{footer}</div>}
    </div>
  );
}

/** The bordered list a section's rows sit in. */
export function PolicyCard({ children }: { children: ReactNode }) {
  return (
    <div className="divide-y divide-brand-main-600/70 overflow-hidden rounded-lg border border-brand-main-600/85 bg-brand-main-900/45 light:divide-brand-main-700 light:border-brand-main-700 light:bg-white">
      {children}
    </div>
  );
}

function RowBody({
  id,
  icon: RowIcon,
  label,
  description,
  note,
  labelFor,
}: {
  id: string;
  icon: LucideIcon;
  label: string;
  description?: string;
  note?: string;
  labelFor?: string;
}) {
  return (
    <div className="flex min-w-0 items-start gap-3.5">
      <RowIcon
        className={`size-5 shrink-0 ${POLICY_HEADING}`}
        strokeWidth={1.5}
        aria-hidden
      />
      <div className="min-w-0">
        {labelFor ? (
          <label htmlFor={labelFor} className={`block text-sm ${POLICY_HEADING}`}>
            {label}
          </label>
        ) : (
          <p className={`text-sm ${POLICY_HEADING}`}>{label}</p>
        )}
        {description && (
          <p
            id={`${id}-description`}
            className={`mt-0.5 text-sm leading-6 ${POLICY_MUTED}`}
          >
            {description}
          </p>
        )}
        {note && (
          <p className="mt-1 flex items-center gap-1.5 text-xs text-success">
            <Check className="size-3 shrink-0" aria-hidden />
            {note}
          </p>
        )}
      </div>
    </div>
  );
}

/** A row the reader can switch on or off. */
export function PolicySwitchRow({
  id,
  icon,
  label,
  description,
  note,
  checked,
  disabled,
  onChange,
}: {
  id: string;
  icon: LucideIcon;
  label: string;
  /** One line saying what the switch does. */
  description?: string;
  /** Shown in the success tone, for example when another policy already covers this one. */
  note?: string;
  checked: boolean;
  disabled: boolean;
  onChange: (enabled: boolean) => void;
}) {
  return (
    <div className="flex items-center justify-between gap-6 px-4 py-4">
      <RowBody
        id={id}
        icon={icon}
        label={label}
        description={description}
        note={note}
        labelFor={id}
      />
      <Switch
        id={id}
        aria-describedby={description ? `${id}-description` : undefined}
        checked={checked}
        disabled={disabled}
        onCheckedChange={onChange}
      />
    </div>
  );
}

/** A row that reports a policy managed somewhere else. */
export function PolicyStatusRow({
  id,
  icon,
  label,
  description,
  on,
  action,
}: {
  id: string;
  icon: LucideIcon;
  label: string;
  description: string;
  on: boolean;
  /** Where the policy is changed, usually a link. */
  action?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 px-4 py-4">
      <RowBody id={id} icon={icon} label={label} description={description} />
      <div className="flex shrink-0 items-center gap-3 pl-[2.125rem] sm:pl-0">
        <span
          className={`rounded-full border px-2 py-0.5 text-xs font-medium ${
            on
              ? "border-success-border bg-success-surface text-success"
              : `border-brand-main-600 ${POLICY_MUTED}`
          }`}
        >
          {on ? "On" : "Off"}
        </span>
        {action}
      </div>
    </div>
  );
}

/** A quiet line under a section, for example who may change it. */
export function PolicyFootnote({
  icon: NoteIcon,
  children,
}: {
  icon: LucideIcon;
  children: ReactNode;
}) {
  return (
    <p className={`flex items-center gap-2 text-xs ${POLICY_MUTED}`}>
      <NoteIcon className="size-3.5 shrink-0" aria-hidden />
      {children}
    </p>
  );
}
