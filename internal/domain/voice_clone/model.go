package voice_clone

import (
	"context"
	"time"
)

// VoiceCloneProfile represents a cloned voice profile created from reference audio.
type VoiceCloneProfile struct {
	ID                           string
	OrgID                        string
	Name                         string
	Description                  string
	ReferenceAudioObjectID       string
	ReferenceAudioDurationSeconds float64
	ReferenceText                string
	Provider                     string
	Model                        string
	ProviderVoiceID              string
	Metadata                     map[string]interface{}
	CreatedBy                    string
	CreatedAt                    time.Time
	UpdatedAt                    time.Time
	DeletedAt                    *time.Time
}

// Repository defines the interface for managing voice clone profiles.
type Repository interface {
	// Create creates a new voice clone profile.
	Create(ctx context.Context, profile *VoiceCloneProfile) error

	// GetByID retrieves a voice clone profile by ID.
	GetByID(ctx context.Context, id string) (*VoiceCloneProfile, error)

	// ListByOrg returns all voice clone profiles for an organization.
	ListByOrg(ctx context.Context, orgID string) ([]*VoiceCloneProfile, error)

	// Update updates a voice clone profile's mutable fields.
	Update(ctx context.Context, profile *VoiceCloneProfile) error

	// Delete soft-deletes a voice clone profile by ID.
	Delete(ctx context.Context, id string) error
}
