package sandbox

import (
	"context"
	"errors"
	"maps"

	"github.com/everstacklabs/everstack/internal/services/encryption"
)

var ErrTailscalePlan = errors.New("customer Tailscale connections require an active paid sandbox plan")

const TailscaleKeyEnv = "SANDBOX_TAILSCALE_AUTH_KEY"
const sealedTailnetKey = "EVS_SEALED_TAILNET_KEY"

func (m *SandboxManager) StoreTailnetKey(cfg *SandboxConfig, tenant, session, key string) error {
	cfg.EnvVars = maps.Clone(cfg.EnvVars)
	if cfg.EnvVars == nil {
		cfg.EnvVars = map[string]string{}
	}
	if m.cloudNetworkAccess == nil {
		cfg.EnvVars[TailscaleKeyEnv] = key
		cfg.TailscaleAuthKey = key
		return nil
	}
	if !m.tailnetCipher.HasKeyring() {
		return encryption.ErrCredential
	}
	sealed, err := m.tailnetCipher.EncryptNewFor(tenant, encryption.Reference("sandbox-tailnet", session), key)
	if err != nil {
		return err
	}
	delete(cfg.EnvVars, TailscaleKeyEnv)
	cfg.TailscaleAuthKey = ""
	cfg.EnvVars[sealedTailnetKey] = sealed
	return nil
}

// prepareCloudLaunch materializes a credential only in the backend request.
// Return the caller's desired policy to the manager so subsequent lookups and
// wakes compare the original request and re-evaluate the subscription.
func (m *SandboxManager) prepareCloudLaunch(ctx context.Context, cfg InstanceConfig) (InstanceConfig, error) {
	if err := m.applyCloudNetwork(ctx, &cfg); err != nil {
		return InstanceConfig{}, err
	}
	if sealed := cfg.EnvVars[sealedTailnetKey]; sealed != "" {
		if m.cloudNetworkAccess == nil || !m.tailnetCipher.HasKeyring() {
			return InstanceConfig{}, encryption.ErrCredential
		}
		key, err := m.tailnetCipher.DecryptFor(cfg.TenantID, encryption.Reference("sandbox-tailnet", cfg.SessionID), sealed)
		if err != nil {
			return InstanceConfig{}, err
		}
		cfg.EnvVars = maps.Clone(cfg.EnvVars)
		delete(cfg.EnvVars, sealedTailnetKey)
		cfg.EnvVars[TailscaleKeyEnv] = key
	}
	return cfg, nil
}

func preserveRequestedNetwork(inst *Instance, requested InstanceConfig) *Instance {
	if inst == nil {
		return nil
	}
	result := *inst
	result.Config.NetworkMode = requested.NetworkMode
	result.Config.AllowedHosts = requested.AllowedHosts
	result.Config.EnvVars = requested.EnvVars
	return &result
}

type CloudNetworkAccess func(context.Context, string) (bool, error)

// ConfigureCloudNetwork is installed at startup on managed Firecracker gateways
// after the operator enables the announced plan policy.
func (m *SandboxManager) ConfigureCloudNetwork(access CloudNetworkAccess, cipher *encryption.CredentialCipher) {
	m.cloudNetworkAccess = access
	m.tailnetCipher = cipher
}

func (m *SandboxManager) ValidateTailscaleAccess(ctx context.Context, tenant string) error {
	if m.cloudNetworkAccess == nil {
		return nil
	}
	paid, err := m.cloudNetworkAccess(ctx, tenant)
	if err != nil {
		return err
	}
	if !paid {
		return ErrTailscalePlan
	}
	return nil
}
