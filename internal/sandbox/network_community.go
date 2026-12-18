package sandbox

import (
	"context"
	"errors"
)

// A self-hosted launch uses the operator's network policy unchanged. If a
// managed access callback is ever installed, fail before contacting the backend.
func (m *SandboxManager) applyCloudNetwork(context.Context, *InstanceConfig) error {
	if m.cloudNetworkAccess != nil {
		return errors.New("managed sandbox networking is unavailable in Community Edition")
	}
	return nil
}
