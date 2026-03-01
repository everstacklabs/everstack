package s3

import "testing"

func TestNormalizeBaseEndpoint(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		endpoint string
		bucket   string
		want     string
	}{
		{
			name:     "strips direct bucket suffix",
			endpoint: "https://example.com/my-bucket",
			bucket:   "my-bucket",
			want:     "https://example.com",
		},
		{
			name:     "strips bucket suffix with path prefix",
			endpoint: "https://example.com/storage/my-bucket",
			bucket:   "my-bucket",
			want:     "https://example.com/storage",
		},
		{
			name:     "preserves query string while stripping bucket",
			endpoint: "https://example.com/my-bucket?x=1",
			bucket:   "my-bucket",
			want:     "https://example.com?x=1",
		},
		{
			name:     "does not modify when bucket not in path",
			endpoint: "https://example.com/storage",
			bucket:   "my-bucket",
			want:     "https://example.com/storage",
		},
		{
			name:     "does not modify malformed url",
			endpoint: "://bad-url",
			bucket:   "my-bucket",
			want:     "://bad-url",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := normalizeBaseEndpoint(tt.endpoint, tt.bucket)
			if got != tt.want {
				t.Fatalf("normalizeBaseEndpoint() = %q, want %q", got, tt.want)
			}
		})
	}
}
