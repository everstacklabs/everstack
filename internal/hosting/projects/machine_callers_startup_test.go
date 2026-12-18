package projects

// Audit startup separately for each edition. Every call and its multiplicity
// must match the compiled sources inspected by TestReviewedMachineCallers.
const reviewedGatewayStartup = `
cmd/serve/start_api.go:startAPI manager.Backend,manager.Backend,manager.Destroy,manager.DestroyAll,manager.LookupPortMappingByPort,manager.PortDialer,manager.PortDialer,manager.PortDialer,manager.SetCloudAuditMetadata,manager.SetComputeTierResolver,manager.SetDB,manager.SetGitHubApp,manager.SetGitHubTenantKeyResolver,manager.SetLogHistoryRecorder,manager.SetManagedMachineProfilesRequired,manager.SetMaxPortsPerSandbox,manager.SetPrivateRepoPolicy,manager.SetProductionPolicy,manager.SetRegistry,manager.SetReleaseAccess,manager.SetSnapshotStore,manager.SetTenantActiveFn,manager.SetTenantCapResolver,manager.SetTenantTierResolver,manager.SetWorkspaceMaxBytes,manager.StartRecovery,manager.StartRootfsReferenceReporter,manager.StartSnapshotGC,manager.StartWorkspaceMaintenance,manager.TriggerRecoverySweep,repo.BackfillShortCodes
`
