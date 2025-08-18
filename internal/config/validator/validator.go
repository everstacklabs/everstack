package validator

import (
	"fmt"
	"strings"
)

// ValidationResult represents the result of a validation operation
type ValidationResult struct {
	Valid    bool
	Errors   []ValidationError
	Warnings []ValidationWarning
}

// ValidationError represents a validation error
type ValidationError struct {
	Field   string
	Message string
	Code    string
}

// ValidationWarning represents a validation warning
type ValidationWarning struct {
	Field   string
	Message string
	Code    string
}

// ConfigValidator provides validation functionality for configuration
type ConfigValidator struct {
	schemas map[string]map[string]interface{}
}

// NewConfigValidator creates a new configuration validator
func NewConfigValidator(schemas map[string]map[string]interface{}) *ConfigValidator {
	return &ConfigValidator{
		schemas: schemas,
	}
}

// ValidateConfig validates a complete configuration against the main schema
func (v *ConfigValidator) ValidateConfig(config map[string]interface{}) *ValidationResult {
	result := &ValidationResult{
		Valid:    true,
		Errors:   []ValidationError{},
		Warnings: []ValidationWarning{},
	}

	// Get the main config schema
	schema, exists := v.schemas["config"]
	if !exists {
		result.Valid = false
		result.Errors = append(result.Errors, ValidationError{
			Field:   "schema",
			Message: "main configuration schema not found",
			Code:    "SCHEMA_NOT_FOUND",
		})
		return result
	}

	// Validate against the schema
	validationErrors := v.validateAgainstSchema(config, schema, "")
	if len(validationErrors) > 0 {
		result.Valid = false
		result.Errors = append(result.Errors, validationErrors...)
	}

	return result
}

// ValidateModelsConfig validates models configuration against the models schema
func (v *ConfigValidator) ValidateModelsConfig(config map[string]interface{}) *ValidationResult {
	result := &ValidationResult{
		Valid:    true,
		Errors:   []ValidationError{},
		Warnings: []ValidationWarning{},
	}

	// Get the models schema
	schema, exists := v.schemas["models"]
	if !exists {
		result.Valid = false
		result.Errors = append(result.Errors, ValidationError{
			Field:   "schema",
			Message: "models schema not found",
			Code:    "SCHEMA_NOT_FOUND",
		})
		return result
	}

	// Validate against the schema
	validationErrors := v.validateAgainstSchema(config, schema, "")
	if len(validationErrors) > 0 {
		result.Valid = false
		result.Errors = append(result.Errors, validationErrors...)
	}

	return result
}

// ValidateSection validates a specific configuration section against its schema
func (v *ConfigValidator) ValidateSection(section string, config map[string]interface{}) *ValidationResult {
	result := &ValidationResult{
		Valid:    true,
		Errors:   []ValidationError{},
		Warnings: []ValidationWarning{},
	}

	// Get the section schema
	schema, exists := v.schemas[section]
	if !exists {
		result.Valid = false
		result.Errors = append(result.Errors, ValidationError{
			Field:   "schema",
			Message: fmt.Sprintf("%s schema not found", section),
			Code:    "SCHEMA_NOT_FOUND",
		})
		return result
	}

	// Validate against the schema
	validationErrors := v.validateAgainstSchema(config, schema, "")
	if len(validationErrors) > 0 {
		result.Valid = false
		result.Errors = append(result.Errors, validationErrors...)
	}

	return result
}

// validateAgainstSchema performs basic schema validation
func (v *ConfigValidator) validateAgainstSchema(data interface{}, schema map[string]interface{}, path string) []ValidationError {
	var errors []ValidationError

	// Check required fields
	if required, ok := schema["required"].([]interface{}); ok {
		if dataMap, ok := data.(map[string]interface{}); ok {
			for _, req := range required {
				if reqStr, ok := req.(string); ok {
					if _, exists := dataMap[reqStr]; !exists {
						fieldPath := reqStr
						if path != "" {
							fieldPath = path + "." + reqStr
						}
						errors = append(errors, ValidationError{
							Field:   fieldPath,
							Message: fmt.Sprintf("field '%s' is required", reqStr),
							Code:    "MISSING_FIELD",
						})
					}
				}
			}
		}
	}

	// Check type
	if schemaType, ok := schema["type"].(string); ok {
		if !v.validateType(data, schemaType) {
			errors = append(errors, ValidationError{
				Field:   path,
				Message: fmt.Sprintf("expected type '%s', got '%T'", schemaType, data),
				Code:    "INVALID_TYPE",
			})
		}
	}

	// Validate properties for objects
	if properties, ok := schema["properties"].(map[string]interface{}); ok {
		if dataMap, ok := data.(map[string]interface{}); ok {
			for key, value := range dataMap {
				if propSchema, ok := properties[key].(map[string]interface{}); ok {
					fieldPath := key
					if path != "" {
						fieldPath = path + "." + key
					}
					propErrors := v.validateAgainstSchema(value, propSchema, fieldPath)
					errors = append(errors, propErrors...)
				}
			}
		}
	}

	// Validate items for arrays
	if items, ok := schema["items"].(map[string]interface{}); ok {
		if dataArray, ok := data.([]interface{}); ok {
			for i, item := range dataArray {
				fieldPath := fmt.Sprintf("[%d]", i)
				if path != "" {
					fieldPath = path + fieldPath
				}
				itemErrors := v.validateAgainstSchema(item, items, fieldPath)
				errors = append(errors, itemErrors...)
			}
		}
	}

	// Validate minimum/maximum for numbers
	if num, ok := data.(float64); ok {
		if min, ok := schema["minimum"].(float64); ok {
			if num < min {
				errors = append(errors, ValidationError{
					Field:   path,
					Message: fmt.Sprintf("value %f is less than minimum %f", num, min),
					Code:    "BELOW_MINIMUM",
				})
			}
		}
		if max, ok := schema["maximum"].(float64); ok {
			if num > max {
				errors = append(errors, ValidationError{
					Field:   path,
					Message: fmt.Sprintf("value %f is greater than maximum %f", num, max),
					Code:    "ABOVE_MAXIMUM",
				})
			}
		}
	}

	// Validate minimum/maximum for integers
	if num, ok := data.(int); ok {
		if min, ok := schema["minimum"].(int); ok {
			if num < min {
				errors = append(errors, ValidationError{
					Field:   path,
					Message: fmt.Sprintf("value %d is less than minimum %d", num, min),
					Code:    "BELOW_MINIMUM",
				})
			}
		}
		if max, ok := schema["maximum"].(int); ok {
			if num > max {
				errors = append(errors, ValidationError{
					Field:   path,
					Message: fmt.Sprintf("value %d is greater than maximum %d", num, max),
					Code:    "ABOVE_MAXIMUM",
				})
			}
		}
	}

	// Validate enum values
	if enum, ok := schema["enum"].([]interface{}); ok {
		found := false
		for _, enumValue := range enum {
			if data == enumValue {
				found = true
				break
			}
		}
		if !found {
			errors = append(errors, ValidationError{
				Field:   path,
				Message: fmt.Sprintf("value '%v' is not in allowed enum values: %v", data, enum),
				Code:    "INVALID_ENUM",
			})
		}
	}

	return errors
}

// validateType checks if the data matches the expected type
func (v *ConfigValidator) validateType(data interface{}, expectedType string) bool {
	switch expectedType {
	case "object":
		_, ok := data.(map[string]interface{})
		return ok
	case "array":
		_, ok := data.([]interface{})
		return ok
	case "string":
		_, ok := data.(string)
		return ok
	case "number":
		_, ok := data.(float64)
		return ok
	case "integer":
		_, ok := data.(int)
		return ok
	case "boolean":
		_, ok := data.(bool)
		return ok
	case "null":
		return data == nil
	default:
		return true // Unknown type, assume valid
	}
}

// AddError adds an error to the validation result
func (r *ValidationResult) AddError(field, message, code string) {
	r.Valid = false
	r.Errors = append(r.Errors, ValidationError{
		Field:   field,
		Message: message,
		Code:    code,
	})
}

// AddWarning adds a warning to the validation result
func (r *ValidationResult) AddWarning(field, message, code string) {
	r.Warnings = append(r.Warnings, ValidationWarning{
		Field:   field,
		Message: message,
		Code:    code,
	})
}

// GetErrorMessages returns all error messages as a slice of strings
func (r *ValidationResult) GetErrorMessages() []string {
	messages := make([]string, len(r.Errors))
	for i, err := range r.Errors {
		messages[i] = fmt.Sprintf("%s: %s", err.Field, err.Message)
	}
	return messages
}

// GetWarningMessages returns all warning messages as a slice of strings
func (r *ValidationResult) GetWarningMessages() []string {
	messages := make([]string, len(r.Warnings))
	for i, warning := range r.Warnings {
		messages[i] = fmt.Sprintf("%s: %s", warning.Field, warning.Message)
	}
	return messages
}

// String returns a string representation of the validation result
func (r *ValidationResult) String() string {
	var parts []string

	if !r.Valid {
		parts = append(parts, "Validation failed:")
		for _, err := range r.Errors {
			parts = append(parts, fmt.Sprintf("  ERROR: %s: %s", err.Field, err.Message))
		}
	}

	if len(r.Warnings) > 0 {
		parts = append(parts, "Warnings:")
		for _, warning := range r.Warnings {
			parts = append(parts, fmt.Sprintf("  WARNING: %s: %s", warning.Field, warning.Message))
		}
	}

	if len(parts) == 0 {
		return "Validation passed"
	}

	return strings.Join(parts, "\n")
}
