// The one source of truth for the quickstart code the launch center shows,
// on the wizard's test step and again on the completion screen. Kept free of
// React so the exact text can be unit tested.
//
// Gateway path: the OpenAI SDKs pointed at this instance's /v1, authenticated
// with an issued key as a Bearer token (the gateway accepts either that or
// x-evs-api-key). Agent path: the Everstack SDKs against the deploy invoke
// endpoint.
//
// Lines are kept under ~72 characters so the panel never scrolls sideways.

import type { OnboardingPath } from '@/stores/onboarding-store'

export type SnippetLang = 'curl' | 'python' | 'node' | 'go'
export type LangSnippets = Record<SnippetLang, string>

export interface SnippetTab {
  value: SnippetLang
  label: string
  // Shiki grammar.
  language: string
  filename: string
}

export const SNIPPET_TABS: readonly SnippetTab[] = [
  { value: 'curl', label: 'cURL', language: 'bash', filename: 'request.sh' },
  { value: 'python', label: 'Python', language: 'python', filename: 'main.py' },
  { value: 'node', label: 'Node', language: 'typescript', filename: 'main.ts' },
  { value: 'go', label: 'Go', language: 'go', filename: 'main.go' },
]

export const KEY_PLACEHOLDER = '<YOUR_KEY>'
export const MODEL_PLACEHOLDER = '<MODEL>'
export const AGENT_PLACEHOLDER = '<AGENT_ID>'
export const TEST_PROMPT = 'Say hello from Everstack'

export interface SnippetInput {
  path: OnboardingPath
  // This instance's gateway origin, no trailing slash.
  base: string
  // Gateway model reference, e.g. "@anthropic/claude-haiku-4-5". Null when
  // the instance has nothing to route to yet.
  model: string | null
  agentId?: string | null
  // The real key, inlined only while it is held in memory right after it was
  // generated. Null keeps the placeholder.
  apiKey?: string | null
}

export function buildSnippets({
  path,
  base,
  model,
  agentId,
  apiKey,
}: SnippetInput): LangSnippets {
  const key = apiKey || KEY_PLACEHOLDER
  const m = model ?? MODEL_PLACEHOLDER

  if (path === 'gateway') {
    return {
      curl: `curl ${base}/v1/chat/completions \\
  -H "Authorization: Bearer ${key}" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${m}",
    "messages": [
      { "role": "user", "content": "${TEST_PROMPT}" }
    ]
  }'`,
      python: `from openai import OpenAI

client = OpenAI(
    api_key="${key}",
    base_url="${base}/v1",
)

res = client.chat.completions.create(
    model="${m}",
    messages=[{"role": "user", "content": "${TEST_PROMPT}"}],
)
print(res.choices[0].message.content)`,
      node: `import OpenAI from "openai"

const client = new OpenAI({
  apiKey: "${key}",
  baseURL: "${base}/v1",
})

const res = await client.chat.completions.create({
  model: "${m}",
  messages: [{ role: "user", content: "${TEST_PROMPT}" }],
})

console.log(res.choices[0].message.content)`,
      go: `package main

import (
	"context"
	"fmt"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
)

func main() {
	client := openai.NewClient(
		option.WithAPIKey("${key}"),
		option.WithBaseURL("${base}/v1"),
	)

	params := openai.ChatCompletionNewParams{
		Model: "${m}",
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.UserMessage("${TEST_PROMPT}"),
		},
	}
	res, err := client.Chat.Completions.New(context.Background(), params)
	if err != nil {
		panic(err)
	}

	fmt.Println(res.Choices[0].Message.Content)
}`,
    }
  }

  const id = agentId || AGENT_PLACEHOLDER
  return {
    curl: `curl -X POST ${base}/v1/deploy/${id}/invoke \\
  -H "Authorization: Bearer ${key}" \\
  -H "Content-Type: application/json" \\
  -d '{ "message": "${TEST_PROMPT}" }'`,
    python: `from everstack import Everstack

client = Everstack(
    api_key="${key}",
    base_url="${base}",
)

session = client.agents.sessions.create(agent_id="${id}")

res = client.agents.sessions.send_message(
    session_id=session["id"],
    message="${TEST_PROMPT}",
)
print(res)`,
    node: `import Everstack from "@everstack/node"

const client = new Everstack({
  apiKey: "${key}",
  baseUrl: "${base}",
})

const session = await client.agents.sessions.create({
  agentId: "${id}",
})

const turn = await client.agents.sessions.runTurn({
  sessionId: session.session.id,
  input: "${TEST_PROMPT}",
})

console.log(turn.outputText)`,
    go: `package main

import (
	"context"
	"fmt"

	everstack "github.com/everstacklabs/everstack-go"
)

func main() {
	client := everstack.NewClient(
		"${key}",
		everstack.WithBaseURL("${base}"),
	)
	ctx := context.Background()

	session, err := client.Agents.Sessions.Create(ctx, map[string]any{
		"agent_id": "${id}",
	})
	if err != nil {
		panic(err)
	}

	result, err := client.Agents.Sessions.RunTurn(
		ctx,
		session["id"].(string),
		map[string]any{"message": "${TEST_PROMPT}"},
	)
	if err != nil {
		panic(err)
	}

	fmt.Println(result)
}`,
  }
}
