// Package replication contains parameter types for the replication topology.
//
// Add fields to ReplicationTopologyParameters and reference it via parametersSchema in
// topology.yaml when this topology needs parameters.
//
// +k8s:openapi-gen=true
package replication

// ReplicationTopologyParameters defines the parameters for the replication topology.
// Currently empty — add fields here when the replication topology needs
// parameters beyond what the base Instance spec provides.
type ReplicationTopologyParameters struct{}
