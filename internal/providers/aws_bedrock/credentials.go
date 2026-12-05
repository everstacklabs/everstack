package aws_bedrock

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go/auth/bearer"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

type iamCredential struct {
	ID         string `json:"access_key_id"`
	Secret     string `json:"secret_access_key"`
	Session    string `json:"session_token"`
	RoleARN    string `json:"role_arn"`
	ExternalID string `json:"external_id"`
}

func (key iamCredential) provider(cfg aws.Config) aws.CredentialsProvider {
	source := credentials.NewStaticCredentialsProvider(key.ID, key.Secret, key.Session)
	if key.RoleARN == "" {
		return source
	}
	// STS always signs with this configuration's source credential. Each
	// Bedrock client owns its refresh cache, including concurrent refreshes.
	cfg.Credentials = source
	role := stscreds.NewAssumeRoleProvider(sts.NewFromConfig(cfg), key.RoleARN, func(o *stscreds.AssumeRoleOptions) {
		o.RoleSessionName = "everstack-bedrock"
		if key.ExternalID != "" {
			o.ExternalID = aws.String(key.ExternalID)
		}
	})
	return aws.NewCredentialsCache(role, func(o *aws.CredentialsCacheOptions) { o.ExpiryWindow = time.Minute })
}

func credentialOptions(raw string, cfg aws.Config) (func(*bedrockruntime.Options), error) {
	if strings.HasPrefix(raw, "{") {
		var key iamCredential
		if err := json.Unmarshal([]byte(raw), &key); err != nil || key.ID == "" || key.Secret == "" {
			return nil, &gw.ProviderConfigError{Provider: "aws-bedrock", Message: "Bedrock IAM credentials require access_key_id and secret_access_key"}
		}
		if key.ExternalID != "" && key.RoleARN == "" {
			return nil, &gw.ProviderConfigError{Provider: "aws-bedrock", Message: "Bedrock external_id requires a role_arn"}
		}
		identity := key.provider(cfg)
		return func(o *bedrockruntime.Options) {
			o.Credentials = identity
			o.BearerAuthTokenProvider = nil
			o.AuthSchemePreference = []string{"sigv4"}
		}, nil
	}
	if raw == "" {
		return nil, &gw.ProviderConfigError{Provider: "aws-bedrock", Message: "empty Bedrock credential"}
	}
	if err := gw.ValidateAPIKeyFormat("aws-bedrock", raw); err != nil {
		return nil, err
	}
	return func(o *bedrockruntime.Options) {
		o.Credentials = nil
		o.BearerAuthTokenProvider = bearer.StaticTokenProvider{Token: bearer.Token{Value: raw}}
		o.AuthSchemePreference = []string{"httpBearerAuth"}
	}, nil
}
