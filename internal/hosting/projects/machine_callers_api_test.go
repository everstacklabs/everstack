package projects

const reviewedMachineAPI = `
# MCP calls the checked service directly. New machines require a free session.
internal/mcp/serverprovider/onboarding.go:Provider.admitSandbox rpc.CreateSandbox
internal/mcp/serverprovider/onboarding.go:Provider.onboardingHandlers rpc.CreateAgent,rpc.ExecuteSandboxCommand,rpc.StopSandbox

# Direct or transported execution and stop check the resolved machine in the service.
internal/api/grpc/agents/v1/agents_sandbox_lifecycle.go:Server.StopSandbox lifecycle.Stop
internal/api/grpc/agents/v1/sandbox_command.go:Server.ExecuteSandboxCommand manager.ExecBySandboxID

# Project readers see the verified tenant's rates for the current month.
internal/api/grpc/agents/v1/hosting_prices.go:Server.HandleHostingPrices manager.CurrentProfileRates

# Agent setup, turns, automatic wake and recovery refuse protected workspaces.
internal/api/grpc/agents/v1/agents.go:Server.CreateAgent rpc.ProvisionAgent
internal/api/grpc/agents/v1/agents.go:Server.UpdateAgent rpc.ProvisionAgent,rpc.ProvisionAgent
internal/api/grpc/agents/v1/agents.go:Server.runTurnStreamInternal manager.ReviveSandbox,manager.TouchActivity,trooper.SyncIdentityFiles
internal/api/grpc/agents/v1/agents_lifecycle.go:Server.ProvisionAgent manager.GetLinked,trooper.Provision
internal/api/grpc/agents/v1/agents_lifecycle.go:Server.maybeReprovisionAgent manager.TerminateSandbox,manager.UpdateInstanceWorkDir,trooper.Provision,trooper.SyncIdentityFiles
internal/api/grpc/agents/v1/agents_lifecycle.go:Server.reprovisionOrphanedAgent manager.BackendDestroy,manager.GetLinked,trooper.Provision
internal/api/grpc/agents/v1/agents_lifecycle.go:Server.tryR2Restore manager.RestoreFromR2Snapshot
internal/api/grpc/agents/v1/agents_trooper_session.go:Server.ensureTrooperReadyForMessage trooper.WakeForAgent

# Completion and cancellation check actual live or durable targets before cleanup.
internal/api/grpc/agents/v1/sandbox_production.go:Server.cleanupSessionMachine lifecycle.Stop,lifecycle.Terminate,manager.Destroy,manager.Destroy

# Retired REST helpers, no registered route. Review policy before wiring them.
internal/api/grpc/agents/v1/agents_rest.go:Server.handleCreateSandbox manager.GetOrCreate
internal/api/grpc/agents/v1/agents_rest.go:Server.handleCreateSandboxConnect manager.GetOrCreate
internal/api/grpc/agents/v1/agents_rest.go:Server.handleRecreateSandboxConnect manager.GetOrCreate

# CLI allocates a fresh ID and checks the selected machine on stop.
internal/api/grpc/cli/v1/server.go:CLIServer.CreateSandbox manager.GetOrCreate
internal/api/grpc/cli/v1/server.go:CLIServer.StopSandbox manager.StopSandbox

# Native adapters and generated Connect registration use the RPC ownership policy.
internal/api/grpc/agents/v1/sandbox_fork.go:GrpcServer.ForkSandbox rpc.ForkSandbox
internal/api/grpc/agents/v1/sandbox_projects.go:GrpcServer.ControlSandboxCodingTask rpc.ControlSandboxCodingTask
internal/api/grpc/agents/v1/sandbox_projects.go:GrpcServer.StartSandboxCodingTask rpc.StartSandboxCodingTask
internal/api/grpc/agents/v1/sandbox_recovery_grpc.go:GrpcServer.CaptureSandboxCheckpoint rpc.CaptureSandboxCheckpoint
internal/api/grpc/agents/v1/sandbox_recovery_grpc.go:GrpcServer.DeleteSandboxCheckpoint rpc.DeleteSandboxCheckpoint
internal/api/grpc/agents/v1/sandbox_recovery_grpc.go:GrpcServer.RestoreSandboxCheckpoint rpc.RestoreSandboxCheckpoint
internal/api/grpc/agents/v1/sandbox_recovery_grpc.go:GrpcServer.UpdateSandboxBackupPolicy rpc.UpdateSandboxBackupPolicy
internal/api/grpc/agents/v1/server.go:GrpcServer.AddSSHKey rpc.AddSSHKey
internal/api/grpc/agents/v1/server.go:GrpcServer.CancelSession rpc.CancelSession
internal/api/grpc/agents/v1/server.go:GrpcServer.CompleteSession rpc.CompleteSession
internal/api/grpc/agents/v1/server.go:GrpcServer.ComputerUse rpc.ComputerUse
internal/api/grpc/agents/v1/server.go:GrpcServer.CreateAgent rpc.CreateAgent
internal/api/grpc/agents/v1/server.go:GrpcServer.CreateCron rpc.CreateCron
internal/api/grpc/agents/v1/server.go:GrpcServer.CreateSandbox rpc.CreateSandbox
internal/api/grpc/agents/v1/server.go:GrpcServer.CreateSandboxSSHToken rpc.CreateSandboxSSHToken
internal/api/grpc/agents/v1/server.go:GrpcServer.CreateWebhook rpc.CreateWebhook
internal/api/grpc/agents/v1/server.go:GrpcServer.DeleteAgent rpc.DeleteAgent
internal/api/grpc/agents/v1/server.go:GrpcServer.DeleteCron rpc.DeleteCron
internal/api/grpc/agents/v1/server.go:GrpcServer.DeleteSSHKey rpc.DeleteSSHKey
internal/api/grpc/agents/v1/server.go:GrpcServer.DeleteTrooper rpc.DeleteTrooper
internal/api/grpc/agents/v1/server.go:GrpcServer.DeleteWebhook rpc.DeleteWebhook
internal/api/grpc/agents/v1/server.go:GrpcServer.DestroySandbox rpc.DestroySandbox
internal/api/grpc/agents/v1/server.go:GrpcServer.ExposePort rpc.ExposePort
internal/api/grpc/agents/v1/server.go:GrpcServer.GlobalReplace rpc.GlobalReplace
internal/api/grpc/agents/v1/server.go:GrpcServer.GrantSandboxSSHAccess rpc.GrantSandboxSSHAccess
internal/api/grpc/agents/v1/server.go:GrpcServer.ProvisionTrooper rpc.ProvisionTrooper
internal/api/grpc/agents/v1/server.go:GrpcServer.RecreateSandbox rpc.RecreateSandbox
internal/api/grpc/agents/v1/server.go:GrpcServer.ResizeSandbox rpc.ResizeSandbox
internal/api/grpc/agents/v1/server.go:GrpcServer.ReviveSandbox rpc.ReviveSandbox
internal/api/grpc/agents/v1/server.go:GrpcServer.RevokeSandboxSSHAccess rpc.RevokeSandboxSSHAccess
internal/api/grpc/agents/v1/server.go:GrpcServer.RevokeSandboxSSHToken rpc.RevokeSandboxSSHToken
internal/api/grpc/agents/v1/server.go:GrpcServer.SandboxLSP rpc.SandboxLSP
internal/api/grpc/agents/v1/server.go:GrpcServer.SleepTrooper rpc.SleepTrooper
internal/api/grpc/agents/v1/server.go:GrpcServer.StopSandbox rpc.StopSandbox
internal/api/grpc/agents/v1/server.go:GrpcServer.TerminateSandbox rpc.TerminateSandbox
internal/api/grpc/agents/v1/server.go:GrpcServer.UnexposePort rpc.UnexposePort
internal/api/grpc/agents/v1/server.go:GrpcServer.UpdateAgent rpc.UpdateAgent
internal/api/grpc/agents/v1/server.go:GrpcServer.UpdateCron rpc.UpdateCron
internal/api/grpc/agents/v1/server.go:GrpcServer.UpdateSandboxAccess rpc.UpdateSandboxAccess
internal/api/grpc/agents/v1/server.go:GrpcServer.UpdateSandboxAutoIntervals rpc.UpdateSandboxAutoIntervals
internal/api/grpc/agents/v1/server.go:GrpcServer.WakeTrooper rpc.WakeTrooper
pkg/grpc/everstack/agents/v1/agentsconnect/agents_service.connect.go:NewAgentsServiceHandler rpc.AddSSHKey,rpc.CancelSession,rpc.CaptureSandboxCheckpoint,rpc.CompleteSession,rpc.ComputerUse,rpc.ControlSandboxCodingTask,rpc.CreateAgent,rpc.CreateAgentRevision,rpc.CreateCron,rpc.CreateSandbox,rpc.CreateSandboxSSHToken,rpc.CreateWebhook,rpc.DeleteAgent,rpc.DeleteCron,rpc.DeleteSSHKey,rpc.DeleteSandboxCheckpoint,rpc.DeleteTrooper,rpc.DeleteWebhook,rpc.DestroySandbox,rpc.ExposePort,rpc.ForkSandbox,rpc.GlobalReplace,rpc.GrantSandboxSSHAccess,rpc.ProvisionAgent,rpc.ProvisionTrooper,rpc.RecreateSandbox,rpc.ResizeSandbox,rpc.RestoreSandboxCheckpoint,rpc.ReviveSandbox,rpc.RevokeSandboxSSHAccess,rpc.RevokeSandboxSSHToken,rpc.RunTurnStream,rpc.SandboxLSP,rpc.SleepAgent,rpc.SleepTrooper,rpc.StartSandboxCodingTask,rpc.StopSandbox,rpc.TerminateSandbox,rpc.UnexposePort,rpc.UpdateAgent,rpc.UpdateCron,rpc.UpdateSandboxAccess,rpc.UpdateSandboxAutoIntervals,rpc.UpdateSandboxBackupPolicy,rpc.WakeAgent,rpc.WakeTrooper

# Fresh sessions only. The manager also checks persistent agent workspace reuse.
internal/api/grpc/agents/v1/agents_sandbox_connect.go:Server.CreateSandbox manager.GetOrCreate,manager.StoreTailnetKey
internal/api/grpc/agents/v1/agents_sandbox_connect.go:Server.createSandboxAsync repo.InsertPendingWithAdmission,repo.InsertPendingWithAdmission
internal/api/grpc/agents/v1/agents_troopers.go:Server.CreateTrooper trooper.Provision
internal/api/grpc/agents/v1/agents_troopers.go:Server.ProvisionTrooper trooper.Provision

# HTTP, WebSocket and RPC machine policy. Destruction also requires delete. Fixed reads retain their existing permissions.
internal/api/grpc/agents/v1/agents.go:Server.DestroySandbox lifecycle.Destroy
internal/api/grpc/agents/v1/agents.go:Server.ExposePort ports.ExposePort
internal/api/grpc/agents/v1/agents.go:Server.UnexposePort ports.UnexposePort
internal/api/grpc/agents/v1/agents.go:Server.ownedSessionPorts manager.PortsForInstance
internal/api/grpc/agents/v1/agents_lifecycle.go:Server.SleepAgent trooper.Sleep
internal/api/grpc/agents/v1/agents_lifecycle.go:Server.WakeAgent trooper.Wake
internal/api/grpc/agents/v1/agents_lifecycle.go:Server.reconcilePersistentAgentsTick manager.SeedRoute
internal/api/grpc/agents/v1/agents_rest.go:Server.handleRunCronNow manager.RunCronNow
internal/api/grpc/agents/v1/agents_sandbox_connect.go:Server.ListSandboxMachines manager.Backend
internal/api/grpc/agents/v1/agents_sandbox_connect.go:Server.RecreateSandbox lifecycle.Recreate
internal/api/grpc/agents/v1/agents_sandbox_lifecycle.go:Server.HandleRecoverSandbox repo.Recover
internal/api/grpc/agents/v1/agents_sandbox_lifecycle.go:Server.HandleRestoreFromArchive repo.SetDesiredStateWithLimit
internal/api/grpc/agents/v1/agents_sandbox_lifecycle.go:Server.ReviveSandbox lifecycle.Revive,repo.SetDesiredStateWithLimit
internal/api/grpc/agents/v1/agents_sandbox_lifecycle.go:Server.TerminateSandbox lifecycle.Terminate
internal/api/grpc/agents/v1/agents_sandbox_lifecycle.go:Server.UpdateSandboxAutoIntervals repo.UpdateAutoIntervals
internal/api/grpc/agents/v1/agents_troopers.go:Server.SleepTrooper trooper.Sleep
internal/api/grpc/agents/v1/agents_troopers.go:Server.WakeTrooper trooper.Wake
internal/api/grpc/agents/v1/browser_stream.go:Server.openBrowserStreamWebSocket manager.ExposePort
internal/api/grpc/agents/v1/sandbox_access.go:Server.changeDesktop manager.ObserveExec
internal/api/grpc/agents/v1/sandbox_access.go:Server.tailnetAction manager.ObserveExec
internal/api/grpc/agents/v1/sandbox_computer_use.go:Server.ComputerUse manager.ObserveExec,manager.RecordEvent,manager.TouchActivityBySandboxID
internal/api/grpc/agents/v1/sandbox_desktop_control.go:Server.desktopControl manager.RecordEvent
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleBulkUpload manager.WriteFile
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleCreateCodeContext code.Create
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleCreateDirectories manager.MkdirAll
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleDeleteCodeContext code.Delete
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleDeleteCodeContextsByLang code.DeleteByLanguage
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleDeleteDirectories manager.DeleteDirectories
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleDeleteFiles manager.DeleteFile
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleExecuteCode code.Execute
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleFilePermissions manager.ChmodFile
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleMoveFiles manager.MoveFile
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleRenewExpiration manager.RenewExpiration
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleReplaceFileContent manager.ReplaceInFile
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleSandboxCommand manager.Exec,manager.Exec
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleSandboxPing manager.Exec
internal/api/grpc/agents/v1/sandbox_execd.go:Server.HandleUploadFile manager.WriteFile,manager.WriteFile
internal/api/grpc/agents/v1/sandbox_execd.go:Server.handleOneShotCodeExec manager.Exec
internal/api/grpc/agents/v1/sandbox_file_search.go:Server.ContentSearch manager.Exec
internal/api/grpc/agents/v1/sandbox_file_search.go:Server.GlobalReplace manager.Exec
internal/api/grpc/agents/v1/sandbox_fork.go:Server.ForkSandbox manager.Backend,manager.Backend,manager.Backend,repo.InsertFork
internal/api/grpc/agents/v1/sandbox_fs.go:Server.HandleSandboxFSUpload manager.WriteFileBySandboxID
internal/api/grpc/agents/v1/sandbox_fs.go:Server.fsExec manager.ExecBySandboxID
internal/api/grpc/agents/v1/sandbox_lsp.go:Server.lspExec manager.Exec
internal/api/grpc/agents/v1/sandbox_process.go:Server.HandleProcessSessionExec manager.ExecBySandboxID,manager.ExecBySandboxID,manager.RecordProcessSessionExec,manager.WatchProcessSessionExec,manager.WatchProcessSessionExec,manager.WriteFileBySandboxID
internal/api/grpc/agents/v1/sandbox_process.go:Server.handleProcessSessionList manager.ExecBySandboxID
internal/api/grpc/agents/v1/sandbox_recovery.go:Server.CaptureSandboxCheckpoint manager.CaptureCheckpoint
internal/api/grpc/agents/v1/sandbox_recovery.go:Server.GetSandboxBackupSettings manager.Backend
internal/api/grpc/agents/v1/sandbox_recovery.go:Server.RestoreSandboxCheckpoint manager.Backend,repo.InsertFork
internal/api/grpc/agents/v1/sandbox_resize.go:Server.ResizeSandbox manager.RecordEvent,repo.ResizeSavedMachine
internal/api/grpc/agents/v1/sandbox_sessions.go:Server.HandleKillSandboxShellSession manager.KillShellSession
internal/api/grpc/agents/v1/sandbox_shell.go:Server.openShellWebSocket manager.Shell
internal/api/grpc/agents/v1/sandbox_verbs.go:Server.handleSandboxVerb manager.ReviveSandbox,manager.StopSandbox,manager.TerminateSandbox,repo.SetDesiredState

# SSH checks admission at session open. Preview checks only when creating a mapping.
internal/gateway/handler_proxy.go:LookupPortMappingByIDAdapter.LookupPortMappingByID manager.LookupPortMappingByPort
internal/ssh/proxy.go:Proxy.handleSession manager.ShellBySandboxID
`
