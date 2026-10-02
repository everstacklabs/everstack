package types

// EmailType represents the type of email to send
type EmailType string

const (
	EmailTypeInvitation       EmailType = "invitation"
	EmailTypeWelcome          EmailType = "welcome"
	EmailTypePaymentSuccess   EmailType = "payment_success"
	EmailTypePaymentFailed    EmailType = "payment_failed"
	EmailTypeUsageWarning     EmailType = "usage_warning"
	EmailTypeUsageExceeded    EmailType = "usage_exceeded"
	EmailTypeCreditLowBalance EmailType = "credit_low_balance"
	// Instance-limit flow (docs/design/instance-over-limit.md): over the
	// plan's instance limit (T0), reminder two days before enforcement, and
	// the enforcement notice naming what was paused.
	EmailTypeInstanceOverLimit         EmailType = "instance_over_limit"
	EmailTypeInstanceOverLimitReminder EmailType = "instance_over_limit_reminder"
	EmailTypeInstancesPaused           EmailType = "instances_paused"
	EmailTypeSubscriptionStarted       EmailType = "subscription_started"
	EmailTypeSubscriptionChanged       EmailType = "subscription_changed"
	EmailTypeCreditPurchased           EmailType = "credit_purchased"
	EmailTypeCreditReversed            EmailType = "credit_reversed"
	EmailTypeMagicLink                 EmailType = "magic_link"
	EmailTypePasswordReset             EmailType = "password_reset"
	EmailTypeEmailVerification         EmailType = "email_verification"
)
