package provider

import (
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
)

var tlsPath = field.NewPath("spec", "parameters", "tls")

// validateTLS checks the TLS parameters against the engine build and the
// topology.
func validateTLS(in *corev1alpha1.Instance) field.ErrorList {
	t := instanceParameters(in).TLS
	if t == nil {
		return nil
	}
	var errs field.ErrorList
	if t.CertificateSecretName != "" {
		for _, msg := range validation.IsDNS1123Subdomain(t.CertificateSecretName) {
			errs = append(errs, field.Invalid(tlsPath.Child("certificateSecretName"), t.CertificateSecretName, msg))
		}
	}
	if !t.Enabled {
		return errs
	}
	if isSharded(in) {
		errs = append(errs, field.Forbidden(tlsPath.Child("enabled"),
			"TLS is offered for replicated Instances only: in cluster mode kividb-operator 0.7.1 announces only the plaintext port to clients"))
	}
	if v := variantOf(in); !v.HasTLS() {
		errs = append(errs, field.Invalid(tlsPath.Child("enabled"), true,
			"the "+string(v)+" engine build has no TLS listener: set spec.components.engine.parameters.variant to tls or full"))
	}
	return errs
}
