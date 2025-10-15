# Model Catalog

This directory contains the centralized model and provider catalog that can be dynamically synced to self-hosted gateways.

## Structure

- `models.yaml` - **Source of truth** for all model definitions, validation, and whitelists
- `providers.yaml` - **Source of truth** for all provider configurations
- `version.txt` - Current catalog version (semantic versioning: MAJOR.MINOR.PATCH)
- `changelog.yaml` - Version history and change tracking

> **Note**: `cmd/config/gateway/defaults/models.yaml` and `providers.yaml` are deprecated and kept only for backward compatibility. All updates should be made to this catalog.

## Version Format

We use semantic versioning:

- **MAJOR**: Breaking changes or major new features
- **MINOR**: New models or providers added
- **PATCH**: Bug fixes, pricing updates, or minor changes

## Updating the Catalog

### Adding a New Model

1. Update `models.yaml` in this directory (this is the source of truth)
2. Increment version in `version.txt` (minor bump for new models)
3. Add entry to `changelog.yaml`:
   ```yaml
   - version: "1.1.0"
     date: "2024-01-20"
     description: "Added GPT-4 Turbo"
     changes:
       new_models:
         - provider: openai
           model: gpt-4-turbo
           display_name: "GPT-4 Turbo"
   ```

### Updating Pricing

1. Update pricing in `models.yaml`
2. Increment version (patch bump for pricing)
3. Add to changelog:
   ```yaml
   pricing_changes:
     - model: gpt-4
       old_input_cost: 0.03
       new_input_cost: 0.025
   ```

## Deployment

The catalog is served via GitHub raw URLs:

```
https://raw.githubusercontent.com/everstacklabs/everstack/main/model-catalog/
```

Gateways automatically check for updates daily and download new catalogs.

## Notes

- This catalog is embedded in the binary and serves as the **single source of truth**
- All model validation, whitelisting, and provider configuration reads from this catalog
- Remote catalog sync allows self-hosted gateways to receive updates without rebuilding
- Gateways check for updates daily and merge remote changes with the embedded catalog
- Users can opt-out of automatic syncing in gateway settings
