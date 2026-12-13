import { Segmented } from "@everstack/ui/rows";
import { RelativeTime } from "../common/relative-time";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  create,
  createClientFor,
  createConnectTransport,
} from "@everstack/client";
import { ApiKeyService } from "@everstack/proto/everstack/api_key/v1/api_key_service_pb";
import {
  ApiKeyType,
  type ApiKey,
  type ApiKeyLocalSpendWindow,
} from "@everstack/proto/everstack/api_key/v1/api_key_pb";
import {
  SpendTotalsSchema,
  SpendLimitSchema,
  SetSpendLimitResponseSchema,
  DeleteSpendLimitResponseSchema,
  SpendBasis,
  SpendLimitType,
  SpendLimitPeriod,
  SpendLimitAction,
  type SpendLimit,
  type SpendTotals,
} from "@everstack/proto/everstack/billing/v1/billing_pb";
import {
  Activity,
  AlertTriangle,
  Check,
  Copy,
  KeyRound,
  Plus,
  Wallet,
  ui,
  type LucideIcon,
} from "@everstack/ui";
import { cn } from "@everstack/utils/functions/cn";
import { useApiConfig } from "../../lib/api-context";
import type { BillingClient } from "../../server/billing";
import {
  ApiKeyPermissionsEditor,
  permissionDraft,
  permissionSummary,
} from "./api-key-permissions";
import { useApiKeysTopbar } from "./api-keys-topbar";
import {
  ExpirationPicker,
  ExpiryText,
  expiryDate,
  expiryDraft,
  expiryStatus,
  isExpired,
  toTimestamp,
} from "./api-key-expiry";

const {
  Badge,
  Button,
  Input,
  Label,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogFooter,
  DialogTitle,
  DialogDescription,
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} = ui;
export type ApiKeysClient = ReturnType<
  ReturnType<typeof createClientFor<typeof ApiKeyService>>
>;
const money = (micros: bigint | undefined) =>
  new Intl.NumberFormat(undefined, {
    style: "currency",
    currency: "USD",
    maximumFractionDigits: 6,
  }).format(Number(micros ?? 0n) / 1_000_000);
const date = (timestamp?: { seconds: bigint }) =>
  timestamp
    ? new Date(Number(timestamp.seconds) * 1000).toLocaleString()
    : "Never";
const relative = (timestamp?: { seconds: bigint }) => {
  if (!timestamp) return "Never";
  const seconds = Number(timestamp.seconds) - Date.now() / 1000;
  const format = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  for (const [unit, size] of [
    ["day", 86400],
    ["hour", 3600],
    ["minute", 60],
  ] as const)
    if (Math.abs(seconds) >= size)
      return format.format(Math.round(seconds / size), unit);
  return "Just now";
};
const errorMessage = (e: unknown) =>
  e instanceof Error ? e.message : "The request failed. Please try again.";
/**
 * The gateway masks a key as its prefix, a long run of asterisks and the last
 * four characters. Show the run as four dots so the key reads at a glance.
 */
export const keyPreview = (masked: string) => masked.replace(/\*{4,}/g, "••••")

const keyTypeLabel = (type: ApiKeyType) =>
  type === ApiKeyType.ORG ? "Service account" : "User account";

// Shared type scale, matching the Cloud settings pages.
const eyebrow = "text-[13px] text-brand-main-400";
const muted = "text-xs text-brand-main-200";
const fieldInput =
  "border-brand-main-600 bg-brand-main-950/70 text-brand-main-50 placeholder:text-brand-main-450";

export function ApiKeysPage({
  client: suppliedClient,
  billing,
  organizationId,
  canManage = true,
  renderLoadError,
  renderTable,
  renderSummary,
  renderLoading,
  emptyState,
}: {
  client?: ApiKeysClient;
  billing?: BillingClient;
  organizationId?: string;
  canManage?: boolean;
  emptyState?: ReactNode;
  renderSummary?: (state: { count: string; active: number; calls: string; spend?: string }) => ReactNode;
  renderTable?: (state: {
    headers: string[];
    rows: { id: string; cells: ReactNode[] }[];
  }) => ReactNode;
  renderLoadError?: (state: {
    error: unknown;
    retrying: boolean;
    onRetry: () => unknown;
  }) => ReactNode;
  /** The page while keys load, given the columns the loaded table will have. */
  renderLoading?: (state: { headers: string[] }) => ReactNode;
}) {
  const config = useApiConfig();
  const client = useMemo(
    () =>
      suppliedClient ??
      createClientFor(ApiKeyService)(
        createConnectTransport({
          baseUrl: config.baseUrl,
          fetch: (input, init) => {
            const headers = new Headers(init?.headers);
            for (const [key, value] of Object.entries(config.headers ?? {}))
              headers.set(key, value);
            return fetch(input, { ...init, headers, credentials: "include" });
          },
        }),
      ),
    [suppliedClient, config],
  );
  const cache = useQueryClient();
  const queryKey = ["api-keys", config.baseUrl, config.headers, organizationId];
  const keys = useQuery({
    queryKey,
    queryFn: ({ signal }) => client.listApiKeys({}, { signal }),
    refetchInterval: 30_000,
    retry: false,
  });
  const spend = useQuery({
    queryKey: ["api-key-spend", organizationId],
    queryFn: ({ signal }) =>
      billing!.getSpendStatus({ organizationId: organizationId! }, { signal }),
    enabled: Boolean(billing && organizationId),
    refetchInterval: 30_000,
    retry: false,
  });
  const limits = useQuery({
    queryKey: ["api-key-limits", organizationId],
    queryFn: ({ signal }) =>
      billing!.getSpendLimits({ organizationId: organizationId! }, { signal }),
    enabled: Boolean(billing && organizationId),
    refetchInterval: 30_000,
    retry: false,
  });
  // Title, search and Create live in the app top bar (see api-keys-topbar).
  const search = useApiKeysTopbar((s) => s.search);
  const createPending = useApiKeysTopbar((s) => s.createPending);
  const [editing, setEditing] = useState<ApiKey | "new" | null>(null);
  const [name, setName] = useState("");
  const [keyType, setKeyType] = useState(ApiKeyType.USER);
  const [userId, setUserId] = useState("");
  const [permissions, setPermissions] = useState(permissionDraft());
  const [expiry, setExpiry] = useState(expiryDraft());
  // Set when an expiry was requested but the gateway did not store one
  // (a gateway older than expiry support drops the field).
  const [expiryIgnored, setExpiryIgnored] = useState(false);
  const [secret, setSecret] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<ApiKey | null>(null);
  const close = () => {
    if (!busy) {
      setEditing(null);
      setSecret(null);
      setError(null);
    }
  };
  const open = (key: ApiKey | "new") => {
    setName(key === "new" ? "" : key.name);
    setPermissions(
      permissionDraft(key === "new" ? undefined : key.permissions),
    );
    setSecret(null);
    setCopied(false);
    setError(null);
    setExpiry(expiryDraft());
    setExpiryIgnored(false);
    setKeyType(key === "new" ? ApiKeyType.USER : key.type);
    setUserId("");
    setEditing(key);
  };
  // Consume Create clicks from the top bar, including one made while this
  // route was still loading. Viewers who cannot manage keys never get the form.
  useEffect(() => {
    if (!createPending) return;
    if (useApiKeysTopbar.getState().takeCreateRequest() && canManage && !busy)
      open("new");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [createPending]);
  // Start each visit with an empty search.
  useEffect(() => () => useApiKeysTopbar.getState().setSearch(""), []);
  async function save() {
    const expiresAt = editing === "new" ? expiryDate(expiry) : null;
    if (expiresAt === undefined) {
      setError("Choose an expiration date after today.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      if (editing === "new") {
        const result = await client.createApiKey({
          name: name.trim(),
          type: keyType,
          userId: userId.trim(),
          permissions,
          expiresAt: expiresAt ? toTimestamp(expiresAt) : undefined,
        });
        if (!result.apiKey?.hash)
          throw new Error("The server did not return a new key.");
        setExpiryIgnored(Boolean(expiresAt && !result.apiKey.expiresAt));
        setSecret(result.apiKey.hash);
        setEditing({ ...result.apiKey, hash: "" });
      } else if (editing) {
        await client.updateApiKey({
          id: editing.id,
          name: name.trim(),
          permissions,
        });
        setEditing(null);
      }
      await cache.invalidateQueries({ queryKey: ["api-keys"] });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const selectedKey =
    editing && editing !== "new"
      ? (keys.data?.apiKeys.find((key) => key.id === editing.id) ?? editing)
      : null;
  const showSpend = Boolean(
    billing || keys.data?.apiKeys.some((key) => key.localSpend),
  );
  const allKeys = keys.data?.apiKeys ?? [];
  const rows = allKeys.filter((key) =>
    `${key.name} ${key.sensitiveId}`
      .toLowerCase()
      .includes(search.toLowerCase()),
  );
  const keySpend = (key: ApiKey) =>
    billing
      ? spend.data && !spend.error
        ? (spend.data.apiKeys.find((item) => item.apiKeyId === key.id)?.month
            ?.spentMicros ?? 0n)
        : undefined
      : key.localSpend?.available
        ? (key.localSpend.month?.spentMicros ?? 0n)
        : undefined;
  const spendKnown = billing
    ? Boolean(spend.data && !spend.error)
    : allKeys.some((key) => key.localSpend?.available);
  const totalSpend = allKeys.reduce(
    (sum, key) => sum + (keySpend(key) ?? 0n),
    0n,
  );
  const totalCalls = allKeys.reduce((sum, key) => sum + key.requestsMonth, 0n);
  const expiredCount = allKeys.filter((key) => isExpired(key.expiresAt)).length;
  const columns = showSpend
    ? "grid-cols-[minmax(200px,1.5fr)_130px_minmax(150px,1fr)_100px_110px_110px_130px_84px]"
    : "grid-cols-[minmax(200px,1.5fr)_130px_minmax(150px,1fr)_100px_110px_110px_84px]";
  const createdKey = secret && editing && editing !== "new" ? editing : null;
  const selectedExpiry = selectedKey
    ? expiryStatus(selectedKey.expiresAt)
    : null;
  const sheetOpen = editing !== null && editing !== "new" && secret === null;
  const dialogOpen = editing === "new" || secret !== null;

  const tableHeaders = [
    "Key",
    "Type",
    "Permissions",
    "Expires",
    "Last used",
    "Calls this month",
    ...(showSpend ? ["Spend this month"] : []),
    "",
  ];
  const tableRows = rows.map((key) => {
    const summary = permissionSummary(key.permissions);
    const keyMonth = keySpend(key);
    return {
      id: key.id,
      cells: [
        <div className="flex min-w-0 items-center gap-3">
          <div className="es-control grid size-8 shrink-0 place-items-center rounded-md">
            <KeyRound className="size-4 text-brand-main-300" />
          </div>
          <div className="min-w-0">
            <button
              type="button"
              className="block h-5 max-w-full truncate p-0 text-left text-sm font-medium text-brand-main-50 hover:underline"
              onClick={() => open(key)}
            >
              {key.name}
            </button>
            <div className="h-4 truncate text-xs leading-4 text-brand-main-400">
              <span className="font-mono">{keyPreview(key.sensitiveId)}</span>
            </div>
          </div>
        </div>,
        <span className="truncate text-xs text-brand-main-200">
          {keyTypeLabel(key.type)}
        </span>,
        <div className="min-w-0">
          <Badge
            variant={summary.empty ? "warning" : "secondary"}
            className={summary.empty ? undefined : "bg-[var(--es-hover)] text-brand-main-300 text-[11px]"}
          >
            {summary.label}
          </Badge>
          {summary.detail && (
            <div className="truncate text-xs text-brand-main-400">
              {summary.detail}
            </div>
          )}
        </div>,
        <div>
          <ExpiryText expiresAt={key.expiresAt} />
        </div>,
        <span className="text-xs text-brand-main-400">
          <RelativeTime value={key.lastUsedAt} fallback="Never" />
        </span>,
        <span className="text-xs tabular-nums text-brand-main-50">
          {key.requestsMonth.toLocaleString()}
        </span>,
        ...(showSpend
          ? [
              <span className="font-mono text-xs tabular-nums text-brand-main-50">
                {keyMonth === undefined ? "Unavailable" : money(keyMonth)}
              </span>,
            ]
          : []),
        <div className="text-right">
          <Button
            variant="outline"
            size="xs"
            className="h-7 gap-1.5 px-2.5 text-xs"
            onClick={() => open(key)}
          >
            Details
          </Button>
        </div>,
      ],
    };
  });

  return (
    <div className="flex h-full min-h-0 w-full flex-1 flex-col text-brand-main-50">
      <div className={cn("min-h-0 flex-1 overflow-y-auto", renderSummary ? "" : "space-y-6 py-4")}>
        {keys.data && allKeys.length > 0 && (renderSummary ? renderSummary({
          count: rows.length === allKeys.length ? `${allKeys.length} key${allKeys.length === 1 ? "" : "s"}` : `${rows.length} of ${allKeys.length} keys`,
          active: allKeys.length - expiredCount,
          calls: totalCalls.toLocaleString(),
          spend: showSpend ? (billing && spend.isPending ? "…" : spendKnown ? money(totalSpend) : "Unavailable") : undefined,
        }) : (
          <div className="flex flex-col gap-3 px-4 sm:flex-row">
            <StatTile icon={KeyRound} label="Active keys">
              {(allKeys.length - expiredCount).toLocaleString()}
              {expiredCount > 0 && (
                <span className="ml-2 text-xs font-normal text-danger">
                  {expiredCount.toLocaleString()} expired
                </span>
              )}
            </StatTile>
            <StatTile icon={Activity} label="Calls this month">
              {totalCalls.toLocaleString()}
            </StatTile>
            {showSpend && (
              <StatTile icon={Wallet} label="Inference spend this month">
                {billing && spend.isPending
                  ? "…"
                  : spendKnown
                    ? money(totalSpend)
                    : "Unavailable"}
              </StatTile>
            )}
          </div>
        ))}

        {(spend.error || limits.error) && (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-warning-border bg-warning-surface px-3 py-2 text-sm text-warning"
          >
            <span className="flex items-center gap-2">
              <AlertTriangle className="size-4 shrink-0" />
              Spending information is unavailable. Existing limits still apply.
            </span>
            <Button
              variant="link"
              size="xs"
              onClick={() => {
                void spend.refetch();
                void limits.refetch();
              }}
              className="h-auto px-0 text-xs font-medium text-warning underline underline-offset-2"
            >
              Retry
            </Button>
          </div>
        )}

        {keys.isPending &&
          (renderLoading ? renderLoading({ headers: tableHeaders }) : <ApiKeysSkeleton />)}
        {keys.error &&
          (renderLoadError ? (
            renderLoadError({
              error: keys.error,
              retrying: keys.isFetching,
              onRetry: () => keys.refetch(),
            })
          ) : (
            <LoadFailed
              error={keys.error}
              retrying={keys.isFetching}
              onRetry={() => keys.refetch()}
            />
          ))}

        {keys.data && allKeys.length === 0 && (emptyState ?? (
          <div className="rounded-lg border border-brand-main-600 bg-brand-main-800/50 px-4 py-10 text-center">
            <div className="mb-3 inline-flex items-center justify-center rounded-md border border-brand-main-600 bg-brand-main-900 p-2">
              <KeyRound className="size-6 text-brand-main-300" />
            </div>
            <p className="text-sm font-medium text-brand-main-50">
              No API keys yet
            </p>
            <p className="mx-auto mt-1 max-w-sm text-xs text-brand-main-200">
              Create a separate API key for each application to track its usage
              and control access.
            </p>
            {canManage && (
              <Button
                className="mx-auto mt-4 flex items-center gap-1.5"
                onClick={() => open("new")}
              >
                <Plus className="size-4" />
                Create API key
              </Button>
            )}
          </div>
        ))}

        {keys.data && allKeys.length > 0 && (
          <div className={renderSummary ? undefined : "space-y-3"}>
            {!renderSummary && (
              <div className={cn(eyebrow, "px-4")}>
                {rows.length === allKeys.length
                  ? `${allKeys.length} key${allKeys.length === 1 ? "" : "s"}`
                  : `${rows.length} of ${allKeys.length} keys`}
              </div>
            )}
            {renderTable ? (
              renderTable({ headers: tableHeaders, rows: tableRows })
            ) : (
              <div className="overflow-x-auto">
                <div className="min-w-[860px]">
                  <div className={cn("grid gap-3 px-3 py-2", columns)}>
                    {tableHeaders.map((text, i) => (
                      <span key={i} className={eyebrow}>
                        {text}
                      </span>
                    ))}
                  </div>
                  {tableRows.map((row) => (
                    <div
                      key={row.id}
                      className={cn(
                        "grid items-center gap-3 border-b border-brand-main-600 px-3 py-2",
                        columns,
                      )}
                    >
                      {row.cells.map((cell, i) => (
                        <div key={i} className="min-w-0">
                          {cell}
                        </div>
                      ))}
                    </div>
                  ))}
                  {rows.length === 0 && (
                    <p className="p-8 text-center text-sm text-brand-main-400">
                      No matching API keys.
                    </p>
                  )}
                </div>
              </div>
            )}
          </div>
        )}
        <p className="px-4 text-xs text-brand-main-400">
          Call counts are approximate and update in the background. Usage
          windows reset at midnight UTC. Permission changes can take up to 30
          seconds across gateways.
        </p>
      </div>

      {/* Create a key, then reveal its secret once. */}
      <Dialog
        open={dialogOpen}
        onOpenChange={(open) => {
          if (!open) close();
        }}
      >
        <DialogContent data-api-key-form="" className="max-h-[90dvh] grid-cols-1 gap-0 overflow-hidden p-0 sm:max-w-2xl">
          <div className="flex max-h-[90dvh] min-w-0 flex-col bg-gradient-to-b from-brand-main-900 to-brand-main-950">
            <DialogHeader className="border-b border-brand-main-700/60 px-4 py-4 pr-10 sm:px-6 sm:py-5">
              <DialogTitle className="flex items-center gap-2 text-brand-main-50">
                {secret && (
                  <span className="flex size-8 items-center justify-center rounded-md border border-success-border bg-success-surface">
                    <Check className="size-4 text-success" />
                  </span>
                )}
                {secret ? "Save your new API key" : "Create API key"}
              </DialogTitle>
              <DialogDescription
                className={cn(
                  "mt-3 rounded-lg border px-3 py-2 text-xs",
                  secret
                    ? "border-warning-border bg-warning-surface text-warning"
                    : "border-brand-main-600 bg-brand-main-800/50 text-brand-main-200",
                )}
              >
                {secret
                  ? "This secret is shown once. Copy it before closing this dialog."
                  : "Configure the operations this key can call. Existing tenant and resource restrictions still apply."}
              </DialogDescription>
            </DialogHeader>
            {secret ? (
              <div className="space-y-5 px-4 py-4 sm:px-6 sm:py-5">
                <div className="rounded-lg border border-brand-main-700/70 bg-brand-main-950/70 p-4">
                  <div className={cn(eyebrow, "mb-2")}>Your API key</div>
                  <div className="flex items-center gap-2">
                    <code className="flex-1 break-all rounded-md border border-brand-main-700/60 bg-brand-main-900 px-3 py-2 font-mono text-sm text-brand-main-50">
                      {secret}
                    </code>
                    <Button
                      variant="outline"
                      className="flex shrink-0 items-center gap-1.5"
                      onClick={async () => {
                        try {
                          await navigator.clipboard.writeText(secret);
                          setCopied(true);
                          setError(null);
                        } catch {
                          setError(
                            "Copy failed. Select and copy the key manually.",
                          );
                        }
                      }}
                    >
                      {copied ? (
                        <Check className="size-3.5 text-success" />
                      ) : (
                        <Copy className="size-3.5" />
                      )}
                      {copied ? "Copied" : "Copy key"}
                    </Button>
                  </div>
                  <p className="mt-3 text-xs text-brand-main-200">
                    {createdKey?.expiresAt
                      ? `${expiryStatus(createdKey.expiresAt).title}.`
                      : "This key never expires."}
                  </p>
                </div>
                {expiryIgnored && (
                  <p
                    role="alert"
                    className="rounded-lg border border-warning-border bg-warning-surface px-3 py-2 text-xs text-warning"
                  >
                    This gateway does not support key expiry yet, so the key was
                    created without one. Revoke it when it is no longer needed.
                  </p>
                )}
                <ErrorText error={error} />
                <DialogFooter className="border-t border-brand-main-700/60 pt-4">
                  <Button variant="outline" onClick={() => setSecret(null)}>
                    Continue to settings
                  </Button>
                  <Button onClick={close}>Done</Button>
                </DialogFooter>
              </div>
            ) : (
              <>
                <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-4 py-4 sm:px-6 sm:py-5">
                  <Field label="Name" htmlFor="api-key-name">
                    <Input
                      id="api-key-name"
                      value={name}
                      disabled={busy}
                      onChange={(e) => setName(e.target.value)}
                      maxLength={200}
                      placeholder="e.g. Production backend"
                      className={fieldInput}
                    />
                  </Field>
                  <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                    <Field label="Owned by">
                      <Segmented
                        label="Key type"
                        value={keyType}
                        options={[ApiKeyType.USER, ApiKeyType.ORG].map((value) => ({
                          value, label: keyTypeLabel(value),
                        }))}
                        disabled={busy}
                        onChange={setKeyType}
                      />
                    </Field>
                    <Field label="User ID (optional)" htmlFor="api-key-user">
                      <Input
                        id="api-key-user"
                        value={userId}
                        disabled={busy}
                        onChange={(e) => setUserId(e.target.value)}
                        placeholder="Defaults to your user"
                        className={fieldInput}
                      />
                    </Field>
                  </div>
                  <Field label="Expiration">
                    <ExpirationPicker
                      value={expiry}
                      onChange={(value) => {
                        setExpiry(value);
                        setError(null);
                      }}
                      disabled={busy}
                    />
                  </Field>
                  <ApiKeyPermissionsEditor
                    value={permissions}
                    onChange={setPermissions}
                    disabled={busy}
                  />
                  <ErrorText error={error} />
                </div>
                <DialogFooter className="border-t border-brand-main-700/60 px-4 py-4 sm:px-6">
                  <Button variant="ghost" disabled={busy} onClick={close}>
                    Cancel
                  </Button>
                  <Button
                    disabled={
                      busy || !name.trim() || expiryDate(expiry) === undefined
                    }
                    onClick={save}
                  >
                    {busy ? "Creating…" : "Create key"}
                  </Button>
                </DialogFooter>
              </>
            )}
          </div>
        </DialogContent>
      </Dialog>

      {/* Inspect usage, permissions and budgets for one key. */}
      <Sheet
        open={sheetOpen}
        onOpenChange={(open) => {
          if (!open) close();
        }}
      >
        <SheetContent
          side="right"
          className="w-full gap-0 bg-brand-main-900 sm:max-w-xl light:bg-background"
        >
          {selectedKey && (
            <>
              <SheetHeader className="min-w-0 py-2">
                <SheetTitle className="truncate text-sm font-medium">
                  {selectedKey.name || "API key details"}
                </SheetTitle>
              </SheetHeader>
              <div className="min-h-0 flex-1 space-y-6 overflow-y-auto px-4 py-4">
                <div>
                  <SheetDescription className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-brand-main-200">
                    <span className="font-mono">{keyPreview(selectedKey.sensitiveId)}</span>
                    <span aria-hidden>·</span>
                    <span>{keyTypeLabel(selectedKey.type)}</span>
                    {selectedKey.createdAt && (
                      <>
                        <span aria-hidden>·</span>
                        <span>Created {date(selectedKey.createdAt)}</span>
                      </>
                    )}
                  </SheetDescription>
                  {selectedExpiry?.state === "expired" && (
                    <div
                      role="alert"
                      className="mt-3 flex items-start gap-2 rounded-lg border border-danger-border bg-danger-surface px-3 py-2 text-xs text-danger"
                    >
                      <AlertTriangle className="mt-px size-3.5 shrink-0" />
                      <span>
                        {selectedExpiry.title}. Requests with this key are
                        refused. Create a new key to replace it, then revoke
                        this one.
                      </span>
                    </div>
                  )}
                  <div className="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-4">
                    <MiniStat label="Calls today">
                      {selectedKey.requestsToday.toLocaleString()}
                    </MiniStat>
                    <MiniStat label="Calls this month">
                      {selectedKey.requestsMonth.toLocaleString()}
                    </MiniStat>
                    <MiniStat
                      label="Last used"
                      title={date(selectedKey.lastUsedAt)}
                    >
                      {relative(selectedKey.lastUsedAt)}
                    </MiniStat>
                    <MiniStat label="Expires" title={selectedExpiry?.title}>
                      <span
                        className={cn(
                          selectedExpiry?.state === "expired" && "text-danger",
                          selectedExpiry?.state === "soon" && "text-warning",
                        )}
                      >
                        {selectedExpiry?.label}
                      </span>
                    </MiniStat>
                  </div>
                </div>

                <Field label="Name" htmlFor="api-key-edit-name">
                  <Input
                    id="api-key-edit-name"
                    value={name}
                    disabled={!canManage || busy}
                    onChange={(e) => setName(e.target.value)}
                    maxLength={200}
                    className={fieldInput}
                  />
                </Field>

                <ApiKeyPermissionsEditor
                  value={permissions}
                  onChange={setPermissions}
                  disabled={!canManage || busy}
                />

                {!billing && selectedKey.localSpend && (
                  <LocalKeySpend
                    apiKey={selectedKey}
                    client={client}
                    canManage={canManage}
                  />
                )}
                {billing && organizationId && (
                  <KeySpend
                    key={selectedKey.id}
                    apiKey={selectedKey}
                    billing={billing}
                    organizationId={organizationId}
                    canManage={canManage}
                    available={spend.data?.apiKeyLimitsAvailable === true}
                    organizationEnforced={keys.data?.organizationSpendLimitsEnforced}
                    loaded={Boolean(
                      spend.data &&
                      limits.data &&
                      !spend.error &&
                      !limits.error,
                    )}
                    today={
                      spend.data?.apiKeys.find(
                        (item) => item.apiKeyId === selectedKey.id,
                      )?.today
                    }
                    month={
                      spend.data?.apiKeys.find(
                        (item) => item.apiKeyId === selectedKey.id,
                      )?.month
                    }
                    limits={
                      limits.data?.spendLimits.filter(
                        (l) => l.apiKeyId === selectedKey.id,
                      ) ?? []
                    }
                  />
                )}
              </div>
              {(canManage || error) && (
                <div className="space-y-2 border-t border-brand-main-600 px-4 py-3">
                  <ErrorText error={error} />
                  {canManage && (
                    <div className="flex items-center justify-between gap-2">
                      <Button
                        variant="destructive"
                        disabled={busy}
                        onClick={() => {
                          setDeleting(selectedKey);
                          setError(null);
                        }}
                      >
                        Revoke key
                      </Button>
                      <div className="flex gap-2">
                        <Button variant="ghost" disabled={busy} onClick={close}>
                          Cancel
                        </Button>
                        <Button disabled={busy || !name.trim()} onClick={save}>
                          {busy ? "Saving…" : "Save permissions"}
                        </Button>
                      </div>
                    </div>
                  )}
                </div>
              )}
            </>
          )}
        </SheetContent>
      </Sheet>

      <Dialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open && !busy) {
            setDeleting(null);
            setError(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="text-brand-main-50">
              Revoke {deleting?.name}?
            </DialogTitle>
            <DialogDescription className="text-brand-main-200">
              Applications using this key will lose access. You can create a new
              key, but cannot restore this secret.
            </DialogDescription>
          </DialogHeader>
          <ErrorText error={deleting ? error : null} />
          <DialogFooter className="mt-2">
            <Button
              variant="ghost"
              disabled={busy}
              onClick={() => {
                setDeleting(null);
                setError(null);
              }}
            >
              Cancel
            </Button>
            <Button
              variant="destructive"
              disabled={busy}
              onClick={async () => {
                if (!deleting) return;
                setBusy(true);
                setError(null);
                try {
                  await client.deleteApiKey({ id: deleting.id });
                  setDeleting(null);
                  setEditing(null);
                  await cache.invalidateQueries({ queryKey: ["api-keys"] });
                } catch (e) {
                  setError(errorMessage(e));
                } finally {
                  setBusy(false);
                }
              }}
            >
              Revoke key
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function StatTile({
  icon: Icon,
  label,
  children,
}: {
  icon: LucideIcon;
  label: string;
  children: ReactNode;
}) {
  return (
    <div className="flex min-w-0 flex-1 items-center gap-3 rounded-md border border-brand-main-600 bg-brand-main-800/40 p-3">
      <div className="shrink-0 rounded-md border border-brand-main-600 bg-brand-main-900 p-2">
        <Icon className="size-4 text-brand-main-300" />
      </div>
      <div className="min-w-0">
        <div className={eyebrow}>{label}</div>
        <div className="mt-0.5 text-lg leading-tight font-semibold text-brand-main-50 tabular-nums">
          {children}
        </div>
      </div>
    </div>
  );
}

function MiniStat({
  label,
  title,
  children,
}: {
  label: string;
  title?: string;
  children: ReactNode;
}) {
  return (
    <div
      className="rounded-md border border-brand-main-600 bg-brand-main-800/40 px-3 py-2"
      title={title}
    >
      <div className={eyebrow}>{label}</div>
      <div className="mt-0.5 truncate text-sm font-medium text-brand-main-50 tabular-nums">
        {children}
      </div>
    </div>
  );
}

function Field({
  label,
  htmlFor,
  children,
}: {
  label: string;
  htmlFor?: string;
  children: ReactNode;
}) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={htmlFor} className="text-xs text-brand-main-200">
        {label}
      </Label>
      {children}
    </div>
  );
}

function ErrorText({ error }: { error: string | null }) {
  if (!error) return null;
  return (
    <p
      role="alert"
      className="rounded-lg border border-danger-border bg-danger-surface px-3 py-2 text-xs text-danger"
    >
      {error}
    </p>
  );
}

function LocalKeySpend({
  apiKey,
  client,
  canManage,
}: {
  apiKey: ApiKey;
  client: ApiKeysClient;
  canManage: boolean;
}) {
  const cache = useQueryClient();
  const local = apiKey.localSpend!;
  const invalidate = () => cache.invalidateQueries({ queryKey: ["api-keys"] });
  const limits = [
    [SpendLimitPeriod.DAILY, local.limits?.dailyMicros],
    [SpendLimitPeriod.MONTHLY, local.limits?.monthlyMicros],
  ] as const;
  const totals = (window?: ApiKeyLocalSpendWindow) =>
    create(SpendTotalsSchema, {
      spentMicros: window?.spentMicros,
      byokEstimatedMicros: window?.spentMicros,
      inputTokens: window?.inputTokens,
      outputTokens: window?.outputTokens,
      attempts: window?.attempts,
      unpricedAttempts: window?.unpricedAttempts,
      resetsAt: window?.resetsAt,
      estimated: true,
    });
  const actions: Pick<BillingClient, "setSpendLimit" | "deleteSpendLimit"> = {
    setSpendLimit: async (request) => {
      if (
        request.period !== SpendLimitPeriod.DAILY &&
        request.period !== SpendLimitPeriod.MONTHLY
      )
        throw new Error("Choose a daily or monthly window.");
      const micros = BigInt(
        Math.round(Number(request.limitAmount) * 1_000_000),
      );
      await client.updateApiKey({
        id: apiKey.id,
        localSpendLimits:
          request.period === SpendLimitPeriod.DAILY
            ? { dailyMicros: micros }
            : { monthlyMicros: micros },
      });
      await invalidate();
      return create(SetSpendLimitResponseSchema);
    },
    deleteSpendLimit: async (request) => {
      if (request.id !== "daily" && request.id !== "monthly")
        throw new Error("Unknown spend window.");
      await client.updateApiKey({
        id: apiKey.id,
        localSpendLimits:
          request.id === "daily" ? { dailyMicros: 0n } : { monthlyMicros: 0n },
      });
      await invalidate();
      return create(DeleteSpendLimitResponseSchema);
    },
  };
  return (
    <KeySpend
      apiKey={apiKey}
      billing={actions}
      organizationId={apiKey.orgId ?? "self-hosted"}
      canManage={canManage}
      available={local.available}
      loaded={local.available}
      source="local"
      pendingToday={local.today?.pendingMicros}
      pendingMonth={local.month?.pendingMicros}
      today={totals(local.today)}
      month={totals(local.month)}
      limits={limits
        .filter(([, amount]) => amount && amount > 0n)
        .map(([period, amount]) =>
          create(SpendLimitSchema, {
            id: period === SpendLimitPeriod.DAILY ? "daily" : "monthly",
            apiKeyId: apiKey.id,
            period,
            limitAmount: Number(amount) / 1_000_000,
            enabled: true,
            basis: SpendBasis.ALL_INFERENCE,
            limitType: SpendLimitType.ESTIMATED_COST,
            actionOnExceed: SpendLimitAction.BLOCK,
          }),
        )}
    />
  );
}

function KeySpend({
  apiKey,
  billing,
  organizationId,
  canManage,
  available,
  loaded,
  today,
  month,
  limits,
  source = "cloud",
  organizationEnforced,
  pendingToday = today?.pendingMicros ?? 0n,
  pendingMonth = month?.pendingMicros ?? 0n,
}: {
  apiKey: ApiKey;
  billing: Pick<BillingClient, "setSpendLimit" | "deleteSpendLimit">;
  source?: "cloud" | "local";
  organizationEnforced?: boolean;
  pendingToday?: bigint;
  pendingMonth?: bigint;
  organizationId: string;
  canManage: boolean;
  available: boolean;
  loaded: boolean;
  today?: SpendTotals;
  month?: SpendTotals;
  limits: SpendLimit[];
}) {
  const cache = useQueryClient();
  const [period, setPeriod] = useState(SpendLimitPeriod.MONTHLY);
  const [amount, setAmount] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const current = limits.find((l) => l.period === period);
  const refresh = () =>
    cache.invalidateQueries({ queryKey: ["api-key-limits", organizationId] });
  const periodName = (p: SpendLimitPeriod) =>
    p === SpendLimitPeriod.DAILY ? "Daily" : "Monthly";
  return (
    <section className="space-y-3">
      <h2 className={eyebrow}>Inference usage and spend</h2>
      {loaded ? (
        <>
          <div className="grid grid-cols-2 gap-2">
            <MiniStat label="Today">
              <span className="font-mono text-base">
                {money(today?.spentMicros)}
              </span>
            </MiniStat>
            <MiniStat label="This month">
              <span className="font-mono text-base">
                {money(month?.spentMicros)}
              </span>
            </MiniStat>
          </div>
          <div className="flex flex-wrap gap-x-2 text-xs text-brand-main-50">
            <span>
              {(month?.attempts ?? 0n).toLocaleString()} provider attempts
            </span>
            <span aria-hidden className="text-brand-main-300">
              ·
            </span>
            <span>
              {(month?.inputTokens ?? 0n).toLocaleString()} input tokens
            </span>
            <span aria-hidden className="text-brand-main-300">
              ·
            </span>
            <span>
              {(month?.outputTokens ?? 0n).toLocaleString()} output tokens
            </span>
          </div>
          {(source === "local" || pendingToday > 0n || pendingMonth > 0n) && (
            <p className={muted}>
              Pending estimates: {money(pendingToday)} today,{" "}
              {money(pendingMonth)} this month. Pending requests count toward
              the budget until final usage is recorded.
            </p>
          )}
          <p className={muted}>
            {source === "cloud" && (
              <>Everstack credit: {money(month?.platformMicros)}. </>
            )}
            Your provider keys: {money(month?.byokEstimatedMicros)} at estimated
            catalog prices. Unpriced attempts:{" "}
            {(month?.unpricedAttempts ?? 0n).toLocaleString()}, not counted
            toward spend. Models without a known price are blocked while a key
            limit is enabled. Already running requests and metering delays can
            increase the final total beyond the limit.
          </p>
          {source === "cloud" && (
            <p className={muted}>
              {organizationEnforced === true
                ? "Organization limits can block new inference on this gateway."
                : organizationEnforced === false
                  ? "Organization limits are monitored on this gateway. Blocking limits on individual API keys still apply."
                  : "Organization enforcement status is unavailable for this gateway."}
            </p>
          )}
        </>
      ) : (
        <p
          role="status"
          className="rounded-lg border border-dashed border-brand-main-600 px-3 py-4 text-center text-xs text-brand-main-200"
        >
          Spending information is unavailable.
        </p>
      )}
      {limits.length > 0 && (
        <div className="space-y-2">
          {limits.map((limit) => {
            const window =
              limit.period === SpendLimitPeriod.DAILY ? today : month;
            const used =
              Number(
                (window?.spentMicros ?? 0n) +
                  (limit.period === SpendLimitPeriod.DAILY
                    ? pendingToday
                    : pendingMonth),
              ) / 1_000_000;
            const blocking =
              limit.enabled && limit.actionOnExceed === SpendLimitAction.BLOCK;
            const exhausted = loaded && blocking && used >= limit.limitAmount;
            const reserved = exhausted && Number(window?.spentMicros ?? 0n) / 1_000_000 < limit.limitAmount;
            const ratio =
              limit.limitAmount > 0 ? Math.min(1, used / limit.limitAmount) : 1;
            return (
              <div
                key={limit.id}
                className="rounded-md border border-brand-main-600 bg-brand-main-800/40 p-3"
              >
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2 text-sm text-brand-main-50">
                      {periodName(limit.period)} limit
                      <span className="font-mono">
                        ${limit.limitAmount.toFixed(2)}
                      </span>
                      <Badge
                        variant={
                          !limit.enabled
                            ? "secondary"
                            : blocking
                              ? "outline"
                              : "warning"
                        }
                        className="text-[10px]"
                      >
                        {limit.enabled
                          ? blocking
                            ? "Blocks new inference"
                            : "Alerts only"
                          : "Disabled"}
                      </Badge>
                    </div>
                    <div className="mt-0.5 text-xs text-brand-main-200">
                      Resets at midnight UTC
                      {window?.resetsAt
                        ? `, ${date(window.resetsAt)} locally`
                        : ""}
                      .
                    </div>
                  </div>
                  {canManage && (
                    <Button
                      variant="ghost"
                      size="xs"
                      className="h-7 px-2.5"
                      disabled={busy || !loaded}
                      onClick={async () => {
                        setBusy(true);
                        setError(null);
                        try {
                          await billing.deleteSpendLimit({
                            organizationId,
                            id: limit.id,
                          });
                          await refresh();
                        } catch (e) {
                          setError(errorMessage(e));
                        } finally {
                          setBusy(false);
                        }
                      }}
                    >
                      Remove
                    </Button>
                  )}
                </div>
                {loaded && blocking && (
                  <div className="mt-2.5 space-y-1.5">
                    <div
                      role="progressbar"
                      aria-label={`${periodName(limit.period)} budget used`}
                      aria-valuemin={0}
                      aria-valuemax={limit.limitAmount}
                      aria-valuenow={Math.min(limit.limitAmount, used)}
                      className="h-1.5 overflow-hidden rounded-full bg-brand-main-600"
                    >
                      <div
                        className={cn(
                          "h-full rounded-full transition-[width]",
                          exhausted
                            ? "bg-danger-solid"
                            : ratio >= 0.8
                              ? "bg-warning-solid"
                              : "bg-brand-main-300",
                        )}
                        style={{ width: `${ratio * 100}%` }}
                      />
                    </div>
                    <div className="flex items-center justify-between gap-2 text-xs">
                      {exhausted ? (
                        <p className="font-medium text-danger">
                          {reserved
                            ? "Pending requests have reserved the remaining budget. New requests are blocked until usage settles or the limit resets."
                            : "Exhausted. New inference requests are blocked."}
                        </p>
                      ) : (
                        <span className="text-brand-main-200">
                          {Math.round(ratio * 100)}% used
                        </span>
                      )}
                      <span className="shrink-0 font-mono text-brand-main-200">
                        {money(BigInt(Math.round(used * 1_000_000)))} / $
                        {limit.limitAmount.toFixed(2)}
                      </span>
                    </div>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
      {canManage && available && (
        <form
          className="flex flex-wrap items-end gap-2 rounded-md border border-brand-main-600 bg-brand-main-950/40 p-3"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            setError(null);
            try {
              await billing.setSpendLimit({
                organizationId,
                apiKeyId: apiKey.id,
                apiKeyName: apiKey.name,
                limitType: SpendLimitType.ESTIMATED_COST,
                basis: SpendBasis.ALL_INFERENCE,
                actionOnExceed: SpendLimitAction.BLOCK,
                period,
                limitAmount: Number(amount),
                enabled: true,
              });
              setAmount("");
              await refresh();
            } catch (err) {
              setError(errorMessage(err));
            } finally {
              setBusy(false);
            }
          }}
        >
          <div className="space-y-1.5">
            <div className="text-xs text-brand-main-200">Window</div>
            <Segmented
              label="Spend limit window"
              value={period}
              options={[SpendLimitPeriod.DAILY, SpendLimitPeriod.MONTHLY].map((value) => ({
                value, label: periodName(value),
              }))}
              onChange={(value) => {
                setPeriod(value);
                setAmount("");
              }}
            />
          </div>
          <div className="min-w-32 flex-1 space-y-1.5">
            <label
              htmlFor="api-key-spend-limit"
              className="text-xs text-brand-main-200"
            >
              USD limit
            </label>
            <Input
              id="api-key-spend-limit"
              aria-label="USD spend limit"
              type="number"
              min="1"
              max="100000"
              step="0.01"
              required
              value={amount}
              placeholder={current ? String(current.limitAmount) : "100.00"}
              onChange={(e) => setAmount(e.target.value)}
              className={cn(fieldInput, "h-8 font-mono")}
            />
          </div>
          <Button disabled={busy || !loaded || !amount} type="submit">
            {current ? "Update limit" : "Set limit"}
          </Button>
        </form>
      )}
      {!available && canManage && (
        <p className={muted}>
          Per-key spend limits are not available for this workspace yet.
        </p>
      )}
      <p className="text-xs text-brand-main-300">
        Limits cover priced chat, Responses, and embeddings. Audio, image,
        moderation, reranking, and voice enrollment are unavailable on a key
        with an enabled limit until those operations support spend metering.
        {source === "cloud"
          ? " Compute and storage use organization billing controls. Creating or raising a limit requires the Build plan or above."
          : " Compute and storage are outside this inference budget. If a gateway stops before recording final usage, its pending estimate remains until the UTC window resets."}
      </p>
      <ErrorText error={error} />
    </section>
  );
}

/**
 * The page's shape while keys load: placeholder tiles and rows the size of
 * the real ones, so nothing jumps when they arrive. Tone-on-tone and still,
 * as the console's other placeholders are. The cloud defines --es-skel; the
 * fallback covers the self-hosted admin.
 */
function ApiKeysSkeleton() {
  const tone =
    "bg-[var(--es-skel,color-mix(in_srgb,var(--color-brand-main-50)_8%,transparent))]";
  const line = cn("block h-2.5 rounded-full", tone);
  const block = cn("block rounded-md", tone);
  const titleW = ["w-40", "w-52", "w-32"];
  const detailW = ["w-56", "w-40", "w-48"];
  return (
    <div role="status" aria-label="Loading API keys" className="space-y-6">
      <div aria-hidden className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        {[0, 1].map((i) => (
          <div
            key={i}
            className="space-y-3 rounded-lg border border-brand-main-600 bg-brand-main-800/50 p-4"
          >
            <span className={cn(line, "w-24")} />
            <span className={cn(block, "h-5 w-16")} />
          </div>
        ))}
      </div>
      <div aria-hidden className="space-y-1.5">
        <span className={cn(line, "mb-3 w-14")} />
        {[0, 1, 2].map((i) => (
          <div
            key={i}
            className="flex items-center gap-3 rounded-lg border border-brand-main-600 bg-brand-main-800/50 px-3 py-3"
          >
            <span className={cn(block, "size-7 shrink-0")} />
            <div className="min-w-0 flex-1 space-y-2">
              <span className={cn(line, "max-w-full", titleW[i])} />
              <span
                className={cn(line, "h-2 max-w-full opacity-70", detailW[i])}
              />
            </div>
            <span className={cn(line, "hidden w-20 sm:block")} />
            <span className={cn(line, "hidden w-14 sm:block")} />
          </div>
        ))}
      </div>
    </div>
  );
}

/** What went wrong, in words a person can act on, never transport text. */
function loadFailureText(error: unknown): string {
  const raw = errorMessage(error).toLowerCase();
  if (
    raw.includes("failed to fetch") ||
    raw.includes("networkerror") ||
    raw.includes("unavailable")
  ) {
    return "The instance didn't answer. It may be paused, restarting or unreachable from this network.";
  }
  if (raw.includes("permission") || raw.includes("unauthenticated")) {
    return "You don't have access to this instance's keys, or your session ended. Sign in again if this persists.";
  }
  return "Something went wrong on our side. Try again in a moment.";
}

function LoadFailed({
  error,
  retrying,
  onRetry,
}: {
  error: unknown;
  retrying: boolean;
  onRetry: () => void;
}) {
  return (
    <div
      role="alert"
      className="flex flex-col items-center gap-3 rounded-lg border border-brand-main-600 bg-brand-main-800/50 px-6 py-10 text-center"
    >
      <AlertTriangle aria-hidden className="size-5 text-warning-solid" />
      <div className="space-y-1">
        <p className="text-sm font-medium text-brand-main-50">
          Couldn't load API keys
        </p>
        <p className="mx-auto max-w-md text-sm text-brand-main-300">
          {loadFailureText(error)}
        </p>
      </div>
      <Button variant="outline" size="sm" disabled={retrying} onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}
