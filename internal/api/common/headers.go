package common

// HTTP header constants shared across the application
const (
	// Authorization is the HTTP Authorization header
	Authorization = "authorization"

	// Other common headers can be moved here as needed
	Accept             = "accept"
	AcceptLanguage     = "accept-language"
	AcceptEncoding     = "accept-encoding"
	AcceptCharset      = "accept-charset"
	AcceptDatetime     = "accept-datetime"
	CacheControl       = "cache-control"
	ContentType        = "content-type"
	ContentLength      = "content-length"
	ContentLocation    = "content-location"
	Expires            = "expires"
	ForwardedFor       = "x-forwarded-for"
	ForwardedProto     = "x-forwarded-proto"
	ForwardedHost      = "x-forwarded-host"
	ForwardedServer    = "x-forwarded-server"
	EverstackForwarded = "x-everstack-forwarded"
	ForwardedVia       = "x-forwarded-via"
	ForwardedBy        = "x-forwarded-by"
	ForwardedByReason  = "x-forwarded-by-reason"
	SetCookie          = "set-cookie"
	SecFetchSite       = "sec-fetch-site"

	// Additional headers used by CORS and other components
	Origin         = "origin"
	Location       = "location"
	Referer        = "referer"
	UserAgent      = "user-agent"
	XUserAgent     = "x-user-agent"
	XGrpcWeb       = "x-grpc-web"
	XRequestedWith = "x-requested-with"
	XRequestID     = "x-request-id"
	XCorrelationID = "x-correlation-id"
	XSessionID     = "x-session-id"
	XThreadID      = "x-thread-id"
	XOrgID         = "x-org-id"
	XUserID        = "x-user-id"
	XRealIP        = "x-real-ip"
	SameOrigin     = "same-origin"

	// Everstack specific headers
	EverstackApiKey          = "x-mf-api-key"
	EverstackOrgId           = "x-mf-org-id"
	EverstackFallbackUsed    = "x-mf-fallback-used"
	EverstackRequestedModel  = "x-mf-requested-model"
	EverstackActualModel     = "x-mf-actual-model"
	EverstackFallbackReason  = "x-mf-fallback-reason"
	EverstackFallbackAttempt = "x-mf-fallback-attempt"
	EverstackUserID          = "x-mf-user-id"
	EverstackSessionID       = "x-mf-session-id"
	EverstackThreadID        = "x-mf-thread-id"
	EverstackTenantID        = "x-mf-tenant-id"
	EverstackAPIKeyHash      = "x-mf-api-key-hash"
	EverstackAPIKey          = "x-mf-api-key"
	EverstackOrgID           = "x-mf-org-id"
	EverstackMode            = "x-mf-mode"
)
