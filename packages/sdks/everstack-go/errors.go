package everstack

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ErrNoBaseURL indicates that no gateway URL was configured.
var ErrNoBaseURL = errors.New("everstack: no base URL configured. Pass WithBaseURL or set EVERSTACK_BASE_URL to your gateway URL, e.g. https://<instance>.<region>.everstack.ai")

// APIError is an error returned by the Everstack API.
type APIError struct {
	StatusCode int    `json:"-"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	Param      string `json:"param,omitempty"`
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("everstack: %d %s: %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("everstack: %d: %s", e.StatusCode, e.Message)
}

// AuthenticationError indicates a 401 response.
type AuthenticationError struct{ *APIError }

func (e *AuthenticationError) Unwrap() error { return e.APIError }

// PermissionDeniedError indicates a 403 response.
type PermissionDeniedError struct{ *APIError }

func (e *PermissionDeniedError) Unwrap() error { return e.APIError }

// NotFoundError indicates a 404 response.
type NotFoundError struct{ *APIError }

func (e *NotFoundError) Unwrap() error { return e.APIError }

// RateLimitError indicates a 429 response.
type RateLimitError struct{ *APIError }

func (e *RateLimitError) Unwrap() error { return e.APIError }

// InternalServerError indicates a 500 response.
type InternalServerError struct{ *APIError }

func (e *InternalServerError) Unwrap() error { return e.APIError }

// ServiceUnavailableError indicates a 503 response.
type ServiceUnavailableError struct{ *APIError }

func (e *ServiceUnavailableError) Unwrap() error { return e.APIError }

// ConnectionError indicates a network-level failure.
type ConnectionError struct {
	Err error
}

func (e *ConnectionError) Error() string {
	return fmt.Sprintf("everstack: connection error: %v", e.Err)
}

func (e *ConnectionError) Unwrap() error {
	return e.Err
}

func parseAPIError(statusCode int, body []byte) error {
	apiErr := &APIError{StatusCode: statusCode, Message: "Unknown error"}

	var errBody struct {
		Message string          `json:"message"`
		Code    json.RawMessage `json:"code"`
		Param   string          `json:"param"`
		Err     json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &errBody); err == nil {
		var stringError string
		var objectError struct {
			Message string          `json:"message"`
			Code    json.RawMessage `json:"code"`
			Param   string          `json:"param"`
		}
		_ = json.Unmarshal(errBody.Err, &stringError)
		_ = json.Unmarshal(errBody.Err, &objectError)
		if errBody.Message != "" {
			apiErr.Message = errBody.Message
		} else if stringError != "" {
			apiErr.Message = stringError
		} else if objectError.Message != "" {
			apiErr.Message = objectError.Message
		}
		apiErr.Code = errorCode(errBody.Code)
		if apiErr.Code == "" {
			apiErr.Code = errorCode(objectError.Code)
		}
		apiErr.Param = errBody.Param
		if apiErr.Param == "" {
			apiErr.Param = objectError.Param
		}
	}

	switch statusCode {
	case 401:
		return &AuthenticationError{apiErr}
	case 403:
		return &PermissionDeniedError{apiErr}
	case 404:
		return &NotFoundError{apiErr}
	case 429:
		return &RateLimitError{apiErr}
	case 500:
		return &InternalServerError{apiErr}
	case 503:
		return &ServiceUnavailableError{apiErr}
	default:
		return apiErr
	}
}

func errorCode(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var code string
	if json.Unmarshal(raw, &code) == nil {
		return code
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		return number.String()
	}
	return ""
}
