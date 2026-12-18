package serve

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/onboarding"
	"github.com/everstacklabs/everstack/internal/retention"
	retentionsettings "github.com/everstacklabs/everstack/internal/retention/settings"
	"github.com/everstacklabs/everstack/internal/sandbox"
	sshpkg "github.com/everstacklabs/everstack/internal/ssh"
)

const (
	defaultSSHProxyPostgresMaxOpenConns = 5
	defaultSSHProxyPostgresMaxIdleConns = 2
)

func newSSHProxyCommand(embeddedDefaults *EmbeddedDefaults) *cobra.Command {
	return &cobra.Command{
		Use:    "ssh-proxy",
		Short:  "Run the internal sandbox SSH proxy",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			config := MustNewConfig(viper.GetViper(), embeddedDefaults)
			return startSSHProxyOnly(cmd.Context(), config, embeddedDefaults)
		},
	}
}

func startSSHProxyOnly(parent context.Context, config *validator.Config, embeddedDefaults *EmbeddedDefaults) error {
	projectInstances, err := hostingInstancesFromEnv()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, closeDB, err := openSSHProxyPostgres(ctx, config)
	if err != nil {
		return err
	}
	defer closeDB()
	onboarding.SetDefault(onboarding.NewStore(db, nil))
	defer onboarding.SetDefault(nil)
	sharedMode := embeddedDefaults != nil && embeddedDefaults.SharedDB != nil
	enterprise.SetManagedGateway(isManagedGateway(sharedMode))
	entryaccess.LogMode()
	policyDB := db
	if sharedMode {
		policyDB = embeddedDefaults.SharedDB.RW
	}
	if dsn := strings.TrimSpace(os.Getenv("EVS_PLATFORM_DSN")); dsn != "" {
		platform, err := database.Open(ctx, database.Config{Type: database.TypePostgres, DSN: dsn})
		if err != nil {
			return fmt.Errorf("ssh-proxy: policy database unavailable: %w", err)
		}
		defer platform.Close(context.Background())
		policyDB = platform.RW
	}
	policyStore := retentionsettings.NewStore(policyDB, db, isManagedGateway(sharedMode))
	retention.SetResolver(policyStore.Resolve, policyStore.AnyEnabled)
	logger.InstallRetentionLogging()

	var sandboxCfg *validator.SandboxFeaturesConfig
	if config != nil && config.Features != nil {
		sandboxCfg = &config.Features.Sandbox
	}
	sandboxMgr := initSandboxManager(sandboxCfg, sharedMode)
	if sandboxMgr == nil {
		return fmt.Errorf("ssh-proxy: sandbox manager is not available")
	}
	// The gateway owns sandbox lifecycle. A restart of this proxy must not
	// stop, persist or close anything.
	sandboxMgr.SetAccessOnly()
	if len(projectInstances) > 0 {
		sandboxMgr.SetProductionPolicy(&projects.Store{Instances: projectInstances, DB: db})
	}
	if isManagedGateway(sharedMode) {
		sandboxMgr.SetReleaseAccess(canManageAppVariables)
	}
	sandboxMgr.SetCloudAuditMetadata(isManagedGateway(sharedMode) && (sandboxMgr.BackendName() == "firecracker" || sandboxMgr.BackendName() == "firecracker-agent"))
	sandboxMgr.SetDB(db)

	sshCfg := resolveSSHRuntimeConfig(sandboxCfg)
	if sshCfg.ListenAddr == "disabled" {
		return fmt.Errorf("ssh-proxy: EVS_SSH_LISTEN_ADDR is disabled")
	}
	hostKeySigner, err := loadSSHHostKeySigner(true)
	if err != nil {
		return fmt.Errorf("ssh-proxy: load host key: %w", err)
	}

	// A pure standalone proxy has no platform entry policy. Shared/managed
	// proxies must retain nil on platform failure, never substitute local data.
	entryDB := policyDB
	if !isManagedGateway(sharedMode) {
		entryDB = nil
	}
	// This process makes its own entry decisions, so it keeps its own list
	// of the organizations that enforce (a nil pool is ignored).
	entryaccess.WatchEnforcingOrganizations(ctx, entryDB)

	traffic := sandbox.NewTrafficRecorder(db)
	defer traffic.Stop()

	proxy := sshpkg.NewProxy(sshpkg.ProxyConfig{
		ListenAddr:      sshCfg.ListenAddr,
		HostKeySigner:   hostKeySigner,
		KeyStore:        sshpkg.NewKeyStore(db),
		AuthorizationDB: entryDB,
		SandboxManager:  sandboxMgr,
		Traffic:         traffic,
	})
	if err := proxy.Start(); err != nil {
		return err
	}
	logger.WithFields("addr", sshCfg.ListenAddr, "host", sshCfg.Host, "port", sshCfg.PublicPort, "fingerprint", proxy.Fingerprint()).
		Info("ssh-proxy: internal SSH proxy started")

	<-ctx.Done()
	proxy.Stop()
	return nil
}

func openSSHProxyPostgres(ctx context.Context, config *validator.Config) (*sqlx.DB, func(), error) {
	dsn := strings.TrimSpace(os.Getenv(database.EnvPostgresDSN))
	if dsn == "" && config != nil && config.Database != nil {
		dsn = strings.TrimSpace(config.Database.Postgres.DSN)
	}
	if dsn == "" {
		return nil, nil, fmt.Errorf("ssh-proxy: Postgres DSN is required via database.postgres.dsn or %s", database.EnvPostgresDSN)
	}

	conn, err := database.Open(ctx, database.Config{
		Type:    database.TypePostgres,
		DSN:     dsn,
		MaxOpen: getEnvIntOrDefault("EVS_SSH_PROXY_POSTGRES_MAX_OPEN_CONNS", defaultSSHProxyPostgresMaxOpenConns),
		MaxIdle: getEnvIntOrDefault("EVS_SSH_PROXY_POSTGRES_MAX_IDLE_CONNS", defaultSSHProxyPostgresMaxIdleConns),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("ssh-proxy: open postgres: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := conn.RW.PingContext(pingCtx); err != nil {
		_ = conn.Close(context.Background())
		return nil, nil, fmt.Errorf("ssh-proxy: postgres ping failed: %w", err)
	}
	return conn.RW, func() { _ = conn.Close(context.Background()) }, nil
}
