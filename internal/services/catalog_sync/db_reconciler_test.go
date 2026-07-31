package catalog_sync

import (
	"testing"
)

func TestCatalogAdditionMetadataDrivesFreshness(t *testing.T) {
	t.Parallel()

	models := []struct {
		name           string
		addedInVersion string
		isNew          bool
		want           string
	}{
		{name: "latest catalog addition", addedInVersion: "2.4.0", want: "new"},
		{name: "remote addition fallback", isNew: true, want: "new"},
		{name: "existing model", want: "stable"},
	}

	for _, test := range models {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := catalogModelFreshness(test.addedInVersion, test.isNew)
			if got != test.want {
				t.Fatalf("freshness = %q, want %q", got, test.want)
			}
		})
	}
}
