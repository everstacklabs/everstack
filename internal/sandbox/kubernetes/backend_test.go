package kubernetes

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestDestroyUsesFunctionSpecificGracePeriod(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		id        string
		wantGrace int64
	}{
		{name: "function", id: sandbox.FunctionEnvironmentIDPrefix + "function-a-1234", wantGrace: 0},
		{name: "ordinary", id: "sbx-session-a", wantGrace: 5},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			backend := newNetworkTestBackend()
			name := podName(testCase.id)
			if _, err := backend.clientset.CoreV1().Pods(backend.config.Namespace).Create(context.Background(), &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: backend.config.Namespace},
			}, metav1.CreateOptions{}); err != nil {
				t.Fatalf("create pod: %v", err)
			}
			if err := backend.Destroy(context.Background(), testCase.id); err != nil {
				t.Fatalf("destroy: %v", err)
			}
			for _, action := range backend.clientset.(*fake.Clientset).Actions() {
				deleteAction, ok := action.(k8stesting.DeleteAction)
				if !ok || action.GetResource().Resource != "pods" {
					continue
				}
				options := deleteAction.GetDeleteOptions()
				if options.GracePeriodSeconds == nil || *options.GracePeriodSeconds != testCase.wantGrace {
					t.Fatalf("grace period = %v, want %d", options.GracePeriodSeconds, testCase.wantGrace)
				}
				return
			}
			t.Fatal("pod delete action not found")
		})
	}
}
