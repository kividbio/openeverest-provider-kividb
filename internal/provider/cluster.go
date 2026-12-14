package provider

import (
	"fmt"
	"net/url"
	"strconv"

	corev1 "k8s.io/api/core/v1"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

const (
	// defaultReplicas is the number of replicas besides the master when the
	// Instance does not say. It matches the replication topology's default and
	// the kividb-operator's own default (spec.replicas).
	defaultReplicas int32 = 2

	// kividbPort is the RESP port. The operator's default is 6380; the
	// provider sets it explicitly so that the connection details and the
	// cluster cannot disagree.
	kividbPort int32 = 6380

	// maxInstanceNameLength bounds the Instance name. The operator derives the
	// StatefulSet, pod and Service names from it, and a pod label value is at
	// most 63 characters. NOT VERIFIED against the operator: the bound is
	// conservative and should be replaced by the operator's real rule.
	maxInstanceNameLength = 40
)

// replicasOf returns the number of replicas besides the master.
func replicasOf(in *corev1alpha1.Instance) int32 {
	engine, ok := in.Spec.Components[common.ComponentEngine]
	if !ok || engine.Replicas == nil {
		return defaultReplicas
	}
	return *engine.Replicas
}

// enginePods returns how many engine pods the cluster will have: the master
// and its replicas (the operator's replicas count is in addition to it).
func enginePods(in *corev1alpha1.Instance) int32 {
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
	return clusterSpec(c.Name(), engine, image, c.PodLabels(common.ComponentEngine), replicasOf(in))
}

// clusterSpec builds the KividbClusterSpec from already-resolved inputs. It
// reads nothing from the cluster.
func clusterSpec(
	instance string,
	engine corev1alpha1.ComponentSpec,
	image string,
	podLabels map[string]string,
	replicas int32,
) (kividbv1alpha1.KividbClusterSpec, error) {
	if engine.Storage == nil || engine.Storage.Size.IsZero() {
		return kividbv1alpha1.KividbClusterSpec{}, fmt.Errorf("spec.components.%s.storage.size is required", common.ComponentEngine)
	}

	spec := kividbv1alpha1.KividbClusterSpec{
		// Shards stays nil: a single master and its replicas.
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
	return connectionDetails(c.Name(), c.Namespace(), password), nil
}

// connectionDetails builds the details from known values.
func connectionDetails(instance, namespace, password string) controller.ConnectionDetails {
	host := fmt.Sprintf("%s.%s.svc", masterServiceName(instance), namespace)
	port := strconv.Itoa(int(kividbPort))
	return controller.ConnectionDetails{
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
		},
	}
}
