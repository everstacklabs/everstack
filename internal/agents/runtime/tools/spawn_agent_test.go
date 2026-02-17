package tools

import "testing"

func TestParseApprovedArg(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   interface{}
		want bool
	}{
		{name: "bool true", in: true, want: true},
		{name: "bool false", in: false, want: false},
		{name: "string true", in: "true", want: true},
		{name: "string yes", in: "yes", want: true},
		{name: "string approved", in: "approved", want: true},
		{name: "string no", in: "no", want: false},
		{name: "number one", in: float64(1), want: true},
		{name: "number zero", in: float64(0), want: false},
		{name: "nil", in: nil, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseApprovedArg(tt.in)
			if got != tt.want {
				t.Fatalf("parseApprovedArg(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestHasExplicitDelegationApproval(t *testing.T) {
	t.Parallel()

	tests := []struct {
		text string
		want bool
	}{
		{text: "Yes, run the research", want: true},
		{text: "I confirm", want: true},
		{text: "approved, go ahead", want: true},
		{text: "no, do not run it", want: false},
		{text: "don't proceed", want: false},
		{text: "maybe later", want: false},
		{text: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			got := hasExplicitDelegationApproval(tt.text)
			if got != tt.want {
				t.Fatalf("hasExplicitDelegationApproval(%q) = %v, want %v", tt.text, got, tt.want)
			}
		})
	}
}
