# Everstack Go SDK

Requires Go 1.22 or later.

```sh
go get github.com/everstacklabs/everstack/packages/sdks/everstack-go
```

Configure your gateway instance URL and API key:

```go
import (
    "context"
    "errors"
    "fmt"
    "log"
    "os"

    everstack "github.com/everstacklabs/everstack/packages/sdks/everstack-go"
)

client := everstack.NewClient(
    os.Getenv("EVERSTACK_API_KEY"),
    everstack.WithBaseURL("https://<instance>.<region>.everstack.ai"),
)
ctx := context.Background()
```

Base URL resolution is `WithBaseURL` > `EVERSTACK_BASE_URL` >
`EVERSTACK_GATEWAY_URL`. Trailing slashes and one trailing `/openai/v1` or `/v1`
are removed. `WithBaseURL("")` uses the environment fallback. With no URL, calls
return an error matching `errors.Is(err, everstack.ErrNoBaseURL)`.
`NewClient` keeps returning a client without panicking.

An empty API key argument falls back to `EVERSTACK_API_KEY`. A missing key is
allowed; `WithAccessToken(token)` supplies Bearer authentication when appropriate.
For environment-only configuration, use `everstack.NewClient("")`.

`WithTimeout` defaults to 60 seconds. It bounds the entire non-streaming request
and only the wait for headers on streaming requests. `WithTimeout(0)` disables the
SDK timeout; caller context deadlines and custom HTTP client timeouts still apply.
The SDK does not change a supplied HTTP client. `WithHeaders` merges headers, with
later options winning per key.

## Chat

Chat uses `/openai/v1/chat/completions`.

```go
response, err := client.Chat.Completions.Create(ctx, &everstack.ChatCompletionParams{
    Model: "@openai/gpt-4o",
    Messages: []everstack.Message{{Role: "user", Content: "Hello!"}},
})
if err != nil {
    log.Fatal(err)
}
if len(response.Choices) > 0 && response.Choices[0].Message.Content != nil {
    fmt.Println(*response.Choices[0].Message.Content)
}
```

```go
stream, err := client.Chat.Completions.CreateStream(ctx, &everstack.ChatCompletionParams{
    Model: "@openai/gpt-4o",
    Messages: []everstack.Message{{Role: "user", Content: "Hello!"}},
})
if err != nil {
    log.Fatal(err)
}
defer stream.Close()
for stream.Next() {
    chunk := stream.Current()
    for _, choice := range chunk.Choices {
        if choice.Delta.Content != nil {
            fmt.Print(*choice.Delta.Content)
        }
    }
}
if err := stream.Err(); err != nil {
    log.Fatal(err)
}
```

Chat streams accept SSE and JSON frames. If the gateway returns one complete chat
response for a streaming request, it is exposed as one `ChatCompletionChunk`.

## Embeddings

Embeddings use `/openai/v1/embeddings`; model listing uses `/openai/v1/models`.

```go
embeddings, err := client.Embeddings.Create(ctx, &everstack.EmbeddingsParams{
    Model: "@openai/text-embedding-3-small",
    Input: "Hello!",
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(embeddings.Data)
```

## Memory

Create a collection, add documents, search it, and delete it when finished:

```go
collection, err := client.Memory.Collections.Create(ctx, &everstack.MemoryCollectionCreateParams{
    Name:        "product-docs",
    Description: "Product documentation",
    Metadata:    map[string]string{"team": "support"},
})
if err != nil {
    log.Fatal(err)
}

_, err = client.Memory.Collections.AddDocuments(ctx, collection.Name, &everstack.MemoryAddDocumentsParams{
    Documents: []everstack.MemoryDocument{{
        Content:  "Returns are accepted within 30 days.",
        Source:   "returns-policy.md",
        Metadata: map[string]string{"topic": "returns"},
    }},
})
if err != nil {
    log.Fatal(err)
}

results, err := client.Memory.Collections.Query(ctx, collection.Name, &everstack.MemoryQueryParams{
    Query: "How long do I have to return an order?",
    TopK:  3,
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(results)

if err := client.Memory.Collections.Delete(ctx, collection.Name); err != nil {
    log.Fatal(err)
}
```

## Trace scores

Create and inspect typed scores, or use the verdict helper for the canonical
fix-attempt outcome:

```go
quality := 0.9
score, err := client.Traces.Scores.Create(ctx, everstack.TraceScoreCreate{
    TraceID:      "4bf92f3577b34da6a3ce929d0e0e4736",
    Name:         "quality",
    DataType:     "NUMERIC",
    NumericValue: &quality,
    Comment:      "Followed the rubric",
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(score.ID)

_, err = client.Traces.Scores.Verdict(
    ctx,
    "4bf92f3577b34da6a3ce929d0e0e4736",
    everstack.VerdictWin,
    nil,
)
if err != nil {
    log.Fatal(err)
}
```

## Sampling rules and scorer generation

`Evaluations.SamplingRules` supports `Create`, `Get`, `Update`, `Delete`, `List`,
and `RunNow`. `Evaluations.GenerateScorer` drafts a scorer from an evaluation
intent. These map-based methods preserve the gateway response fields.

```go
rule, err := client.Evaluations.SamplingRules.Create(ctx, map[string]any{
    "name":         "production-quality",
    "sampleRate":   0.1,
    "enabled":      true,
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(rule["id"])

run, err := client.Evaluations.SamplingRules.RunNow(ctx, rule["id"].(string))
if err != nil {
    log.Fatal(err)
}
fmt.Println(run)
```

## Traces and agent operations

Trace queries include `GetSpans`, `ListRich`, `GetAnalytics`, and the
`Performance.Breakdown` and `Performance.Utilization` methods.

Agent resources include Opencode import and export, expanded sandbox operations,
crons, webhooks and trigger history, GitHub installations, SSH keys, memory
setup, deployment keys and invocations, and trigger tests and executions.
Sandbox operations also include spawn trees, auto-interval updates, and the
`Start`, `Archive`, `Delete`, and `Recover` lifecycle methods.

## Identity, channels, and issues

`Identity.Whoami` returns the current user and organization. `Channels` supports
`Create`, `Get`, `Update`, `Delete`, `List`, `Test`, `ListStatuses`,
`ListSessions`, and `ListPlatformChannels`. `Issues` supports `List`, `Get`, and
`UpdateStatus`.

## Sandbox filesystem and process sessions

`Agents.Sandboxes.FS` supports `List`, `Upload`, `Download`, `Mkdir`, `Delete`,
`Move`, and `SetPermissions`. `Agents.Sandboxes.Process` supports
`CreateSession`, `ListSessions`, `DeleteSession`, `ExecuteSessionCommand`,
`GetCommandStatus`, and `GetCommandLogs`.

## Error capture

Capture caught errors or free-form messages as event observations. Error-level
events can surface in Issues with provider, model, and status facets.

```go
if err := callProvider(); err != nil {
    _, captureErr := client.Traces.CaptureException(ctx, err, &everstack.CaptureOptions{
        Provider:   "openai",
        Model:      "gpt-4o",
        StatusCode: 504,
        Context:    map[string]string{"request.id": "req-123"},
    })
    if captureErr != nil {
        log.Print(captureErr)
    }
}

_, err = client.Traces.CaptureMessage(ctx, "worker unavailable", nil)
if err != nil {
    log.Fatal(err)
}
```

## Responses and errors

`Responses.Create` uses `/v1/responses` and returns the last snapshot from the
native JSON frame stream. `Responses.CreateStream` returns
`*Stream[map[string]any]` with native `{"result": {...}}` frames preserved. Inspect
`stream.Err()` after iteration to catch errors sent within a stream.

Use `errors.As` to inspect API errors, including status-specific errors:

```go
_, err = client.Models.List(ctx)
if err != nil {
    var apiErr *everstack.APIError
    if errors.As(err, &apiErr) {
        fmt.Printf("status=%d code=%s message=%s\n", apiErr.StatusCode, apiErr.Code, apiErr.Message)
    } else {
        log.Print(err)
    }
}
```

## Client resources

The resource fields on `Client` are:

- `Chat` (including `Chat.Completions`)
- `Embeddings`
- `Models`
- `Audio`
- `Images`
- `Moderations`
- `Rerank`
- `Decisions`
- `Responses`
- `Agents` (including `Sandboxes`, `Crons`, `Webhooks`, `GitHub`, and `SSHKeys`)
- `Datasets`
- `Evaluations` (including `Evaluations.SamplingRules`)
- `Memory` (including `Memory.Collections`)
- `Observability`
- `Traces` (including `Traces.Scores` and `Traces.Performance`)
- `Identity`
- `Channels`
- `Issues`
- `OpenAIAgents`
