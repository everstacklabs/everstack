package license_monitor

import (
	"errors"
)

// ErrSpendLimitExceeded is returned when a spend limit is exceeded.
// This error should be checked mid-stream to terminate ongoing requests.
var ErrSpendLimitExceeded = errors.New("spend limit exceeded")

// SpendLimitExceededError provides details about the exceeded spend limit.
type SpendLimitExceededError struct {
	CurrentSpend float64
	LimitAmount  float64
	Reason       string
}

func (e *SpendLimitExceededError) Error() string {
	return e.Reason
}

func (e *SpendLimitExceededError) Is(target error) bool {
	return target == ErrSpendLimitExceeded
}

// IsSpendLimitExceeded checks if an error is a spend limit exceeded error.
func IsSpendLimitExceeded(err error) bool {
	return errors.Is(err, ErrSpendLimitExceeded)
}
