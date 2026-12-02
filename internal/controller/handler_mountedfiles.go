package controller

import (
	"context"
	"path"
	"sort"

	"github.com/go-logr/logr"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
)

// effectiveVolumes returns the user-configured pod volumes from the EffectiveNginxProxy,
// or nil if none are configured.
func effectiveVolumes(np *graph.EffectiveNginxProxy) []v1.Volume {
	if np == nil || np.Kubernetes == nil {
		return nil
	}

	if np.Kubernetes.Deployment != nil {
		return np.Kubernetes.Deployment.Pod.Volumes
	}

	if np.Kubernetes.DaemonSet != nil {
		return np.Kubernetes.DaemonSet.Pod.Volumes
	}

	return nil
}

// resolveMountedFileNames deterministically computes the file names that exist under the user's
// volume mounts by reading the data keys of the Secret or ConfigMap that backs each mount.
//
// Files that cannot be resolved (e.g. a Secret in a namespace the control plane does not watch,
// or an unsupported volume source such as an emptyDir written by an init container) are omitted;
// those fall back to the agent-reported latestFileNames path.
func (h *eventHandlerImpl) resolveMountedFileNames(
	ctx context.Context,
	logger logr.Logger,
	namespace string,
	volumeMounts []v1.VolumeMount,
	volumes []v1.Volume,
) []string {
	if len(volumeMounts) == 0 || len(volumes) == 0 {
		return nil
	}

	volumesByName := make(map[string]v1.Volume, len(volumes))
	for _, vol := range volumes {
		volumesByName[vol.Name] = vol
	}

	fileNameSet := make(map[string]struct{})
	for _, vm := range volumeMounts {
		vol, ok := volumesByName[vm.Name]
		if !ok {
			continue
		}

		keys := h.resolveVolumeKeys(ctx, logger, namespace, vol)
		for _, key := range keys {
			// A mount with a SubPath mounts a single key at the mount path itself.
			if vm.SubPath != "" {
				if key == vm.SubPath {
					fileNameSet[vm.MountPath] = struct{}{}
				}
				continue
			}
			fileNameSet[path.Join(vm.MountPath, key)] = struct{}{}
		}
	}

	fileNames := make([]string, 0, len(fileNameSet))
	for name := range fileNameSet {
		fileNames = append(fileNames, name)
	}
	sort.Strings(fileNames)

	return fileNames
}

// resolveVolumeKeys returns the file name keys that a Secret- or ConfigMap-backed volume exposes.
// For volumes that specify an explicit items list, the item paths are used. Otherwise all data
// keys of the backing object are returned. Unsupported volume sources return nil.
func (h *eventHandlerImpl) resolveVolumeKeys(
	ctx context.Context,
	logger logr.Logger,
	namespace string,
	vol v1.Volume,
) []string {
	switch {
	case vol.Secret != nil:
		if len(vol.Secret.Items) > 0 {
			return itemPaths(vol.Secret.Items)
		}

		secret := &v1.Secret{}
		key := types.NamespacedName{Namespace: namespace, Name: vol.Secret.SecretName}
		if err := h.cfg.k8sClient.Get(ctx, key, secret); err != nil {
			logFailedVolumeResolution(logger, err, "Secret", key)
			return nil
		}

		return dataKeys(secret.Data, secret.StringData)

	case vol.ConfigMap != nil:
		if len(vol.ConfigMap.Items) > 0 {
			return itemPaths(vol.ConfigMap.Items)
		}

		configMap := &v1.ConfigMap{}
		key := types.NamespacedName{Namespace: namespace, Name: vol.ConfigMap.Name}
		if err := h.cfg.k8sClient.Get(ctx, key, configMap); err != nil {
			logFailedVolumeResolution(logger, err, "ConfigMap", key)
			return nil
		}

		return dataKeys(configMap.BinaryData, configMap.Data)

	default:
		return nil
	}
}

// logFailedVolumeResolution logs a best-effort warning when a volume-backing object cannot be read.
// A NotFound is expected when the backing object lives outside the control plane's watched
// namespaces, so it is logged at a lower verbosity.
func logFailedVolumeResolution(logger logr.Logger, err error, kind string, key types.NamespacedName) {
	msg := "Unable to resolve mounted file names for volume; falling back to agent-reported files"
	if apierrors.IsNotFound(err) {
		logger.V(1).Info(msg, "kind", kind, "object", key.String())
		return
	}
	logger.Error(err, msg, "kind", kind, "object", key.String())
}

// itemPaths returns the Path field of each KeyToPath item.
func itemPaths(items []v1.KeyToPath) []string {
	paths := make([]string, 0, len(items))
	for _, item := range items {
		paths = append(paths, item.Path)
	}
	return paths
}

// dataKeys returns the union of keys from the provided maps.
func dataKeys[V any, W any](first map[string]V, second map[string]W) []string {
	keySet := make(map[string]struct{}, len(first)+len(second))
	for k := range first {
		keySet[k] = struct{}{}
	}
	for k := range second {
		keySet[k] = struct{}{}
	}

	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	return keys
}
