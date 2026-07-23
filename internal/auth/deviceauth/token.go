package deviceauth

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/hkdf"
)

const (
	TokenAudience = "everstack-cli-token"
	TokenIssuer   = "everstack"
)

var ErrInvalidSigningKey = errors.New("device token signing key must be at least 32 bytes")

type Identity struct {
	UserID           string
	Email            string
	OrganizationID   string
	OrganizationSlug string
	ClientID         string
}

type tokenClaims struct {
	Email            string `json:"email"`
	OrganizationID   string `json:"organization_id"`
	OrganizationSlug string `json:"organization_slug"`
	ClientID         string `json:"client_id"`
	jwt.RegisteredClaims
}

type TokenManager struct {
	key []byte
	ttl time.Duration
	now func() time.Time
}

func NewTokenManager(masterKey []byte, ttl time.Duration) (*TokenManager, error) {
	if len(masterKey) < 32 {
		return nil, ErrInvalidSigningKey
	}
	if ttl <= 0 {
		return nil, errors.New("device token TTL must be positive")
	}
	return &TokenManager{
		key: deriveTokenKey(masterKey),
		ttl: ttl,
		now: time.Now,
	}, nil
}

func (m *TokenManager) Issue(identity Identity) (string, error) {
	if identity.UserID == "" || identity.OrganizationID == "" {
		return "", errors.New("device token identity requires user and organization IDs")
	}
	now := m.now().UTC()
	claims := tokenClaims{
		Email:            identity.Email,
		OrganizationID:   identity.OrganizationID,
		OrganizationSlug: identity.OrganizationSlug,
		ClientID:         identity.ClientID,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    TokenIssuer,
			Subject:   identity.UserID,
			Audience:  jwt.ClaimStrings{TokenAudience},
			ExpiresAt: jwt.NewNumericDate(now.Add(m.ttl)),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ID:        uuid.NewString(),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(m.key)
}

func (m *TokenManager) Verify(tokenString string) (*Identity, error) {
	claims := &tokenClaims{}
	token, err := jwt.ParseWithClaims(
		tokenString,
		claims,
		func(token *jwt.Token) (any, error) {
			if token.Method != jwt.SigningMethodHS256 {
				return nil, fmt.Errorf("unexpected signing method %q", token.Method.Alg())
			}
			return m.key, nil
		},
		jwt.WithAudience(TokenAudience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(30*time.Second),
		jwt.WithTimeFunc(m.now),
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	)
	if err != nil {
		return nil, fmt.Errorf("verify device token: %w", err)
	}
	if claims.Issuer != "" && claims.Issuer != TokenIssuer {
		return nil, errors.New("verify device token: invalid issuer")
	}
	if !token.Valid || claims.Subject == "" || claims.OrganizationID == "" {
		return nil, errors.New("verify device token: required claims are missing")
	}
	return &Identity{
		UserID:           claims.Subject,
		Email:            claims.Email,
		OrganizationID:   claims.OrganizationID,
		OrganizationSlug: claims.OrganizationSlug,
		ClientID:         claims.ClientID,
	}, nil
}

func deriveTokenKey(masterKey []byte) []byte {
	reader := hkdf.New(sha256.New, masterKey, nil, []byte("everstack-m2m-cli-token"))
	derivedKey := make([]byte, 32)
	if _, err := io.ReadFull(reader, derivedKey); err != nil {
		panic(fmt.Sprintf("derive device token key: %v", err))
	}
	return derivedKey
}
