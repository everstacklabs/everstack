# Updating the Model Catalog

The hierarchical files under `model-catalog/providers/` are the source of
truth. Do not edit the generated embedded `models.yaml` or `providers.yaml`
files by hand.

## Add or update models

1. Edit the relevant files under
   `model-catalog/providers/<provider>/models/`.
2. Include an ISO `release_date` so provider sheets can sort newest-first.
3. Keep model IDs compatible with the provider adapter. Meta-providers may
   keep a curated static fallback when their full inventory is discovered at
   runtime.
4. Add a structured entry to `model-catalog/changelog.yaml`.
5. Bump `model-catalog/version.txt`:
   - minor for new models or providers;
   - patch for metadata, pricing, or status corrections.

For a catalog-wide refresh from the same models.dev source used by the current
catalog, review the allowlist and run:

```bash
# Dry run
node model-catalog/scripts/sync-models-dev.mjs --source /path/to/api.json

# Apply reviewed additions and release-date backfills
node model-catalog/scripts/sync-models-dev.mjs \
  --source /path/to/api.json \
  --write
```

## Regenerate artifacts

Run both generators from the repository root:

```bash
model-catalog/scripts/generate-manifest.sh
go run model-catalog/scripts/generate-embedded-defaults.go
```

The manifest drives legacy unsigned sync. The embedded defaults keep offline and
pre-sync gateway behavior aligned with the same catalog.

The manifest is retained for source compatibility. Signed production releases
are built directly from the complete hierarchical directory and do not need
GitHub or raw file-by-file retrieval.

## Verify

At minimum:

```bash
go test ./cmd/config/gateway/validator \
  ./internal/services/provider_catalog \
  ./internal/services/catalog_sync \
  ./internal/api/grpc/catalog/v1 \
  ./internal/api/grpc/providers/v1
```

Also verify that:

- `manifest.yaml` matches `version.txt`;
- manifest model counts match the files on disk;
- the newest dated models appear first in the provider API;
- `changelog.yaml` contains every model intended to receive a “new” marker.

## Publish without a gateway deployment

Create signing keys once and keep the private file outside the repository:

```bash
go run ./tools/catalog-release keygen \
  --private-key-file /secure/path/catalog-signing-private.key \
  --public-key-file /secure/path/catalog-signing-public.key
```

Load the private file through the release secret manager, configure the
bucket-scoped `EVS_CATALOG_R2_*` variables, and publish:


To publish from the standalone catalog repository while GitHub is unavailable,
point the tool at its local checkout:

```bash
go run ./tools/catalog-release \
  --catalog-dir /path/to/llm-catalog \
  --publish
```

The release succeeds only after the immutable bundle and promoted channel have
both been read back byte-for-byte. Reusing a version with different content is
rejected, and channel promotion uses an ETag compare-and-swap.

The signed production distribution target is:

```text
https://catalog.everstack.ai/v1
```

Gateways require the matching `EVS_CATALOG_PUBLIC_KEY`. Before changing
production configuration, complete the live verification gate in
`infra/cloudflare/r2-catalog-distribution/README.md`.
