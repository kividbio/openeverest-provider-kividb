// Package definition contains shared types used across the provider definition.
//
// +k8s:openapi-gen=true
package definition

// Parameters are the Instance-wide parameters (Instance.spec.parameters).
// definition/provider.yaml references this type through parametersSchema,
// and provider-sdk generate publishes it as the Provider's parametersSchema.
type Parameters struct {
	// VolumesOnDelete says what happens to the instance's volumes (the
	// PersistentVolumeClaims of its KiviDB pods) when the Instance is
	// deleted. Retain, the default, keeps them: an Instance created later
	// with the same name in the same namespace gets them back, data
	// included. Delete removes them once the database pods are gone, and
	// the data with them. It can be changed at any time before the delete.
	// +kubebuilder:validation:Enum=Retain;Delete
	// +default="Retain"
	// +optional
	VolumesOnDelete VolumesOnDelete `json:"volumesOnDelete,omitempty"`
}

// VolumesOnDelete is what Cleanup does with an instance's volumes. The words
// are those of a StatefulSet's persistentVolumeClaimRetentionPolicy.
type VolumesOnDelete string

const (
	// VolumesRetain keeps the volumes when the Instance is deleted.
	VolumesRetain VolumesOnDelete = "Retain"
	// VolumesDelete deletes the volumes once the database pods are gone.
	VolumesDelete VolumesOnDelete = "Delete"
)
