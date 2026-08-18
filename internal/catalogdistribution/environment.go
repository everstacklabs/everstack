package catalogdistribution

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
)

const requireSignatureEnvironmentVariable = "EVS_CATALOG_REQUIRE_SIGNATURE"

// NewClientFromEnvironment creates a signed distribution client when trust
// anchors are configured. Legacy unsigned mode remains available during the
// staged migration unless signatures are explicitly required.
func NewClientFromEnvironment(baseURL string, httpClient *http.Client) (*Client, error) {
	requireSignature := false
	if value := strings.TrimSpace(os.Getenv(requireSignatureEnvironmentVariable)); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", requireSignatureEnvironmentVariable, err)
		}
		requireSignature = parsed
	}
	publicKeys, err := PublicKeysFromEnvironment()
	if err != nil {
		return nil, err
	}
	if len(publicKeys) == 0 {
		if requireSignature {
			return nil, fmt.Errorf("%s is true but no catalog public key is configured", requireSignatureEnvironmentVariable)
		}
		return nil, nil
	}
	return NewClient(ClientConfig{
		BaseURL:    baseURL,
		Channel:    ChannelFromEnvironment(),
		PublicKeys: publicKeys,
		HTTPClient: httpClient,
	})
}
