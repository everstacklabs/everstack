package cloudinstances

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

type organizationClaims struct {
	ID   string `json:"organization_id"`
	Slug string `json:"organization_slug"`
}

// readOrganizationClaims decodes an unverified routing hint. The control plane
// verifies the token and organization before returning any instances.
func readOrganizationClaims(token string) (organizationClaims, error) {
	var claims organizationClaims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return claims, errors.New("invalid cloud access token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return organizationClaims{}, errors.New("invalid cloud access token payload")
	}
	if claims.ID == "" {
		return organizationClaims{}, errors.New("cloud access token is missing an organization ID")
	}
	return claims, nil
}
