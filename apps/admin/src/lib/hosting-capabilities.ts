// Wire names only. Reserving a name here never turns a feature on.
export const hostingFeatureKeys = [
  'build_settings',
  'workers',
  'docker_images',
  'plans',
  'networking',
  'private_network',
  'address',
  'previews',
  'can_deploy_preview',
  'can_request_production',
  'can_ship_production',
  'databases',
  'product_placements',
  'functions',
  'agents',
  'sites',
  'can_place_functions',
  'can_place_agents',
  'can_place_sites',
  'buckets',
  'can_write_buckets',
  'can_delete_bucket_files',
  'can_delete_buckets',
  'can_link_buckets',
  'duplicate_review',
  'can_keep_one',
  'can_terminate_duplicates',
  'service_ops',
  'usage',
  'show_prices',
  'deployments_nav',
  'scoped_features',
  'deployments_pages',
  'deployments_personal',
] as const

export type HostingFeature = (typeof hostingFeatureKeys)[number]

export type ProjectCapabilities = {
  redesign: boolean
  enabled: boolean
  write: boolean
  production: boolean
  place: boolean
  remove: boolean
  feature: (key: HostingFeature) => boolean
}
