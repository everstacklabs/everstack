/**
 * Snippets for the Connect SDK sheet: the SDK capture helpers and
 * OpenTelemetry (gateway-proxied calls need nothing). They match the SDKs'
 * real surface (packages/sdks): Python Everstack(api_key, base_url) with
 * capture_exception / traces.span, Node new Everstack({ apiKey, baseUrl })
 * with an awaited captureException / traces.withSpan. A curl example is left
 * out on purpose: OTLP JSON needs nanosecond timestamps and exact ids, and a
 * hand-written one is easy to get silently wrong (spans stored at 1970).
 */

export type Snippet = { label: string; lang: string; code: string }

// Keys are shown as the gateway issues them. The base URL is this console's
// gateway, so a self-hosted install does not send its errors to Cloud.
const KEY_PLACEHOLDER = 'sk-mf-...'

export function pythonSnippets(baseUrl: string): Snippet[] {
  return [
    { label: 'Install', lang: 'bash', code: 'pip install everstack' },
    {
      label: 'Capture an exception',
      lang: 'python',
      code: `from everstack import Everstack
from openai import OpenAI

client = Everstack(api_key="${KEY_PLACEHOLDER}", base_url="${baseUrl}")
openai = OpenAI()

try:
    resp = openai.chat.completions.create(model="gpt-4o", messages=[...])
except Exception as e:
    # Recurring failures with the same signature become one Issue.
    client.capture_exception(e, provider="openai", model="gpt-4o")
    raise`,
    },
    {
      label: 'Auto-capture in a span',
      lang: 'python',
      code: `# An exception raised inside the span is reported, then re-raised.
with client.traces.span(trace_id="req-123", name="generate"):
    resp = openai.chat.completions.create(model="gpt-4o", messages=[...])`,
    },
  ]
}

export function nodeSnippets(baseUrl: string): Snippet[] {
  return [
    { label: 'Install', lang: 'bash', code: 'npm install @everstack/node' },
    {
      label: 'Capture an exception',
      lang: 'typescript',
      code: `import { Everstack } from "@everstack/node";
import OpenAI from "openai";

const client = new Everstack({ apiKey: "${KEY_PLACEHOLDER}", baseUrl: "${baseUrl}" });
const openai = new OpenAI();

try {
  await openai.chat.completions.create({ model: "gpt-4o", messages: [/* ... */] });
} catch (err) {
  // Recurring failures with the same signature become one Issue.
  await client.captureException(err, { provider: "openai", model: "gpt-4o" });
  throw err;
}`,
    },
    {
      label: 'Auto-capture in a span',
      lang: 'typescript',
      code: `// An error thrown inside the span is reported, then rethrown.
await client.traces.withSpan({ traceId: "req-123", name: "generate" }, async () => {
  await openai.chat.completions.create({ model: "gpt-4o", messages: [/* ... */] });
});`,
    },
  ]
}

export function otelSnippets(baseUrl: string): Snippet[] {
  return [
    {
      label: 'OpenTelemetry exporter',
      lang: 'bash',
      code: `# Point any OpenTelemetry exporter at this gateway's OTLP endpoint.
# Spans with an error status become Issues automatically.
OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=${baseUrl}/api/public/otel/v1/traces
OTEL_EXPORTER_OTLP_TRACES_HEADERS=Authorization=Bearer%20${KEY_PLACEHOLDER}`,
    },
  ]
}

