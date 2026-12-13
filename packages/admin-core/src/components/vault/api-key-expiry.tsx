import { formatRelativeTime } from "@everstack/utils/functions/datetime";
import { useState } from "react";
import { CalendarDays } from "@everstack/ui";
import { ui } from "@everstack/ui";
import { cn } from "@everstack/utils/functions/cn";
import { onRadioGroupKeyDown } from "./api-key-permissions";

const {
  Button,
  Calendar,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Tooltip,
  TooltipProvider,
} = ui;

type Timestamp = { seconds: bigint };
const DAY = 86_400_000;

export type ExpiryChoice = "never" | "7d" | "30d" | "90d" | "1y" | "custom";

const choices: { value: ExpiryChoice; label: string; days?: number }[] = [
  { value: "never", label: "Never" },
  { value: "7d", label: "7 days", days: 7 },
  { value: "30d", label: "30 days", days: 30 },
  { value: "90d", label: "90 days", days: 90 },
  { value: "1y", label: "1 year", days: 365 },
  { value: "custom", label: "Custom" },
];

export type ExpiryDraft = { choice: ExpiryChoice; date: string };
export const expiryDraft = (): ExpiryDraft => ({ choice: "never", date: "" });

/** yyyy-mm-dd for a local date, as <input type="date"> expects. */
const isoDay = (d: Date) =>
  `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;

/**
 * The moment a draft expires, computed when the key is created so "30 days"
 * counts from creation. A custom date lasts to the end of that local day.
 * null means never; undefined means the custom date is missing or invalid.
 */
export function expiryDate(
  draft: ExpiryDraft,
  now = new Date(),
): Date | null | undefined {
  if (draft.choice === "never") return null;
  const preset = choices.find((c) => c.value === draft.choice)?.days;
  if (preset) return new Date(now.getTime() + preset * DAY);
  const [y, m, d] = draft.date.split("-").map(Number);
  if (!y || !m || !d) return undefined;
  // The picker offers tomorrow onwards, so a custom date must be after today.
  if (draft.date <= isoDay(now)) return undefined;
  return new Date(y, m - 1, d, 23, 59, 59);
}

export const toTimestamp = (date: Date) => ({
  seconds: BigInt(Math.floor(date.getTime() / 1000)),
  nanos: 0,
});

const longDate = (ms: number) =>
  new Date(ms).toLocaleDateString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
  });

export type ExpiryStatus = {
  state: "never" | "active" | "soon" | "expired";
  label: string;
  title: string;
};

/** How a key's expiry reads in lists. "soon" is within a week. */
export function expiryStatus(
  expiresAt?: Timestamp,
  now = Date.now(),
): ExpiryStatus {
  if (!expiresAt)
    return {
      state: "never",
      label: "Never",
      title: "This key does not expire",
    };
  const ms = Number(expiresAt.seconds) * 1000;
  const when = new Date(ms).toLocaleString();
  if (ms <= now)
    return { state: "expired", label: "Expired", title: `Expired ${when}` };
  const left = ms - now;
  const format = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  const label =
    left >= DAY
      ? format.format(Math.round(left / DAY), "day")
      : left >= 3_600_000
        ? format.format(Math.round(left / 3_600_000), "hour")
        : format.format(Math.max(1, Math.round(left / 60_000)), "minute");
  return {
    state: left <= 7 * DAY ? "soon" : "active",
    label,
    title: `Expires ${when}`,
  };
}

export const isExpired = (expiresAt?: Timestamp, now = Date.now()) =>
  expiryStatus(expiresAt, now).state === "expired";

/** Expiry cell for the keys list. */
export function ExpiryText({ expiresAt }: { expiresAt?: Timestamp }) {
  const status = expiryStatus(expiresAt);
  return (
    <TooltipProvider>
      <Tooltip content={status.title}>
        <span
          className={cn(
            "text-xs",
            status.state === "expired"
              ? "inline-flex rounded border border-danger-border bg-danger-surface px-1.5 py-px text-[11px] font-medium text-danger"
              : status.state === "soon"
                ? "font-medium text-warning"
                : "text-brand-main-400",
          )}
        >
          {status.state === "never" || status.state === "expired"
            ? status.label
            : formatRelativeTime(expiresAt)}
        </span>
      </Tooltip>
    </TooltipProvider>
  );
}

export function ExpirationPicker({
  value,
  onChange,
  disabled = false,
}: {
  value: ExpiryDraft;
  onChange: (value: ExpiryDraft) => void;
  disabled?: boolean;
}) {
  const tomorrow = new Date(Date.now() + DAY);
  const at = expiryDate(value);
  return (
    <div className="space-y-2">
      <div
        role="radiogroup"
        aria-label="Expiration"
        onKeyDown={onRadioGroupKeyDown}
        className="grid grid-cols-3 rounded border border-brand-main-600 bg-brand-main-950/70 p-0.5 sm:grid-cols-6"
      >
        {choices.map((choice) => {
          const selected = value.choice === choice.value;
          return (
            <button
              key={choice.value}
              type="button"
              role="radio"
              aria-checked={selected}
              tabIndex={selected ? 0 : -1}
              disabled={disabled}
              onClick={() =>
                onChange({
                  choice: choice.value,
                  date:
                    choice.value === "custom" && !value.date
                      ? isoDay(new Date(Date.now() + 60 * DAY))
                      : value.date,
                })
              }
              className={cn(
                "rounded-sm px-2 py-1.5 text-xs transition-colors",
                selected
                  ? "bg-[color:var(--es-vault-choice-bg,color-mix(in_oklab,var(--color-brand-secondary-500)_20%,transparent))] text-[color:var(--es-vault-choice-fg,var(--color-brand-secondary-100))] light:text-[color:var(--es-vault-choice-fg,var(--color-brand-secondary-800))]"
                  : "text-brand-main-200 hover:text-brand-main-50",
              )}
            >
              {choice.label}
            </button>
          );
        })}
      </div>
      {value.choice === "custom" && (
        <ExpiryDateField
          value={value.date}
          min={tomorrow}
          disabled={disabled}
          onChange={(date) => onChange({ ...value, date })}
        />
      )}
      <p
        className={cn(
          "text-xs",
          at === undefined ? "text-danger" : "text-brand-main-200",
        )}
      >
        {at === null
          ? "This key never expires. Set an expiry for keys used by CI, contractors or short-lived jobs."
          : at === undefined
            ? "Choose a date after today."
            : `Expires ${longDate(at.getTime())}. Requests with the key are refused after that, and it can't be extended.`}
      </p>
    </div>
  );
}

/** yyyy-mm-dd back to a local Date at midnight, or undefined. */
const fromIsoDay = (day: string): Date | undefined => {
  const [y, m, d] = day.split("-").map(Number);
  return y && m && d ? new Date(y, m - 1, d) : undefined;
};

/**
 * The custom expiry date: a field that opens the console's calendar in a
 * popover, tomorrow onwards. Replaces the browser's own date input, which
 * ignores the theme.
 */
function ExpiryDateField({
  value,
  min,
  disabled,
  onChange,
}: {
  value: string;
  min: Date;
  disabled?: boolean;
  onChange: (day: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const selected = fromIsoDay(value);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={disabled}
          aria-label="Expiration date"
          className="w-48 justify-between font-normal"
        >
          <span
            className={selected ? "text-brand-main-50" : "text-brand-main-300"}
          >
            {selected ? longDate(selected.getTime()) : "Pick a date"}
          </span>
          <CalendarDays aria-hidden className="size-4 text-brand-main-300" />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-auto p-2">
        <Calendar
          mode="single"
          selected={selected}
          defaultMonth={selected ?? min}
          disabled={{ before: min }}
          weekStartsOn={1}
          onSelect={(day) => {
            if (!day) return;
            onChange(isoDay(day));
            setOpen(false);
          }}
        />
      </PopoverContent>
    </Popover>
  );
}
