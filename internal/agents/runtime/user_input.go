package runtime

// UserInputRequest is sent from the ask_user tool handler to the SessionManager.
type UserInputRequest struct {
	InputID    string
	SessionID  string
	TenantID   string
	Question   string
	Options    []string // optional choices presented to the user
	TimeoutSec int
}

// UserInputResponse is sent from the SessionManager back to the ask_user tool handler.
type UserInputResponse struct {
	InputID string
	Text    string
}
