package kube

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// Run only against a disposable local k3s cluster. Never use the ambient
// kubeconfig. This exercises API defaulting, the real StatefulSet controller,
// storage binding and the cleanup sequence that client-go's fake omits.
func TestLocalClusterLifecycle(t *testing.T) {
	path := os.Getenv("EVS_TEST_APP_SERVICE_KUBECONFIG")
	if path == "" {
		t.Skip("requires an explicit disposable k3s kubeconfig")
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", path)
	require.NoError(t, err)
	u, err := url.Parse(cfg.Host)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	require.Equal(t, "https", u.Scheme)
	cfg.QPS, cfg.Burst = 35, 50
	client, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	t.Cleanup(cancel)
	ns, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		GenerateName: "evs-db-qual-", Labels: map[string]string{"pod-security.kubernetes.io/enforce": "restricted"}}}, metav1.CreateOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		require.NoError(t, client.CoreV1().Namespaces().Delete(ctx, ns.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &ns.UID}}))
	})
	config := testConfig()
	config.Namespace = ns.Name
	config.StorageClass = "local-path"
	config.StorageGiB = 1
	d, err := New(client, config)
	require.NoError(t, err)
	t.Log("disposable database namespace", ns.Name)
	for _, kind := range []string{appservices.Postgres, appservices.Redis} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r := testResource(kind)
			r.ID = uuid.NewString()
			drive := func(op func(context.Context, appservices.Resource) (bool, error)) {
				t.Helper()
				for {
					ok, err := op(ctx, r)
					require.NoError(t, err)
					if ok {
						return
					}
					select {
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					case <-time.After(2 * time.Second):
					}
				}
			}
			prepare(t, d, &r)
			drive(d.Ensure)
			state, err := d.inspect(ctx, r)
			require.NoError(t, err)
			claim := state.claim.live.UID
			require.NotEmpty(t, claim)
			drive(d.Suspend)
			drive(d.Ensure)
			state, err = d.inspect(ctx, r)
			require.NoError(t, err)
			require.Equal(t, claim, state.claim.live.UID)
			drive(d.Delete)
			drive(d.Delete)
		})
	}
}
