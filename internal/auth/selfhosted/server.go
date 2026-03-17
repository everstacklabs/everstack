package selfhosted

import (
	"net/http"
	"time"

	"connectrpc.com/connect"
	grpcserver "github.com/everstacklabs/everstack/internal/api/grpc/server"
	"github.com/everstacklabs/everstack/internal/auth/selfhosted/repository"
	"github.com/everstacklabs/everstack/internal/auth/selfhosted/service"
	"github.com/everstacklabs/everstack/internal/auth/selfhosted/transport"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	authpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1/authconnect"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Config holds the external-facing configuration for the self-hosted auth server.
type Config struct {
	SessionSecret     string
	SessionCookieName string
	SessionMaxAge     int
	SessionSecure     bool
	SessionHTTPOnly   bool
	SessionSameSite   string
}

// Server implements grpcserver.ConnectServer for self-hosted auth.
type Server struct {
	handler           authconnect.AuthServiceHandler
	selfHostedHandler *transport.SelfHostedAuthHandler
	seatLimit         int
}

// Ensure Server implements the ConnectServer interface at compile time.
var _ grpcserver.ConnectServer = (*Server)(nil)

// CreateServer constructs a self-hosted auth server.
func CreateServer(db *sqlx.DB, cfg *Config, seatLimit int) (*Server, error) {
	if db == nil {
		return nil, nil // Auth not configured
	}
	if cfg == nil {
		cfg = &Config{}
	}

	// Convert to internal config
	internalCfg := &InternalConfig{
		Session: SessionConfig{
			Secret:     cfg.SessionSecret,
			CookieName: cfg.SessionCookieName,
			MaxAge:     time.Duration(cfg.SessionMaxAge) * time.Second,
			Secure:     cfg.SessionSecure,
			HTTPOnly:   cfg.SessionHTTPOnly,
			SameSite:   cfg.SessionSameSite,
		},
	}

	// Initialize repositories
	userRepo := repository.NewUserRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	orgRepo := repository.NewOrganizationRepository(db)
	credentialsRepo := repository.NewCredentialsRepository(db)
	invitationRepo := repository.NewInvitationRepository(db)
	magicLinkRepo := repository.NewMagicLinkRepository(db)

	selfHostedHandler := transport.NewSelfHostedAuthHandler(internalCfg, selfHostedSvc, seatLimit)

	logger.Info("auth: server created in SELF-HOSTED mode")

	return &Server{
		handler:           selfHostedHandler,
		selfHostedHandler: selfHostedHandler,
		seatLimit:         seatLimit,
	}, nil
}

// FileDescriptor returns the protobuf file descriptor.
func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return authpb.File_everstack_auth_v1_auth_service_proto
}

// AppName returns the service name.
func (s *Server) AppName() string { return authconnect.AuthServiceName }

// MethodPrefix returns the service prefix for routing.
func (s *Server) MethodPrefix() string { return authconnect.AuthServiceName }

// RegisterHTTPRoutes registers HTTP endpoints for login/register on the given router.
func (s *Server) RegisterHTTPRoutes(router *mux.Router) {
	if s.selfHostedHandler != nil {
		s.selfHostedHandler.RegisterHTTPRoutes(router)
		logger.Info("auth: HTTP routes registered for self-hosted mode")
	}
}
