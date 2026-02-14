// Package kubernetes provides a Kubernetes-based sandbox backend that runs
// sandbox environments as Pods in a K8s cluster. Each sandbox maps to a single
// Pod with one container running "sleep infinity", and all operations (Exec,
// Shell, file I/O) are performed via the K8s exec API over SPDY.
package kubernetes

import (
	"fmt"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"
)

// KubernetesConfig holds configuration for the Kubernetes sandbox backend.
type KubernetesConfig struct {
	// Kubeconfig is the path to a kubeconfig file. When empty, in-cluster
	// config is used (ServiceAccount token mounted in the pod).
	Kubeconfig string

	// Namespace where sandbox pods are created. Defaults to "everstack-sandboxes".
	Namespace string

	// LabelPrefix used for sandbox pod labels. Defaults to "everstack.sandbox".
	LabelPrefix string

	// ImagePullPolicy for sandbox containers. Defaults to "IfNotPresent".
	ImagePullPolicy string

	// ServiceAccount assigned to sandbox pods. Defaults to "default".
	ServiceAccount string

	// NodeSelector provides optional node targeting for sandbox pods.
	NodeSelector map[string]string
}

// defaultConfig fills in zero-value fields with sensible defaults.
func (c *KubernetesConfig) defaultConfig() {
	if c.Namespace == "" {
		c.Namespace = "everstack-sandboxes"
	}
	if c.LabelPrefix == "" {
		c.LabelPrefix = "everstack.sandbox"
	}
	if c.ImagePullPolicy == "" {
		c.ImagePullPolicy = "IfNotPresent"
	}
	if c.ServiceAccount == "" {
		c.ServiceAccount = "default"
	}
}

// New creates a new KubernetesBackend. If Kubeconfig is empty, in-cluster
// config is used (standard for pods running inside the cluster). Otherwise
// the provided kubeconfig path is loaded (development / external access).
func New(cfg KubernetesConfig) (*KubernetesBackend, error) {
	cfg.defaultConfig()

	var restCfg *rest.Config
	var err error

	clientset, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return nil, fmt.Errorf("kubernetes sandbox: failed to create clientset: %w", err)
	}

	// Metrics client is optional — stats degrade gracefully when metrics-server
	// is not installed.
	metricsClient, _ := metricsv.NewForConfig(restCfg)

	return &KubernetesBackend{
		clientset:     clientset,
		metricsClient: metricsClient,
		restConfig:    restCfg,
		config:        cfg,
	}, nil
}
