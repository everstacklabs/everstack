// Package keyidentity defines the stable principal of a verified gateway API key.
package keyidentity

import (
	"fmt"
	"os"
	"strconv"
)

const WriteStableEnv = "EVS_API_KEY_STABLE_IDENTITY"

// Enabled defaults off while gateways and SSH proxies install alias-aware reads.
func Enabled() bool {
	enabled, _ := configured()
	return enabled
}

func Validate() error {
	_, err := configured()
	return err
}

func configured() (bool, error) {
	raw, present := os.LookupEnv(WriteStableEnv)
	if !present {
		return false, nil
	}
	enabled, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean", WriteStableEnv)
	}
	return enabled, nil
}

// Principal accepts only an ID obtained from a verified API-key record.
func Principal(keyID string) string {
	if keyID == "" {
		return ""
	}
	return "apikey:" + keyID
}
