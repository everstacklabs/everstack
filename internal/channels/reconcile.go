package channels

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// ReconcileConfigs propagates remote edits, deletes and instance holds.
// A failed read leaves the last known snapshot untouched. Serializing reads
// with reload prevents an older snapshot from undoing a local disable.
func (m *ChannelManager) ReconcileConfigs(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			m.reconcile()
		}
	}
}

func (m *ChannelManager) reconcile() {
	m.changes.Lock()
	defer m.changes.Unlock()
	ctx, cancel := context.WithTimeout(m.ctx, 4*time.Second)
	defer cancel()
	configs, err := m.store.ListEnabledChannelConfigs(ctx)
	if err != nil {
		logger.WithError(err).Warn("channels: refresh failed")
		return
	}
	wanted := map[string]*ChannelConfigRecord{}
	for _, cfg := range configs {
		if cfg != nil && cfg.Enabled && (cfg.InstanceAffinity == "" || cfg.InstanceAffinity == m.instanceID) {
			wanted[cfg.ID] = cfg
		}
	}
	var stop []string
	m.mu.RLock()
	for id, ac := range m.connectors {
		cfg := wanted[id]
		if cfg == nil || cfg.UpdatedAt.UnixNano() != ac.config.Revision || cfg.TenantID != ac.config.TenantID {
			stop = append(stop, id)
		} else {
			delete(wanted, id)
		}
	}
	m.mu.RUnlock()
	for _, id := range stop {
		m.stopConnector(id)
	}
	for _, cfg := range wanted {
		if err := m.startConnector(cfg); err != nil {
			logger.WithFields("channel_config_id", cfg.ID).Warn("channels: could not apply configuration")
		}
	}
}
