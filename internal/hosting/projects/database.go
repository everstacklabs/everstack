package projects

import "context"

// CheckDatabase is called with the refreshed login decision before dialing
// and throughout the lifetime of a protocol tunnel.
func (s *Store) CheckDatabase(ctx context.Context, tenant, id string) error {
	if s == nil {
		return nil
	}
	if s.DB == nil {
		return errAccessUnavailable
	}
	var placed bool
	err := s.DB.GetContext(ctx, &placed, `SELECT EXISTS(
 SELECT 1 FROM hosting_placements h JOIN hosting_environments e
   ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id
 WHERE h.tenant_id=$1 AND h.service_id=$2 AND e.kind='production')`, tenant, id)
	if err != nil {
		return err
	}
	if placed && !Access(ctx, tenant).Production {
		return ErrForbidden
	}
	return nil
}
