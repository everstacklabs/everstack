package projects

const reviewedMachineRuntime = `
# Agent tools, browser and message delivery refuse protected workspaces on every use.
internal/agents/runtime/agent_message_bus.go:AgentMessageBus.SendMessage trooper.WakeForAgent
internal/agents/runtime/tools/browser.go:BrowserSessionContext.establishBrowser manager.ExposePort
internal/agents/runtime/tools/browser.go:BrowserSessionContext.waitForSidecarReady manager.Exec
internal/agents/runtime/tools/browser_tools.go:browserScreenshotHandler.Execute manager.WriteFile
internal/agents/runtime/tools/sandbox.go:SandboxSessionContext.ExecWithRecovery manager.Exec,manager.Exec
internal/agents/runtime/tools/sandbox.go:SandboxSessionContext.WriteFileWithRecovery manager.WriteFile,manager.WriteFile
internal/agents/runtime/tools/sandbox.go:WriteSkillsToSandbox manager.WriteFile
internal/agents/runtime/tools/sandbox.go:ensureRepoReadyIfNeeded manager.EnsureRepoReady
internal/agents/runtime/tools/sandbox.go:ensureSandbox manager.GetLinked,manager.GetOrCreate,manager.GetOrCreateTrooper
internal/agents/runtime/tools/sandbox.go:sandboxExecuteHandler.Execute manager.Exec,manager.Exec,manager.WriteFile,manager.WriteFile,manager.WriteFile
internal/agents/runtime/tools/sandbox.go:sandboxShellHandler.Execute manager.Exec,manager.Exec
internal/agents/runtime/tools/sandbox.go:sandboxShellHandler.tryAutoExposePort manager.ExposePort
internal/agents/runtime/tools/sandbox.go:sandboxWriteFileHandler.Execute manager.WriteFile,manager.WriteFile
internal/agents/runtime/tools/sandbox_cron.go:SandboxCronHandler.resolveSandboxID manager.GetOrCreate
internal/agents/runtime/tools/sandbox_file_tools.go:sandboxPatchHandler.Execute manager.Exec
internal/agents/runtime/tools/sandbox_git.go:sandboxGitCloneHandler.cloneIntoExistingSandbox manager.Exec
internal/agents/runtime/tools/sandbox_ports.go:sandboxExposePortHandler.Execute manager.ExposePort,manager.ExposePort
internal/agents/runtime/tools/sandbox_ports.go:sandboxUnexposePortHandler.Execute manager.UnexposePort,manager.UnexposePort
internal/agents/runtime/tools/sandbox_templates.go:sandboxSetTemplateHandler.Execute manager.Destroy

# ADK, OpenAI, eval and isolated coding adapters enforce agent policy, including cleanup.
internal/adk/sandbox_adapter.go:managerSandbox.Create manager.GetOrCreate
internal/adk/sandbox_adapter.go:managerSandbox.Destroy manager.Destroy
internal/adk/sandbox_adapter.go:managerSandbox.Exec manager.Exec
internal/adk/sandbox_adapter.go:managerSandbox.WriteFile manager.Exec
internal/agents/openaiapi/executor/manager_backend.go:ManagerBackend.Destroy manager.DestroyWithReason,manager.LookupOpenAIExecutorSandbox
internal/agents/openaiapi/executor/manager_backend.go:ManagerBackend.Exec manager.ExecBySandboxID
internal/agents/openaiapi/executor/manager_backend.go:ManagerBackend.Provision manager.BindOpenAIExecutorOwnership,manager.GetOrCreateForInstance
internal/agents/openaiapi/executor/manager_backend.go:ManagerBackend.VerifyOwnership manager.LookupOpenAIExecutorSandbox
internal/agents/openaiapi/executor/manager_backend.go:ManagerBackend.WriteFile manager.WriteFileBySandboxID
internal/sandbox/coding/runner.go:OfflineRunner manager.Destroy,manager.Exec,manager.GetOrCreateForInstance,manager.WriteFile
internal/services/eval_runner/sandbox_scorer.go:SandboxScorer.DestroyRunSandboxes manager.DestroyBySessionPrefix
internal/services/eval_runner/sandbox_scorer.go:SandboxScorer.ensureSandbox manager.GetOrCreate
internal/services/eval_runner/sandbox_scorer.go:SandboxScorer.runCodeInSandbox manager.Exec

# Automatic wake, provisioning and identity writes refuse production. Manual sleep and wake use the machine policy.
internal/trooper/manager.go:Manager.InitDatabases manager.Exec
internal/trooper/manager.go:Manager.Provision manager.GetOrCreateTrooper,trooper.InitDatabases,trooper.SyncIdentityFiles
internal/trooper/manager.go:Manager.Sleep manager.StopSandbox
internal/trooper/manager.go:Manager.SyncIdentityFiles manager.WriteFile
# Global policy presence is only for resolving the owner before checking that instance.
internal/sandbox/production.go:SandboxManager.ProductionEnabled manager.HasProductionPolicy
internal/trooper/manager.go:Manager.WakeForAgent manager.HasProductionPolicy,trooper.Wake
internal/trooper/manager.go:Manager.wakeSandbox manager.ReviveSandbox,trooper.SyncIdentityFiles

# Stored jobs bind to the saved machine. Check the actual target again before execution.
internal/sandbox/scheduler.go:CronScheduler.execCronCommand manager.Exec,manager.Exec
internal/sandbox/scheduler.go:CronScheduler.executeCron manager.GetOrRecreate
internal/sandbox/webhooks.go:WebhookRouter.ServeHTTP manager.Exec,manager.GetOrRecreate

# Reserved function backend IDs. User machines cannot enter this namespace.
internal/functions/isolation/envmanager/manager.go:Manager.DestroyAll guest.Destroy
internal/functions/isolation/envmanager/manager.go:Manager.Sweep guest.Destroy
internal/functions/isolation/envmanager/manager.go:Manager.checkRuntime guest.Exec
internal/functions/isolation/envmanager/manager.go:Manager.destroyEnvironment guest.Destroy
internal/functions/isolation/envmanager/manager.go:Manager.ensureAlive guest.Create,guest.Destroy,guest.Destroy
internal/functions/isolation/envmanager/manager.go:Manager.hasGuestTimeout guest.Exec
internal/functions/isolation/envmanager/manager.go:Manager.healthy guest.Exec
internal/functions/isolation/envmanager/manager.go:backendExecer.Exec guest.Exec
internal/functions/isolation/envmanager/manager.go:backendExecer.WriteFile guest.WriteFile

# Operator initialization, shutdown and tenant suspension. Access-only SSH also installs the policy.
cmd/serve/paused_tenants.go:pausedTenantSweeper.restore manager.ResumeTenantAgents
cmd/serve/paused_tenants.go:pausedTenantSweeper.sweep manager.StopTenantSandboxes,manager.SuspendTenantAgents
cmd/serve/ssh_proxy.go:startSSHProxyOnly manager.SetAccessOnly,manager.SetCloudAuditMetadata,manager.SetDB,manager.SetProductionPolicy,manager.SetReleaseAccess

# Internal reconciliation of admitted desired state, recovery, health, archival and expiry.
internal/orchestrator/sandbox/archive.go:ArchiveChecker.tickArchive repo.SetDesiredState
internal/orchestrator/sandbox/archive.go:ArchiveChecker.tickDelete repo.SetDesiredState
internal/orchestrator/sandbox/health_sweeper.go:HealthSweeper.tick manager.CloseMissingCompute,manager.RemoteSandboxMissing,repo.MarkError
internal/orchestrator/sandbox/reconciler.go:Reconciler.processRow repo.ApplyTransition,repo.ApplyTransition,repo.RecordFailure
internal/orchestrator/sandbox/reconciler.go:Reconciler.tick repo.ClaimDue
internal/orchestrator/sandbox/recovery.go:RecoveryChecker.tick repo.AutoRecover
internal/orchestrator/sandbox/repository.go:Repository.InsertPendingWithAdmission repo.InsertPending
internal/orchestrator/sandbox/repository.go:Repository.InsertPendingWithLimit repo.InsertPendingWithAdmission
internal/orchestrator/sandbox/repository.go:Repository.SetDesiredStateWithLimit repo.SetDesiredState
internal/orchestrator/sandbox/step.go:Step manager.ExecuteArchive,manager.ExecuteAssignedRevive,manager.ExecuteCreate,manager.ExecuteRevive,manager.ExecuteStop,manager.ExecuteTerminate,manager.SelectCreateRunner,manager.SelectReviveRunner

# Trusted boot of an admitted guest. Automatic enrollment resets the client with inbound access blocked.
internal/sandbox/tailnet.go:SandboxManager.joinTailnetAtBoot guest.Exec

# Controller executes admitted releases, scales pools and reads fixed health or journal data.
internal/sandbox/apps/checkout.go:Service.checkout manager.CheckoutAuthenticatedGitHubRelease,manager.ExecBySandboxID
internal/sandbox/apps/checkout.go:Service.openGitHubRepository manager.OpenGitHubRepository
internal/sandbox/apps/controller.go:Service.guest manager.ExecBySandboxID
internal/sandbox/apps/controller.go:Service.launch manager.ExecBySandboxID
internal/sandbox/apps/controller.go:Service.reconcile repo.ScaleAppReplica,repo.ScaleAppReplica
internal/sandbox/apps/environment_file.go:Service.releaseRedactor manager.ReleaseOutputRedactor
internal/sandbox/apps/follow.go:Service.readJournal manager.ObserveExec
internal/sandbox/apps/follow.go:Service.recordUnitTail manager.RecordSandboxLines
internal/sandbox/apps/follow.go:journalFollower.pollOne manager.RecordSandboxLines
internal/sandbox/apps/health.go:Service.unitActive manager.ObserveExec
internal/sandbox/apps/release_journal.go:releaseJournal.poll manager.ObserveExec

# Lifecycle implementation called after admission. Inventory its manager calls too.
internal/sandbox/controlplane/lifecycle.go:LifecycleService.Destroy manager.Destroy,manager.PurgeTerminatedSandbox
internal/sandbox/controlplane/lifecycle.go:LifecycleService.Recreate manager.GetOrCreate
internal/sandbox/controlplane/lifecycle.go:LifecycleService.Revive manager.ReviveSandbox,repo.SetDesiredState
internal/sandbox/controlplane/lifecycle.go:LifecycleService.Stop manager.StopSandbox,repo.SetDesiredState
internal/sandbox/controlplane/lifecycle.go:LifecycleService.Terminate manager.TerminateSandbox,repo.SetDesiredState

# Manager implementation and guest adapters. Admission at the calling boundary, actual target checks for agent tools and jobs.
internal/sandbox/code_context.go:CodeContextManager.Create guest.Shell
internal/sandbox/coding_agents.go:SandboxManager.primeCodingAgent guest.WriteFile
internal/sandbox/coding_agents_idle.go:SandboxManager.probeCodingAgentOutput guest.Exec
internal/sandbox/fcagent/backend.go:FCAgentBackend.setRoute manager.UpdateAgentTarget
internal/sandbox/fs_protect.go:SandboxManager.resolveGuestPaths guest.Exec
internal/sandbox/git_checkout_host.go:SandboxManager.copyGitCheckout guest.WriteFile
internal/sandbox/git_source.go:SandboxManager.cleanupFailedGitImport guest.Destroy
internal/sandbox/git_source.go:SandboxManager.cloneRepoInGuest manager.OpenGitHubRepository
internal/sandbox/git_source.go:SandboxManager.execWithGitCredentialGuard guest.Exec
internal/sandbox/log_history.go:SandboxManager.ObserveExec guest.Exec
internal/sandbox/log_history.go:SandboxManager.quietGuestRead guest.Exec
internal/sandbox/machine_profiles.go:SandboxManager.SupportsMachineClass manager.Backend
internal/sandbox/manager.go:InstancePorts.ExposePort exposure.ExposePort
internal/sandbox/manager.go:InstancePorts.UnexposePort exposure.UnexposePort
internal/sandbox/manager.go:SandboxManager.ChmodFile guest.Exec
internal/sandbox/manager.go:SandboxManager.DeleteDirectories guest.Exec
internal/sandbox/manager.go:SandboxManager.DeleteFile guest.Exec
internal/sandbox/manager.go:SandboxManager.Destroy manager.DestroyWithReason
internal/sandbox/manager.go:SandboxManager.DestroyAll manager.StopSandbox,manager.StopSnapshotScheduler
internal/sandbox/manager.go:SandboxManager.DestroyBySessionPrefix manager.Destroy
internal/sandbox/manager.go:SandboxManager.DestroyWithReason manager.StopSandbox
internal/sandbox/manager.go:SandboxManager.DetectListeningPorts manager.PortsForInstance
internal/sandbox/manager.go:SandboxManager.ExposePort manager.PortsForInstance,ports.ExposePort
internal/sandbox/manager.go:SandboxManager.GetFileInfo guest.Exec
internal/sandbox/manager.go:SandboxManager.GetOrCreateTrooper manager.PatchInstanceConfig,manager.PatchInstanceConfig,manager.PatchInstanceConfig,manager.ReviveSandbox,manager.ReviveSandbox,manager.ReviveSandbox
internal/sandbox/manager.go:SandboxManager.GetOrRecreate manager.GetOrCreate
internal/sandbox/manager.go:SandboxManager.ListExposedPorts manager.PortsForInstance
internal/sandbox/manager.go:SandboxManager.LookupPortMappingByPort manager.ExposePort,manager.PortsForInstance,ports.ExposePort
internal/sandbox/manager.go:SandboxManager.MkdirAll guest.Exec
internal/sandbox/manager.go:SandboxManager.MoveFile guest.Exec
internal/sandbox/manager.go:SandboxManager.ReplaceInFile manager.WriteFile
internal/sandbox/manager.go:SandboxManager.SearchFiles guest.Exec
internal/sandbox/manager.go:SandboxManager.Shell manager.TouchActivity,manager.TouchActivity
internal/sandbox/manager.go:SandboxManager.ShellBySandboxID manager.TouchActivityBySandboxID,manager.TouchActivityBySandboxID
internal/sandbox/manager.go:SandboxManager.StopTenantSandboxes manager.StopSandbox
internal/sandbox/manager.go:SandboxManager.UnexposePort manager.PortsForInstance,ports.UnexposePort
internal/sandbox/manager.go:SandboxManager.UpdateInstanceWorkDir manager.PatchInstanceConfig
internal/sandbox/manager.go:SandboxManager.WriteFile guest.WriteFile
internal/sandbox/manager.go:SandboxManager.adoptFromBackend manager.SeedRoute
internal/sandbox/manager.go:SandboxManager.backendConfirmsAbsent manager.RemoteSandboxMissing
internal/sandbox/manager.go:SandboxManager.cleanupDeferredLegacyShadows manager.BackendDestroy
internal/sandbox/manager.go:SandboxManager.createBackendInstance guest.Create
internal/sandbox/manager.go:SandboxManager.destroyBackendAndConfirmGone guest.Destroy
internal/sandbox/manager.go:SandboxManager.keepAwakeDuringExec manager.TouchActivityBySandboxID,manager.TouchActivityBySandboxID
internal/sandbox/manager.go:SandboxManager.openShell guest.Shell
internal/sandbox/manager.go:SandboxManager.restoreOrCloseStalePortMappings exposure.ExposePort
internal/sandbox/manager.go:SandboxManager.seedRouteFromInstance manager.SeedRoute
internal/sandbox/manager.go:SandboxManager.touchLastUsed manager.TouchActivity
internal/sandbox/manager.go:SandboxManager.warmKeepAliveSandboxes manager.GetOrRecreate
internal/sandbox/manager_executor.go:SandboxManager.ExecuteStop guest.Destroy,guest.Destroy,manager.SaveR2Snapshot
internal/sandbox/manager_executor.go:SandboxManager.ExecuteTerminate guest.Destroy
internal/sandbox/manager_executor.go:SandboxManager.ReadFileBySandboxID manager.TouchActivityBySandboxID
internal/sandbox/manager_executor.go:SandboxManager.RemoteSandboxMissing manager.Backend,manager.RemoteSandboxMissing
internal/sandbox/manager_executor.go:SandboxManager.SelectCreateRunner manager.SelectCreateRunner
internal/sandbox/manager_executor.go:SandboxManager.WriteFileBySandboxID guest.WriteFile,manager.TouchActivityBySandboxID
internal/sandbox/manager_executor.go:SandboxManager.provisionRevive guest.Destroy
internal/sandbox/manager_lifecycle.go:SandboxManager.StopSandbox guest.Destroy,guest.Destroy,manager.SaveR2Snapshot
internal/sandbox/manager_lifecycle.go:SandboxManager.compensateRevive guest.Destroy
internal/sandbox/manager_lifecycle.go:SandboxManager.execRestore guest.Exec,guest.WriteFile
internal/sandbox/manager_lifecycle.go:SandboxManager.execSnapshot guest.Exec,guest.Exec,guest.Exec
internal/sandbox/manager_lifecycle.go:SandboxManager.terminateSandbox guest.Destroy
internal/sandbox/manager_lifecycle.go:SandboxManager.terminateWithoutLifecycleRow guest.Destroy
internal/sandbox/manager_recovery.go:SandboxManager.runBackupPolicies manager.CaptureCheckpoint
internal/sandbox/manager_workspace.go:SandboxManager.refuseSleep manager.TouchActivityBySandboxID
internal/sandbox/metrics/collector.go:Collector.collect manager.RunningMetricInstances
internal/sandbox/proxy.go:SandboxProxy.serveProxy manager.TouchActivityBySandboxID
internal/sandbox/r2_snapshots.go:SandboxManager.snapshotRunningSandboxes manager.SaveR2Snapshot
internal/sandbox/reaper.go:Reaper.sweep manager.DestroyWithReason,manager.StopSandbox
internal/sandbox/reaper.go:SandboxManager.parkForAttention guest.Destroy,manager.CloseMissingCompute
internal/sandbox/session_reaper.go:ShellSessionReaper.sweep manager.KillShellSession
` + reviewedGatewayStartup
