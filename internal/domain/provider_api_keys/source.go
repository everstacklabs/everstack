package provider_api_keys

// Values of provider_api_keys.source. The column records how a row was
// written, not who owns it: "config" rows come from gateway YAML/env seeding
// (seedDatabaseFromYAML, config_sync) but also from HandleConfigureProvider
// when a tenant configures a provider without naming the key. Only the
// owning provider_configurations.organization_id says whose key it is.
const (
	SourcePlatform = "config"
	// SourceBYOK marks a user-managed row. BYOK inference is never metered.
	SourceBYOK = "manual"
)

func BillingSource(ownerOrgID *string, labelled string) string {
	if ownerOrgID != nil && *ownerOrgID != "" {
		return SourceBYOK
	}
	return labelled
}
