package cohere

import (
	"encoding/json"
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// upstreamError decodes a Cohere error body into a typed upstream error
// with the real HTTP status. Cohere's body is {"id":..,"message":..}
// (https://docs.cohere.com/reference/errors), not the OpenAI envelope, so
// the message is read here when the shared decoder found none.
//
// The returned *gw.UpstreamError has Provider "cohere"; its Error() text is
// "cohere returned <status>: <message>" and HTTPStatusCode() is the
// upstream status, so retry classification can rely on the status.
func upstreamError(statusCode int, body []byte) *gw.UpstreamError {
	e := gw.NewUpstreamError("cohere", statusCode, body)
	var flat struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &flat) == nil && strings.TrimSpace(flat.Message) != "" {
		e.Message = strings.TrimSpace(flat.Message)
	}
	return e
}
