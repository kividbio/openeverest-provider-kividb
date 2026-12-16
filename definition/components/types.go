// Package components contains parameter types for provider component types.
//
// Each struct here corresponds to a component type defined in versions.yaml
// and is converted to an OpenAPI schema during generation.
// Add fields when a component type accepts parameters beyond
// what the base Instance spec provides.
//
// +k8s:openapi-gen=true
package components

// KividbParameters are the engine component's parameters
// (spec.components.engine.parameters).
type KividbParameters struct {
	// Variant is the build of the KiviDB engine image: standard (no TLS, no
	// Lua), lua (Lua scripting: EVAL, EVALSHA, FUNCTION), tls (a TLS
	// listener) or full (TLS and Lua). The image is the version's image with
	// the variant's tag suffix (v1.3.0-lua). Changing it rolls the pods.
	// +kubebuilder:validation:Enum=standard;lua;tls;full
	// +default="standard"
	// +optional
	Variant Variant `json:"variant,omitempty"`

	// Configuration holds engine settings: kividb.conf directive names and
	// their values, such as maxmemory or maxmemory-policy. Changing them
	// restarts the pods one at a time. Settings the operator or the provider
	// manage (port, replication, passwords, TLS, cluster mode, files) are
	// refused with the reason.
	// +kubebuilder:validation:MaxProperties=64
	// +optional
	Configuration map[string]string `json:"configuration,omitempty"`
}

// Variant is a build of the KiviDB engine image.
type Variant string

const (
	// VariantStandard is the base build: no TLS, no Lua.
	VariantStandard Variant = "standard"
	// VariantLua adds Lua scripting.
	VariantLua Variant = "lua"
	// VariantTLS adds the TLS listener.
	VariantTLS Variant = "tls"
	// VariantFull has TLS and Lua.
	VariantFull Variant = "full"
)

// HasTLS reports whether the build has the TLS listener.
func (v Variant) HasTLS() bool { return v == VariantTLS || v == VariantFull }
