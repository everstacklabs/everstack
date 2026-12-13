import type { KeyboardEvent } from "react";
import { cn } from "@everstack/utils/functions/cn";
import {
  ApiKeyPermissionMode as Mode,
  type ApiKeyPermissions,
} from "@everstack/proto/everstack/api_key/v1/api_key_pb";

export type PermissionDraft = { mode: Mode; scopes: string[] };
type Action = "read" | "write";
type Resource = {
  id: string;
  label: string;
  description: string;
  read?: boolean;
  write?: boolean;
};

// Mirrors apikey.ValidPermission on the gateway: models and api_keys are
// read-only, inference/a2a/telemetry are write-only, the rest take both.
export const permissionGroups: { label: string; resources: Resource[] }[] = [
  {
    label: "Models and inference",
    resources: [
      {
        id: "models",
        label: "Model catalog",
        description: "List the models this workspace can call",
        read: true,
      },
      {
        id: "inference",
        label: "Inference",
        description: "Chat, Responses, embeddings, audio, images, rerank",
        write: true,
      },
      {
        id: "providers",
        label: "Providers",
        description: "Provider connections and model discovery",
        read: true,
        write: true,
      },
    ],
  },
  {
    label: "Agents and runtime",
    resources: [
      {
        id: "agents",
        label: "Agents",
        description: "Agents, sessions, runs, crons and webhooks",
        read: true,
        write: true,
      },
      {
        id: "sandboxes",
        label: "Sandboxes",
        description: "Sandbox instances, templates and ports",
        read: true,
        write: true,
      },
      {
        id: "functions",
        label: "Functions",
        description: "Deploy and invoke functions",
        read: true,
        write: true,
      },
      {
        id: "workflows",
        label: "Workflows",
        description: "Workflow definitions and runs",
        read: true,
        write: true,
      },
      {
        id: "mcp",
        label: "MCP servers and tools",
        description: "Registered MCP servers and tool calls",
        read: true,
        write: true,
      },
      {
        id: "a2a",
        label: "Agent-to-agent",
        description: "Call agents over the A2A protocol",
        write: true,
      },
    ],
  },
  {
    label: "Data and observability",
    resources: [
      {
        id: "memory",
        label: "Memory",
        description: "Memory stores and retrieval",
        read: true,
        write: true,
      },
      {
        id: "storage",
        label: "Storage",
        description: "Objects in workspace storage",
        read: true,
        write: true,
      },
      {
        id: "observability",
        label: "Observability",
        description: "Traces, logs and evaluations",
        read: true,
        write: true,
      },
      {
        id: "telemetry",
        label: "Telemetry ingestion",
        description: "Send OpenTelemetry data to the gateway",
        write: true,
      },
    ],
  },
  {
    label: "Administration",
    resources: [
      {
        id: "api_keys",
        label: "API key metadata",
        description: "Read key names and usage. Keys can never create keys",
        read: true,
      },
    ],
  },
];
export const permissionResources: Resource[] = permissionGroups.flatMap(
  (group) => group.resources,
);

export function permissionDraft(value?: ApiKeyPermissions): PermissionDraft {
  return { mode: value?.mode || Mode.ALL, scopes: [...(value?.scopes ?? [])] };
}
export function permissionLabel(mode?: Mode) {
  return mode === Mode.RESTRICTED
    ? "Restricted"
    : mode === Mode.READ_ONLY
      ? "Read only"
      : "All";
}

/** Scopes a preset grants, expressed in Restricted vocabulary. */
function effectiveScopes(draft: PermissionDraft): string[] {
  if (draft.mode === Mode.RESTRICTED) return draft.scopes;
  return permissionResources.flatMap((resource) =>
    (["read", "write"] as const)
      .filter(
        (action) =>
          resource[action] && (draft.mode === Mode.ALL || action === "read"),
      )
      .map((action) => `${resource.id}.${action}`),
  );
}

type Level = "none" | "read" | "write";
function levelOf(resource: Resource, scopes: string[]) {
  const read = scopes.includes(`${resource.id}.read`);
  const write = scopes.includes(`${resource.id}.write`);
  return {
    level: (write ? "write" : read ? "read" : "none") as Level,
    // A stored write grant without read on a resource that supports both.
    // Shown as-is and never widened unless this row is changed.
    writeOnly: Boolean(resource.read && write && !read),
  };
}
function withLevel(scopes: string[], resource: Resource, level: Level) {
  const rest = scopes.filter(
    (s) => s !== `${resource.id}.read` && s !== `${resource.id}.write`,
  );
  // The gateway does not imply read from write, so "Write" grants both.
  const add: Action[] =
    level === "none"
      ? []
      : level === "read"
        ? ["read"]
        : (["read", "write"] as const).filter((a) => resource[a]);
  return [...rest, ...add.map((a) => `${resource.id}.${a}`)];
}

/**
 * Arrow-key behaviour for button-based radio groups: move focus and selection
 * to the next enabled radio, wrapping, as native radio inputs do. Pair with a
 * roving tabIndex (checked radio 0, the rest -1).
 */
export function onRadioGroupKeyDown(event: KeyboardEvent<HTMLElement>) {
  const step = (
    { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 } as Record<
      string,
      number
    >
  )[event.key];
  if (!step) return;
  const radios = Array.from(
    event.currentTarget.querySelectorAll<HTMLButtonElement>(
      '[role="radio"]:not(:disabled)',
    ),
  );
  const index = radios.indexOf(document.activeElement as HTMLButtonElement);
  if (index < 0) return;
  event.preventDefault();
  const next = radios[(index + step + radios.length) % radios.length]!;
  next.focus();
  next.click();
}

/** Short human summary used in the keys list. */
export function permissionSummary(value?: ApiKeyPermissions) {
  const draft = permissionDraft(value);
  if (draft.mode !== Mode.RESTRICTED)
    return { label: permissionLabel(draft.mode), detail: "", empty: false };
  const granted = permissionResources.filter(
    (r) => levelOf(r, draft.scopes).level !== "none",
  );
  if (granted.length === 0)
    return { label: "Restricted", detail: "No access", empty: true };
  const names = granted.map((r) => r.label);
  return {
    label: "Restricted",
    detail:
      names.length <= 2
        ? names.join(", ")
        : `${names.slice(0, 2).join(", ")} +${names.length - 2}`,
    empty: false,
  };
}

const presets = [
  { mode: Mode.ALL, label: "All", hint: "Every operation this workspace allows" },
  {
    mode: Mode.RESTRICTED,
    label: "Restricted",
    hint: "Only the permissions you choose below",
  },
  {
    mode: Mode.READ_ONLY,
    label: "Read only",
    hint: "Read access everywhere. No inference or writes",
  },
];

export function ApiKeyPermissionsEditor({
  value,
  onChange,
  disabled = false,
}: {
  value: PermissionDraft;
  onChange: (value: PermissionDraft) => void;
  disabled?: boolean;
}) {
  const restricted = value.mode === Mode.RESTRICTED;
  const scopes = effectiveScopes(value);
  const setLevel = (resource: Resource, level: Level) =>
    // Editing a row under a preset starts a Restricted copy of that preset,
    // so the matrix is always the place to fine-tune access.
    onChange({ mode: Mode.RESTRICTED, scopes: withLevel(scopes, resource, level) });
  return (
    <fieldset disabled={disabled} className="min-w-0 space-y-3">
      <legend className="mb-2 text-[11px] uppercase tracking-wider text-white/45 light:text-black/45">
        Permissions
      </legend>
      <div
        role="radiogroup"
        aria-label="Permission profile"
        onKeyDown={onRadioGroupKeyDown}
        className="grid gap-2 sm:grid-cols-3"
      >
        {presets.map((preset) => {
          const selected = value.mode === preset.mode;
          return (
            <button
              key={preset.mode}
              type="button"
              role="radio"
              aria-checked={selected}
              tabIndex={selected ? 0 : -1}
              disabled={disabled}
              // Re-selecting the current profile must not clear its grants.
              onClick={() =>
                !selected && onChange({ mode: preset.mode, scopes: [] })
              }
              className={cn(
                "rounded-md border px-3 py-2.5 text-left transition-colors disabled:cursor-not-allowed",
                selected
                  ? "border-[color:var(--es-vault-profile-border,color-mix(in_oklab,var(--color-brand-secondary-500)_60%,transparent))] bg-[color:var(--es-vault-profile-bg,color-mix(in_oklab,var(--color-brand-secondary-500)_10%,transparent))]"
                  : "border-brand-main-600 bg-brand-main-800/40 hover:border-brand-main-500 disabled:hover:border-brand-main-600",
              )}
            >
              <span className="flex items-center gap-2 text-sm font-medium text-brand-main-50">
                <span
                  aria-hidden
                  className={cn(
                    "size-3 shrink-0 rounded-full border",
                    selected
                      ? "border-[color:var(--es-vault-profile-mark,var(--color-brand-secondary-400))] bg-[color:var(--es-vault-profile-mark,var(--color-brand-secondary-400))] shadow-[inset_0_0_0_2px_var(--color-brand-main-900)]"
                      : "border-brand-main-400",
                  )}
                />
                {preset.label}
              </span>
              <span className="mt-1 block text-xs leading-snug text-brand-main-200">
                {preset.hint}
              </span>
            </button>
          );
        })}
      </div>

      <div className="overflow-hidden rounded-md border border-brand-main-600">
        <div className="flex items-center justify-between gap-3 border-b border-brand-main-600 bg-brand-main-950/60 px-3 py-2">
          <span className="text-xs text-brand-main-200">
            {restricted
              ? "Write includes read. Unlisted operations are denied."
              : `${permissionLabel(value.mode)} grants the access shown. Change any row to customise it.`}
          </span>
        </div>
        {permissionGroups.map((group) => (
          <div key={group.label}>
            <div className="border-b border-brand-main-700/70 bg-brand-main-800/40 px-3 py-1.5 text-[11px] uppercase tracking-wider text-white/45 light:text-black/45">
              {group.label}
            </div>
            {group.resources.map((resource) => {
              const { level, writeOnly } = levelOf(resource, scopes);
              return (
                <div
                  key={resource.id}
                  className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-brand-main-700/70 px-3 py-2 last:border-b-0"
                >
                  <div className="min-w-0">
                    <div className="flex items-center gap-2 text-sm text-brand-main-50">
                      {resource.label}
                      {writeOnly && (
                        <span className="rounded border border-warning-border bg-warning-surface px-1.5 py-px text-[10px] text-warning">
                          Write without read
                        </span>
                      )}
                    </div>
                    <div className="text-xs text-brand-main-200">
                      {resource.description}
                    </div>
                  </div>
                  <div
                    role="radiogroup"
                    aria-label={`${resource.label} access`}
                    onKeyDown={onRadioGroupKeyDown}
                    className={cn(
                      "inline-flex shrink-0 rounded border border-brand-main-600 bg-brand-main-950/60 p-0.5",
                      !restricted && "opacity-70",
                    )}
                  >
                    {(["none", "read", "write"] as const).map((option) => {
                      const supported =
                        option === "none" || Boolean(resource[option]);
                      const selected = level === option;
                      return (
                        <button
                          key={option}
                          type="button"
                          role="radio"
                          aria-checked={selected}
                          tabIndex={selected ? 0 : -1}
                          disabled={disabled || !supported}
                          title={
                            supported
                              ? undefined
                              : `${resource.label} has no ${option} operations`
                          }
                          onClick={() => setLevel(resource, option)}
                          className={cn(
                            "min-w-14 rounded-sm px-2.5 py-1 text-xs transition-colors",
                            selected
                              ? option === "none"
                                ? "bg-[color:var(--es-vault-choice-bg,var(--color-brand-main-600))] text-[color:var(--es-vault-choice-fg,var(--color-brand-main-50))]"
                                : "bg-[color:var(--es-vault-choice-bg,color-mix(in_oklab,var(--color-brand-secondary-500)_20%,transparent))] text-[color:var(--es-vault-choice-fg,var(--color-brand-secondary-100))] light:text-[color:var(--es-vault-choice-fg,var(--color-brand-secondary-800))]"
                              : supported
                                ? "text-brand-main-200 hover:text-brand-main-50 disabled:hover:text-brand-main-200"
                                : "cursor-not-allowed text-brand-main-400/60",
                          )}
                        >
                          {option === "none"
                            ? "None"
                            : option === "read"
                              ? "Read"
                              : "Write"}
                        </button>
                      );
                    })}
                  </div>
                </div>
              );
            })}
          </div>
        ))}
      </div>
      {restricted && value.scopes.length === 0 && (
        <p className="rounded border border-warning-border bg-warning-surface px-3 py-2 text-xs text-warning">
          This key cannot call anything until you grant at least one
          permission.
        </p>
      )}
    </fieldset>
  );
}
