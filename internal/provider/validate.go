package provider

import (
	"fmt"

	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

var componentsPath = field.NewPath("spec", "components")

// Validate checks the rules about the Instance alone and returns every error
// with its field path. It gets no client, so it cannot read the cluster.
//
// The runtime calls it once the Instance matches the topologies, components,
// versions, parameter schemas and supportedFields the Provider declares.
func (p *Provider) Validate(in controller.ValidationInput) controller.ValidationResult {
	var errs field.ErrorList

	engine, ok := in.Instance.Spec.Components[common.ComponentEngine]
	enginePath := componentsPath.Key(common.ComponentEngine)
	if !ok {
		return controller.ValidationResult{Errors: field.ErrorList{field.Required(enginePath, "")}}
	}

	if engine.Storage == nil || engine.Storage.Size.IsZero() {
		errs = append(errs, field.Required(enginePath.Child("storage", "size"),
			"the kividb-operator requires a volume size"))
	}
	if len(in.Instance.Name) > maxInstanceNameLength {
		errs = append(errs, field.Invalid(field.NewPath("metadata", "name"), in.Instance.Name,
			fmt.Sprintf("must be at most %d characters: the operator derives pod and Service names from it", maxInstanceNameLength)))
	}
	// kividb-operator 0.7.2 reads a replica count of 0 as unset and runs its
	// default of 2, so a master without replicas is not offered.
	if replicasOf(in.Instance) == 0 {
		errs = append(errs, field.Invalid(enginePath.Child("replicas"), replicasOf(in.Instance),
			"must be at least 1: kividb-operator 0.7.2 runs its default of 2 replicas when given 0"))
	}
	if isSharded(in.Instance) {
		if nodes := enginePods(in.Instance); nodes > maxClusterNodes {
			errs = append(errs, field.Invalid(enginePath.Child("replicas"), replicasOf(in.Instance),
				fmt.Sprintf("a sharded cluster runs at most %d pods (shards x (replicas + 1)); this asks for %d", maxClusterNodes, nodes)))
		}
	}
	errs = append(errs, validateBackup(in.Instance)...)
	errs = append(errs, validateTLS(in.Instance)...)
	errs = append(errs, validateService(in.Instance)...)
	errs = append(errs, validateConfiguration(in.Instance)...)
	if in.Old != nil {
		// The operator refuses to add or remove spec.shards on an existing
		// cluster: a cluster is sharded, or not, for good.
		if isSharded(in.Instance) != isSharded(in.Old) {
			errs = append(errs, field.Forbidden(field.NewPath("spec", "topology", "type"),
				"cannot change between replication and sharded after creation"))
		}
		// A volume cannot shrink. The exception: a resize the StorageClass
		// refused (the Instance is held with that message) may be set back;
		// ValidateReferences still refuses a size below the volumes.
		if oldEngine, ok := in.Old.Spec.Components[common.ComponentEngine]; ok && !resizeRefusedBefore(in.Old) &&
			oldEngine.Storage != nil && engine.Storage != nil &&
			engine.Storage.Size.Cmp(oldEngine.Storage.Size) < 0 {
			errs = append(errs, field.Forbidden(enginePath.Child("storage", "size"),
				"the volume size cannot shrink"))
		}
	}

	return controller.ValidationResult{Errors: errs}
}
