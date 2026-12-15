// Package common defines shared constants used across the provider.
package common

const (
	// ProviderName is this provider's identity: the name of the Provider CR it
	// ships and the value Instances put in spec.providerRef.name. It must match
	// `name` in definition/provider.yaml — the runtime uses it to fetch the
	// Provider CR, so a mismatch means nothing ever reconciles.
	ProviderName = "kividb"

	// ComponentEngine is the logical role that runs the KiviDB server. It
	// matches the component name in definition/provider.yaml.
	ComponentEngine = "engine"

	// ComponentTypeKividb is the software the engine runs: the key in
	// definition/versions.yaml's componentTypes.
	ComponentTypeKividb = "kividb"

	// TopologyReplication is the single-shard topology, matching the directory
	// name under definition/topologies.
	TopologyReplication = "replication"

	// TopologySharded is KiviDB's cluster mode (the operator's spec.shards),
	// matching the directory name under definition/topologies.
	TopologySharded = "sharded"
)
