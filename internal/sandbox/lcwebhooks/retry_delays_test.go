package lcwebhooks

import "time"

// Deliveries retry three times; tests do not wait 35 seconds for that.
func init() { retryDelays = []time.Duration{0, 0, 0} }
