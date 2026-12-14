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
// versions, parameter schemas and supportedFields the Provider declares, so
// the replica minimum (0) is already enforced by the topology.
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
	if in.Old != nil {
		// The operator applies a larger volume size only by hand and refuses
		// a smaller one (docs/CONFIGURATION.md, "storage").
		if oldEngine, ok := in.Old.Spec.Components[common.ComponentEngine]; ok &&
			oldEngine.Storage != nil && engine.Storage != nil &&
			engine.Storage.Size.Cmp(oldEngine.Storage.Size) < 0 {
			errs = append(errs, field.Forbidden(enginePath.Child("storage", "size"),
				"the volume size cannot shrink"))
		}
	}

	return controller.ValidationResult{Errors: errs}
}
