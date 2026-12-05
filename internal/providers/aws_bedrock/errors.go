package aws_bedrock

import (
	"errors"
	"fmt"
	"net/http"

	"connectrpc.com/connect"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/smithy-go"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/mferrors"
)

// upstreamError is a Bedrock failure as a typed gateway upstream error. It
// keeps the SDK error in the chain, so callers can still inspect it.
type upstreamError struct {
	*gw.UpstreamError
	cause error
}

func (e *upstreamError) Unwrap() []error { return []error{e.UpstreamError, e.cause} }

// converseErrorStatus is the HTTP status Bedrock documents for each
// Converse / ConverseStream exception:
// https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_Converse.html#API_runtime_Converse_Errors
// https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_ConverseStream.html#API_runtime_ConverseStream_Errors
var converseErrorStatus = map[string]int{
	"AccessDeniedException":         http.StatusForbidden,
	"InternalServerException":       http.StatusInternalServerError,
	"ModelErrorException":           http.StatusFailedDependency,
	"ModelStreamErrorException":     http.StatusFailedDependency,
	"ModelNotReadyException":        http.StatusTooManyRequests,
	"ModelTimeoutException":         http.StatusRequestTimeout,
	"ResourceNotFoundException":     http.StatusNotFound,
	"ServiceUnavailableException":   http.StatusServiceUnavailable,
	"ThrottlingException":           http.StatusTooManyRequests,
	"ValidationException":           http.StatusBadRequest,
	"ServiceQuotaExceededException": http.StatusTooManyRequests,
}

// typedError converts an AWS SDK error into a gw.UpstreamError carrying the
// upstream status: the HTTP response status when the SDK has one, else the
// documented status of the exception type. Errors that are neither (a
// cancelled context, a transport failure) are returned unchanged.
func typedError(provider string, err error) error {
	if err == nil {
		return nil
	}
	status := 0
	var respErr *awshttp.ResponseError
	if errors.As(err, &respErr) && respErr.HTTPStatusCode() >= 400 {
		status = respErr.HTTPStatusCode()
	}
	var apiErr smithy.APIError
	hasAPIErr := errors.As(err, &apiErr)
	if status == 0 && hasAPIErr {
		status = converseErrorStatus[apiErr.ErrorCode()]
	}
	if status == 0 {
		return err
	}
	up := &gw.UpstreamError{Provider: provider, StatusCode: status}
	if hasAPIErr {
		up.Code = apiErr.ErrorCode()
		up.Message = apiErr.ErrorMessage()
	}
	if up.Message == "" {
		up.Message = http.StatusText(status)
	}
	wrapped := &upstreamError{UpstreamError: up, cause: err}
	switch up.Code {
	case "ExpiredToken", "ExpiredTokenException", "InvalidClientTokenId", "UnrecognizedClientException":
		return mferrors.ThrowUnauthenticated(wrapped, up.Code, "Bedrock rejected the configured credential")
	}
	return wrapped
}

// invalidRequest reports a request the adapter cannot translate for
// Converse. It is a Connect InvalidArgument error, so the gateway answers
// 400; no upstream was called.
func invalidRequest(format string, args ...interface{}) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...))
}
