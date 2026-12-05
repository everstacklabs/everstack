package channels

import (
	"context"
	"time"
)

type NotifyChannel struct {
	Ref  string `json:"ref"`
	Name string `json:"name"`
}

type NotifyTarget struct {
	ChannelConfigID     string          `json:"channel_config_id"`
	Platform            string          `json:"platform"`
	Name                string          `json:"name"`
	Channels            []NotifyChannel `json:"channels,omitempty"`
	ChannelsUnavailable bool            `json:"channels_unavailable,omitempty"`
}

// WorkflowChannelDirectory exposes only non-secret channel metadata to
// workflow-building agents. Credentials and platform configuration never
// leave the channel subsystem.
type WorkflowChannelDirectory struct {
	store   ChannelStore
	manager *ChannelManager
}

func NewWorkflowChannelDirectory(store ChannelStore, manager *ChannelManager) *WorkflowChannelDirectory {
	return &WorkflowChannelDirectory{store: store, manager: manager}
}

func (d *WorkflowChannelDirectory) ListNotifyTargets(ctx context.Context, tenantID string) ([]NotifyTarget, error) {
	if d == nil || d.store == nil || tenantID == "" {
		return nil, nil
	}
	configs, _, err := d.store.ListChannelConfigs(ctx, tenantID, nil, nil, nil, 1000, 0)
	if err != nil {
		return nil, err
	}
	targets := make([]NotifyTarget, 0, len(configs))
	for _, cfg := range configs {
		if cfg == nil || cfg.TenantID != tenantID {
			continue
		}
		target := NotifyTarget{ChannelConfigID: cfg.ID, Platform: cfg.Platform, Name: cfg.Name}
		var connector Connector
		if d.manager != nil {
			connector = d.manager.GetConnector(cfg.ID)
		}
		lister, ok := connector.(ChannelLister)
		if !ok {
			target.ChannelsUnavailable = true
			targets = append(targets, target)
			continue
		}
		listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		channels, listErr := lister.ListPlatformChannels(listCtx)
		cancel()
		if listErr != nil {
			target.ChannelsUnavailable = true
			targets = append(targets, target)
			continue
		}
		for _, channel := range channels {
			target.Channels = append(target.Channels, NotifyChannel{Ref: channel.ID, Name: channel.Name})
		}
		targets = append(targets, target)
	}
	return targets, nil
}
