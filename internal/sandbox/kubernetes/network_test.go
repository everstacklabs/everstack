package kubernetes

import (
	"context"
	"fmt"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func newNetworkTestBackend() *KubernetesBackend {
	return &KubernetesBackend{
		clientset: fake.NewSimpleClientset(),
		config: KubernetesConfig{
			Namespace:   "sandboxes",
			LabelPrefix: "everstack.sandbox",
		},
	}
}

func TestFunctionPodUsesInternalIdentityLabels(t *testing.T) {
	backend := newNetworkTestBackend()
	pod := backend.buildPodSpec("fn-function-a-1234", sandbox.InstanceConfig{
		SessionID: "fn-caller-controlled",
		TenantID:  "tenant-a",
	})
	if _, ok := pod.Labels[backend.config.LabelPrefix+"/session-id"]; ok {
		t.Fatalf("function pod labels include caller session: %v", pod.Labels)
	}
	if got := pod.Labels[backend.config.LabelPrefix+"/function-environment"]; got != "true" {
		t.Fatalf("function marker = %q, want true", got)
	}
}

func TestNetworkPolicySelectsBackendIDAndTenant(t *testing.T) {
	backend := newNetworkTestBackend()
	config := sandbox.InstanceConfig{
		SessionID:   "session-a",
		TenantID:    "tenant-a",
		NetworkMode: sandbox.NetworkDeny,
	}
	if err := backend.applyNetworkPolicy(context.Background(), "sbx_session-a", config); err != nil {
		t.Fatalf("apply network policy: %v", err)
	}
	policy := onlyPolicy(t, backend)
	labels := policy.Spec.PodSelector.MatchLabels
	if labels[backend.config.LabelPrefix+"/id"] != "sbx_session-a" {
		t.Fatalf("selector = %v, want backend id", labels)
	}
	if labels[backend.config.LabelPrefix+"/tenant-id"] != "tenant-a" {
		t.Fatalf("selector = %v, want tenant", labels)
	}
	if _, ok := labels[backend.config.LabelPrefix+"/session-id"]; ok {
		t.Fatalf("selector still depends on session label: %v", labels)
	}
	if len(policy.Spec.PolicyTypes) != 1 || policy.Spec.PolicyTypes[0] != networkingv1.PolicyTypeEgress {
		t.Fatalf("policy types = %v, want egress only", policy.Spec.PolicyTypes)
	}
}

func TestFunctionEnvironmentDeniesIngressEvenWhenEgressAllowed(t *testing.T) {
	backend := newNetworkTestBackend()
	config := sandbox.InstanceConfig{TenantID: "tenant-a", NetworkMode: sandbox.NetworkAllow}
	if err := backend.applyNetworkPolicy(context.Background(), "fn-function-a-1234", config); err != nil {
		t.Fatalf("apply network policy: %v", err)
	}
	policy := onlyPolicy(t, backend)
	if len(policy.Spec.PolicyTypes) != 1 || policy.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress {
		t.Fatalf("policy types = %v, want ingress only", policy.Spec.PolicyTypes)
	}
	if policy.Spec.Ingress == nil || len(policy.Spec.Ingress) != 0 {
		t.Fatalf("ingress rules = %v, want explicit deny all", policy.Spec.Ingress)
	}
}

func TestOrdinaryAllowSandboxHasNoNetworkPolicy(t *testing.T) {
	backend := newNetworkTestBackend()
	if err := backend.applyNetworkPolicy(context.Background(), "sbx_session-a", sandbox.InstanceConfig{
		TenantID:    "tenant-a",
		NetworkMode: sandbox.NetworkAllow,
	}); err != nil {
		t.Fatalf("apply network policy: %v", err)
	}
	policies, err := backend.clientset.NetworkingV1().NetworkPolicies(backend.config.Namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list policies: %v", err)
	}
	if len(policies.Items) != 0 {
		t.Fatalf("ordinary allow policies = %v, want none", policies.Items)
	}
}

func TestRestrictedPolicyFailureDeletesPod(t *testing.T) {
	for name, testCase := range map[string]struct {
		id   string
		mode sandbox.NetworkMode
	}{
		"deny":           {id: "sbx_session-a", mode: sandbox.NetworkDeny},
		"whitelist":      {id: "sbx_session-a", mode: sandbox.NetworkWhitelist},
		"function allow": {id: "fn-function-a-1234", mode: sandbox.NetworkAllow},
	} {
		t.Run(name, func(t *testing.T) {
			backend := newNetworkTestBackend()
			podName := podName(testCase.id)
			if _, err := backend.clientset.CoreV1().Pods(backend.config.Namespace).Create(context.Background(), &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: podName, Namespace: backend.config.Namespace},
			}, metav1.CreateOptions{}); err != nil {
				t.Fatalf("create pod: %v", err)
			}
			fakeClient := backend.clientset.(*fake.Clientset)
			fakeClient.PrependReactor("create", "networkpolicies", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, fmt.Errorf("policy API unavailable")
			})

			err := backend.applyRequiredNetworkPolicy(context.Background(), podName, testCase.id, sandbox.InstanceConfig{
				TenantID:    "tenant-a",
				NetworkMode: testCase.mode,
			})
			if err == nil {
				t.Fatal("expected network policy failure")
			}
			_, getErr := backend.clientset.CoreV1().Pods(backend.config.Namespace).Get(context.Background(), podName, metav1.GetOptions{})
			if !k8serrors.IsNotFound(getErr) {
				t.Fatalf("pod get error = %v, want deleted pod", getErr)
			}
		})
	}
}

func onlyPolicy(t *testing.T, backend *KubernetesBackend) networkingv1.NetworkPolicy {
	t.Helper()
	policies, err := backend.clientset.NetworkingV1().NetworkPolicies(backend.config.Namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list policies: %v", err)
	}
	if len(policies.Items) != 1 {
		t.Fatalf("policies = %d, want 1", len(policies.Items))
	}
	return policies.Items[0]
}
