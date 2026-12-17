package cli

// Stable process exit codes documented for scripts and AI agents.
const (
	ExitOK       = 0 // Success.
	ExitError    = 1 // Network, upstream HTTP, or runtime error.
	ExitUsage    = 2 // Invalid flags, missing required arguments, or invalid input.
	ExitNotFound = 3 // Requested location was not found (HTTP 404).
)

// ErrorDetail is the structured stderr error payload emitted in JSON mode.
type ErrorDetail struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

// ErrorEnvelope wraps ErrorDetail for machine-readable stderr output.
type ErrorEnvelope struct {
	Error ErrorDetail `json:"error"`
}
