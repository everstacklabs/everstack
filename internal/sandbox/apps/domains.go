package apps

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

type DNSResolver interface {
	LookupTXT(context.Context, string) ([]string, error)
	LookupCNAME(context.Context, string) (string, error)
}

var domainLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var ErrDNS = errors.New("DNS not verified. Check the TXT record and CNAME, then retry")
var ErrDomain = errors.New("use an available, fully qualified custom hostname")

func (s *Service) customHost(host string) bool {
	if !strings.Contains(host, ".") || len(host) > 240 || net.ParseIP(host) != nil {
		return false
	}
	for _, reserved := range []string{s.Domain.BaseDomain, "evs.run", "everstack.ai", "localhost", "local", "internal"} {
		if host == reserved || strings.HasSuffix(host, "."+reserved) {
			return false
		}
	}
	for _, p := range strings.Split(host, ".") {
		if !domainLabel.MatchString(p) {
			return false
		}
	}
	return true
}

func (s *Service) verifyDomain(parent context.Context, host, label string) bool {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	resolver := s.DNS
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	records, err := resolver.LookupTXT(ctx, "_everstack."+host+".")
	if err != nil {
		return false
	}
	for _, value := range records {
		if value == "everstack="+label {
			target, err := resolver.LookupCNAME(ctx, host+".")
			return err == nil && strings.EqualFold(strings.TrimSuffix(target, "."), label+"."+s.Domain.BaseDomain)
		}
	}
	return false
}

func (s *Service) setDomain(ctx context.Context, tenant, id, host string) (Deployment, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	d, err := s.Status(ctx, tenant, id)
	if err != nil {
		return Deployment{}, err
	}
	if d.Worker {
		return Deployment{}, ErrWorker
	}
	if host != "" {
		if !d.Published {
			return Deployment{}, ErrUnavailable
		}
		if !s.customHost(host) {
			return Deployment{}, ErrDomain
		}
		if !s.verifyDomain(ctx, host, d.Label) {
			return Deployment{}, ErrDNS
		}
	}
	err = s.writeOrigin(ctx, tenant, id, nil, func(db sqlx.ExtContext) error {
		result, err := db.ExecContext(ctx, `UPDATE sandbox_apps a SET custom_domain=NULLIF($1,''),verified_until=CASE WHEN $1<>'' THEN now()+interval '24 hours' END
 FROM sandbox_instances s WHERE a.tenant_id=$2 AND a.label=$3 AND a.revision=$4 AND a.sandbox_id=$5 AND `+sameApp, host, tenant, d.Label, d.Revision, id)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return ErrChanged
		}
		return nil
	})
	if err != nil {
		var dbErr *pgconn.PgError
		if errors.As(err, &dbErr) && dbErr.Code == "23505" {
			return Deployment{}, ErrDomain
		}
		return Deployment{}, err
	}
	return s.Status(ctx, tenant, id)
}

func (s *Service) renew(ctx context.Context) {
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		var due []struct{ Label, Host string }
		if err := s.DB.SelectContext(ctx, &due, `SELECT label,custom_domain AS host FROM sandbox_apps a WHERE `+httpOrigin+` AND ($1::text='' OR tenant_id=$1) AND custom_domain IS NOT NULL AND published AND verified_until<now()+interval '12 hours' ORDER BY random() LIMIT 25`, s.CanaryTenant); err != nil {
			logError("domain lookup", err)
			continue
		}
		for _, row := range due {
			if !s.verifyDomain(ctx, row.Host, row.Label) {
				continue
			}
			if _, err := s.DB.ExecContext(ctx, `UPDATE sandbox_apps SET verified_until=now()+interval '24 hours' WHERE label=$1 AND custom_domain=$2 AND published`, row.Label, row.Host); err != nil {
				logError("domain renewal", err)
			}
		}
	}
}
