import { useMemo, useState } from "react";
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
import { ui } from "@everstack/ui";
import { useApiConfig } from "../../lib/api-context";
import type { BillingClient } from "../../server/billing";
import {
  ApiKeyPermissionsEditor,
  permissionDraft,
  permissionLabel,
} from "./api-key-permissions";

const {
  Button,
  Input,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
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
const errorMessage = (e: unknown) =>
  e instanceof Error ? e.message : "The request failed. Please try again.";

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
  const [editing, setEditing] = useState<ApiKey | "new" | null>(null);
  const [name, setName] = useState("");
  const [keyType, setKeyType] = useState(ApiKeyType.USER);
  const [userId, setUserId] = useState("");
  const [permissions, setPermissions] = useState(permissionDraft());
  const [secret, setSecret] = useState<string | null>(null);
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
    setError(null);
    setKeyType(key === "new" ? ApiKeyType.USER : key.type);
    setUserId("");
    setEditing(key);
  };
  async function save() {
    setBusy(true);
    setError(null);
    try {
      if (editing === "new") {
        const result = await client.createApiKey({
          name: name.trim(),
          type: keyType,
          userId: userId.trim(),
          permissions,
        });
        if (!result.apiKey?.hash)
          throw new Error("The server did not return a new key.");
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
  const rows = (keys.data?.apiKeys ?? []).filter((key) =>
    `${key.name} ${key.sensitiveId}`
      .toLowerCase()
      .includes(search.toLowerCase()),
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
}
