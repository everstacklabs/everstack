package kube

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// StaticPool only reads the exact PV names authorized by the operator. A
// Released volume is not reusable storage. An unbound service row, including
// a concurrent creation, still needs one free disk. Never accept a listing
// of addresses, volume names or claim IDs from the request.
func (d *Driver) StaticPool(prefix string, slots int) (func(context.Context, map[string]string) (bool, error), error) {
	if len(validation.IsDNS1123Label(prefix)) != 0 || len(prefix) > 60 || slots < 1 || slots > 16 {
		return nil, errors.New("app services require a static volume prefix and 1–16 slots")
	}
	size := resource.NewQuantity(int64(d.cfg.StorageGiB)<<30, resource.BinarySI)
	return func(parent context.Context, reservations map[string]string) (bool, error) {
		ctx, cancel := context.WithTimeout(parent, 3*time.Second)
		defer cancel()
		available := 0
		bound := make(map[string]bool)
		for i := 1; i <= slots; i++ {
			name := fmt.Sprintf("%s-%02d", prefix, i)
			pv, err := d.client.CoreV1().PersistentVolumes().Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return false, err
			}
			if pv.DeletionTimestamp != nil || pv.Spec.StorageClassName != d.cfg.StorageClass ||
				pv.Spec.PersistentVolumeReclaimPolicy != corev1.PersistentVolumeReclaimRetain ||
				pv.Spec.VolumeMode == nil || *pv.Spec.VolumeMode != corev1.PersistentVolumeFilesystem ||
				len(pv.Spec.AccessModes) != 1 || pv.Spec.AccessModes[0] != corev1.ReadWriteOnce ||
				pv.Spec.Capacity.Storage().Cmp(*size) != 0 {
				continue
			}
			ref := pv.Spec.ClaimRef
			switch pv.Status.Phase {
			case corev1.VolumeAvailable:
				if ref == nil {
					available++
				}
			case corev1.VolumeBound:
				if ref != nil && ref.Namespace == d.cfg.Namespace && ref.UID != "" {
					id, ok := strings.CutPrefix(ref.Name, "evs-db-")
					if ok && reservations[id] == string(ref.UID) {
						bound[id] = true
					}
				}
			}
			if available > len(reservations)-len(bound) {
				return true, nil
			}
		}
		return false, nil
	}, nil
}
