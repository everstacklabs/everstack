import { ui } from "@everstack/ui";
import {
  formatRelativeTime,
  formatTimestamp,
} from "@everstack/utils/functions/datetime";

const { Tooltip, TooltipProvider } = ui;

/** The Agents time format, with the full local time in a replay-safe tooltip. */
export function RelativeTime({
  value,
  fallback = "-",
}: {
  value: unknown;
  fallback?: string;
}) {
  if (value == null || value === "") return <>{fallback}</>;
  const full = formatTimestamp(value);
  if (full === "Invalid Date") return <>{fallback}</>;
  return (
    <TooltipProvider>
      <Tooltip content={full}>
        <span className="whitespace-nowrap text-brand-main-400">
          {formatRelativeTime(value)}
        </span>
      </Tooltip>
    </TooltipProvider>
  );
}
