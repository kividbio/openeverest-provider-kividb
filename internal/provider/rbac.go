package provider

// Run `make manifests` to regenerate config/rbac/role.yaml from these markers.
// This file contains kubebuilder RBAC markers for controller-gen.
// See: https://book.kubebuilder.io/reference/markers/rbac

// Base RBAC (required by all providers):
// +kubebuilder:rbac:groups=core.openeverest.io,resources=instances,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=core.openeverest.io,resources=instances/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=core.openeverest.io,resources=instances/finalizers,verbs=update
// +kubebuilder:rbac:groups=core.openeverest.io,resources=providers,verbs=get;list;watch
// +kubebuilder:rbac:groups=coordination.k8s.io,resources=leases,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// The runtime records validation warnings as events.k8s.io Events.
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// The runtime writes the connection details returned by Status() into a Secret.
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete

// =============================================================================
// PROVIDER-SPECIFIC RBAC — Add markers for your operator's resources.
// =============================================================================
// The kividb-operator resources this provider creates and reads. The
// password Secret is covered by the base secrets rule above.
// +kubebuilder:rbac:groups=kividb.io,resources=kividbclusters,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kividb.io,resources=kividbclusters/status,verbs=get
// +kubebuilder:rbac:groups=kividb.io,resources=kividbclusters/finalizers,verbs=update
// +kubebuilder:rbac:groups=kividb.io,resources=kividbaclconfigs,verbs=get;list;watch;create;update;patch;delete
//
// The engine's KividbConfig: the TLS listener (and its certificate Secret).
// +kubebuilder:rbac:groups=kividb.io,resources=kividbconfigs,verbs=get;list;watch;create;update;patch;delete
// Sync calls c.PodLabels for the engine, so the runtime counts the pods that
// carry those labels into the Instance's status.components: it needs to list
// and watch pods.
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// With spec.parameters.volumesOnDelete: Delete, Cleanup lists the instance's
// PersistentVolumeClaims and deletes them once its pods are gone; a larger
// volume size is patched into them (resize.go).
// +kubebuilder:rbac:groups="",resources=persistentvolumeclaims,verbs=get;list;watch;patch;delete
