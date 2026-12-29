package predicate

import (
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

// ServiceChangedPredicate implements an update predicate function for a Service.
type ServiceChangedPredicate struct {
	predicate.Funcs
}

// portInfo contains the information that the Gateway cares about.
type portInfo struct {
	targetPort intstr.IntOrString
	// name is used to match a Service port to the ports of its EndpointSlices.
	name        string
	appProtocol string
	servicePort int32
}

// Update implements default UpdateEvent filter for validating Service port information changes.
func (ServiceChangedPredicate) Update(e event.UpdateEvent) bool {
	if e.ObjectOld == nil {
		return false
	}
	if e.ObjectNew == nil {
		return false
	}

	oldSvc, ok := e.ObjectOld.(*apiv1.Service)
	if !ok {
		return false
	}

	newSvc, ok := e.ObjectNew.(*apiv1.Service)
	if !ok {
		return false
	}

	if oldSvc.Spec.Type != newSvc.Spec.Type &&
		(oldSvc.Spec.Type == apiv1.ServiceTypeExternalName || newSvc.Spec.Type == apiv1.ServiceTypeExternalName) {
		return true
	}

	if oldSvc.Spec.ExternalName != newSvc.Spec.ExternalName {
		return true
	}

	oldPorts := oldSvc.Spec.Ports
	newPorts := newSvc.Spec.Ports

	if len(oldPorts) != len(newPorts) {
		return true
	}

	oldPortSet := make(map[portInfo]struct{})
	newPortSet := make(map[portInfo]struct{})

	for i := range len(oldSvc.Spec.Ports) {
		var oldAppProtocol, newAppProtocol string

		if oldPorts[i].AppProtocol != nil {
			oldAppProtocol = *oldPorts[i].AppProtocol
		}

		if newPorts[i].AppProtocol != nil {
			newAppProtocol = *newPorts[i].AppProtocol
		}

		oldPortSet[portInfo{
			name:        oldPorts[i].Name,
			servicePort: oldPorts[i].Port,
			targetPort:  oldPorts[i].TargetPort,
			appProtocol: oldAppProtocol,
		}] = struct{}{}
		newPortSet[portInfo{
			name:        newPorts[i].Name,
			servicePort: newPorts[i].Port,
			targetPort:  newPorts[i].TargetPort,
			appProtocol: newAppProtocol,
		}] = struct{}{}
	}

	for pd := range oldPortSet {
		if _, exists := newPortSet[pd]; exists {
			delete(newPortSet, pd)
		} else {
			return true
		}
	}

	return len(newPortSet) > 0
}
