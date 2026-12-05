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
- `Agents`
- `Datasets`
- `Evaluations`
- `Observability`
- `Traces`
- `OpenAIAgents`
