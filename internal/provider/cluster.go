package provider

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	corev1 "k8s.io/api/core/v1"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/definition/topologies/sharded"
	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

const (
	// defaultReplicas is the number of replicas besides the master when the
	// Instance does not say. It matches the replication topology's default and
	// the kividb-operator's own default (spec.replicas).
	defaultReplicas int32 = 2

	// defaultShardReplicas is the number of replicas of each shard's master
	// in the sharded topology when the Instance does not say.
	defaultShardReplicas int32 = 1

	// defaultShards is the number of shards of the sharded topology when its
	// parameters do not say.
	defaultShards int32 = 3

	// maxClusterNodes is the kividb-operator's cap on the pods of a sharded
	// cluster, shards x (replicas + 1) (docs/CONFIGURATION.md, "Sharded
	// clusters").
	maxClusterNodes int32 = 24

	// kividbPort is the RESP port. The operator's default is 6380; the
	// provider sets it explicitly so that the connection details and the
	// cluster cannot disagree.
	kividbPort int32 = 6380

	// maxInstanceNameLength bounds the Instance name. The operator derives the
	// StatefulSet, pod and Service names from it; for a sharded cluster its
	// documented limit is 40 characters (docs/CONFIGURATION.md, "Sharded
	// clusters"), which is applied to both topologies.
	maxInstanceNameLength = 40
)

// isSharded reports whether the Instance uses the sharded topology. An
// Instance without a topology is a replicated one.
func isSharded(in *corev1alpha1.Instance) bool {
	return in.GetTopologyType() == common.TopologySharded
}

// replicasOf returns the number of replicas besides each master.
func replicasOf(in *corev1alpha1.Instance) int32 {
	engine, ok := in.Spec.Components[common.ComponentEngine]
	if !ok || engine.Replicas == nil {
		if isSharded(in) {
			return defaultShardReplicas
		}
		return defaultReplicas
	}
	return *engine.Replicas
}

// shardsOf returns the number of shards of a sharded Instance, and 0 for a
// replicated one. Parameters that do not decode count as unset: the runtime
// checks them against the published schema before Sync.
func shardsOf(in *corev1alpha1.Instance) int32 {
	if !isSharded(in) {
		return 0
	}
	var params sharded.ShardedTopologyParameters
	if raw := in.GetTopologyParameters(); raw != nil && len(raw.Raw) > 0 {
		_ = json.Unmarshal(raw.Raw, &params)
	}
	if params.Shards > 0 {
		return params.Shards
	}
	return defaultShards
}

// enginePods returns how many engine pods the cluster will have: each master
// and its replicas (the operator's replicas count is in addition to it), in
// every shard of a sharded cluster.
func enginePods(in *corev1alpha1.Instance) int32 {
	if shards := shardsOf(in); shards > 0 {
		return shards * (replicasOf(in) + 1)
	}
	return replicasOf(in) + 1
}

// masterServiceName is the name of the Service the operator points at the
// current master (kividb-operator docs/CONFIGURATION.md, "services").
func masterServiceName(instance string) string { return instance + "-master" }

// buildClusterSpec translates an Instance into a KividbClusterSpec.
func buildClusterSpec(c *controller.Context) (kividbv1alpha1.KividbClusterSpec, error) {
	in := c.Instance()
	engine, ok := in.Spec.Components[common.ComponentEngine]
	if !ok {
		return kividbv1alpha1.KividbClusterSpec{}, fmt.Errorf("the Instance has no %q component", common.ComponentEngine)
	}

	image, err := resolveEngineImage(c, engine)
	if err != nil {
		return kividbv1alpha1.KividbClusterSpec{}, err
	}
	spec, err := clusterSpec(c.Name(), engine, image, c.PodLabels(common.ComponentEngine), replicasOf(in), shardsOf(in))
	if err != nil {
		return spec, err
	}
	// The engine build: the image is the version's with the variant's tag
	// suffix (an image override is taken as it is), and the operator is told
	// which build it runs.
	variant := variantOf(in)
	if engine.Image == "" {
		spec.Image = variantImage(spec.Image, variant)
	}
	spec.Variant = operatorVariant(variant)
	// Exposure of a replicated Instance: the master Service's type
	// (Validate refuses anything but ClusterIP for a sharded one).
	if !isSharded(in) {
		spec.Services.Master = masterService(engine)
	}
	return spec, nil
}

// clusterSpec builds the KividbClusterSpec from already-resolved inputs. It
// reads nothing from the cluster. shards is 0 for a replicated cluster.
func clusterSpec(
	instance string,
	engine corev1alpha1.ComponentSpec,
	image string,
	podLabels map[string]string,
	replicas int32,
	shards int32,
) (kividbv1alpha1.KividbClusterSpec, error) {
	if engine.Storage == nil || engine.Storage.Size.IsZero() {
		return kividbv1alpha1.KividbClusterSpec{}, fmt.Errorf("spec.components.%s.storage.size is required", common.ComponentEngine)
	}

	spec := kividbv1alpha1.KividbClusterSpec{
		Replicas: replicas,
		Image:    image,
		Variant:  kividbv1alpha1.VariantStandard,
		Port:     kividbPort,
		Storage: kividbv1alpha1.StorageSpec{
			Size:             engine.Storage.Size.String(),
			StorageClassName: engine.Storage.StorageClass,
		},
		AclConfigRef: &corev1.LocalObjectReference{Name: instance},
		// The runtime reports the pods of a component through these labels.
		PodLabels: podLabels,
	}
	if shards > 0 {
		// Cluster mode. Left nil, Shards gives a single master and its
		// replicas.
		spec.Shards = &shards
	}
	if engine.Resources != nil {
		spec.Resources = *engine.Resources
	}
	// Scheduling policy (affinity, tolerations, node selector) is not offered:
	// the replication topology's supportedFields leave it out. NOT YET
	// IMPLEMENTED.
	return spec, nil
}

// resolveEngineImage resolves the KiviDB image from the user override, the
// selected version bundle, or the provider default.
func resolveEngineImage(c *controller.Context, engine corev1alpha1.ComponentSpec) (string, error) {
	if engine.Image != "" {
		return engine.Image, nil
	}
	spec, err := c.ProviderSpec()
	if err != nil {
		return "", err
	}
	image := ""
	if engine.Version != "" {
		image = controller.GetImageForVersion(spec, common.ComponentEngine, engine.Version)
	}
	if image == "" {
		image = controller.GetDefaultImageForComponent(spec, common.ComponentEngine)
	}
	if image == "" {
		return "", fmt.Errorf("no KiviDB image for version %q in the Provider's catalog", engine.Version)
	}
	return image, nil
}

// buildConnectionDetails describes how clients reach the master. The master
// Service follows the master across failovers.
func buildConnectionDetails(c *controller.Context) (controller.ConnectionDetails, error) {
	password, err := readPassword(c)
	if err != nil {
		return controller.ConnectionDetails{}, err
	}
	details := connectionDetails(c.Name(), c.Namespace(), password, shardsOf(c.Instance()))
	if t := tlsOf(c.Instance()); t != nil {
		ca, err := readCA(c, t)
		if err != nil {
			return controller.ConnectionDetails{}, err
		}
		withTLS(&details, password, ca)
	}
	if err := withExternalAddress(c, &details); err != nil {
		return controller.ConnectionDetails{}, err
	}
	return details, nil
}

// withTLS points the connection details at the TLS listener: port 6443, a
// rediss:// URI and the CA certificate that signed the server's (when the
// certificate Secret has one). The plaintext port stays open and is kept as
// plaintextPort.
func withTLS(details *controller.ConnectionDetails, password, ca string) {
	port := strconv.Itoa(int(tlsPort))
	details.AdditionalProperties["plaintextPort"] = details.Port
	details.Port = port
	details.URI = fmt.Sprintf("rediss://%s:%s@%s:%s",
		url.QueryEscape(defaultUsername), url.QueryEscape(password), details.Host, port)
	details.AdditionalProperties["scheme"] = "rediss"
	details.AdditionalProperties["tls"] = "true"
	if ca != "" {
		details.AdditionalProperties[tlsCAKey] = ca
	}
}

// connectionDetails builds the details from known values. shards is 0 for a
// replicated cluster. A sharded cluster has no master Service: the Service
// named after the cluster selects every pod and is the seed address for a
// Redis Cluster client, which then follows the nodes' announced pod DNS names
// (kividb-operator docs/CONFIGURATION.md, "Sharded clusters", Services).
func connectionDetails(instance, namespace, password string, shards int32) controller.ConnectionDetails {
	service := masterServiceName(instance)
	if shards > 0 {
		service = instance
	}
	host := fmt.Sprintf("%s.%s.svc", service, namespace)
	port := strconv.Itoa(int(kividbPort))
	details := controller.ConnectionDetails{
		Type:     "kividb",
		Provider: common.ProviderName,
		Host:     host,
		Port:     port,
		Username: defaultUsername,
		Password: password,
		URI: fmt.Sprintf("redis://%s:%s@%s:%s",
			url.QueryEscape(defaultUsername), url.QueryEscape(password), host, port),
		AdditionalProperties: map[string]string{
			// Reads can be spread over the replicas through this Service.
			"replicasHost": fmt.Sprintf("%s-replicas.%s.svc", instance, namespace),
			"scheme":       "redis",
		},
	}
	if shards > 0 {
		details.AdditionalProperties["clusterMode"] = "true"
		details.AdditionalProperties["shards"] = strconv.Itoa(int(shards))
	}
	return details
}
