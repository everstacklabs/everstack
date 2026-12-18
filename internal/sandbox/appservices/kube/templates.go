package kube

import (
	"crypto/sha256"
	"fmt"
	"maps"

	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

const (
	tenantLabel = "everstack.ai/app-service-tenant"
	clientLabel = "everstack.ai/app-service-client"
)

// Only the init container mounts the verifier. The temporary server reads
// it directly, over a peer-authenticated local session. An error in dynamic
// SQL can include the verifier in its context, so suppress both server and
// client diagnostics for this step. Publish only a completed cluster.
const postgresInit = `set -eu
if test -s "$PGDATA/PG_VERSION"; then
	# A replacement Secret must not silently adopt a pre-verifier volume.
	if test ! -f "$PGDATA/.everstack-scram-v1"; then
		echo 'Unrecognized PostgreSQL data directory' >&2
		exit 1
	fi
	chmod 0700 "$PGDATA"
	exit 0
fi
test ! -e "$PGDATA"
stage="$PGDATA.init"
rm -rf "$stage"
initdb -D "$stage" --username=postgres --auth-local=peer --auth-host=scram-sha-256 --encoding=UTF8
printf 'local all postgres peer\nhost app app all scram-sha-256\n' > "$stage/pg_hba.conf"
pg_ctl -D "$stage" -w -l /dev/null -o "-c listen_addresses= -c unix_socket_directories=/tmp -c logging_collector=off -c log_destination=stderr" start
status=0
psql -X -w -h /tmp -U postgres -d postgres -v ON_ERROR_STOP=1 >/dev/null 2>&1 <<'SQL' || status=$?
DO $bootstrap$
DECLARE
    verifier text := pg_read_file('/credentials/scram');
BEGIN
    IF verifier NOT LIKE 'SCRAM-SHA-256$%' THEN
        RAISE EXCEPTION 'invalid PostgreSQL verifier';
    END IF;
    CREATE ROLE app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
    EXECUTE format('ALTER ROLE app PASSWORD %L', verifier);
    -- PostgreSQL silently hashes malformed verifiers as plaintext passwords.
    IF (SELECT rolpassword FROM pg_authid WHERE rolname = 'app') IS DISTINCT FROM verifier THEN
        RAISE EXCEPTION 'invalid PostgreSQL verifier';
    END IF;
END
$bootstrap$;
CREATE DATABASE app OWNER app;
SQL
pg_ctl -D "$stage" -w -m fast stop
if test "$status" -ne 0; then
	echo 'PostgreSQL role or database initialization failed' >&2
	exit 1
fi
: > "$stage/.everstack-scram-v1"
mv "$stage" "$PGDATA"
`

// Use a password verifier and grant only ordinary data-plane commands.
// Categories overlap, so apply the exclusions last.
const redisACL = "user default reset off\n" +
	"user app reset on #%x ~* &* +@read +@write +@connection +@transaction +@pubsub -@admin -@dangerous -@scripting\n"

func (d *Driver) secretData(r appservices.Resource) (map[string][]byte, error) {
	if r.Kind == appservices.Redis {
		return map[string][]byte{"users.acl": fmt.Appendf(nil, redisACL, sha256.Sum256([]byte(r.Password)))}, nil
	}
	verifier, err := d.postgresVerifier(r)
	if err != nil {
		return nil, err
	}
	return map[string][]byte{"scram": []byte(verifier)}, nil
}

func (d *Driver) resources(r appservices.Resource) (*resources, error) {
	data, err := d.secretData(r)
	if err != nil {
		return nil, err
	}
	tenant := sha256.Sum256([]byte(r.Tenant))
	labels := map[string]string{
		"app.kubernetes.io/managed-by":  "everstack-app-services",
		"everstack.ai/app-service-id":   r.ID,
		"everstack.ai/app-service-kind": r.Kind,
		tenantLabel:                     fmt.Sprintf("%x", tenant[:16]),
	}
	meta := metav1.ObjectMeta{Name: "evs-db-" + r.ID, Namespace: d.cfg.Namespace, Labels: labels}
	selector := metav1.LabelSelector{MatchLabels: labels}
	image, port := d.cfg.PostgresImage, int32(5432)
	if r.Kind == appservices.Redis {
		image, port = d.cfg.RedisImage, 6379
	}
	policy := &networkingv1.NetworkPolicy{
		ObjectMeta: meta,
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: selector,
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: d.cfg.GatewayNamespace}},
					PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{clientLabel: "true"}},
				}},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt32(port))}},
			}},
		},
	}
	secret := &corev1.Secret{ObjectMeta: meta, Immutable: ptr.To(true), Type: corev1.SecretTypeOpaque, Data: data}
	claim := &corev1.PersistentVolumeClaim{
		ObjectMeta: meta,
		Spec: corev1.PersistentVolumeClaimSpec{
			StorageClassName: &d.cfg.StorageClass,
			AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			VolumeMode:       ptr.To(corev1.PersistentVolumeFilesystem),
			Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{
				corev1.ResourceStorage: resource.MustParse(fmt.Sprintf("%dGi", d.cfg.StorageGiB)),
			}},
		},
	}
	// Limit the endpoint to the single ordinal named by the controller.
	serviceSelector := maps.Clone(labels)
	serviceSelector[appsv1.StatefulSetPodNameLabel] = meta.Name + "-0"
	service := &corev1.Service{
		ObjectMeta: meta,
		Spec: corev1.ServiceSpec{
			Type:                  corev1.ServiceTypeClusterIP,
			Selector:              serviceSelector,
			Ports:                 []corev1.ServicePort{{Name: r.Kind, Protocol: corev1.ProtocolTCP, Port: port, TargetPort: intstr.FromInt32(port)}},
			IPFamilyPolicy:        ptr.To(corev1.IPFamilyPolicySingleStack),
			InternalTrafficPolicy: ptr.To(corev1.ServiceInternalTrafficPolicyCluster),
			SessionAffinity:       corev1.ServiceAffinityNone,
		},
	}
	// The claim is independent of the StatefulSet and has no owner reference.
	// Neither scale-down nor StatefulSet garbage collection can remove it.
	set := &appsv1.StatefulSet{
		ObjectMeta: meta,
		Spec: appsv1.StatefulSetSpec{
			ServiceName: meta.Name, Replicas: ptr.To(int32(1)), Selector: &selector,
			PodManagementPolicy:  appsv1.OrderedReadyPodManagement,
			UpdateStrategy:       appsv1.StatefulSetUpdateStrategy{Type: appsv1.OnDeleteStatefulSetStrategyType},
			RevisionHistoryLimit: ptr.To(int32(1)),
			PersistentVolumeClaimRetentionPolicy: &appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
				WhenDeleted: appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
				WhenScaled:  appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       podSpec(meta.Name, r.Kind, image, port),
			},
		},
	}
	ns := meta.Namespace
	core := d.client.CoreV1()
	return &resources{
		policy:  managed[*networkingv1.NetworkPolicy]{api: d.client.NetworkingV1().NetworkPolicies(ns), want: policy, matches: matchesPolicy},
		secret:  managed[*corev1.Secret]{api: core.Secrets(ns), want: secret, matches: matchesSecret},
		claim:   managed[*corev1.PersistentVolumeClaim]{api: core.PersistentVolumeClaims(ns), want: claim, matches: matchesClaim},
		service: managed[*corev1.Service]{api: core.Services(ns), want: service, matches: matchesService},
		set:     managed[*appsv1.StatefulSet]{api: d.client.AppsV1().StatefulSets(ns), want: set, matches: matchesSet},
	}, nil
}

func podSpec(name, kind, image string, port int32) corev1.PodSpec {
	secret := &corev1.SecretVolumeSource{SecretName: name, DefaultMode: ptr.To(int32(0440))}
	if kind == appservices.Postgres {
		// Never project a legacy password key, even if the Secret is replaced.
		secret.Items = []corev1.KeyToPath{{Key: "scram", Path: "scram"}}
	}
	spec := corev1.PodSpec{
		AutomountServiceAccountToken:  ptr.To(false),
		EnableServiceLinks:            ptr.To(false),
		RestartPolicy:                 corev1.RestartPolicyAlways,
		DNSPolicy:                     corev1.DNSClusterFirst,
		SchedulerName:                 corev1.DefaultSchedulerName,
		TerminationGracePeriodSeconds: ptr.To(int64(60)),
		SecurityContext: &corev1.PodSecurityContext{
			RunAsNonRoot: ptr.To(true), RunAsUser: ptr.To(int64(999)), RunAsGroup: ptr.To(int64(999)),
			FSGroup: ptr.To(int64(999)), FSGroupChangePolicy: ptr.To(corev1.FSGroupChangeOnRootMismatch),
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		Volumes: []corev1.Volume{
			{Name: "data", VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: name},
			}},
			{Name: "credentials", VolumeSource: corev1.VolumeSource{
				Secret: secret,
			}},
			{Name: "tmp", VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: ptr.To(resource.MustParse("64Mi"))},
			}},
		},
	}
	c := corev1.Container{
		Name: kind, Image: image, ImagePullPolicy: corev1.PullIfNotPresent,
		TerminationMessagePath:   corev1.TerminationMessagePathDefault,
		TerminationMessagePolicy: corev1.TerminationMessageReadFile,
		SecurityContext: &corev1.SecurityContext{
			RunAsNonRoot: ptr.To(true), ReadOnlyRootFilesystem: ptr.To(true), AllowPrivilegeEscalation: ptr.To(false),
			Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		},
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("512Mi")},
		},
		VolumeMounts: []corev1.VolumeMount{{Name: "data", MountPath: "/data"}, {Name: "tmp", MountPath: "/tmp"}},
	}
	credentials := corev1.VolumeMount{Name: "credentials", MountPath: "/credentials", ReadOnly: true}
	probe := corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(port)}}
	if kind == appservices.Postgres {
		c.Env = []corev1.EnvVar{{Name: "PGDATA", Value: "/data/pgdata"}}
		init := c
		init.Name = "initialize"
		init.Command = []string{"/bin/sh", "-c", postgresInit}
		init.VolumeMounts = append(init.VolumeMounts, credentials)
		spec.InitContainers = []corev1.Container{init}
		c.Command = []string{"postgres"}
		c.Args = []string{"-c", "listen_addresses=*", "-c", "unix_socket_directories=/tmp", "-c", "password_encryption=scram-sha-256", "-c", "shared_buffers=64MB", "-c", "max_connections=40"}
		probe = corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"pg_isready", "-h", "127.0.0.1", "-U", "app", "-d", "app"}}}
	} else {
		c.VolumeMounts = append(c.VolumeMounts, credentials)
		c.Command = []string{"redis-server"}
		c.Args = []string{"--dir", "/data", "--aclfile", "/credentials/users.acl", "--appendonly", "yes", "--appendfsync", "everysec", "--save", "", "--maxmemory", "256mb"}
	}
	c.Ports = []corev1.ContainerPort{{Name: kind, ContainerPort: port, Protocol: corev1.ProtocolTCP}}
	c.StartupProbe = &corev1.Probe{ProbeHandler: probe, TimeoutSeconds: 3, PeriodSeconds: 5, SuccessThreshold: 1, FailureThreshold: 60}
	c.ReadinessProbe = &corev1.Probe{ProbeHandler: probe, TimeoutSeconds: 3, PeriodSeconds: 5, SuccessThreshold: 1, FailureThreshold: 3}
	c.LivenessProbe = &corev1.Probe{ProbeHandler: probe, TimeoutSeconds: 5, PeriodSeconds: 15, SuccessThreshold: 1, FailureThreshold: 5}
	spec.Containers = []corev1.Container{c}
	return spec
}
