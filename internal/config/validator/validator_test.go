package validator

import (
	"testing"
	"time"
)

func TestValidationStatus(t *testing.T) {
	schemas := map[string]map[string]interface{}{
		"config": {
			"type": "object",
			"properties": map[string]interface{}{
				"grpc": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"server": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"port": map[string]interface{}{
									"type":    "integer",
									"minimum": float64(1),
									"maximum": float64(65535),
								},
								"host": map[string]interface{}{
									"type": "string",
								},
							},
							"required": []interface{}{"port", "host"},
						},
					},
					"required": []interface{}{"server"},
				},
			},
			"required": []interface{}{"grpc"},
		},
	}

	validator := NewConfigValidator(schemas)

	// Test valid configuration
	t.Run("ValidConfig", func(t *testing.T) {
		config := map[string]interface{}{
			"grpc": map[string]interface{}{
				"server": map[string]interface{}{
					"port": 8080,
					"host": "localhost",
				},
			},
		}

		result := validator.ValidateConfig(config)

		if !result.Valid {
			t.Errorf("Expected valid config, got invalid. Errors: %+v", result.Errors)
		}

		if result.Status == nil {
			t.Error("Expected status to be set")
		}

		if result.Status.State != ValidationStateValid {
			t.Errorf("Expected state to be Valid, got %v", result.Status.State)
		}

		if result.Status.ErrorCount != 0 {
			t.Errorf("Expected 0 errors, got %d", result.Status.ErrorCount)
		}

		if len(result.ValidatedSections) != 1 || result.ValidatedSections[0] != "config" {
			t.Errorf("Expected ValidatedSections to be ['config'], got %v", result.ValidatedSections)
		}
	})

	// Test invalid configuration
	t.Run("InvalidConfig", func(t *testing.T) {
		config := map[string]interface{}{
			"grpc": map[string]interface{}{
				"server": map[string]interface{}{
					"port": 99999, // Invalid port > 65535
					// Missing required "host" field
				},
			},
		}

		result := validator.ValidateConfig(config)

		if result.Valid {
			t.Error("Expected invalid config, got valid")
		}

		if result.Status == nil {
			t.Error("Expected status to be set")
		}

		if result.Status.State != ValidationStateInvalid {
			t.Errorf("Expected state to be Invalid, got %v", result.Status.State)
		}

		if result.Status.ErrorCount == 0 {
			t.Error("Expected errors, got none")
		}

		if len(result.Status.FailedSections) == 0 {
			t.Error("Expected failed sections, got none")
		}
	})

	// Test validation status retrieval
	t.Run("ValidationStatusRetrieval", func(t *testing.T) {
		// First validate something
		config := map[string]interface{}{
			"grpc": map[string]interface{}{
				"server": map[string]interface{}{
					"port": 8080,
					"host": "localhost",
				},
			},
		}
		validator.ValidateConfig(config)

		// Get the status
		status := validator.GetValidationStatus()
		if status == nil {
			t.Error("Expected status to be returned")
		}

		if status.State != ValidationStateValid {
			t.Errorf("Expected state to be Valid, got %v", status.State)
		}
	})

	// Test validation history
	t.Run("ValidationHistory", func(t *testing.T) {
		// Validate multiple configs to build history
		configs := []map[string]interface{}{
			{
				"grpc": map[string]interface{}{
					"server": map[string]interface{}{
						"port": 8080,
						"host": "localhost",
					},
				},
			},
			{
				"grpc": map[string]interface{}{
					"server": map[string]interface{}{
						"port": 99999, // Invalid
					},
				},
			},
		}

		for _, config := range configs {
			validator.ValidateConfig(config)
			time.Sleep(time.Millisecond) // Ensure different timestamps
		}

		history := validator.GetValidationHistory(10)
		if len(history) < 2 {
			t.Errorf("Expected at least 2 history entries, got %d", len(history))
		}

		// Most recent should be first
		if history[0].State != ValidationStateInvalid {
			t.Errorf("Expected most recent state to be Invalid, got %v", history[0].State)
		}

		if history[1].State != ValidationStateValid {
			t.Errorf("Expected second most recent state to be Valid, got %v", history[1].State)
		}
	})
}

func TestValidationSeverity(t *testing.T) {
	result := &ValidationResult{
		Valid:    false,
		Errors:   []ValidationError{},
		Warnings: []ValidationWarning{},
	}

	// Test adding errors with different severities
	result.AddErrorWithSeverity("field1", "Critical error", "CRITICAL_ERROR", ValidationSeverityCritical)
	result.AddErrorWithSeverity("field2", "Normal error", "ERROR", ValidationSeverityError)

	if len(result.Errors) != 2 {
		t.Errorf("Expected 2 errors, got %d", len(result.Errors))
	}

	if result.Errors[0].Severity != ValidationSeverityCritical {
		t.Errorf("Expected first error to be Critical, got %v", result.Errors[0].Severity)
	}

	if result.Errors[1].Severity != ValidationSeverityError {
		t.Errorf("Expected second error to be Error, got %v", result.Errors[1].Severity)
	}
}

func TestValidationStateString(t *testing.T) {
	tests := []struct {
		state    ValidationState
		expected string
	}{
		{ValidationStateValid, "VALID"},
		{ValidationStateInvalid, "INVALID"},
		{ValidationStateWarning, "WARNING"},
		{ValidationStatePartial, "PARTIAL"},
		{ValidationStatePending, "PENDING"},
		{ValidationStateError, "ERROR"},
		{ValidationStateUnspecified, "UNSPECIFIED"},
	}

	for _, test := range tests {
		if test.state.String() != test.expected {
			t.Errorf("Expected %s, got %s", test.expected, test.state.String())
		}
	}
}

func TestValidationSeverityString(t *testing.T) {
	tests := []struct {
		severity ValidationSeverity
		expected string
	}{
		{ValidationSeverityInfo, "INFO"},
		{ValidationSeverityWarning, "WARNING"},
		{ValidationSeverityError, "ERROR"},
		{ValidationSeverityCritical, "CRITICAL"},
		{ValidationSeverityUnspecified, "UNSPECIFIED"},
	}

	for _, test := range tests {
		if test.severity.String() != test.expected {
			t.Errorf("Expected %s, got %s", test.expected, test.severity.String())
		}
	}
}