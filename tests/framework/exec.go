package framework

import (
	"bytes"
	"context"
	"fmt"
	"net/http"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

// ExecResult holds the output of an exec command.
type ExecResult struct {
	Stdout string
	Stderr string
}

// ExecInPod executes a command inside a container of a Kubernetes pod.
// If container is empty, the first container in the pod is used.
func (rm *ResourceManager) ExecInPod(
	ctx context.Context,
	namespace, podName, container string,
	command []string,
) (ExecResult, error) {
	return execInPod(ctx, rm.ClientGoClient, rm.K8sConfig, namespace, podName, container, command)
}

// addEphemeralContainer adds container to the pod unless one with the same name is already there.
// The existing ephemeral containers are kept, since the API rejects removing them.
func addEphemeralContainer(
	ctx context.Context,
	k8sClient kubernetes.Interface,
	namespace, podName string,
	container core.EphemeralContainer,
) error {
	podClient := k8sClient.CoreV1().Pods(namespace)

	pod, err := podClient.Get(ctx, podName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("error getting pod: %w", err)
	}

	for _, c := range pod.Spec.EphemeralContainers {
		if c.Name == container.Name {
			return nil
		}
	}

	pod.Spec.EphemeralContainers = append(pod.Spec.EphemeralContainers, container)
	if _, err := podClient.UpdateEphemeralContainers(ctx, podName, pod, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("error adding ephemeral container: %w", err)
	}

	return nil
}

// execInPod executes a command inside a container of a Kubernetes pod.
// If container is empty, the first container in the pod is used.
func execInPod(
	ctx context.Context,
	k8sClient kubernetes.Interface,
	k8sConfig *rest.Config,
	namespace, podName, container string,
	command []string,
) (ExecResult, error) {
	opts := &core.PodExecOptions{
		Command:   command,
		Container: container,
		Stdout:    true,
		Stderr:    true,
	}

	req := k8sClient.CoreV1().RESTClient().Post().
		Resource("pods").
		SubResource("exec").
		Name(podName).
		Namespace(namespace).
		VersionedParams(opts, scheme.ParameterCodec)

	exec, err := remotecommand.NewSPDYExecutor(k8sConfig, http.MethodPost, req.URL())
	if err != nil {
		return ExecResult{}, fmt.Errorf("failed to create executor: %w", err)
	}

	var stdout, stderr bytes.Buffer

	if err := exec.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdout: &stdout,
		Stderr: &stderr,
	}); err != nil {
		return ExecResult{
			Stdout: stdout.String(),
			Stderr: stderr.String(),
		}, fmt.Errorf("exec failed: %w (stderr: %s)", err, stderr.String())
	}

	return ExecResult{
		Stdout: stdout.String(),
		Stderr: stderr.String(),
	}, nil
}
