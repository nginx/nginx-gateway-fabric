package controller

import (
	"context"
	"testing"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestResolveMountedFileNames(t *testing.T) {
	t.Parallel()

	const ns = "default"

	// Secret-backed volume with arbitrary (non-allow-listed) keys. The cache transform retains
	// these keys with emptied values, so key enumeration still works even though the values are
	// empty. This mirrors the user-mounted custom-includes Secret from issue #6288.
	customIncludesSecret := &v1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "custom-includes", Namespace: ns},
		Data: map[string][]byte{
			"http-custom.conf":   {},
			"server-custom.conf": {},
		},
	}

	customIncludesConfigMap := &v1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "custom-includes-cm", Namespace: ns},
		Data: map[string]string{
			"http-custom.conf": "",
		},
		BinaryData: map[string][]byte{
			"server-custom.conf": {},
		},
	}

	tests := []struct {
		name         string
		volumeMounts []v1.VolumeMount
		volumes      []v1.Volume
		expected     []string
		expectNil    bool
	}{
		{
			name:         "no volume mounts",
			volumeMounts: nil,
			volumes:      nil,
			expected:     nil,
			expectNil:    true,
		},
		{
			name: "secret-backed volume resolves all keys",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx/custom-includes"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{SecretName: "custom-includes"},
					},
				},
			},
			expected: []string{
				"/etc/nginx/custom-includes/http-custom.conf",
				"/etc/nginx/custom-includes/server-custom.conf",
			},
		},
		{
			name: "configmap-backed volume resolves data and binaryData keys",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes-cm", MountPath: "/etc/nginx/custom-includes"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes-cm",
					VolumeSource: v1.VolumeSource{
						ConfigMap: &v1.ConfigMapVolumeSource{
							LocalObjectReference: v1.LocalObjectReference{Name: "custom-includes-cm"},
						},
					},
				},
			},
			expected: []string{
				"/etc/nginx/custom-includes/http-custom.conf",
				"/etc/nginx/custom-includes/server-custom.conf",
			},
		},
		{
			name: "explicit items list is used without reading the backing object",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx/custom-includes"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{
							SecretName: "nonexistent",
							Items: []v1.KeyToPath{
								{Key: "http-custom.conf", Path: "http.conf"},
							},
						},
					},
				},
			},
			expected: []string{"/etc/nginx/custom-includes/http.conf"},
		},
		{
			name: "subPath mount resolves to the mount path itself",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx/custom.conf", SubPath: "http-custom.conf"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{SecretName: "custom-includes"},
					},
				},
			},
			expected: []string{"/etc/nginx/custom.conf"},
		},
		{
			name: "directory subPath maps descendant files under the mount path",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx/inc", SubPath: "includes"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{
							SecretName: "custom-includes",
							Items: []v1.KeyToPath{
								{Key: "http-custom.conf", Path: "includes/http.conf"},
								{Key: "server-custom.conf", Path: "includes/server.conf"},
								{Key: "other", Path: "other.conf"},
							},
						},
					},
				},
			},
			expected: []string{
				"/etc/nginx/inc/http.conf",
				"/etc/nginx/inc/server.conf",
			},
		},
		{
			name: "subPath that matches no key resolves to empty",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx/custom.conf", SubPath: "missing"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{SecretName: "custom-includes"},
					},
				},
			},
			expected: []string{},
		},
		{
			name: "literal subPathExpr resolves a single file to the mount path",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx/custom.conf", SubPathExpr: "http-custom.conf"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{SecretName: "custom-includes"},
					},
				},
			},
			expected: []string{"/etc/nginx/custom.conf"},
		},
		{
			name: "literal subPathExpr maps descendant files under the mount path",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx/inc", SubPathExpr: "includes"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{
							SecretName: "custom-includes",
							Items: []v1.KeyToPath{
								{Key: "http-custom.conf", Path: "includes/http.conf"},
							},
						},
					},
				},
			},
			expected: []string{"/etc/nginx/inc/http.conf"},
		},
		{
			name: "subPathExpr with variable references is deferred to agent-reported files",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx/x", SubPathExpr: "$(POD_NAME)/http.conf"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{SecretName: "custom-includes"},
					},
				},
			},
			expected: []string{},
		},
		{
			name: "missing backing object falls back to empty (agent-reported files)",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx/custom-includes"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{SecretName: "nonexistent"},
					},
				},
			},
			expected: []string{},
		},
		{
			name: "volume mount without a matching volume is skipped",
			volumeMounts: []v1.VolumeMount{
				{Name: "no-such-volume", MountPath: "/etc/nginx/custom-includes"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{SecretName: "custom-includes"},
					},
				},
			},
			expected: []string{},
		},
		{
			name: "mount outside the agent's allowed directories is dropped",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/custom-includes"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{SecretName: "custom-includes"},
					},
				},
			},
			expected: []string{},
		},
		{
			name: "mount under an allowed directory is kept",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx/custom-includes"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{SecretName: "custom-includes"},
					},
				},
			},
			expected: []string{
				"/etc/nginx/custom-includes/http-custom.conf",
				"/etc/nginx/custom-includes/server-custom.conf",
			},
		},
		{
			name: "mount at a sibling path sharing an allowed-dir prefix is dropped",
			volumeMounts: []v1.VolumeMount{
				{Name: "custom-includes", MountPath: "/etc/nginx-extra"},
			},
			volumes: []v1.Volume{
				{
					Name: "custom-includes",
					VolumeSource: v1.VolumeSource{
						Secret: &v1.SecretVolumeSource{SecretName: "custom-includes"},
					},
				},
			},
			expected: []string{},
		},
	}

	scheme := runtime.NewScheme()
	g := NewWithT(t)
	g.Expect(v1.AddToScheme(scheme)).To(Succeed())

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			fakeClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(customIncludesSecret.DeepCopy(), customIncludesConfigMap.DeepCopy()).
				Build()

			handler := &eventHandlerImpl{
				cfg: eventHandlerConfig{
					k8sClient: fakeClient,
				},
			}

			result := handler.resolveMountedFileNames(
				context.Background(),
				logr.Discard(),
				ns,
				test.volumeMounts,
				test.volumes,
			)

			if test.expectNil {
				g.Expect(result).To(BeNil())
				return
			}
			g.Expect(result).ToNot(BeNil())
			g.Expect(result).To(Equal(test.expected))
		})
	}
}
