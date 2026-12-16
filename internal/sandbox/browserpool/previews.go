package browserpool

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/apppreview"
	corev1 "k8s.io/api/core/v1"
	networkv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/utils/ptr"
)

const previewLabel = "everstack.ai/app-preview"
const previewLauncher = "/usr/local/bin/capture-chromium"

var errPreviewUnavailable = errors.New("browserpool: app preview unavailable")

type previewRuntime interface {
	launchPreview(context.Context) (io.ReadWriteCloser, error)
	reapPreviews(context.Context, time.Time)
}

func (c Config) validPreviewConfig() bool {
	ns, profile := c.PreviewNamespace, c.PreviewSeccompProfile
	return ns != c.Namespace && strings.HasSuffix(ns, "-app-previews") && len(validation.IsDNS1123Label(ns)) == 0 &&
		(profile == "" || (fs.ValidPath(profile) && profile != "." && !strings.Contains(profile, `\`)))
}

func (p *Pool) PreviewsEnabled() bool {
	return p != nil && p.previews != nil && p.cfg.validPreviewConfig()
}

// CapturePreview never creates a customer lease, consults plan limits or
// reserves an agent pod. Admission is by the durable per-instance queue.
// Even if every preview slot is busy, all agent slots and quota remain free.
func (p *Pool) CapturePreview(ctx context.Context, origin, healthPath string, dial func(context.Context) (net.Conn, error)) ([]byte, []byte, error) {
	if !p.PreviewsEnabled() || p.beginOperation() != nil {
		return nil, nil, errPreviewUnavailable
	}
	defer p.operations.Done()
	ctx, cancel := p.operationContext(ctx)
	defer cancel()
	return apppreview.Capture(ctx, origin, healthPath, dial, p.previews.launchPreview)
}

func (r *kubernetesRuntime) previewPod(name string) *corev1.Pod {
	// Reuse the pool image and resource envelope. No agent session, service
	// links, streaming server, CDP listener or persistent browser profile.
	browser := r.browserPod(name, "", "", browserSettings{})
	ns := r.cfg.PreviewNamespace
	profile := &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}
	if local := r.cfg.PreviewSeccompProfile; local != "" {
		profile = &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeLocalhost, LocalhostProfile: &local}
	}
	src := browser.Spec.Containers[0]
	// Both writable directories must be discarded with the pod and fit
	// inside its memory limit, including any renderer-created files.
	for i := range browser.Spec.Volumes {
		browser.Spec.Volumes[i].EmptyDir.Medium = corev1.StorageMediumMemory
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: ns, Labels: map[string]string{previewLabel: "true"},
		},
		Spec: corev1.PodSpec{
			AutomountServiceAccountToken:  ptr.To(false),
			EnableServiceLinks:            ptr.To(false),
			PriorityClassName:             ns,
			RestartPolicy:                 corev1.RestartPolicyNever,
			ActiveDeadlineSeconds:         ptr.To(int64(45)),
			TerminationGracePeriodSeconds: ptr.To(int64(1)),
			SecurityContext: &corev1.PodSecurityContext{
				RunAsUser: ptr.To(int64(10001)), RunAsGroup: ptr.To(int64(10001)), RunAsNonRoot: ptr.To(true),
				SeccompProfile: profile,
			},
			Containers: []corev1.Container{{
				Name: "browser", Image: src.Image, ImagePullPolicy: src.ImagePullPolicy,
				// Override the streaming image's entrypoint AND arguments.
				// Only the filtered holder runs before the single CDP exec.
				Command:   []string{previewLauncher},
				Args:      []string{"--hold"},
				Resources: src.Resources, VolumeMounts: src.VolumeMounts,
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: ptr.To(false), ReadOnlyRootFilesystem: ptr.To(true),
					Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
			}},
			Volumes: browser.Spec.Volumes,
		},
	}
}

// Reject injected processes, process sharing or a pre-populated readiness
// directory. Kubelet readiness alone does not mean PID 1 is already isolated.
// The exec's launcher waits for the holder before accepting browser input.
func validPreviewPod(pod *corev1.Pod) bool {
	if pod == nil {
		return false
	}
	s := &pod.Spec
	if len(s.Containers) != 1 || len(s.InitContainers) != 0 || len(s.EphemeralContainers) != 0 ||
		ptr.Deref(s.AutomountServiceAccountToken, true) || ptr.Deref(s.ShareProcessNamespace, false) ||
		s.HostNetwork || s.HostPID || s.HostIPC || s.RestartPolicy != corev1.RestartPolicyNever ||
		len(s.Volumes) != 2 {
		return false
	}
	c := &s.Containers[0]
	if c.Name != "browser" || !slices.Equal(c.Command, []string{previewLauncher}) ||
		!slices.Equal(c.Args, []string{"--hold"}) || c.Lifecycle != nil || c.ReadinessProbe != nil ||
		c.StartupProbe != nil || c.LivenessProbe != nil || len(c.VolumeMounts) != 2 {
		return false
	}
	for _, v := range s.Volumes {
		if v.EmptyDir == nil || v.EmptyDir.Medium != corev1.StorageMediumMemory {
			return false
		}
	}
	for _, mount := range c.VolumeMounts {
		if mount.MountPath == "/tmp" && mount.SubPath == "" && mount.SubPathExpr == "" {
			return true
		}
	}
	return false
}

// Policies are additive. Require the dedicated namespace's deny-all to be
// the sole policy. The launcher additionally refuses to run without the
// kernel socket filter, including on loopback where NetworkPolicy falls short.
func (r *kubernetesRuntime) isolated(ctx context.Context) bool {
	policies, err := r.client.NetworkingV1().NetworkPolicies(r.cfg.PreviewNamespace).List(ctx, metav1.ListOptions{Limit: 2})
	if err != nil || len(policies.Items) != 1 || policies.Continue != "" {
		return false
	}
	s := policies.Items[0].Spec
	return len(s.PodSelector.MatchLabels) == 0 && len(s.PodSelector.MatchExpressions) == 0 &&
		slices.Contains(s.PolicyTypes, networkv1.PolicyTypeEgress) && len(s.Egress) == 0 &&
		slices.Contains(s.PolicyTypes, networkv1.PolicyTypeIngress) && len(s.Ingress) == 0
}

func (r *kubernetesRuntime) launchPreview(ctx context.Context) (io.ReadWriteCloser, error) {
	if !r.cfg.validPreviewConfig() || !r.isolated(ctx) {
		return nil, errPreviewUnavailable
	}
	name, err := randomPodName()
	if err != nil {
		return nil, errPreviewUnavailable
	}
	ns := r.cfg.PreviewNamespace
	pod, err := r.client.CoreV1().Pods(ns).Create(ctx, r.previewPod(name), metav1.CreateOptions{})
	if err != nil {
		// Ambiguous creates never run Chromium. The reaper also handles
		// unscheduled pods whose active deadline hasn't started.
		return nil, errPreviewUnavailable
	}
	remove := func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		r.deletePreview(cleanup, pod)
	}
	ready, err := r.waitForPodReady(ctx, ns, name, 20*time.Second)
	if err != nil || !validPreviewPod(ready) || ready.UID != pod.UID {
		remove()
		return nil, errPreviewUnavailable
	}
	req := r.client.CoreV1().RESTClient().Post().Namespace(ns).Resource("pods").Name(name).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: "browser", Command: []string{previewLauncher, "--capture"},
			Stdin: true, Stdout: true, Stderr: true,
		}, scheme.ParameterCodec)
	exec, err := remotecommand.NewSPDYExecutor(r.restConfig, "POST", req.URL())
	if err != nil {
		remove()
		return nil, errPreviewUnavailable
	}
	// No proxy in the pod, no credentials sent to it. Only the gateway
	// talks to the Kubernetes API and opens this non-TTY binary stream.
	ctx, cancel := context.WithCancel(ctx)
	local, remote := net.Pipe()
	go func() {
		defer remote.Close()
		_ = exec.StreamWithContext(ctx, remotecommand.StreamOptions{
			Stdin: remote, Stdout: remote, Stderr: io.Discard,
		})
	}()
	return &previewPipe{Conn: local, cancel: cancel, remove: remove}, nil
}

type previewPipe struct {
	net.Conn
	cancel context.CancelFunc
	remove func()
}

func (s *previewPipe) Close() error {
	s.cancel()
	err := s.Conn.Close()
	s.remove()
	return err
}

func (r *kubernetesRuntime) deletePreview(ctx context.Context, pod *corev1.Pod) {
	if pod.Namespace != r.cfg.PreviewNamespace || pod.Labels[previewLabel] != "true" || pod.UID == "" {
		return
	}
	_ = r.client.CoreV1().Pods(pod.Namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &pod.UID},
	})
}

func (r *kubernetesRuntime) reapPreviews(ctx context.Context, now time.Time) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	pods, err := r.client.CoreV1().Pods(r.cfg.PreviewNamespace).List(ctx, metav1.ListOptions{LabelSelector: previewLabel + "=true"})
	if err != nil {
		return
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if now.Sub(pod.CreationTimestamp.Time) >= time.Minute {
			r.deletePreview(ctx, pod)
		}
	}
}
