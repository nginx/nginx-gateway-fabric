package licensing_test

import (
	"context"
	"testing"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/licensing"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

func TestDeploymentContextCollector(t *testing.T) {
	t.Parallel()

	t.Run("collects the deployment context", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		clusterID := "test-uid"
		kubeNamespace := &v1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: metav1.NamespaceSystem,
				UID:  "test-uid",
			},
		}

		nodeList := &v1.NodeList{
			Items: []v1.Node{{}},
		}
		collector := licensing.NewDeploymentContextCollector(licensing.DeploymentContextCollectorConfig{
			K8sClientReader: fake.NewFakeClient(kubeNamespace, nodeList),
			PodUID:          "pod-uid",
		})

		expCtx := dataplane.DeploymentContext{
			Integration:      "ngf",
			ClusterID:        &clusterID,
			InstallationID:   helpers.GetPointer("pod-uid"),
			ClusterNodeCount: helpers.GetPointer(1),
		}

		depCtx, err := collector.Collect(context.Background(), logr.Discard())
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(depCtx).To(Equal(expCtx))
	})

	t.Run("returns an error and default deployment context if cluster info isn't found", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		collector := licensing.NewDeploymentContextCollector(licensing.DeploymentContextCollectorConfig{
			K8sClientReader: fake.NewFakeClient(),
			PodUID:          "pod-uid",
		})

		expCtx := dataplane.DeploymentContext{
			Integration:    "ngf",
			InstallationID: helpers.GetPointer("pod-uid"),
		}

		depCtx, err := collector.Collect(context.Background(), logr.Discard())
		g.Expect(err).To(HaveOccurred())
		g.Expect(err.Error()).To(ContainSubstring("error collecting cluster ID and cluster node count"))
		g.Expect(depCtx).To(Equal(expCtx))
	})
}
