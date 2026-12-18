package kube

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestStaticPoolCountsReservationsAndRetainedDisks(t *testing.T) {
	d, client := testDriver(t)
	_, err := d.StaticPool("", 4)
	require.Error(t, err)
	_, err = d.StaticPool("../pool", 4)
	require.Error(t, err)
	_, err = d.StaticPool("pool", 17)
	require.Error(t, err)
	check, err := d.StaticPool("pool", 2)
	require.NoError(t, err)
	ctx := t.Context()
	pvs := client.CoreV1().PersistentVolumes()
	available, err := check(ctx, nil)
	require.Error(t, err)
	require.False(t, available)
	mode := corev1.PersistentVolumeFilesystem
	pv := &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: "pool-01"},
		Spec: corev1.PersistentVolumeSpec{
			StorageClassName: d.cfg.StorageClass, PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimRetain,
			VolumeMode: &mode, AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("5Gi")},
		},
		Status: corev1.PersistentVolumeStatus{Phase: corev1.VolumeAvailable},
	}
	_, err = pvs.Create(ctx, pv, metav1.CreateOptions{})
	require.NoError(t, err)
	other := pv.DeepCopy()
	other.Name = "pool-02"
	other.Status.Phase = corev1.VolumeReleased
	other.Spec.ClaimRef = &corev1.ObjectReference{Name: "evs-db-db", Namespace: d.cfg.Namespace, UID: "uid"}
	_, err = pvs.Create(ctx, other, metav1.CreateOptions{})
	require.NoError(t, err)
	available, err = check(ctx, nil)
	require.NoError(t, err)
	require.True(t, available)
	expect := func(uid string, want bool) {
		t.Helper()
		_, err = pvs.Update(ctx, other, metav1.UpdateOptions{})
		require.NoError(t, err)
		available, err := check(ctx, map[string]string{"db": uid})
		require.NoError(t, err)
		require.Equal(t, want, available)
	}
	expect("", false)
	expect("uid", false)
	other.Status.Phase = corev1.VolumeBound
	expect("uid", true)
	expect("different-uid", false)
	other.Spec.ClaimRef.Namespace = "wrong"
	expect("uid", false)
	other.Status.Phase = corev1.VolumeAvailable
	expect("", false)
	other.Spec.ClaimRef = nil
	expect("", true)
	other.Spec.PersistentVolumeReclaimPolicy = corev1.PersistentVolumeReclaimDelete
	expect("", false)
	other.Spec.PersistentVolumeReclaimPolicy = corev1.PersistentVolumeReclaimRetain
	other.Spec.StorageClassName = "other"
	expect("", false)
	other.Spec.StorageClassName = d.cfg.StorageClass
	other.Spec.VolumeMode = nil
	expect("", false)
	block := corev1.PersistentVolumeBlock
	other.Spec.VolumeMode = &block
	expect("", false)
	other.Spec.VolumeMode = &mode
	other.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}
	expect("", false)
	other.Spec.AccessModes = pv.Spec.AccessModes
	expect("", true)
	other.Spec.Capacity[corev1.ResourceStorage] = resource.MustParse("1Gi")
	expect("", false)
	for _, action := range client.Actions() {
		require.NotEqual(t, "list", action.GetVerb())
	}
}
