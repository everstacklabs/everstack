import {
  ApiKeyPermissionMode as Mode,
  type ApiKeyPermissions,
} from "@everstack/proto/everstack/api_key/v1/api_key_pb";

export type PermissionDraft = { mode: Mode; scopes: string[] };
export const permissionResources: {
  id: string;
  label: string;
  read?: boolean;
  write?: boolean;
}[] = [
  { id: "models", label: "Model catalog", read: true },
  { id: "inference", label: "Inference", write: true },
  ...[
    "agents",
    "sandboxes",
    "memory",
    "functions",
    "workflows",
    "storage",
    "observability",
    "providers",
  ].map((id) => ({
    id,
    label: id[0]!.toUpperCase() + id.slice(1),
    read: true,
    write: true,
  })),
  { id: "api_keys", label: "API key metadata", read: true },
  { id: "mcp", label: "MCP servers and tools", read: true, write: true },
  { id: "telemetry", label: "Telemetry ingestion", write: true },
  { id: "a2a", label: "Agent-to-agent access", write: true },
];
export function permissionDraft(value?: ApiKeyPermissions): PermissionDraft {
  return { mode: value?.mode || Mode.ALL, scopes: [...(value?.scopes ?? [])] };
}
export function permissionLabel(mode?: Mode) {
  return mode === Mode.RESTRICTED
    ? "Restricted"
    : mode === Mode.READ_ONLY
      ? "Read Only"
      : "All";
}
export function ApiKeyPermissionsEditor({
  value,
  onChange,
  disabled = false,
}: {
  value: PermissionDraft;
  onChange: (value: PermissionDraft) => void;
  disabled?: boolean;
}) {
  return (
    <fieldset disabled={disabled} className="space-y-3">
      <legend className="mb-2 text-sm font-medium">Permissions</legend>
      <select
        aria-label="Permission profile"
        value={value.mode}
        onChange={(event) =>
          onChange({ mode: Number(event.target.value) as Mode, scopes: [] })
        }
        className="w-full rounded border border-brand-main-600 bg-brand-main-900 p-2"
      >
        <option value={Mode.ALL}>All</option>
        <option value={Mode.READ_ONLY}>Read Only</option>
        <option value={Mode.RESTRICTED}>Restricted</option>
      </select>
      <p className="text-xs text-brand-main-300">
        Read Only cannot run inference. Restricted starts with no access. Each
        permission is granted explicitly.
      </p>
      {value.mode === Mode.RESTRICTED && (
        <div className="max-h-64 overflow-y-auto rounded border border-brand-main-700">
          {permissionResources.map((resource) => (
            <div
              key={resource.id}
              className="flex items-center justify-between gap-3 border-b border-brand-main-700 px-3 py-2 text-sm last:border-0"
            >
              <span>{resource.label}</span>
              <span className="flex gap-4">
                {(["read", "write"] as const).map(
                  (action) =>
                    resource[action] && (
                      <label key={action} className="flex items-center gap-1.5">
                        <input
                          type="checkbox"
                          aria-label={`${resource.label}: ${action}`}
                          checked={value.scopes.includes(
                            `${resource.id}.${action}`,
                          )}
                          onChange={(event) =>
                            onChange({
                              ...value,
                              scopes: event.target.checked
                                ? [...value.scopes, `${resource.id}.${action}`]
                                : value.scopes.filter(
                                    (s) => s !== `${resource.id}.${action}`,
                                  ),
                            })
                          }
                        />
                        {action === "read" ? "Read" : "Write"}
                      </label>
                    ),
                )}
              </span>
            </div>
          ))}
        </div>
      )}
    </fieldset>
  );
}
