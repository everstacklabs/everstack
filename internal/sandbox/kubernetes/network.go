package kubernetes

import (
	"context"
	"fmt"
	"net/netip"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// applyNetworkPolicy creates the egress policy requested by the sandbox and
// denies ingress to internal function environments.
func (b *KubernetesBackend) applyNetworkPolicy(ctx context.Context, id string, config sandbox.InstanceConfig) error {
	functionEnvironment := sandbox.IsFunctionEnvironmentID(id)
	if config.NetworkMode == sandbox.NetworkAllow && !functionEnvironment {
		return nil
	}

	prefix := b.config.LabelPrefix
	selector := map[string]string{prefix + "/id": id}
	if config.TenantID != "" {
		selector[prefix+"/tenant-id"] = config.TenantID
	}
	policy := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      podName(id) + "-network",
			Namespace: b.config.Namespace,
			Labels: map[string]string{
				prefix + "/id":         id,
				prefix + "/managed-by": "everstack",
			},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: selector},
		},
	}

	if functionEnvironment {
		policy.Spec.PolicyTypes = append(policy.Spec.PolicyTypes, networkingv1.PolicyTypeIngress)
		policy.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{}
	}

	switch config.NetworkMode {
	case sandbox.NetworkAllow:
		if functionEnvironment {
			policy.Spec.PolicyTypes = append(policy.Spec.PolicyTypes, networkingv1.PolicyTypeEgress)
			policy.Spec.Egress = functionAllowEgressRules()
		}
	case sandbox.NetworkWhitelist:
		policy.Spec.PolicyTypes = append(policy.Spec.PolicyTypes, networkingv1.PolicyTypeEgress)
		if functionEnvironment {
			rules, err := functionWhitelistEgressRules(config.AllowedHosts)
			if err != nil {
				return err
			}
			policy.Spec.Egress = rules
		} else {
			policy.Spec.Egress = b.whitelistEgressRules(id, config.AllowedHosts)
		}
	case sandbox.NetworkDeny:
		policy.Spec.PolicyTypes = append(policy.Spec.PolicyTypes, networkingv1.PolicyTypeEgress)
		policy.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{}
	default:
		policy.Spec.PolicyTypes = append(policy.Spec.PolicyTypes, networkingv1.PolicyTypeEgress)
		policy.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{}
	}

	_, err := b.clientset.NetworkingV1().NetworkPolicies(b.config.Namespace).Create(ctx, policy, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("failed to create sandbox NetworkPolicy: %w", err)
	}

	logger.WithFields("sandbox_id", id, "policy", policy.Name, "function_environment", functionEnvironment).
		Debug("k8s_sandbox: NetworkPolicy created")
	return nil
}

func (b *KubernetesBackend) whitelistEgressRules(id string, allowedHosts []string) []networkingv1.NetworkPolicyEgressRule {
	if len(allowedHosts) == 0 {
		logger.WithFields("sandbox_id", id).
			Warn("k8s_sandbox: whitelist mode with no allowed hosts; applying deny policy")
		return []networkingv1.NetworkPolicyEgressRule{}
	}

	rules := []networkingv1.NetworkPolicyEgressRule{dnsEgressRule()}

	var peers []networkingv1.NetworkPolicyPeer
	for _, host := range allowedHosts {
		if isCIDR(host) {
			peers = append(peers, networkingv1.NetworkPolicyPeer{
				IPBlock: &networkingv1.IPBlock{CIDR: host},
			})
		} else {
			logger.WithFields("sandbox_id", id, "host", host).
				Warn("k8s_sandbox: hostname-based whitelist not supported in NetworkPolicy, skipping")
		}
	}
	if len(peers) > 0 {
		rules = append(rules, networkingv1.NetworkPolicyEgressRule{To: peers})
	}
	return rules
}

func functionAllowEgressRules() []networkingv1.NetworkPolicyEgressRule {
	v4Except, v6Except := functionNetworkExceptions()
	return []networkingv1.NetworkPolicyEgressRule{
		dnsEgressRule(),
		{To: []networkingv1.NetworkPolicyPeer{
			{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: v4Except}},
			{IPBlock: &networkingv1.IPBlock{CIDR: "::/0", Except: v6Except}},
		}},
	}
}

func functionWhitelistEgressRules(allowedHosts []string) ([]networkingv1.NetworkPolicyEgressRule, error) {
	if len(allowedHosts) == 0 {
		return []networkingv1.NetworkPolicyEgressRule{}, nil
	}
	peers := make([]networkingv1.NetworkPolicyPeer, 0, len(allowedHosts))
	for _, host := range allowedHosts {
		prefix, err := functionNetworkPrefix(host)
		if err != nil {
			return nil, err
		}
		peers = append(peers, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: prefix}})
	}
	return []networkingv1.NetworkPolicyEgressRule{dnsEgressRule(), {To: peers}}, nil
}

func functionNetworkPrefix(host string) (string, error) {
	if sandbox.IsRestrictedFunctionNetworkTarget(host) {
		return "", &sandbox.FunctionEnvironmentSetupError{Message: "Private or special IP ranges are not supported for function allowlists on this gateway."}
	}
	if prefix, err := netip.ParsePrefix(host); err == nil {
		return prefix.Masked().String(), nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return netip.PrefixFrom(addr, addr.BitLen()).String(), nil
	}
	return "", &sandbox.FunctionEnvironmentSetupError{Message: "Hostname allowlists are not supported on this gateway. Use IP ranges."}
}

func functionNetworkExceptions() ([]string, []string) {
	var v4, v6 []string
	for _, cidr := range sandbox.FunctionEnvironmentRestrictedCIDRs() {
		prefix := netip.MustParsePrefix(cidr)
		if prefix.Addr().Is4() {
			v4 = append(v4, cidr)
		} else {
			v6 = append(v6, cidr)
		}
	}
	return v4, v6
}

func dnsEgressRule() networkingv1.NetworkPolicyEgressRule {
	dnsPort := intstr.FromInt32(53)
	udpProto := corev1.ProtocolUDP
	tcpProto := corev1.ProtocolTCP
	return networkingv1.NetworkPolicyEgressRule{Ports: []networkingv1.NetworkPolicyPort{
		{Port: &dnsPort, Protocol: &udpProto},
		{Port: &dnsPort, Protocol: &tcpProto},
	}}
}

// deleteNetworkPolicy removes the NetworkPolicy for a sandbox (best-effort).
func (b *KubernetesBackend) deleteNetworkPolicy(ctx context.Context, id string) error {
	prefix := b.config.LabelPrefix
	selector := prefix + "/id=" + id

	policies, err := b.clientset.NetworkingV1().NetworkPolicies(b.config.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: selector,
	})
	if err != nil {
		return err
	}

	for _, p := range policies.Items {
		_ = b.clientset.NetworkingV1().NetworkPolicies(b.config.Namespace).Delete(ctx, p.Name, metav1.DeleteOptions{})
	}

	return nil
}

// isCIDR checks if a string looks like a CIDR notation (e.g. "10.0.0.0/8").
func isCIDR(s string) bool {
	for _, ch := range s {
		if ch == '/' {
			return true
		}
	}
	return false
}
