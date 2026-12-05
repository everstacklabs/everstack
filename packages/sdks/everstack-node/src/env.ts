import { EverstackError, TimeoutError } from "./errors.js";

/** Read an environment variable on runtimes that have one (Node, Bun, Deno with --allow-env). */
function readEnv(name: string): string | undefined {
  try {
    const proc = (globalThis as { process?: { env?: Record<string, string | undefined> } }).process;
    const value = proc?.env?.[name];
    return value ? value : undefined;
  } catch {
    // Deno without env permission throws; treat as unset.
    return undefined;
  }
}

export const NO_BASE_URL_MESSAGE =
  "everstack: no base URL configured. Pass baseUrl or set EVERSTACK_BASE_URL to your gateway URL, e.g. https://<instance>.<region>.everstack.ai";

/**
 * Normalise a gateway URL to its root: trailing slashes go, and so does one
 * trailing `/openai/v1` or `/v1`, since the console shows the OpenAI-compatible
 * base URL and people paste that.
 */
export function gatewayRoot(url: string): string {
  const trimmed = url.trim().replace(/\/+$/, "");
  // Strip one suffix only, so ".../v1/openai/v1" keeps its "/v1" prefix. A gateway
  // served under a bare "/v1" path prefix is not supported.
  if (trimmed.endsWith("/openai/v1")) return trimmed.slice(0, -"/openai/v1".length);
  if (trimmed.endsWith("/v1")) return trimmed.slice(0, -"/v1".length);
  return trimmed;
}

/**
 * Resolve the gateway base URL: explicit option, then EVERSTACK_BASE_URL, then
 * EVERSTACK_GATEWAY_URL. There is deliberately no built-in default: the only
 * shared host is admin-only, and customers each have their own instance URL.
 */
export function resolveBaseUrl(explicit?: string): string {
  const raw = explicit || readEnv("EVERSTACK_BASE_URL") || readEnv("EVERSTACK_GATEWAY_URL");
  if (!raw) throw new EverstackError(NO_BASE_URL_MESSAGE);
  return gatewayRoot(raw);
}

/** Resolve the API key: explicit option, then EVERSTACK_API_KEY. */
export function resolveApiKey(explicit?: string): string {
  return explicit ?? readEnv("EVERSTACK_API_KEY") ?? "";
}

/** Options the REST (non-Connect) resources share with the client. */
export interface RestFetchOptions {
  /** Custom fetch implementation (the client's `fetch` option). */
  fetch?: typeof globalThis.fetch;
  /** Per-request timeout in milliseconds (the client's `timeout` option). */
  timeout?: number;
}

/**
 * fetch with the client's `fetch` override and `timeout` applied. The timeout
 * covers the request until the response headers arrive.
 */
export async function restFetch(
  opts: RestFetchOptions | undefined,
  url: string,
  init: RequestInit = {},
): Promise<Response> {
  const fetchImpl = opts?.fetch ?? globalThis.fetch;
  const timeout = opts?.timeout;
  if (!timeout || timeout <= 0) return fetchImpl(url, init);

  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, timeout);
  const outer = init.signal;
  const onAbort = () => controller.abort();
  if (outer) {
    if (outer.aborted) controller.abort();
    else outer.addEventListener("abort", onAbort, { once: true });
  }
  try {
    return await fetchImpl(url, { ...init, signal: controller.signal });
  } catch (err) {
    if (timedOut) throw new TimeoutError(`Request timed out after ${timeout}ms`);
    throw err;
  } finally {
    clearTimeout(timer);
    outer?.removeEventListener("abort", onAbort);
  }
}
