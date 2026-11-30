package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

type retiredGeneration struct {
	Manifest  Manifest  `json:"manifest"`
	RetiredAt time.Time `json:"retired_at"`
}

// Failed cleanup never invalidates a successful publication. A missing marker
// conservatively retains data until sandbox deletion. Runtime restore has a
// ten-minute deadline; the retirement grace is a full day.
func (s *ObjectStoreBacked) retireGeneration(ctx context.Context, m *Manifest) error {
	if m == nil || m.Generation == "" || m.Version != 2 {
		return nil
	}
	body, err := json.Marshal(retiredGeneration{*m, time.Now().UTC()})
	if err != nil {
		return err
	}
	_, err = s.store.Put(ctx, s.bucket, sandboxPrefix(m.TenantID, m.SandboxID)+"/retired/"+m.Generation+".json", "application/json", bytesReader(body))
	return err
}

func (s *ObjectStoreBacked) PruneRetiredGenerations(ctx context.Context, tenant, id string, now time.Time) error {
	current, err := s.GetManifest(ctx, tenant, id)
	if err != nil {
		return err
	}
	prefix := sandboxPrefix(tenant, id) + "/retired/"
	objects, err := s.store.List(ctx, s.bucket, prefix)
	if err != nil {
		return err
	}
	count := 0
	for _, object := range objects {
		if count >= 100 {
			break
		}
		count++
		if !strings.HasPrefix(object.Key, prefix) {
			return errors.New("snapshot: foreign retirement marker")
		}
		rc, err := s.getObject(ctx, object.Key)
		if err != nil {
			return err
		}
		raw, readErr := io.ReadAll(io.LimitReader(rc, (1<<20)+1))
		closeErr := rc.Close()
		if err = errors.Join(readErr, closeErr); err != nil {
			return err
		}
		if len(raw) > 1<<20 {
			return errors.New("snapshot: oversized retirement marker")
		}
		var old retiredGeneration
		if err = json.Unmarshal(raw, &old); err != nil {
			return err
		}
		m := old.Manifest
		if err = ValidateManifest(&m, tenant, id); err != nil {
			return err
		}
		if object.Key != prefix+m.Generation+".json" || m.Version != 2 {
			return errors.New("snapshot: invalid retirement marker")
		}
		if m.Generation == current.Generation || old.RetiredAt.IsZero() || now.Sub(old.RetiredAt) < 24*time.Hour {
			continue
		}
		// Even a malformed old manifest must not delete a currently referenced key.
		live := map[string]bool{}
		for _, rec := range current.Streams {
			live[rec.Key] = true
		}
		for _, rec := range m.Streams {
			if !live[rec.Key] {
				if err = s.store.Delete(ctx, s.bucket, rec.Key); err != nil {
					return err
				}
			}
		}
		if err = s.store.Delete(ctx, s.bucket, sandboxPrefix(tenant, id)+"/generations/"+m.Generation+"/manifest.json"); err != nil {
			return err
		}
		if err = s.store.Delete(ctx, s.bucket, object.Key); err != nil {
			return err
		}
	}
	return nil
}

// DiscardUnpublished removes only this capture's private streams after a
// failure. An ambiguous manifest PUT is resolved by reading the current head;
// if that read fails, retain the objects rather than deleting recoverable data.
func (s *ObjectStoreBacked) DiscardUnpublished(ctx context.Context, m *Manifest) error {
	if m == nil {
		return nil
	}
	if err := ValidateManifest(m, m.TenantID, m.SandboxID); err != nil {
		return err
	}
	current, err := s.GetManifest(ctx, m.TenantID, m.SandboxID)
	if err != nil && !errors.Is(err, ErrSnapshotMissing) {
		return err
	}
	if current != nil && current.Generation == m.Generation {
		return nil
	}
	live := map[string]bool{}
	if current != nil {
		for _, rec := range current.Streams {
			live[rec.Key] = true
		}
	}
	for _, rec := range m.Streams {
		if !live[rec.Key] {
			if err := s.store.Delete(ctx, s.bucket, rec.Key); err != nil {
				return err
			}
		}
	}
	return s.store.Delete(ctx, s.bucket, sandboxPrefix(m.TenantID, m.SandboxID)+"/generations/"+m.Generation+"/manifest.json")
}
