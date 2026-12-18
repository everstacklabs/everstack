package database

import "testing"

func TestReviewGradeTypes(t *testing.T) {
	low, high := 0.0, 1.0
	tests := []struct {
		name   string
		rubric gradeDefinition
		value  any
		accept bool
	}{
		{"false", gradeDefinition{OutputType: "boolean"}, false, true},
		{"boolean string", gradeDefinition{OutputType: "boolean"}, "false", false},
		{"numeric zero", gradeDefinition{OutputType: "numeric", Min: &low, Max: &high}, 0.0, true},
		{"outside range", gradeDefinition{OutputType: "numeric", Min: &low, Max: &high}, 2.0, false},
		{"configured category", gradeDefinition{OutputType: "categorical", Categories: []byte(`{"0":"Helpful"}`)}, "Helpful", true},
		{"not configured", gradeDefinition{OutputType: "categorical", Categories: []byte(`{"0":"Helpful"}`)}, "Harmful", false},
		{"legacy category", gradeDefinition{OutputType: "categorical"}, "Helpful", true},
		{"valid choice", gradeDefinition{OutputType: "choice", Choices: []byte(`[{"choice":"No","score":0}]`)}, "No", true},
		{"unknown choice", gradeDefinition{OutputType: "choice", Choices: []byte(`[{"choice":"No","score":0}]`)}, "Sure", false},
		{"invalid choices", gradeDefinition{OutputType: "choice", Choices: []byte(`{}`)}, "No", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.rubric.accepts(tc.value) != tc.accept {
				t.Fatalf("unexpected result for %#v", tc.value)
			}
		})
	}
}
