import {
  Check,
  Database,
  RefreshCwOff,
  ShieldCheck,
  X,
  ui,
  type LucideIcon,
} from "@everstack/ui";
import {
  POLICY_HEADING,
  POLICY_MUTED,
  PolicyCard,
  PolicySection,
} from "./policy-layout";

const {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  Button,
} = ui;

/* What zero data retention does, as enforced by the gateway's allowlist. Keep
 * these in step with internal/retention/http.go when an API is added to or
 * removed from it. Exported so a page with its own card layout (the instance
 * dashboard's settings) can draw the same lists. */
export const ZERO_RETENTION_EFFECTS = {
  staysAvailable: [
    "Chat completions, embeddings, moderation, rerank and model listing",
    "Provider and API key management",
    "Sign-in, team members and invitations",
    "Token counts, cost, latency and status for usage and billing",
  ],
  turnedOff: [
    "Agents, sessions, memory and conversation history",
    "Sandboxes, checkpoints and SSH access",
    "Workflows, triggers, MCP and agent-to-agent endpoints",
    "Response caching",
    "Prompt and response content in logs and traces",
    "The rest of the instance dashboard, including data stored earlier",
  ],
  footnote:
    "Changes apply to new requests as soon as they are saved. Data stored earlier is not deleted. Requests you send to external providers are still subject to each provider’s own retention terms.",
  summary: (subject: string) =>
    `${subject} becomes a stateless inference gateway. Nothing that needs stored customer content is available.`,
} as const;
const STAYS_AVAILABLE = ZERO_RETENTION_EFFECTS.staysAvailable;
const TURNED_OFF = ZERO_RETENTION_EFFECTS.turnedOff;

function EffectList({
  heading,
  icon: ItemIcon,
  iconClass,
  items,
}: {
  heading: string;
  icon: LucideIcon;
  iconClass: string;
  items: readonly string[];
}) {
  return (
    <div>
      <h4 className="text-xs font-medium text-white/60 light:text-black/60">
        {heading}
      </h4>
      <ul className="mt-2 space-y-1.5">
        {items.map((item) => (
          <li
            key={item}
            className={`flex items-start gap-2 text-sm leading-6 ${POLICY_HEADING}`}
          >
            <ItemIcon
              className={`mt-[5px] size-3.5 shrink-0 ${iconClass}`}
              aria-hidden
            />
            {item}
          </li>
        ))}
      </ul>
    </div>
  );
}

/**
 * What an instance can and cannot do while zero data retention applies.
 * With a `subject`, a one-line summary sits under the heading; without one,
 * the two lists speak for themselves.
 */
export function ZeroRetentionEffects({ subject }: { subject?: string }) {
  return (
    <PolicySection
      title="What changes when it’s on"
      description={
        subject ? ZERO_RETENTION_EFFECTS.summary(subject) : undefined
      }
    >
      <PolicyCard>
        <div className="grid grid-cols-1 gap-5 px-4 py-4 sm:grid-cols-2">
          <EffectList
            heading="Stays available"
            icon={Check}
            iconClass="text-success"
            items={STAYS_AVAILABLE}
          />
          <EffectList
            heading="Turned off"
            icon={X}
            iconClass="text-danger"
            items={TURNED_OFF}
          />
        </div>
        <p className={`px-4 py-3 text-xs leading-5 ${POLICY_MUTED}`}>
          {ZERO_RETENTION_EFFECTS.footnote}
        </p>
      </PolicyCard>
    </PolicySection>
  );
}

/** Whether the policy is in effect right now, and where it comes from. */
export function ZeroRetentionStatus({
  on,
  title,
  detail,
}: {
  on: boolean;
  title: string;
  detail: string;
}) {
  const StatusIcon = on ? ShieldCheck : Database;
  return (
    <div
      role="status"
      className={`flex items-start gap-3 rounded-lg border px-4 py-3.5 ${
        on
          ? "border-success-border bg-success-surface"
          : "border-brand-main-600/85 bg-brand-main-900/45 light:border-brand-main-700 light:bg-white"
      }`}
    >
      <StatusIcon
        className={`size-5 shrink-0 ${on ? "text-success" : POLICY_MUTED}`}
        strokeWidth={1.5}
        aria-hidden
      />
      <div className="min-w-0">
        <p className={`text-sm font-medium ${POLICY_HEADING}`}>{title}</p>
        <p className={`mt-0.5 text-sm leading-6 ${POLICY_MUTED}`}>{detail}</p>
      </div>
    </div>
  );
}

/** Shown when a loaded policy could not be refreshed. */
export function PolicyStaleNotice() {
  return (
    <p
      role="status"
      className="flex items-center gap-2 rounded-md border border-warning-border bg-warning-surface px-3 py-2 text-xs text-warning"
    >
      <RefreshCwOff className="size-3.5 shrink-0" aria-hidden />
      Couldn’t refresh. This is the policy as it was last loaded.
    </p>
  );
}

export type ZeroRetentionChange = {
  scope: "organization" | "instance";
  enabling: boolean;
  orgName: string;
  /**
   * Set when the page shows one instance: whether the other scope's policy
   * still applies to it. Leave undefined on the organization page, which has
   * no single instance in view.
   */
  otherStillOn?: boolean;
};

/** Says, before saving, what a change to zero data retention will do. */
export function describeZeroRetentionChange({
  scope,
  enabling,
  orgName,
  otherStillOn,
}: ZeroRetentionChange): { title: string; description: string } {
  const forOrg = scope === "organization";
  const target = forOrg ? orgName : "this instance";
  const title = enabling
    ? `Turn on zero data retention for ${target}?`
    : `Turn off zero data retention for ${target}?`;
  const unavailable =
    "Agents, sandboxes, workflows, caching and most of the instance dashboard become unavailable until you turn this off.";

  if (enabling)
    return {
      title,
      description: forOrg
        ? `Every instance in ${orgName} stops storing customer content for new requests. ${unavailable}`
        : `This instance stops storing customer content for new requests. ${unavailable}`,
    };
  if (otherStillOn)
    // Turning one policy off does nothing here while the other still applies.
    return {
      title,
      description: forOrg
        ? "Other instances go back to storing customer content. This instance stays on zero data retention because its own policy is still on."
        : "Nothing changes yet: this instance stays on zero data retention because the organization policy is still on.",
    };
  return {
    title,
    description: forOrg
      ? `Instances in ${orgName} without their own policy go back to storing customer content for new requests.`
      : "This instance goes back to storing customer content for new requests.",
  };
}

/** Confirms a policy change, and keeps a failed save and its reason in view. */
export function ConfirmPolicyChangeDialog({
  open,
  enabling,
  title,
  description,
  saving,
  error,
  onCancel,
  onConfirm,
}: {
  open: boolean;
  enabling: boolean;
  title: string;
  description: string;
  saving: boolean;
  error?: string;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => !next && !saving && onCancel()}
    >
      <AlertDialogContent className="sm:max-w-md">
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>
            {description}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {enabling && (
          <p className="rounded-md border border-warning-border bg-warning-surface px-3 py-2 text-xs leading-5 text-warning">
            Finish or stop running agents, sandboxes and workflows first. Work
            that is still running can’t save its state once this is on.
          </p>
        )}
        {error && (
          <p role="alert" className="text-sm text-danger">
            {error}
          </p>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={saving}>Cancel</AlertDialogCancel>
          <Button
            variant={enabling ? "default" : "destructive"}
            disabled={saving}
            onClick={onConfirm}
          >
            {saving ? "Saving…" : enabling ? "Turn on" : "Turn off"}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
