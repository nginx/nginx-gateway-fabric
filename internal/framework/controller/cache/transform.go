package cache

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/cache"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/configmaps"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
)

var (
	secretKeys = []string{
		secrets.AuthKey,
		secrets.LicenseJWTKey,
		secrets.CAKey,
		secrets.TLSCertKey,
		secrets.TLSKeyKey,
		secrets.ClientSecretKey,
		secrets.CRLKey,
		secrets.DataplaneSecretKey,
		corev1.DockerConfigJsonKey,
		corev1.DockerConfigKey,
		// WAF bundle auth credentials
		secrets.BundleUsernameKey,
		secrets.BundlePasswordKey,
		secrets.BundleTokenKey,
		secrets.PLMS3Secret,
		// AI Guardrails ExtProcess auth token
		secrets.GuardrailsTokenKey,
		// mgmt-bootstrap Secret stores the rendered mgmt.conf under this key.
		configmaps.MgmtConfKey,
	}

	configMapKeys = []string{
		secrets.CAKey,
		configmaps.AgentConfKey,
		configmaps.MainConfKey,
		configmaps.EventsConfKey,
		configmaps.MgmtConfKey,
	}

	// secretKeySet and configMapKeySet are the allow-listed keys as sets.
	// They are built once at package initialization and only ever read afterwards, so they
	// are safe for concurrent use by the transform closures.
	secretKeySet    = sets.New[string](secretKeys...)
	configMapKeySet = sets.New[string](configMapKeys...)
)

// TransformGatewayClass filters GatewayClass objects to only include those
// that match the specified controller name. It also removes managed fields
// to reduce memory usage.
// Non-matching GatewayClasses are returned with their spec stripped to minimize memory
// while preserving cache key integrity.
func TransformGatewayClass(controllerName string) cache.TransformFunc {
	return func(obj any) (any, error) {
		gc, ok := obj.(*gatewayv1.GatewayClass)
		if !ok {
			return obj, nil
		}

		if gc.Spec.ControllerName != gatewayv1.GatewayController(controllerName) {
			gc.Spec = gatewayv1.GatewayClassSpec{}
			gc.SetManagedFields(nil)
			return gc, nil
		}

		gc.SetManagedFields(nil)
		return gc, nil
	}
}

// TransformSecret filters Secret objects to retain the values of allow-listed keys only.
// Allow-listed keys keep both their key and value. All other keys are retained with an emptied
// value: the key name is preserved, while the value is dropped to
// minimize memory and avoid caching arbitrary user Secret contents.
// Managed fields are removed to reduce memory usage.
func TransformSecret() cache.TransformFunc {
	// preserving the keys is necessary when creating the list of unmanaged
	// files for agent
	return func(obj any) (any, error) {
		secret, ok := obj.(*corev1.Secret)
		if !ok {
			return obj, nil
		}

		if secret.Data != nil {
			newData := make(map[string][]byte, len(secret.Data))
			for k, v := range secret.Data {
				if secretKeySet.Has(k) {
					newData[k] = v
					continue
				}
				newData[k] = []byte{}
			}
			secret.Data = newData
		}

		secret.SetManagedFields(nil)
		return secret, nil
	}
}

// TransformConfigMap filters ConfigMap objects to retain the values of allow-listed keys only.
// Allow-listed keys keep both their key and value. All other keys are retained with an emptied
// value: the key name is preserved, while the value is dropped to
// minimize memory and avoid caching arbitrary user ConfigMap contents.
// Managed fields are removed to reduce memory usage.
func TransformConfigMap() cache.TransformFunc {
	// preserving the keys is necessary when creating the list of unmanaged
	// files for agent
	return func(obj any) (any, error) {
		cm, ok := obj.(*corev1.ConfigMap)
		if !ok {
			return obj, nil
		}

		if cm.Data != nil {
			newData := make(map[string]string, len(cm.Data))
			for k, v := range cm.Data {
				if configMapKeySet.Has(k) {
					newData[k] = v
					continue
				}
				newData[k] = ""
			}
			cm.Data = newData
		}

		if cm.BinaryData != nil {
			newBinaryData := make(map[string][]byte, len(cm.BinaryData))
			for k, v := range cm.BinaryData {
				if configMapKeySet.Has(k) {
					newBinaryData[k] = v
					continue
				}
				newBinaryData[k] = []byte{}
			}
			cm.BinaryData = newBinaryData
		}

		cm.SetManagedFields(nil)
		return cm, nil
	}
}
