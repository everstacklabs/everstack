package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/logbuffer"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"
)

// KubernetesBackend implements sandbox.Backend using Kubernetes Pods.
type KubernetesBackend struct {
	clientset     kubernetes.Interface
	metricsClient metricsv.Interface
	restConfig    *rest.Config
	config        KubernetesConfig

	logsMu sync.RWMutex
	logs   map[string]*logbuffer.Buffer // sandbox ID → log buffer
}

// ensure interface compliance at compile time.
var _ sandbox.Backend = (*KubernetesBackend)(nil)

func (b *KubernetesBackend) Name() string { return "kubernetes" }

// getOrCreateLogs returns the log buffer for a sandbox, creating one if needed.
func (b *KubernetesBackend) getOrCreateLogs(id string) *logbuffer.Buffer {
	b.logsMu.RLock()
	buf, ok := b.logs[id]
	b.logsMu.RUnlock()
	if ok {
		return buf
	}

	b.logsMu.Lock()
	defer b.logsMu.Unlock()
	if buf, ok := b.logs[id]; ok {
		return buf
	}
	buf = logbuffer.NewBuffer()
	if b.logs == nil {
		b.logs = make(map[string]*logbuffer.Buffer)
	}
	b.logs[id] = buf
	return buf
}

// Create provisions a new sandbox as a Kubernetes Pod.
func (b *KubernetesBackend) Create(ctx context.Context, id string, config sandbox.InstanceConfig) (*sandbox.Instance, error) {
	pod := b.buildPodSpec(id, config)

	created, err := b.clientset.CoreV1().Pods(b.config.Namespace).Create(ctx, pod, metav1.CreateOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to create pod: %w", err)
	}

	// Wait for the pod to reach Running phase (30s timeout)
	if err := b.waitForPodRunning(ctx, pod.Name, 30*time.Second); err != nil {
		// Clean up the pending pod
		_ = b.clientset.CoreV1().Pods(b.config.Namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{})
		return nil, fmt.Errorf("pod did not reach Running phase: %w", err)
	}

	// Apply network policy based on network mode
	if config.NetworkMode != sandbox.NetworkAllow {
		if err := b.applyNetworkPolicy(ctx, id, config); err != nil {
			logger.WithFields("sandbox_id", id, "error", err.Error()).
				Warn("k8s_sandbox: failed to apply network policy")
		}
	}

	now := time.Now()
	expiresAt := now.Add(time.Duration(config.TimeoutSeconds) * time.Second)

	// Initialize log buffer
	sl := b.getOrCreateLogs(id)
	sl.Append(logbuffer.Entry{
		Timestamp: now,
		Stream:    "system",
		Line:      fmt.Sprintf("sandbox created (image=%s, pod=%s)", config.Image, pod.Name),
	})

	logger.WithFields("sandbox_id", id, "pod", pod.Name, "image", config.Image).
		Info("k8s_sandbox: pod created and running")

	return &sandbox.Instance{
		ID:          id,
		ContainerID: string(created.UID),
		Status:      sandbox.StatusRunning,
		Config:      config,
		CreatedAt:   now,
		ExpiresAt:   expiresAt,
		LastUsedAt:  now,
		Backend:     "kubernetes",
	}, nil
}

// waitForPodRunning watches the pod until it reaches the Running phase or the
// timeout expires.
func (b *KubernetesBackend) waitForPodRunning(ctx context.Context, name string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	watcher, err := b.clientset.CoreV1().Pods(b.config.Namespace).Watch(ctx, metav1.ListOptions{
		FieldSelector: "metadata.name=" + name,
	})
	if err != nil {
		return fmt.Errorf("failed to watch pod: %w", err)
	}
	defer watcher.Stop()

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for pod %s to start", name)
		case event, ok := <-watcher.ResultChan():
			if !ok {
				return fmt.Errorf("watch channel closed for pod %s", name)
			}
			if event.Type == watch.Deleted {
				return fmt.Errorf("pod %s was deleted before reaching Running", name)
			}
			pod, ok := event.Object.(*corev1.Pod)
			if !ok {
				continue
			}
			if pod.Status.Phase == corev1.PodRunning {
				return nil
			}
			if pod.Status.Phase == corev1.PodFailed {
				return fmt.Errorf("pod %s entered Failed phase", name)
			}
		}
	}
}

// Destroy deletes the sandbox pod and its associated NetworkPolicy.
func (b *KubernetesBackend) Destroy(ctx context.Context, id string) error {
	// Clean up port exposure services
	b.deletePortServices(ctx, id)

	// Close log buffer
	b.logsMu.Lock()
	if sl, ok := b.logs[id]; ok {
		sl.Close()
		delete(b.logs, id)
	}
	b.logsMu.Unlock()

	name := podName(id)
	gracePeriod := int64(5)

	// Delete the pod
	err := b.clientset.CoreV1().Pods(b.config.Namespace).Delete(ctx, name, metav1.DeleteOptions{
		GracePeriodSeconds: &gracePeriod,
	})
	if err != nil {
		logger.WithFields("sandbox_id", id, "error", err.Error()).
			Debug("k8s_sandbox: failed to delete pod")
	}

	// Delete associated NetworkPolicy (best-effort)
	_ = b.deleteNetworkPolicy(ctx, id)

	logger.WithFields("sandbox_id", id, "pod", name).Debug("k8s_sandbox: pod destroyed")
	return err
}

// Status returns the current state of a sandbox pod.
func (b *KubernetesBackend) Status(ctx context.Context, id string) (*sandbox.Instance, error) {
	name := podName(id)
	pod, err := b.clientset.CoreV1().Pods(b.config.Namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get pod: %w", err)
	}

	status := mapPodPhase(pod.Status.Phase)
	prefix := b.config.LabelPrefix

	inst := &sandbox.Instance{
		ID:          id,
		ContainerID: string(pod.UID),
		Status:      status,
		Backend:     "kubernetes",
	}

	// Reconstruct config from annotations if available
	if configJSON, ok := pod.Annotations[prefix+"/config"]; ok {
		var cfg sandbox.InstanceConfig
		if json.Unmarshal([]byte(configJSON), &cfg) == nil {
			inst.Config = cfg
		}
	}

	return inst, nil
}

// Healthy verifies that the K8s API server is reachable and the target
// namespace exists.
func (b *KubernetesBackend) Healthy(ctx context.Context) error {
	// Verify API server connectivity
	_, err := b.clientset.Discovery().ServerVersion()
	if err != nil {
		return fmt.Errorf("kubernetes API unreachable: %w", err)
	}

	// Verify namespace exists
	_, err = b.clientset.CoreV1().Namespaces().Get(ctx, b.config.Namespace, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("namespace %s not found: %w", b.config.Namespace, err)
	}

	return nil
}

// List returns all sandbox pods managed by everstack in the configured namespace.
// Used on startup to rediscover pods from a previous run.
func (b *KubernetesBackend) List(ctx context.Context) ([]*sandbox.Instance, error) {
	prefix := b.config.LabelPrefix
	selector := prefix + "/managed-by=everstack"

	pods, err := b.clientset.CoreV1().Pods(b.config.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: selector,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list sandbox pods: %w", err)
	}

	var instances []*sandbox.Instance
	for _, pod := range pods.Items {
		// Only include running pods
		if pod.Status.Phase != corev1.PodRunning {
			continue
		}

		id := pod.Labels[prefix+"/id"]
		sessionID := pod.Labels[prefix+"/session-id"]
		tenantID := pod.Labels[prefix+"/tenant-id"]

		if id == "" || sessionID == "" {
			continue
		}

		var expiresAt time.Time
		if v, ok := pod.Annotations[prefix+"/expires-at"]; ok {
			if parsed, err := time.Parse(time.RFC3339, v); err == nil {
				expiresAt = parsed
			}
		}

		var idleRetentionSecs int
		if v, ok := pod.Annotations[prefix+"/idle-retention"]; ok {
			fmt.Sscanf(v, "%d", &idleRetentionSecs)
		}

		// Reconstruct config from annotation
		var cfg sandbox.InstanceConfig
		if configJSON, ok := pod.Annotations[prefix+"/config"]; ok {
			_ = json.Unmarshal([]byte(configJSON), &cfg)
		}
		cfg.SessionID = sessionID
		cfg.TenantID = tenantID

		// Determine image from container spec as fallback
		if cfg.Image == "" && len(pod.Spec.Containers) > 0 {
			cfg.Image = pod.Spec.Containers[0].Image
		}

		createdAt := pod.CreationTimestamp.Time

		instances = append(instances, &sandbox.Instance{
			ID:                id,
			ContainerID:       string(pod.UID),
			Status:            sandbox.StatusRunning,
			Config:            cfg,
			CreatedAt:         createdAt,
			ExpiresAt:         expiresAt,
			LastUsedAt:        createdAt, // best-effort; will be updated on first use
			IdleRetentionSecs: idleRetentionSecs,
			Backend:           "kubernetes",
		})

		// Re-create log buffer for restored pod
		b.getOrCreateLogs(id)
	}

	return instances, nil
}

// mapPodPhase converts a K8s PodPhase to a sandbox Status.
func mapPodPhase(phase corev1.PodPhase) sandbox.Status {
	switch phase {
	case corev1.PodPending:
		return sandbox.StatusPending
	case corev1.PodRunning:
		return sandbox.StatusRunning
	case corev1.PodSucceeded, corev1.PodUnknown:
		return sandbox.StatusStopped
	case corev1.PodFailed:
		return sandbox.StatusFailed
	default:
		return sandbox.StatusStopped
	}
}

// Ensure KubernetesBackend implements PortExposer at compile time.
var _ sandbox.PortExposer = (*KubernetesBackend)(nil)

// ExposePort creates a ClusterIP Service targeting the sandbox pod on the given port.
// Returns the service port (same as the container port for ClusterIP).
func (b *KubernetesBackend) ExposePort(ctx context.Context, id string, port int, protocol string) (int, error) {
	name := podName(id)
	svcName := fmt.Sprintf("%s-%d", name, port)
	prefix := b.config.LabelPrefix

	svcProtocol := corev1.ProtocolTCP
	if strings.EqualFold(protocol, "udp") {
		svcProtocol = corev1.ProtocolUDP
	}

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      svcName,
			Namespace: b.config.Namespace,
			Labels: map[string]string{
				prefix + "/managed-by": "everstack",
				prefix + "/id":         id,
				prefix + "/port-svc":   fmt.Sprintf("%d", port),
			},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP,
			Selector: map[string]string{
				prefix + "/id": id,
			},
			Ports: []corev1.ServicePort{
				{
					Port:     int32(port),
					Protocol: svcProtocol,
				},
			},
		},
	}

	_, err := b.clientset.CoreV1().Services(b.config.Namespace).Create(ctx, svc, metav1.CreateOptions{})
	if err != nil {
		return 0, fmt.Errorf("failed to create service: %w", err)
	}

	logger.WithFields("sandbox_id", id, "port", port, "service", svcName).
		Info("k8s_sandbox: ClusterIP service created for port exposure")

	return port, nil
}

// UnexposePort deletes the ClusterIP Service for the given port.
func (b *KubernetesBackend) UnexposePort(ctx context.Context, id string, port int) error {
	name := podName(id)
	svcName := fmt.Sprintf("%s-%d", name, port)

	err := b.clientset.CoreV1().Services(b.config.Namespace).Delete(ctx, svcName, metav1.DeleteOptions{})
	if err != nil {
		return fmt.Errorf("failed to delete service: %w", err)
	}

	logger.WithFields("sandbox_id", id, "port", port, "service", svcName).
		Debug("k8s_sandbox: port service deleted")

	return nil
}

// deletePortServices deletes all ClusterIP services associated with a sandbox.
// Called during Destroy for cleanup.
func (b *KubernetesBackend) deletePortServices(ctx context.Context, id string) {
	prefix := b.config.LabelPrefix
	selector := fmt.Sprintf("%s/id=%s,%s/port-svc", prefix, id, prefix)

	svcs, err := b.clientset.CoreV1().Services(b.config.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: selector,
	})
	if err != nil {
		logger.WithFields("sandbox_id", id, "error", err.Error()).
			Debug("k8s_sandbox: failed to list port services for cleanup")
		return
	}

	for _, svc := range svcs.Items {
		_ = b.clientset.CoreV1().Services(b.config.Namespace).Delete(ctx, svc.Name, metav1.DeleteOptions{})
	}
}
