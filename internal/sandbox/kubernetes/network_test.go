package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	if len(policy.Spec.PolicyTypes) != 2 || policy.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress || policy.Spec.PolicyTypes[1] != networkingv1.PolicyTypeEgress {
		t.Fatalf("policy types = %v, want ingress and egress", policy.Spec.PolicyTypes)
	}
	if policy.Spec.Ingress == nil || len(policy.Spec.Ingress) != 0 {
		t.Fatalf("ingress rules = %v, want explicit deny all", policy.Spec.Ingress)
	}
	if len(policy.Spec.Egress) != 2 {
		t.Fatalf("egress rules = %v, want DNS and public-address rules", policy.Spec.Egress)
	}
	if len(policy.Spec.Egress[0].Ports) != 2 {
		t.Fatalf("DNS ports = %v, want UDP and TCP 53", policy.Spec.Egress[0].Ports)
	}
	publicPeers := policy.Spec.Egress[1].To
	if len(publicPeers) != 2 || publicPeers[0].IPBlock == nil || publicPeers[1].IPBlock == nil {
		t.Fatalf("public peers = %v, want IPv4 and IPv6 ipBlocks", publicPeers)
	}
	if publicPeers[0].IPBlock.CIDR != "0.0.0.0/0" || publicPeers[1].IPBlock.CIDR != "::/0" {
		t.Fatalf("public peers = %v, want default routes", publicPeers)
	}
	for _, want := range []string{"10.0.0.0/8", "169.254.0.0/16", "127.0.0.0/8"} {
		if !slices.Contains(publicPeers[0].IPBlock.Except, want) {
			t.Fatalf("IPv4 exceptions = %v, missing %s", publicPeers[0].IPBlock.Except, want)
		}
	}
	for _, want := range []string{"fc00::/7", "fe80::/10", "::1/128"} {
		if !slices.Contains(publicPeers[1].IPBlock.Except, want) {
			t.Fatalf("IPv6 exceptions = %v, missing %s", publicPeers[1].IPBlock.Except, want)
		}
	}
}

func TestFunctionWhitelistAcceptsOnlyPublicIPRanges(t *testing.T) {
	backend := newNetworkTestBackend()
	err := backend.applyNetworkPolicy(context.Background(), "fn-function-a-1234", sandbox.InstanceConfig{
		TenantID: "tenant-a", NetworkMode: sandbox.NetworkWhitelist,
		AllowedHosts: []string{"8.8.8.8", "1.1.1.0/24", "2606:4700:4700::1111"},
	})
	if err != nil {
		t.Fatalf("apply network policy: %v", err)
	}
	policy := onlyPolicy(t, backend)
	if len(policy.Spec.Egress) != 2 || len(policy.Spec.Egress[1].To) != 3 {
		t.Fatalf("egress rules = %v, want DNS plus three IP peers", policy.Spec.Egress)
	}
	got := []string{
		policy.Spec.Egress[1].To[0].IPBlock.CIDR,
		policy.Spec.Egress[1].To[1].IPBlock.CIDR,
		policy.Spec.Egress[1].To[2].IPBlock.CIDR,
	}
	want := []string{"8.8.8.8/32", "1.1.1.0/24", "2606:4700:4700::1111/128"}
	if !slices.Equal(got, want) {
		t.Fatalf("whitelist peers = %v, want %v", got, want)
	}
}

func TestFunctionWhitelistRejectsHostnamesAndRestrictedRanges(t *testing.T) {
	for name, host := range map[string]string{
		"hostname": "example.com",
		"private":  "10.0.0.0/8",
		"metadata": "169.254.169.254",
		"wide":     "0.0.0.0/0",
	} {
		t.Run(name, func(t *testing.T) {
			backend := newNetworkTestBackend()
			err := backend.applyNetworkPolicy(context.Background(), "fn-function-a-1234", sandbox.InstanceConfig{
				TenantID: "tenant-a", NetworkMode: sandbox.NetworkWhitelist, AllowedHosts: []string{host},
			})
			var setupErr *sandbox.FunctionEnvironmentSetupError
			if !errors.As(err, &setupErr) {
				t.Fatalf("error = %v, want FunctionEnvironmentSetupError", err)
			}
			policies, listErr := backend.clientset.NetworkingV1().NetworkPolicies(backend.config.Namespace).List(context.Background(), metav1.ListOptions{})
			if listErr != nil || len(policies.Items) != 0 {
				t.Fatalf("policies = %v, err = %v, want none", policies.Items, listErr)
			}
		})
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
