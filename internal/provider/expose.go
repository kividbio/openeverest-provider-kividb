package provider

import (
	"context"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

// The operator's Services are read for the address a NodePort or a load
// balancer gives the master.
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch

// serviceTypeOf is the engine's Service type, ClusterIP when unset.
func serviceTypeOf(in *corev1alpha1.Instance) corev1.ServiceType {
	engine := in.Spec.Components[common.ComponentEngine]
	if engine.Service == nil || engine.Service.ServiceType == "" {
		return corev1.ServiceTypeClusterIP
	}
	return engine.Service.ServiceType
}

// isExposed reports whether the master is reachable from outside the
// Kubernetes cluster (NodePort or LoadBalancer).
func isExposed(in *corev1alpha1.Instance) bool {
	t := serviceTypeOf(in)
	return t == corev1.ServiceTypeNodePort || t == corev1.ServiceTypeLoadBalancer
}

// masterService maps spec.components.engine.service onto the operator's
// master Service. The replicas Service stays ClusterIP.
func masterService(engine corev1alpha1.ComponentSpec) kividbv1alpha1.ServiceSpec {
	var out kividbv1alpha1.ServiceSpec
	if engine.Service == nil {
		return out
	}
	out.Type = engine.Service.ServiceType
	out.Annotations = engine.Service.Annotations
	if engine.Service.ServiceType == corev1.ServiceTypeLoadBalancer && engine.Service.LoadBalancerService != nil {
		out.LoadBalancerSourceRanges = engine.Service.LoadBalancerService.SourceRanges
	}
	return out
}

// validateService checks spec.components.engine.service.
func validateService(in *corev1alpha1.Instance) field.ErrorList {
	engine := in.Spec.Components[common.ComponentEngine]
	if engine.Service == nil {
		return nil
	}
	path := componentsPath.Key(common.ComponentEngine).Child("service")
	svc := engine.Service
	t := serviceTypeOf(in)
	var errs field.ErrorList
	if isSharded(in) {
		if t != corev1.ServiceTypeClusterIP {
			errs = append(errs, field.Forbidden(path.Child("serviceType"),
				"a sharded Instance is reachable inside the Kubernetes cluster only (ClusterIP): cluster clients follow "+
					"each node's announced address, and kividb-operator 0.7.2 creates no per-node load balancers; "+
					"see the README, \"Exposure\", for exposing the pods by hand"))
		}
		if len(svc.Annotations) > 0 || svc.LoadBalancerService != nil {
			errs = append(errs, field.Forbidden(path,
				"a sharded Instance's Services are made by kividb-operator 0.7.2 without annotations or load-balancer settings"))
		}
		return errs
	}
	switch t {
	case corev1.ServiceTypeClusterIP, corev1.ServiceTypeNodePort, corev1.ServiceTypeLoadBalancer:
	default:
		errs = append(errs, field.NotSupported(path.Child("serviceType"), t, []string{
			string(corev1.ServiceTypeClusterIP), string(corev1.ServiceTypeNodePort), string(corev1.ServiceTypeLoadBalancer),
		}))
	}
	if svc.LoadBalancerService != nil && len(svc.LoadBalancerService.SourceRanges) > 0 && t != corev1.ServiceTypeLoadBalancer {
		errs = append(errs, field.Forbidden(path.Child("loadBalancerService", "sourceRanges"),
			"source ranges apply to serviceType LoadBalancer only"))
	}
	return errs
}

// externalAddress adds where the master is reached from outside to the
// connection details: externalHost (a load balancer's address) and
// externalPort (the load balancer's port, or the node port; with TLS the
// TLS port's). Nothing while the load balancer has no address yet.
func externalAddress(svc *corev1.Service, tls bool, details *controller.ConnectionDetails) {
	portName := "kividb"
	if tls {
		portName = "tls"
	}
	var port *corev1.ServicePort
	for i := range svc.Spec.Ports {
		if svc.Spec.Ports[i].Name == portName {
			port = &svc.Spec.Ports[i]
		}
	}
	if port == nil {
		return
	}
	switch svc.Spec.Type {
	case corev1.ServiceTypeNodePort:
		if port.NodePort != 0 {
			details.AdditionalProperties["externalPort"] = strconv.Itoa(int(port.NodePort))
			details.AdditionalProperties["exposure"] = string(corev1.ServiceTypeNodePort)
		}
	case corev1.ServiceTypeLoadBalancer:
		for _, ing := range svc.Status.LoadBalancer.Ingress {
			host := ing.IP
			if host == "" {
				host = ing.Hostname
			}
			if host != "" {
				details.AdditionalProperties["externalHost"] = host
				details.AdditionalProperties["externalPort"] = strconv.Itoa(int(port.Port))
				details.AdditionalProperties["exposure"] = string(corev1.ServiceTypeLoadBalancer)
				return
			}
		}
	}
}

// withExternalAddress reads the master Service when the Instance is exposed.
func withExternalAddress(c *controller.Context, details *controller.ConnectionDetails) error {
	in := c.Instance()
	if !isExposed(in) || isSharded(in) {
		return nil
	}
	svc := &corev1.Service{}
	found, err := c.Exists(svc, masterServiceName(c.Name()))
	if err != nil || !found {
		return err
	}
	externalAddress(svc, tlsOf(in) != nil, details)
	return nil
}

// clusterServiceWatch reconciles the Instance when a Service of its
// KividbCluster changes, so a load balancer's address reaches the
// connection Secret when it is assigned. The operator, not the Instance,
// owns the Services; they carry the cluster's name, which is the
// Instance's.
func clusterServiceWatch() controller.WatchConfig {
	return controller.WatchExternal(&corev1.Service{},
		handler.EnqueueRequestsFromMapFunc(func(_ context.Context, obj client.Object) []reconcile.Request {
			name := obj.GetLabels()[kividbv1alpha1.ClusterLabel]
			if name == "" {
				return nil
			}
			return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: obj.GetNamespace(), Name: name}}}
		}),
		predicate.NewPredicateFuncs(func(obj client.Object) bool {
			_, ok := obj.GetLabels()[kividbv1alpha1.ClusterLabel]
			return ok && obj.GetName() == masterServiceName(obj.GetLabels()[kividbv1alpha1.ClusterLabel])
		}),
	)
}
