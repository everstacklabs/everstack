import { Code, ConnectError } from "@everstack/client";
import {
  CloudOff,
  KeyRound,
  Lock,
  LogIn,
  PackageX,
  Unplug,
  ui,
  type LucideIcon,
} from "@everstack/ui";
import { POLICY_HEADING, POLICY_MUTED } from "./policy-layout";

const { Button } = ui;

export type PolicyLoadProblem = {
  icon: LucideIcon;
  title: string;
  detail: string;
  /** False when asking again cannot change the answer. */
  canRetry: boolean;
};

/** Turns a failed policy read into something the reader can act on. */
export function describePolicyLoadError(error: unknown): PolicyLoadProblem {
  const connectError = error instanceof ConnectError ? error : undefined;
  if (connectError?.rawMessage.includes("ORGANIZATION_SSO_REQUIRED"))
    return {
      icon: KeyRound,
      title: "Sign in with single sign-on to continue",
      detail:
        "This organization requires single sign-on. Sign in through your identity provider to view its data policies.",
      canRetry: false,
    };
  switch (connectError?.code) {
    case Code.PermissionDenied:
      return {
        icon: Lock,
        title: "You don’t have access to data policies",
        detail:
          "Only members of this organization can view its data policies. Ask an organization owner to add you.",
        canRetry: false,
      };
    case Code.Unauthenticated:
      return {
        icon: LogIn,
        title: "Your session has expired",
        detail: "Sign in again to view data policies.",
        canRetry: false,
      };
    case Code.FailedPrecondition:
      return {
        icon: Unplug,
        title: "Data policies aren’t set up for this instance",
        detail:
          "This instance isn’t linked to an organization yet, so there is no policy to manage.",
        canRetry: true,
      };
    case Code.Unimplemented:
      return {
        icon: PackageX,
        title: "Data policies aren’t available here yet",
        detail:
          "This deployment doesn’t support organization data policies. Your instances keep the policy they have now.",
        canRetry: false,
      };
    default:
      return {
        icon: CloudOff,
        title: "Couldn’t load data policies",
        detail:
          "The policy service didn’t respond. Your current policy is unchanged and still enforced.",
        canRetry: true,
      };
  }
}

/** Says why a policy change was not saved, and what to do about it. */
export function describePolicySaveError(error: unknown): string {
  if (error instanceof ConnectError) {
    if (error.code === Code.Aborted)
      return "These settings were changed somewhere else. The latest values are loaded; review them and try again.";
    if (error.code === Code.PermissionDenied)
      return "Only an organization owner can change data policies.";
    if (error.code === Code.Unauthenticated)
      return "Your session has expired. Sign in again, then retry the change.";
    if (error.code === Code.Unavailable)
      return "The policy service didn’t respond, so this change may not have been saved. Check the current policy before trying again.";
    return error.rawMessage;
  }
  return "The change could not be saved. Try again.";
}

/** Replaces the page when no policy could be loaded at all. */
export function PolicyLoadProblemCard({
  problem,
  retrying,
  onRetry,
}: {
  problem: PolicyLoadProblem;
  retrying: boolean;
  /** Omit when there is nothing to ask again, whatever the problem says. */
  onRetry?: () => void;
}) {
  const ProblemIcon = problem.icon;
  return (
    <div
      role="alert"
      className="flex min-h-64 flex-col items-center justify-center rounded-lg border border-brand-main-600/85 bg-brand-main-900/45 px-6 py-10 text-center light:border-brand-main-700 light:bg-white"
    >
      <div className="mb-4 flex size-10 items-center justify-center rounded-md border border-brand-main-600 bg-brand-main-800/80 light:border-brand-main-700 light:bg-brand-main-900">
        <ProblemIcon className={`size-5 ${POLICY_MUTED}`} aria-hidden />
      </div>
      <h2 className={`text-sm font-medium ${POLICY_HEADING}`}>
        {problem.title}
      </h2>
      <p className={`mt-1 max-w-sm text-sm leading-6 ${POLICY_MUTED}`}>
        {problem.detail}
      </p>
      {problem.canRetry && onRetry && (
        <Button
          variant="outline"
          className="mt-4"
          disabled={retrying}
          onClick={onRetry}
        >
          {retrying ? "Retrying…" : "Try again"}
        </Button>
      )}
    </div>
  );
}
