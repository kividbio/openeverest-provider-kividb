// Package sharded contains parameter types for the sharded topology.
//
// ShardedTopologyParameters is referenced by topology.yaml through
// parametersSchema and converted to an OpenAPI schema by provider-sdk generate.
//
// +k8s:openapi-gen=true
package sharded

// ShardedTopologyParameters defines the parameters of the sharded topology:
// KiviDB's cluster mode, the kividb-operator's spec.shards.
type ShardedTopologyParameters struct {
	// Shards is the number of shards, each a master and
	// spec.components.engine.replicas replicas, over which the 16384 hash
	// slots are spread. Unset: 3. The kividb-operator moves slots when it
	// changes, and runs at most 24 pods (shards x (replicas + 1)).
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=24
	// +optional
	Shards int32 `json:"shards,omitempty"`
}
