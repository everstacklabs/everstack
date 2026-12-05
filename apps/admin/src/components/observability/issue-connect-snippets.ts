/**
 * Snippets for the Connect SDK sheet: the SDK capture helpers and
 * OpenTelemetry (gateway-proxied calls need nothing). They match the SDKs'
 * real surface (packages/sdks): Python Everstack(api_key, base_url) with
 * capture_exception / traces.span, Node new Everstack({ apiKey, baseUrl })
 * with an awaited captureException / traces.withSpan. A curl example is left
 * out on purpose: OTLP JSON needs nanosecond timestamps and exact ids, and a
 * hand-written one is easy to get silently wrong (spans stored at 1970).
 *
 * Lines are kept short enough for the sheet (see SNIPPET_COLUMNS): the client
 * constructor takes one argument per line, so a long base URL is never cut.
 */

export type Snippet = {
  /** The step's title. Absent on a snippet that continues the step above it. */
  title?: string
  /** One line saying what the code is for. */
  note: string
  lang: string
  code: string
}

/** The widest line the sheet shows without scrolling, base URL aside. */
export const SNIPPET_COLUMNS = 68

// Keys are shown as the gateway issues them. The base URL is this console's
// gateway, so a self-hosted install does not send its errors to Cloud.
const KEY_PLACEHOLDER = 'sk-mf-...'
const EXAMPLE_MODEL = 'gpt-5.5'

export function pythonSnippets(baseUrl: string): Snippet[] {
  return [
    { title: 'Install', note: 'Add the SDK to your project.', lang: 'bash', code: 'pip install everstack' },
    {
      title: 'Create the client',
      note: 'Use an API key from this workspace.',
      lang: 'python',
      code: `from everstack import Everstack

client = Everstack(
    api_key="${KEY_PLACEHOLDER}",
    base_url="${baseUrl}",
)`,
    },
    {
      title: 'Capture errors',
      note: 'Report the exception where you catch it. Repeats of the same error become one issue.',
      lang: 'python',
      code: `from openai import OpenAI

openai = OpenAI()

try:
    openai.chat.completions.create(model="${EXAMPLE_MODEL}", messages=[...])
except Exception as e:
    client.capture_exception(e, provider="openai", model="${EXAMPLE_MODEL}")
    raise`,
    },
    {
      note: 'Or let a span catch them: an exception raised inside it is reported, then re-raised.',
      lang: 'python',
      code: `with client.traces.span(trace_id="req-123", name="generate"):
    openai.chat.completions.create(model="${EXAMPLE_MODEL}", messages=[...])`,
    },
  ]
}

export function nodeSnippets(baseUrl: string): Snippet[] {
  return [
    { title: 'Install', note: 'Add the SDK to your project.', lang: 'bash', code: 'npm install @everstack/node' },
    {
      title: 'Create the client',
      note: 'Use an API key from this workspace.',
      lang: 'typescript',
      code: `import { Everstack } from "@everstack/node";

const client = new Everstack({
  apiKey: "${KEY_PLACEHOLDER}",
  baseUrl: "${baseUrl}",
});`,
    },
    {
      title: 'Capture errors',
      note: 'Report the error where you catch it. Repeats of the same error become one issue.',
      lang: 'typescript',
      code: `import OpenAI from "openai";

const openai = new OpenAI();

try {
  await openai.chat.completions.create({
    model: "${EXAMPLE_MODEL}",
    messages: [/* ... */],
  });
} catch (err) {
  await client.captureException(err, {
    provider: "openai",
    model: "${EXAMPLE_MODEL}",
  });
  throw err;
}`,
    },
    {
      note: 'Or let a span catch them: an error thrown inside it is reported, then rethrown.',
      lang: 'typescript',
      code: `await client.traces.withSpan(
  { traceId: "req-123", name: "generate" },
  async () => {
    await openai.chat.completions.create({
      model: "${EXAMPLE_MODEL}",
      messages: [/* ... */],
    });
  },
);`,
    },
  ]
}

export function otelSnippets(baseUrl: string): Snippet[] {
  return [
    {
      title: 'Point your exporter here',
      note: 'Any OpenTelemetry exporter works. Spans with an error status become issues on their own.',
      lang: 'bash',
      code: `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=${baseUrl}/api/public/otel/v1/traces
OTEL_EXPORTER_OTLP_TRACES_HEADERS=Authorization=Bearer%20${KEY_PLACEHOLDER}`,
    },
  ]
}
