package controller

import (
	"context"
	"path"
	"sort"
	"strings"

	"github.com/go-logr/logr"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
)

// allowedMountedFileDirs mirrors the allowed_directories list written into the nginx agent
// configuration by the provisioner (see the agentTemplateText `allowed_directories` block in
// internal/controller/provisioner/templates.go). The agent rejects an entire ConfigApply if any
// file in the overview — including files marked Unmanaged — falls outside these directories, so the
// control plane must not report resolved mounted files that live outside of them.
//
// Keep this list in sync with the agent template's allowed_directories.
var allowedMountedFileDirs = []string{
	"/etc/nginx",
	"/usr/share/nginx",
	"/var/run/nginx",
	"/etc/app_protect/bundles",
}

// isPathUnderAllowedDir reports whether filePath resides within one of allowedMountedFileDirs,
// mirroring the nginx agent's ancestor-walk semantics (a path is allowed if it equals or sits
// beneath an allowed directory).
func isPathUnderAllowedDir(filePath string) bool {
	cleaned := path.Clean(filePath)
	for _, dir := range allowedMountedFileDirs {
		allowed := path.Clean(dir)
		if cleaned == allowed || strings.HasPrefix(cleaned, allowed+"/") {
			return true
		}
	}

	return false
}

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
// SubPath and literal SubPathExpr mounts are resolved to their exact in-container paths, whether
// the sub-path selects a single file (mounted at the mount path) or a directory (whose descendants
// are mapped under the mount path). SubPathExpr values containing $(VAR) references are expanded by
// the kubelet at runtime using the container's environment, which the control plane cannot reliably
// reproduce, so those mounts are deferred to the agent-reported latestFileNames path.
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

		if strings.Contains(vm.SubPathExpr, "$(") {
			logger.V(1).Info(
				"Volume mount uses a SubPathExpr with variable references; "+
					"deferring mounted-file resolution to agent-reported files",
				"volume", vm.Name,
				"mountPath", vm.MountPath,
				"subPathExpr", vm.SubPathExpr,
			)
			continue
		}

		// SubPath and SubPathExpr are mutually exclusive; a literal SubPathExpr is treated like SubPath.
		effectiveSubPath := vm.SubPath
		if effectiveSubPath == "" {
			effectiveSubPath = vm.SubPathExpr
		}

		keys := h.resolveVolumeKeys(ctx, logger, namespace, vol)
		for _, key := range keys {
			mounted, ok := mountedPathForKey(vm.MountPath, effectiveSubPath, key)
			if !ok {
				continue
			}

			if !isPathUnderAllowedDir(mounted) {
				logger.V(1).Info(
					"Resolved mounted file is outside the nginx agent's managed directories; "+
						"it remains mounted and usable but will not be tracked by NGF",
					"volume", vm.Name,
					"mountPath", vm.MountPath,
					"file", mounted,
				)
				continue
			}

			fileNameSet[mounted] = struct{}{}
		}
	}

	fileNames := make([]string, 0, len(fileNameSet))
	for name := range fileNameSet {
		fileNames = append(fileNames, name)
	}
	sort.Strings(fileNames)

	return fileNames
}

// mountedPathForKey returns the in-container path at which key is mounted for a volume mount,
// and whether the key is exposed by the mount at all.
//
// subPath is the effective sub-path selector (either VolumeMount.SubPath or a literal
// VolumeMount.SubPathExpr). When empty, the whole volume is mounted and every key appears under
// mountPath. When set, only the key that equals subPath (mounted as a single file at mountPath) or
// keys that live beneath subPath/ (mounted as descendants under mountPath) are exposed; all other
// keys are not mounted.
func mountedPathForKey(mountPath, subPath, key string) (string, bool) {
	if subPath == "" {
		return path.Join(mountPath, key), true
	}

	if key == subPath {
		return mountPath, true
	}

	if rel, ok := strings.CutPrefix(key, subPath+"/"); ok {
		return path.Join(mountPath, rel), true
	}

	return "", false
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
	const msg = "Unable to resolve mounted file names for volume; falling back to agent-reported files"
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
