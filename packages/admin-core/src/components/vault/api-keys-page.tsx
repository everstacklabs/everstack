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
  Loader2,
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
  onRadioGroupKeyDown,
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
    maximumFractionDigits: 4,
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
const keyTypeLabel = (type: ApiKeyType) =>
  type === ApiKeyType.ORG ? "Service account" : "User account";

const muted = "text-xs text-brand-main-200";
const fieldInput =
  "border-brand-main-600 bg-brand-main-950/70 text-brand-main-50 placeholder:text-white/25 light:placeholder:text-black/25";

export function ApiKeysPage({
  client: suppliedClient,
  billing,
  organizationId,
  canManage = true,
}: {
  client?: ApiKeysClient;
  billing?: BillingClient;
  organizationId?: string;
  canManage?: boolean;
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
    ? "grid-cols-[minmax(200px,1.5fr)_minmax(150px,1fr)_100px_110px_110px_130px_84px]"
    : "grid-cols-[minmax(200px,1.5fr)_minmax(150px,1fr)_100px_110px_110px_84px]";
  const createdKey = secret && editing && editing !== "new" ? editing : null;
  const selectedExpiry = selectedKey ? expiryStatus(selectedKey.expiresAt) : null;
  const sheetOpen = editing !== null && editing !== "new" && secret === null;
  const dialogOpen = editing === "new" || secret !== null;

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
  pendingToday = 0n,
  pendingMonth = 0n,
}: {
  apiKey: ApiKey;
  billing: Pick<BillingClient, "setSpendLimit" | "deleteSpendLimit">;
  source?: "cloud" | "local";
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
}

/**
 * The page's shape while keys load: placeholder tiles and rows the size of
 * the real ones, so nothing jumps when they arrive. Tone-on-tone and still,
 * as the console's other placeholders are. The cloud defines --es-skel; the
 * fallback covers the self-hosted admin.
 */
function ApiKeysSkeleton() {
  const tone = "bg-[var(--es-skel,color-mix(in_srgb,var(--color-brand-main-50)_8%,transparent))]";
  const line = cn("block h-2.5 rounded-full", tone);
  const block = cn("block rounded-md", tone);
  const titleW = ["w-40", "w-52", "w-32"];
  const detailW = ["w-56", "w-40", "w-48"];
  return (
    <div role="status" aria-label="Loading API keys" className="space-y-6">
      <div aria-hidden className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        {[0, 1].map((i) => (
          <div key={i} className="space-y-3 rounded-lg border border-brand-main-600 bg-brand-main-800/50 p-4">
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
              <span className={cn(line, "h-2 max-w-full opacity-70", detailW[i])} />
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
  if (raw.includes("failed to fetch") || raw.includes("networkerror") || raw.includes("unavailable")) {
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
        <p className="text-sm font-medium text-brand-main-50">Couldn't load API keys</p>
        <p className="mx-auto max-w-md text-sm text-brand-main-300">{loadFailureText(error)}</p>
      </div>
      <Button variant="outline" size="sm" disabled={retrying} onClick={onRetry}>
        {retrying && <Loader2 aria-hidden className="size-3.5 animate-spin" />}
        Try again
      </Button>
    </div>
  );
}
