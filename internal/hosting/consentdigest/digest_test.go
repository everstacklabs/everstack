package consentdigest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestV1Golden(t *testing.T) {
	// Pin the original machine field names and order independently of the
	// apps alias, which is shared with the legacy oracle.
	fields := V1Fields{
		Build: "make", Start: "run", Health: "/", Version: "v1", Keep: true,
		Machines: []Machine{{ID: "main", Incarnation: "inc-main"}},
		Minimum:  1, RPM: 20, Services: []string{"db"},
	}
	require.Equal(t, "50c9049399dcd2ce64b7f163c0625d1c89075b9183c02d11050d433ae1ff8bd5", V1(fields))
}

func TestComposeGolden(t *testing.T) {
	recipe := Part{"recipe", strings.Repeat("0", 64)}
	scale := Part{"scale", strings.Repeat("a", 64)}
	for _, tc := range []struct {
		profile Version
		parts   []Part
		want    string
	}{
		{2, nil, "9dc68f136c55f5e100b59942b766d0f2891a6791b33db2a69f077093fa190841"},
		{2, []Part{recipe}, "2e24f4dd7b55f4dbfc6698aeab8826aa3e5d6a6b3562b895f33dc6862394e1d5"},
		{2, []Part{scale, recipe}, "2ac272a0aa545eacdf10f986acd0246c01fb228784d0e95e48456fcc60025507"},
		{3, []Part{recipe, scale}, "b7a8d653cfdb2603886c6a021135a5332fad48c27ea33ebf3713602163c05b85"},
	} {
		before := slices.Clone(tc.parts)
		require.Equal(t, tc.want, Compose(tc.profile, tc.parts))
		require.Equal(t, before, tc.parts)
		slices.Reverse(before)
		require.Equal(t, tc.want, Compose(tc.profile, before))
	}
	for _, v := range []Version{0, 1, 4} {
		require.Empty(t, Compose(v, []Part{recipe}))
	}
	for _, parts := range [][]Part{{recipe, recipe}, {{"", ""}}, {{"recipe", "invalid"}}, {{"recipe", strings.Repeat("z", 64)}}, {{"bad\x00name", scale.Digest}}, {{"scale\n", scale.Digest}}} {
		require.Empty(t, Compose(2, parts))
	}
}

func TestCollectParts(t *testing.T) {
	var p Parts
	in := PartInput{Tenant: "t", Label: "l", Placement: "p", ReleaseID: "r", Spec: []byte("{}")}
	recipe := Part{"recipe", strings.Repeat("1", 64)}
	p.Register("pool", "apps", func(_ context.Context, i PartInput) (Part, bool, error) {
		i.Spec[0] = 'x'
		return Part{}, false, nil
	})
	source := func(_ context.Context, i PartInput) (Part, bool, error) {
		require.Equal(t, in, i)
		require.Equal(t, "{}", string(i.Spec))
		return recipe, true, nil
	}
	p.Register("recipe", "apps", source)
	require.Panics(t, func() { p.Register("recipe", "another", source) })
	parts, err := p.Collect(t.Context(), in)
	require.NoError(t, err)
	require.Equal(t, []Part{recipe}, parts)
	require.Panics(t, func() { p.Register("scale", "ops", source) })
	for _, bad := range []PartSource{source, func(context.Context, PartInput) (Part, bool, error) { return Part{}, false, errors.New("unavailable") }} {
		var failed Parts
		failed.Register("recipe", "apps", source)
		failed.Register("scale", "ops", bad)
		parts, err = failed.Collect(t.Context(), in)
		require.Error(t, err)
		require.Nil(t, parts)
	}
}
