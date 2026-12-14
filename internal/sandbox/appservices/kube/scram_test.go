package kube

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPostgresVerifierIdentity(t *testing.T) {
	d, _ := testDriver(t)
	r := testResource(appservices.Postgres)
	verifier, err := d.postgresVerifier(r)
	require.NoError(t, err)
	// Independently computed with Python's hashlib.pbkdf2_hmac and hmac.
	// Pin the complete wire format, including the salt and iteration count.
	require.Equal(t, "99580c9d0ffdc4e84d3de3e0495f3114d05f66e8c1be1baf05489de52836fea6",
		fmt.Sprintf("%x", sha256.Sum256([]byte(verifier))))

	// Kubernetes may mutate a submitted Secret. The next inspection must
	// reconstruct its expected bytes independently of that object.
	data, err := d.secretData(r)
	require.NoError(t, err)
	data["scram"][0] ^= 1
	r.VolumeUID = "bound-after-prepare"
	restarted, _ := testDriver(t)
	require.Zero(t, restarted.verifiers.Len())
	for _, driver := range []*Driver{d, restarted} {
		got, err := driver.secretData(r)
		require.NoError(t, err)
		require.True(t, string(got["scram"]) == verifier)
		require.Equal(t, 1, driver.verifiers.Len())
	}

	for _, change := range []func(*appservices.Resource){
		func(other *appservices.Resource) { other.ID = "2ff94e82-8ca8-46f9-a9c5-38106063cb68" },
		func(other *appservices.Resource) { other.Tenant = "another-tenant" },
	} {
		other := r
		change(&other)
		got, err := d.postgresVerifier(other)
		require.NoError(t, err)
		// Compare the salt, even when two fixtures have the same password.
		require.NotEqual(t, strings.Split(verifier, "$")[1], strings.Split(got, "$")[1])
	}
	r.Password = strings.Repeat("a", 64)
	got, err := d.postgresVerifier(r)
	require.NoError(t, err)
	require.False(t, got == verifier, "the cache must bind the password as well as the service")
}

func TestPrepareRejectsLegacyPostgresSecret(t *testing.T) {
	d, client := testDriver(t)
	r := testResource(appservices.Postgres)
	s, err := d.resources(r)
	require.NoError(t, err)
	legacy := s.secret.want.DeepCopy()
	legacy.Data = map[string][]byte{"password": []byte(r.Password)}
	_, err = s.secret.api.Create(t.Context(), legacy, metav1.CreateOptions{})
	require.NoError(t, err)
	client.ClearActions()
	_, err = d.Prepare(t.Context(), r)
	require.Error(t, err)
	require.NotContains(t, err.Error(), r.Password)
	require.Empty(t, mutations(client))
}
