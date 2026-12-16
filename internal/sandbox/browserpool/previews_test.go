package browserpool

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

const previewNS = "test-app-previews"

func TestPreviewPodIsDisposableAndOffline(t *testing.T) {
	cfg := testConfig()
	cfg.PreviewNamespace = previewNS
	r := newKubernetesRuntime(cfg, fake.NewSimpleClientset(), nil, false)
	agent := r.browserPod("agent", "tenant", "session", browserSettings{})
	require.NotNil(t, agent.Spec.AutomountServiceAccountToken)
	require.False(t, *agent.Spec.AutomountServiceAccountToken)
	require.NotEmpty(t, agent.Spec.Containers[0].Ports)
	pod := r.previewPod("preview")
	require.Equal(t, previewNS, pod.Namespace)
	require.NotEqual(t, agent.Namespace, pod.Namespace)
	require.Equal(t, map[string]string{previewLabel: "true"}, pod.Labels)
	require.Empty(t, pod.Annotations)
	s := pod.Spec
	require.False(t, *s.AutomountServiceAccountToken)
	require.False(t, *s.EnableServiceLinks)
	require.False(t, s.HostNetwork || s.HostPID || s.HostIPC)
	require.Equal(t, previewNS, s.PriorityClassName)
	require.Equal(t, corev1.RestartPolicyNever, s.RestartPolicy)
	require.EqualValues(t, 45, *s.ActiveDeadlineSeconds)
	require.True(t, *s.SecurityContext.RunAsNonRoot)
	require.Equal(t, corev1.SeccompProfileTypeRuntimeDefault, s.SecurityContext.SeccompProfile.Type)
	require.Len(t, s.Containers, 1)
	c := s.Containers[0]
	require.Equal(t, agent.Spec.Containers[0].Image, c.Image)
	require.Equal(t, []string{"/usr/local/bin/capture-chromium"}, c.Command)
	require.Equal(t, []string{"--hold"}, c.Args)
	require.True(t, validPreviewPod(pod))
	for _, mutate := range []func(*corev1.PodSpec){
		func(s *corev1.PodSpec) { s.Containers[0].Command = []string{"/bin/sleep", "45"} },
		func(s *corev1.PodSpec) { s.Containers[0].Args = nil },
		func(s *corev1.PodSpec) { s.Containers[0].Lifecycle = &corev1.Lifecycle{} },
		func(s *corev1.PodSpec) { s.Containers[0].StartupProbe = &corev1.Probe{} },
		func(s *corev1.PodSpec) { s.Containers[0].LivenessProbe = &corev1.Probe{} },
		func(s *corev1.PodSpec) { s.Containers[0].ReadinessProbe = &corev1.Probe{} },
		func(s *corev1.PodSpec) { s.InitContainers = []corev1.Container{{}} },
		func(s *corev1.PodSpec) { s.EphemeralContainers = []corev1.EphemeralContainer{{}} },
		func(s *corev1.PodSpec) { s.ShareProcessNamespace = ptr.To(true) },
		func(s *corev1.PodSpec) { s.Volumes[1].EmptyDir = nil },
	} {
		changed := pod.DeepCopy()
		mutate(&changed.Spec)
		require.False(t, validPreviewPod(changed))
	}
	require.Empty(t, c.Env)
	require.Empty(t, c.Ports)
	require.Nil(t, c.ReadinessProbe)
	require.False(t, *c.SecurityContext.AllowPrivilegeEscalation)
	require.True(t, *c.SecurityContext.ReadOnlyRootFilesystem)
	require.Equal(t, []corev1.Capability{"ALL"}, c.SecurityContext.Capabilities.Drop)
	require.Equal(t, "1Gi", c.Resources.Limits.Memory().String())
	require.EqualValues(t, 1000, c.Resources.Limits.Cpu().MilliValue())
	require.Equal(t, "512Mi", c.Resources.Requests.Memory().String())
	require.EqualValues(t, 500, c.Resources.Requests.Cpu().MilliValue())
	require.Len(t, s.Volumes, 2)
	for _, v := range s.Volumes {
		require.Equal(t, corev1.StorageMediumMemory, v.EmptyDir.Medium)
		require.Equal(t, "256Mi", v.EmptyDir.SizeLimit.String())
	}
	r.cfg.PreviewSeccompProfile = "everstack/chromium.json"
	require.True(t, r.cfg.validPreviewConfig())
	require.Equal(t, r.cfg.PreviewSeccompProfile, *r.previewPod("local").Spec.SecurityContext.SeccompProfile.LocalhostProfile)
	r.cfg.PreviewSeccompProfile = "../other"
	require.False(t, r.cfg.validPreviewConfig())
	cfg.Namespace = previewNS
	require.False(t, cfg.validPreviewConfig())
}

func TestPreviewRequiresDedicatedPolicyAndCleansFailedLaunch(t *testing.T) {
	cfg := testConfig()
	cfg.PreviewNamespace = previewNS
	client := fake.NewSimpleClientset()
	r := newKubernetesRuntime(cfg, client, nil, false)
	ctx := t.Context()
	_, err := r.launchPreview(ctx)
	require.ErrorIs(t, err, errPreviewUnavailable)
	require.Len(t, client.Actions(), 1)
	require.Equal(t, "networkpolicies", client.Actions()[0].GetResource().Resource)
	deny := &networkv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "deny-all", Namespace: previewNS},
		Spec:       networkv1.NetworkPolicySpec{PolicyTypes: []networkv1.PolicyType{networkv1.PolicyTypeIngress, networkv1.PolicyTypeEgress}},
	}
	policies := client.NetworkingV1().NetworkPolicies(previewNS)
	_, err = policies.Create(ctx, deny, metav1.CreateOptions{})
	require.NoError(t, err)
	require.True(t, r.isolated(ctx))
	extra := deny.DeepCopy()
	extra.Name = "exception"
	extra.Spec.Egress = []networkv1.NetworkPolicyEgressRule{{}}
	_, err = policies.Create(ctx, extra, metav1.CreateOptions{})
	require.NoError(t, err)
	require.False(t, r.isolated(ctx))
	require.NoError(t, policies.Delete(ctx, extra.Name, metav1.DeleteOptions{}))
	client.PrependReactor("create", "pods", func(action ktesting.Action) (bool, runtime.Object, error) {
		pod := action.(ktesting.CreateAction).GetObject().(*corev1.Pod)
		pod.UID = types.UID("failed")
		pod.Status.Phase = corev1.PodFailed
		return false, nil, nil
	})
	_, err = r.launchPreview(ctx)
	require.ErrorIs(t, err, errPreviewUnavailable)
	last := client.Actions()[len(client.Actions())-1].(ktesting.DeleteAction)
	require.Equal(t, previewNS, last.GetNamespace())
	require.Equal(t, types.UID("failed"), *last.GetDeleteOptions().Preconditions.UID)
	pods, err := client.CoreV1().Pods(previewNS).List(ctx, metav1.ListOptions{})
	require.NoError(t, err)
	require.Empty(t, pods.Items)
}

func TestPreviewOrphansAreFencedByLabelAgeNamespaceAndUID(t *testing.T) {
	cfg := testConfig()
	cfg.PreviewNamespace = previewNS
	client := fake.NewSimpleClientset()
	r := newKubernetesRuntime(cfg, client, nil, false)
	ctx, now := t.Context(), time.Now()
	for _, name := range []string{"old", "new", "other", "agent"} {
		pod := r.previewPod(name)
		pod.UID = types.UID(name)
		pod.CreationTimestamp = metav1.NewTime(now.Add(-2 * time.Minute))
		switch name {
		case "new":
			pod.CreationTimestamp = metav1.NewTime(now)
		case "other":
			pod.Labels = nil
		case "agent":
			pod.Namespace = cfg.Namespace
		}
		_, err := client.CoreV1().Pods(pod.Namespace).Create(ctx, pod, metav1.CreateOptions{})
		require.NoError(t, err)
	}
	r.reapPreviews(ctx, now)
	pods, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, pods.Items, 3)
	for _, pod := range pods.Items {
		require.NotEqual(t, "old", pod.Name)
	}
}

type heldPreview struct {
	started chan struct{}
	resume  chan struct{}
}

func (h heldPreview) reapPreviews(context.Context, time.Time) {}
func (h heldPreview) launchPreview(ctx context.Context) (io.ReadWriteCloser, error) {
	close(h.started)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-h.resume:
	}
	// Run a successful capture too when the local test image is available.
	launcher := os.Getenv("EVS_TEST_PREVIEW_LAUNCHER")
	if launcher == "" {
		return nil, errPreviewUnavailable
	}
	cmd := exec.CommandContext(ctx, launcher)
	local, remote := net.Pipe()
	cmd.Stdin, cmd.Stdout = remote, remote
	if err := cmd.Start(); err != nil {
		local.Close()
		remote.Close()
		return nil, err
	}
	go func() {
		defer remote.Close()
		_ = cmd.Wait()
	}()
	return local, nil
}

func TestPGPreviewLeavesAgentQuotaCountsAndUsageIntact(t *testing.T) {
	cfg := testConfig()
	cfg.PreviewNamespace = previewNS
	cfg.MaxPodsTotal = 1
	h := heldPreview{make(chan struct{}), make(chan struct{})}
	agent := newFakeRuntime(fake.NewSimpleClientset())
	p := newPool(cfg, agent, h)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	defer p.Close()
	db := pgscratch.New(t, "previewmeter")
	for _, suffix := range []string{"20260723120000", "20261214021002"} {
		b, err := os.ReadFile("../../database/migrations/sql/postgres/browser_usage_windows_" + suffix + "/up.sql")
		require.NoError(t, err)
		pgscratch.MustExec(t, db, string(b))
	}
	price, err := NewUsagePricing(0.36, 1, 60)
	require.NoError(t, err)
	meter, err := NewPostgresUsageMeter(db, price)
	require.NoError(t, err)
	p.SetUsageRecorder(meter, true)
	var lookups atomic.Int32
	p.SetLimitsResolver(func(context.Context, string) (TenantLimits, error) {
		lookups.Add(1)
		return TenantLimits{MaxConcurrent: 1, MaxSession: time.Hour}, nil
	}, true)
	check := func(active, windows int, cost int64) {
		t.Helper()
		p.mu.Lock()
		count := p.tenantAllocationCountLocked("instance", nil)
		bound := len(p.leases)
		p.mu.Unlock()
		require.Equal(t, active, count)
		require.Equal(t, active, bound)
		var n int
		require.NoError(t, db.Get(&n, "SELECT count(*) FROM browser_usage_windows"))
		require.Equal(t, windows, n)
		require.NoError(t, db.Get(&n, "SELECT count(*) FROM browser_usage_windows WHERE ended_at IS NULL"))
		require.Equal(t, active, n)
		total, err := meter.Totals(ctx, time.Now())
		require.NoError(t, err)
		tenant, err := meter.TotalsForTenant(ctx, "instance", time.Now())
		require.NoError(t, err)
		require.Equal(t, total, tenant)
		require.Equal(t, cost, total.CostMicros)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<!doctype html><h1>Live</h1>")
	}))
	defer server.Close()
	finished := make(chan error, 1)
	go func() {
		shot, _, err := p.CapturePreview(ctx, "https://app-0123456789abcdef0123456789abcdef.preview.test", "/",
			func(ctx context.Context) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
			})
		if err == nil && len(shot) == 0 {
			err = io.ErrUnexpectedEOF
		}
		finished <- err
	}()
	select {
	case <-h.started:
	case err := <-finished:
		t.Fatalf("preview never launched: %v", err)
	case <-ctx.Done():
		t.Fatal("preview launch timed out")
	}
	check(0, 0, 0)
	require.Zero(t, lookups.Load())
	require.Zero(t, agent.provisionCount.Load())
	_, err = p.EnsureBrowser(ctx, "paid", "instance", sandbox.BrowserConfig{Headless: true})
	require.NoError(t, err)
	require.EqualValues(t, 1, lookups.Load())
	check(1, 1, 6000)
	_, err = p.EnsureBrowser(ctx, "extra", "instance", sandbox.BrowserConfig{Headless: true})
	require.Error(t, err)
	close(h.resume)
	err = <-finished
	if os.Getenv("EVS_TEST_PREVIEW_LAUNCHER") != "" {
		require.NoError(t, err)
	} else {
		require.Error(t, err)
	}
	check(1, 1, 6000)
	require.NoError(t, p.Release(ctx, "paid"))
	check(0, 1, 6000)
	require.EqualValues(t, 1, agent.provisionCount.Load())
}
