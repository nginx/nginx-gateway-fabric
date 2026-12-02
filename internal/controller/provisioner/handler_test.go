package provisioner

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/configmaps"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/events"
)

func TestHandleEventBatch_Upsert(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore([]string{dockerTestSecretName}, "", jwtTestSecretName, "", "", "", "nginx")
	provisioner, fakeClient, _ := defaultNginxProvisioner()
	provisioner.cfg.StatusQueue = status.NewQueue()

	labelSelector := metav1.LabelSelector{
		MatchLabels: map[string]string{"app": "nginx"},
	}
	gcName := "nginx"

	handler, err := newEventHandler(store, provisioner, provisioner.k8sClient, labelSelector, gcName)
	g.Expect(err).ToNot(HaveOccurred())

	ctx := t.Context()
	logger := logr.Discard()

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx"},
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "gw-nginx",
			Namespace:       "default",
			ResourceVersion: "1",
			Labels:          map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
	}

	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "gw-nginx",
			Namespace:       "default",
			ResourceVersion: "1",
			Labels:          map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
	}

	jwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "gw-nginx-" + jwtTestSecretName,
			Namespace:       "default",
			ResourceVersion: "1",
			Labels:          map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
		Data: map[string][]byte{
			"data": []byte("oldData"),
		},
	}

	userJwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jwtTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			"data": []byte("oldData"),
		},
	}
	g.Expect(fakeClient.Create(ctx, userJwtSecret)).To(Succeed())

	dockerSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "gw-nginx-" + dockerTestSecretName,
			Namespace:       "default",
			ResourceVersion: "1",
			Labels:          map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
		Data: map[string][]byte{
			"data": []byte("oldDockerData"),
		},
	}

	userDockerSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dockerTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			"data": []byte("oldDockerData"),
		},
	}
	g.Expect(fakeClient.Create(ctx, userDockerSecret)).To(Succeed())

	// Test handling Gateway
	upsertEvent := &events.UpsertEvent{Resource: gateway}
	batch := events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(store.getGateway(client.ObjectKeyFromObject(gateway))).To(Equal(gateway))

	store.registerResourceInGatewayConfig(
		client.ObjectKeyFromObject(gateway),
		&graph.Gateway{
			Source: gateway,
			Valid:  true,
			Listeners: []*graph.Listener{
				{
					Name:   "listener-80",
					Source: gatewayv1.Listener{Port: 80},
				},
			},
		},
	)

	// Test handling Deployment
	upsertEvent = &events.UpsertEvent{Resource: deployment}
	batch = events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(deployment), &appsv1.Deployment{})).To(Succeed())

	// Test handling Service
	upsertEvent = &events.UpsertEvent{Resource: service}
	batch = events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(provisioner.cfg.StatusQueue.Dequeue(ctx)).ToNot(BeNil())
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(service), &corev1.Service{})).To(Succeed())

	// Test handling provisioned Secret
	upsertEvent = &events.UpsertEvent{Resource: jwtSecret}
	batch = events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(jwtSecret), &corev1.Secret{})).To(Succeed())

	// Test handling user Plus Secret
	secret := &corev1.Secret{}
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(jwtSecret), secret)).To(Succeed())
	g.Expect(secret.Data).To(HaveKey("data"))
	g.Expect(secret.Data["data"]).To(Equal([]byte("oldData")))

	userJwtSecret.Data["data"] = []byte("newData")
	g.Expect(fakeClient.Update(ctx, userJwtSecret)).To(Succeed())
	upsertEvent = &events.UpsertEvent{Resource: userJwtSecret}
	batch = events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(jwtSecret), secret)).To(Succeed())
	g.Expect(secret.Data).To(HaveKey("data"))
	g.Expect(secret.Data["data"]).To(Equal([]byte("newData")))

	// Test handling user Docker Secret
	upsertEvent = &events.UpsertEvent{Resource: dockerSecret}
	batch = events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(dockerSecret), secret)).To(Succeed())
	g.Expect(secret.Data).To(HaveKey("data"))
	g.Expect(secret.Data["data"]).To(Equal([]byte("oldDockerData")))

	userDockerSecret.Data["data"] = []byte("newDockerData")
	g.Expect(fakeClient.Update(ctx, userDockerSecret)).To(Succeed())
	upsertEvent = &events.UpsertEvent{Resource: userDockerSecret}
	batch = events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(dockerSecret), secret)).To(Succeed())
	g.Expect(secret.Data).To(HaveKey("data"))
	g.Expect(secret.Data["data"]).To(Equal([]byte("newDockerData")))

	// remove Gateway from store and verify that Deployment UpsertEvent results in deletion of resource
	store.deleteGateway(client.ObjectKeyFromObject(gateway))
	g.Expect(store.getGateway(client.ObjectKeyFromObject(gateway))).To(BeNil())

	upsertEvent = &events.UpsertEvent{Resource: deployment}
	batch = events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	// do the same thing but when provisioner is not leader.
	// non-leader should not delete resources, but instead track them
	deployment.ResourceVersion = ""
	deploymentNonLeader := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw-nginx-non-leader",
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
	}
	g.Expect(fakeClient.Create(ctx, deploymentNonLeader)).To(Succeed())
	provisioner.leader = false

	upsertEvent = &events.UpsertEvent{Resource: deploymentNonLeader}
	batch = events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(provisioner.resourcesToDeleteOnStartup).To(HaveLen(1))
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(deploymentNonLeader), &appsv1.Deployment{})).To(Succeed())
}

func TestHandleEventBatch_ProxyCredentialsRotation(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	const proxyCredsSecretName = "proxy-creds"

	proxyCredsSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      proxyCredsSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			"username": []byte("olduser"),
			"password": []byte("oldpass"),
		},
	}

	provisioner, fakeClient, _ := defaultNginxProvisioner(proxyCredsSecret)
	provisioner.cfg.PlusUsageConfig.ProxyCredentialsSecretName = proxyCredsSecretName
	provisioner.cfg.StatusQueue = status.NewQueue()

	ctx := t.Context()
	logger := logr.Discard()

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	testStore := newStore([]string{dockerTestSecretName}, "", jwtTestSecretName, "", "", "", "nginx")
	testStore.updateGateway(gateway)
	testStore.registerResourceInGatewayConfig(
		client.ObjectKeyFromObject(gateway),
		&graph.Gateway{
			Source: gateway,
			Valid:  true,
			Listeners: []*graph.Listener{
				{Name: "listener-80", Source: gatewayv1.Listener{Port: 80}},
			},
		},
	)

	labelSelector := metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}
	handler, err := newEventHandler(testStore, provisioner, fakeClient, labelSelector, "nginx")
	g.Expect(err).ToNot(HaveOccurred())

	mgmtSecretName := controller.CreateNginxResourceName("gw-nginx", nginxMgmtBootstrapSecretNameSuffix)
	mgmtBootstrapSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      mgmtSecretName,
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
		Data: map[string][]byte{
			configmaps.MgmtConfKey: []byte("mgmt {\n" +
				`    proxy_username "olduser";` + "\n" +
				`    proxy_password "oldpass";` + "\n}"),
		},
	}
	g.Expect(fakeClient.Create(ctx, mgmtBootstrapSecret)).To(Succeed())

	proxyCredsSecret.Data["username"] = []byte("newuser")
	proxyCredsSecret.Data["password"] = []byte("newpass")
	g.Expect(fakeClient.Update(ctx, proxyCredsSecret)).To(Succeed())

	batch := events.EventBatch{&events.UpsertEvent{Resource: proxyCredsSecret}}
	handler.HandleEventBatch(ctx, logger, batch)

	updatedSecret := &corev1.Secret{}
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mgmtBootstrapSecret), updatedSecret)).To(Succeed())
	g.Expect(string(updatedSecret.Data[configmaps.MgmtConfKey])).To(ContainSubstring(`proxy_username "newuser";`))
	g.Expect(string(updatedSecret.Data[configmaps.MgmtConfKey])).To(ContainSubstring(`proxy_password "newpass";`))
}

func TestHandleEventBatch_SharedSecretProxyCredentialsRotation(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// nplus-license holds both license.jwt and proxy credentials
	sharedSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: jwtTestSecretName, Namespace: ngfNamespace},
		Data: map[string][]byte{
			"license.jwt": []byte("jwt"),
			"username":    []byte("olduser"),
			"password":    []byte("oldpass"),
		},
	}

	provisioner, fakeClient, _ := defaultNginxProvisioner(sharedSecret)
	provisioner.cfg.PlusUsageConfig.ProxyCredentialsSecretName = jwtTestSecretName
	provisioner.cfg.StatusQueue = status.NewQueue()

	ctx := t.Context()
	logger := logr.Discard()

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
		Spec:       gatewayv1.GatewaySpec{Listeners: []gatewayv1.Listener{{Port: 80}}},
	}

	testStore := newStore([]string{}, "", jwtTestSecretName, "", "", "", "nginx")
	testStore.updateGateway(gateway)
	testStore.registerResourceInGatewayConfig(
		client.ObjectKeyFromObject(gateway),
		&graph.Gateway{
			Source: gateway, Valid: true,
			Listeners: []*graph.Listener{{Name: "l", Source: gatewayv1.Listener{Port: 80}}},
		},
	)

	labelSelector := metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}
	handler, err := newEventHandler(testStore, provisioner, fakeClient, labelSelector, "nginx")
	g.Expect(err).ToNot(HaveOccurred())

	mgmtSecretName := controller.CreateNginxResourceName("gw-nginx", nginxMgmtBootstrapSecretNameSuffix)
	mgmtBootstrapSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      mgmtSecretName,
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
		Data: map[string][]byte{
			configmaps.MgmtConfKey: []byte(`mgmt {` + "\n" +
				`    proxy_username "olduser";` + "\n" +
				`    proxy_password "oldpass";` + "\n}"),
		},
	}
	g.Expect(fakeClient.Create(ctx, mgmtBootstrapSecret)).To(Succeed())

	// Rotate proxy credentials on the shared Secret.
	sharedSecret.Data["username"] = []byte("newuser")
	sharedSecret.Data["password"] = []byte("newpass")
	g.Expect(fakeClient.Update(ctx, sharedSecret)).To(Succeed())

	handler.HandleEventBatch(ctx, logger, events.EventBatch{&events.UpsertEvent{Resource: sharedSecret}})

	// mgmt-bootstrap must reflect the new credentials even though the JWT copy also matched.
	updated := &corev1.Secret{}
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mgmtBootstrapSecret), updated)).To(Succeed())
	g.Expect(string(updated.Data[configmaps.MgmtConfKey])).To(ContainSubstring(`proxy_username "newuser";`))
	g.Expect(string(updated.Data[configmaps.MgmtConfKey])).To(ContainSubstring(`proxy_password "newpass";`))
}

func TestHandleEventBatch_ProxyCredentialsSecretDeletion(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	const proxyCredsSecretName = "proxy-creds"

	proxyCredsSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: proxyCredsSecretName, Namespace: ngfNamespace},
		Data: map[string][]byte{
			"username": []byte("myuser"),
			"password": []byte("mypass"),
		},
	}
	jwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: jwtTestSecretName, Namespace: ngfNamespace},
		Data:       map[string][]byte{"license.jwt": []byte("jwt")},
	}

	provisioner, fakeClient, _ := defaultNginxProvisioner(proxyCredsSecret, jwtSecret)
	provisioner.cfg.PlusUsageConfig.ProxyCredentialsSecretName = proxyCredsSecretName
	provisioner.cfg.StatusQueue = status.NewQueue()

	ctx := t.Context()
	logger := logr.Discard()

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
		Spec:       gatewayv1.GatewaySpec{Listeners: []gatewayv1.Listener{{Port: 80}}},
	}

	testStore := newStore([]string{}, "", jwtTestSecretName, "", "", proxyCredsSecretName, "nginx")
	testStore.updateGateway(gateway)
	testStore.registerResourceInGatewayConfig(
		client.ObjectKeyFromObject(gateway),
		&graph.Gateway{
			Source: gateway, Valid: true,
			Listeners: []*graph.Listener{{Name: "l", Source: gatewayv1.Listener{Port: 80}}},
		},
	)

	labelSelector := metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}
	handler, err := newEventHandler(testStore, provisioner, fakeClient, labelSelector, "nginx")
	g.Expect(err).ToNot(HaveOccurred())

	mgmtSecretName := controller.CreateNginxResourceName("gw-nginx", nginxMgmtBootstrapSecretNameSuffix)
	mgmtBootstrapSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      mgmtSecretName,
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
		Data: map[string][]byte{
			configmaps.MgmtConfKey: []byte(`mgmt {` + "\n" +
				`    proxy_username "myuser";` + "\n" +
				`    proxy_password "mypass";` + "\n}"),
		},
	}
	g.Expect(fakeClient.Create(ctx, mgmtBootstrapSecret)).To(Succeed())
	testStore.registerResourceInGatewayConfig(client.ObjectKeyFromObject(gateway), mgmtBootstrapSecret)

	// Delete the proxy credentials Secret.
	g.Expect(fakeClient.Delete(ctx, proxyCredsSecret)).To(Succeed())
	deleteEvent := &events.DeleteEvent{
		Type:           proxyCredsSecret,
		NamespacedName: client.ObjectKeyFromObject(proxyCredsSecret),
	}
	handler.HandleEventBatch(ctx, logger, events.EventBatch{deleteEvent})

	// mgmt-bootstrap must no longer contain the proxy credentials.
	updated := &corev1.Secret{}
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mgmtBootstrapSecret), updated)).To(Succeed())
	g.Expect(string(updated.Data[configmaps.MgmtConfKey])).NotTo(ContainSubstring("proxy_username"))
	g.Expect(string(updated.Data[configmaps.MgmtConfKey])).NotTo(ContainSubstring("proxy_password"))
}

func TestHandleEventBatch_ProxyCredentialsDeletion_NoJWTCollision(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// "jwt-secret" is a suffix of the JWT copy name "gw-nginx-my-jwt-secret".
	// The old code used HasSuffix in deprovisionMatchingSecrets, so deleting
	// "jwt-secret" would have matched and deleted the JWT copy. The new code
	// bypasses that path entirely for proxy credentials.
	const (
		jwtSourceName  = "my-jwt-secret"
		proxyCredsName = "jwt-secret"
	)

	jwtSource := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: jwtSourceName, Namespace: ngfNamespace},
		Data:       map[string][]byte{"license.jwt": []byte("jwt")},
	}
	proxyCredsSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: proxyCredsName, Namespace: ngfNamespace},
		Data:       map[string][]byte{"username": []byte("u"), "password": []byte("p")},
	}

	provisioner, fakeClient, _ := defaultNginxProvisioner(jwtSource, proxyCredsSecret)
	provisioner.cfg.PlusUsageConfig.SecretName = jwtSourceName
	provisioner.cfg.PlusUsageConfig.ProxyCredentialsSecretName = proxyCredsName
	provisioner.cfg.StatusQueue = status.NewQueue()

	ctx := t.Context()
	logger := logr.Discard()

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
		Spec:       gatewayv1.GatewaySpec{Listeners: []gatewayv1.Listener{{Port: 80}}},
	}

	testStore := newStore(nil, "", jwtSourceName, "", "", proxyCredsName, "nginx")
	testStore.updateGateway(gateway)
	testStore.registerResourceInGatewayConfig(
		client.ObjectKeyFromObject(gateway),
		&graph.Gateway{
			Source: gateway, Valid: true,
			Listeners: []*graph.Listener{{Name: "l", Source: gatewayv1.Listener{Port: 80}}},
		},
	)

	labelSelector := metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}
	handler, err := newEventHandler(testStore, provisioner, fakeClient, labelSelector, "nginx")
	g.Expect(err).ToNot(HaveOccurred())

	// Create the JWT copy in the Gateway namespace so we can verify it survives.
	jwtCopyName := controller.CreateNginxResourceName("gw-nginx", jwtSourceName)
	jwtCopy := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jwtCopyName,
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
		Data: map[string][]byte{"license.jwt": []byte("jwt")},
	}
	g.Expect(fakeClient.Create(ctx, jwtCopy)).To(Succeed())
	testStore.registerResourceInGatewayConfig(client.ObjectKeyFromObject(gateway), jwtCopy)

	mgmtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      controller.CreateNginxResourceName("gw-nginx", nginxMgmtBootstrapSecretNameSuffix),
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
		Data: map[string][]byte{
			configmaps.MgmtConfKey: []byte(`mgmt { proxy_username "u"; proxy_password "p"; }`),
		},
	}
	g.Expect(fakeClient.Create(ctx, mgmtSecret)).To(Succeed())
	testStore.registerResourceInGatewayConfig(client.ObjectKeyFromObject(gateway), mgmtSecret)

	g.Expect(fakeClient.Delete(ctx, proxyCredsSecret)).To(Succeed())
	handler.HandleEventBatch(ctx, logger, events.EventBatch{&events.DeleteEvent{
		Type:           proxyCredsSecret,
		NamespacedName: client.ObjectKeyFromObject(proxyCredsSecret),
	}})

	// JWT copy must still exist — the suffix collision must not have deleted it.
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(jwtCopy), &corev1.Secret{})).To(Succeed())

	// mgmt-bootstrap must have credentials stripped.
	updated := &corev1.Secret{}
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mgmtSecret), updated)).To(Succeed())
	g.Expect(string(updated.Data[configmaps.MgmtConfKey])).NotTo(ContainSubstring("proxy_username"))
	g.Expect(string(updated.Data[configmaps.MgmtConfKey])).NotTo(ContainSubstring("proxy_password"))
}

func TestHandleEventBatch_MgmtBootstrapSecretEdit(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore([]string{dockerTestSecretName}, agentTLSTestSecretName, jwtTestSecretName, "", "", "", "nginx")
	provisioner, fakeClient, _ := defaultNginxProvisioner()
	provisioner.cfg.StatusQueue = status.NewQueue()

	labelSelector := metav1.LabelSelector{
		MatchLabels: map[string]string{"app": "nginx"},
	}

	handler, err := newEventHandler(store, provisioner, provisioner.k8sClient, labelSelector, "nginx")
	g.Expect(err).ToNot(HaveOccurred())

	ctx := t.Context()
	logger := logr.Discard()

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx"},
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	userJwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: jwtTestSecretName, Namespace: ngfNamespace},
	}
	g.Expect(fakeClient.Create(ctx, userJwtSecret)).To(Succeed())

	store.registerResourceInGatewayConfig(
		client.ObjectKeyFromObject(gateway),
		&graph.Gateway{
			Source:    gateway,
			Valid:     true,
			Listeners: []*graph.Listener{{Name: "l", Source: gatewayv1.Listener{Port: 80}}},
		},
	)
	// Register the gateway in the gateways map so updateOrDeleteResources can find it.
	handler.HandleEventBatch(ctx, logger, events.EventBatch{&events.UpsertEvent{Resource: gateway}})

	mgmtBootstrapKey := types.NamespacedName{Name: "gw-nginx-" + nginxMgmtBootstrapSecretNameSuffix, Namespace: "default"}

	// Create the mgmt-bootstrap Secret with known content and register it in the store,
	// so the store holds its initial ResourceVersion.
	original := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      mgmtBootstrapKey.Name,
			Namespace: mgmtBootstrapKey.Namespace,
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
		Data: map[string][]byte{configmaps.MgmtConfKey: []byte("mgmt { original_content; }")},
	}
	g.Expect(fakeClient.Create(ctx, original)).To(Succeed())
	store.registerResourceInGatewayConfig(client.ObjectKeyFromObject(gateway), original)

	// Corrupt the content — this bumps the ResourceVersion, so the store's copy is now stale.
	tampered := original.DeepCopy()
	tampered.Data[configmaps.MgmtConfKey] = []byte("mgmt { corrupted; }")
	g.Expect(fakeClient.Update(ctx, tampered)).To(Succeed())

	// Send an upsert event for the tampered Secret — the new ResourceVersion differs from the
	// stored one, so the handler reconciles it back to the provisioner's expected content.
	handler.HandleEventBatch(ctx, logger, events.EventBatch{&events.UpsertEvent{Resource: tampered}})

	restored := &corev1.Secret{}
	g.Expect(fakeClient.Get(ctx, mgmtBootstrapKey, restored)).To(Succeed())
	g.Expect(string(restored.Data[configmaps.MgmtConfKey])).To(ContainSubstring("mgmt {"))
	g.Expect(string(restored.Data[configmaps.MgmtConfKey])).NotTo(ContainSubstring("corrupted"))
}

func TestHandleEventBatch_Delete(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore(
		[]string{dockerTestSecretName},
		agentTLSTestSecretName,
		jwtTestSecretName,
		caTestSecretName,
		clientTestSecretName,
		dataplaneKeySecretName,
		"nginx",
	)
	provisioner, fakeClient, _ := defaultNginxProvisioner()
	provisioner.cfg.StatusQueue = status.NewQueue()

	labelSelector := metav1.LabelSelector{
		MatchLabels: map[string]string{"app": "nginx"},
	}
	gcName := "nginx"

	handler, err := newEventHandler(store, provisioner, provisioner.k8sClient, labelSelector, gcName)
	g.Expect(err).ToNot(HaveOccurred())

	ctx := t.Context()
	logger := logr.Discard()

	// initialize resources
	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx"},
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	store.registerResourceInGatewayConfig(
		client.ObjectKeyFromObject(gateway),
		&graph.Gateway{
			Source: gateway,
			Valid:  true,
			Listeners: []*graph.Listener{
				{
					Name:   "listener-80",
					Source: gatewayv1.Listener{Port: 80},
				},
			},
		},
	)

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw-nginx",
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
	}

	originalAgentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
	}
	g.Expect(fakeClient.Create(ctx, originalAgentTLSSecret)).To(Succeed())

	jwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw-nginx-" + jwtTestSecretName,
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
	}

	userJwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jwtTestSecretName,
			Namespace: ngfNamespace,
		},
	}
	g.Expect(fakeClient.Create(ctx, userJwtSecret)).To(Succeed())

	userCASecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      caTestSecretName,
			Namespace: ngfNamespace,
		},
	}
	g.Expect(fakeClient.Create(ctx, userCASecret)).To(Succeed())

	userClientSSLSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      clientTestSecretName,
			Namespace: ngfNamespace,
		},
	}
	g.Expect(fakeClient.Create(ctx, userClientSSLSecret)).To(Succeed())

	userDockerSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dockerTestSecretName,
			Namespace: ngfNamespace,
		},
	}
	g.Expect(fakeClient.Create(ctx, userDockerSecret)).To(Succeed())

	userDataplaneKeySecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dataplaneKeySecretName,
			Namespace: ngfNamespace,
		},
	}
	g.Expect(fakeClient.Create(ctx, userDataplaneKeySecret)).To(Succeed())

	upsertEvent := &events.UpsertEvent{Resource: gateway}
	batch := events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)
	store.registerResourceInGatewayConfig(client.ObjectKeyFromObject(gateway), deployment)

	// if deployment is deleted, it should be re-created since Gateway still exists
	deleteEvent := &events.DeleteEvent{Type: deployment, NamespacedName: client.ObjectKeyFromObject(deployment)}
	batch = events.EventBatch{deleteEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(deployment), &appsv1.Deployment{})).To(Succeed())

	// if provisioned secret is deleted, it should be re-created
	deleteEvent = &events.DeleteEvent{Type: jwtSecret, NamespacedName: client.ObjectKeyFromObject(jwtSecret)}
	batch = events.EventBatch{deleteEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(jwtSecret), &corev1.Secret{})).To(Succeed())

	// if the mgmt-bootstrap Secret is deleted, it should be re-created
	mgmtBootstrapSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw-nginx-" + nginxMgmtBootstrapSecretNameSuffix,
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
	}
	store.registerResourceInGatewayConfig(client.ObjectKeyFromObject(gateway), mgmtBootstrapSecret)
	mgmtBootstrapKey := client.ObjectKeyFromObject(mgmtBootstrapSecret)
	deleteEvent = &events.DeleteEvent{Type: mgmtBootstrapSecret, NamespacedName: mgmtBootstrapKey}
	batch = events.EventBatch{deleteEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mgmtBootstrapSecret), &corev1.Secret{})).To(Succeed())

	// if user-provided secrets are deleted, then delete the duplicates of them
	verifySecret := func(name string, userSecret *corev1.Secret) {
		key := types.NamespacedName{
			Name:      "gw-nginx-" + name,
			Namespace: "default",
		}

		secret := &corev1.Secret{}
		g.Expect(fakeClient.Get(ctx, key, secret)).To(Succeed())
		store.registerResourceInGatewayConfig(client.ObjectKeyFromObject(gateway), secret)

		g.Expect(fakeClient.Delete(ctx, userSecret)).To(Succeed())
		deleteEvent = &events.DeleteEvent{Type: userSecret, NamespacedName: client.ObjectKeyFromObject(userSecret)}
		batch = events.EventBatch{deleteEvent}
		handler.HandleEventBatch(ctx, logger, batch)

		g.Expect(fakeClient.Get(ctx, key, &corev1.Secret{})).ToNot(Succeed())
	}

	verifySecret(agentTLSTestSecretName, originalAgentTLSSecret)
	verifySecret(jwtTestSecretName, userJwtSecret)
	verifySecret(caTestSecretName, userCASecret)
	verifySecret(clientTestSecretName, userClientSSLSecret)
	verifySecret(dockerTestSecretName, userDockerSecret)
	verifySecret(dataplaneKeySecretName, userDataplaneKeySecret)

	// delete Gateway when provisioner is not leader
	provisioner.leader = false

	deleteEvent = &events.DeleteEvent{Type: gateway, NamespacedName: client.ObjectKeyFromObject(gateway)}
	batch = events.EventBatch{deleteEvent}
	handler.HandleEventBatch(ctx, logger, batch)
	g.Expect(handler.store.isGatewayDeleting(client.ObjectKeyFromObject(gateway))).To(BeTrue())

	g.Expect(provisioner.resourcesToDeleteOnStartup).To(Equal([]types.NamespacedName{
		{
			Namespace: "default",
			Name:      "gw",
		},
	}))
	g.Expect(store.getGateway(client.ObjectKeyFromObject(gateway))).To(BeNil())
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(deployment), &appsv1.Deployment{})).To(Succeed())

	// delete Gateway when provisioner is leader
	provisioner.leader = true

	deleteEvent = &events.DeleteEvent{Type: gateway, NamespacedName: client.ObjectKeyFromObject(gateway)}
	batch = events.EventBatch{deleteEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(store.getGateway(client.ObjectKeyFromObject(gateway))).To(BeNil())
}

// TestHandleEventBatch_GatewayDeletingClearedOnRecreate verifies that when a Gateway is deleted
// and then a new Gateway with the same name/namespace is created,
// the "deleting" mark is cleared so that reprovisionResources can re-create managed resources.
func TestHandleEventBatch_GatewayDeletingClearedOnRecreate(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore([]string{dockerTestSecretName}, agentTLSTestSecretName, "", "", "", "", "nginx")
	provisioner, fakeClient, _ := defaultNginxProvisioner()
	provisioner.cfg.StatusQueue = status.NewQueue()

	labelSelector := metav1.LabelSelector{
		MatchLabels: map[string]string{"app": "nginx"},
	}
	gcName := "nginx"

	handler, err := newEventHandler(store, provisioner, provisioner.k8sClient, labelSelector, gcName)
	g.Expect(err).ToNot(HaveOccurred())

	ctx := t.Context()
	logger := logr.Discard()

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "test-ns",
			Labels:    map[string]string{"app": "nginx"},
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}
	gwKey := client.ObjectKeyFromObject(gateway)

	graphGateway := &graph.Gateway{
		Source: gateway,
		Valid:  true,
		Listeners: []*graph.Listener{
			{
				Name:   "listener-80",
				Source: gatewayv1.Listener{Port: 80},
			},
		},
	}

	// Step 1: Upsert the Gateway and register it in the store.
	store.registerResourceInGatewayConfig(gwKey, graphGateway)
	upsertEvent := &events.UpsertEvent{Resource: gateway}
	handler.HandleEventBatch(ctx, logger, events.EventBatch{upsertEvent})

	g.Expect(store.isGatewayDeleting(gwKey)).To(BeFalse())
	g.Expect(store.getGateway(gwKey)).ToNot(BeNil())

	// Register a managed Deployment so we can verify reprovisioning.
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw-nginx",
			Namespace: "test-ns",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw"},
		},
	}
	g.Expect(fakeClient.Create(ctx, deployment)).To(Succeed())
	store.registerResourceInGatewayConfig(gwKey, deployment)

	// Step 2: Delete the Gateway. It should be marked as deleting.
	deleteEvent := &events.DeleteEvent{Type: gateway, NamespacedName: gwKey}
	handler.HandleEventBatch(ctx, logger, events.EventBatch{deleteEvent})

	g.Expect(store.isGatewayDeleting(gwKey)).To(BeTrue())
	g.Expect(store.getGateway(gwKey)).To(BeNil())

	// Step 3: Re-create the Gateway (simulating namespace recycling).
	// The upsert should clear the deleting mark.
	store.registerResourceInGatewayConfig(gwKey, graphGateway)
	upsertEvent = &events.UpsertEvent{Resource: gateway}
	handler.HandleEventBatch(ctx, logger, events.EventBatch{upsertEvent})

	g.Expect(store.isGatewayDeleting(gwKey)).To(BeFalse(), "deleting mark should be cleared after Gateway re-create")
	g.Expect(store.getGateway(gwKey)).ToNot(BeNil())

	// Step 4: Simulate a stale delete event for a managed resource (e.g. old namespace Service
	// delete event arriving after the new Gateway's resources were created). The deployment
	// should be re-created because the Gateway is no longer marked as deleting.
	store.registerResourceInGatewayConfig(gwKey, deployment)
	g.Expect(fakeClient.Delete(ctx, deployment)).To(Succeed())

	deleteEvent = &events.DeleteEvent{Type: deployment, NamespacedName: client.ObjectKeyFromObject(deployment)}
	handler.HandleEventBatch(ctx, logger, events.EventBatch{deleteEvent})

	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(deployment), &appsv1.Deployment{})).To(Succeed(),
		"managed Deployment should be reprovisioned after Gateway re-create clears the deleting mark")
}

func TestHandleEventBatch_NoListeners(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore([]string{dockerTestSecretName}, agentTLSTestSecretName, "", "", "", "", "nginx")
	provisioner, fakeClient, _ := defaultNginxProvisioner()
	provisioner.cfg.StatusQueue = status.NewQueue()

	labelSelector := metav1.LabelSelector{
		MatchLabels: map[string]string{"app": "nginx"},
	}
	gcName := "nginx"

	handler, err := newEventHandler(store, provisioner, provisioner.k8sClient, labelSelector, gcName)
	g.Expect(err).ToNot(HaveOccurred())

	ctx := t.Context()
	logger := logr.Discard()

	// Create a gateway with no listeners
	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw-no-listeners",
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx"},
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{}, // Empty listeners
		},
	}

	// Create agentTLS secret that's needed for provisioning
	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			"tls.crt": []byte("cert"),
			"tls.key": []byte("key"),
		},
	}
	g.Expect(fakeClient.Create(ctx, agentTLSSecret)).To(Succeed())

	// Test handling Gateway upsert
	upsertEvent := &events.UpsertEvent{Resource: gateway}
	batch := events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	g.Expect(store.getGateway(client.ObjectKeyFromObject(gateway))).To(Equal(gateway))

	// Register the gateway in the store as valid
	store.registerResourceInGatewayConfig(
		client.ObjectKeyFromObject(gateway),
		&graph.Gateway{Source: gateway, Valid: true},
	)

	// Dummy deployment resource to trigger upsert event on gateway with no listeners
	// This verifies the handler doesn't panic when processing resources for gateways without listeners
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw-no-listeners-nginx",
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw-no-listeners"},
		},
	}
	g.Expect(fakeClient.Create(ctx, deployment)).To(Succeed())

	// Test handling Deployment upsert
	upsertEvent = &events.UpsertEvent{Resource: deployment}
	batch = events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	// Deployment remains unchanged (handler does nothing since there are no listeners to provision)
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(deployment), &appsv1.Deployment{})).To(Succeed())

	// Dummy service resource to trigger upsert event on gateway with no listeners
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw-no-listeners-nginx",
			Namespace: "default",
			Labels:    map[string]string{"app": "nginx", controller.GatewayLabel: "gw-no-listeners"},
		},
	}
	g.Expect(fakeClient.Create(ctx, service)).To(Succeed())

	// Test handling Service upsert
	upsertEvent = &events.UpsertEvent{Resource: service}
	batch = events.EventBatch{upsertEvent}
	handler.HandleEventBatch(ctx, logger, batch)

	// Service remains unchanged - handler does nothing since there are no listeners to provision
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(service), &corev1.Service{})).To(Succeed())

	// Now test delete event - when deployment is deleted, handler will attempt to re-provision
	// with no listeners and nothing should be created
	store.registerResourceInGatewayConfig(client.ObjectKeyFromObject(gateway), deployment)

	deleteEvent := &events.DeleteEvent{Type: deployment, NamespacedName: client.ObjectKeyFromObject(deployment)}
	batch = events.EventBatch{deleteEvent}

	// Delete the deployment first
	g.Expect(fakeClient.Delete(ctx, deployment)).To(Succeed())

	// Handle the delete event - should not panic even with no listeners
	handler.HandleEventBatch(ctx, logger, batch)

	// Deployment should still not exist because gateway has no listeners
	err = fakeClient.Get(ctx, client.ObjectKeyFromObject(deployment), &appsv1.Deployment{})
	g.Expect(err).To(HaveOccurred())
	g.Expect(err.Error()).To(ContainSubstring("not found"))
}

func TestEventHandler_HasResourceVersionChanged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		k8sGetError          error
		name                 string
		storeResourceVersion string
		k8sResourceVersion   string
		expectedResult       bool
		deepCopySucceeds     bool
	}{
		{
			name:                 "resource version found in store",
			storeResourceVersion: "42",
			k8sResourceVersion:   "100", // should be ignored
			deepCopySucceeds:     true,
			expectedResult:       true,
		},
		{
			name:                 "resource version not in store, found via k8s client",
			storeResourceVersion: "",
			k8sResourceVersion:   "100",
			deepCopySucceeds:     true,
			expectedResult:       false,
		},
		{
			name:                 "resource version not in store, k8s client fails",
			storeResourceVersion: "",
			k8sResourceVersion:   "100", // should be ignored due to error
			k8sGetError:          errors.New("not found"),
			deepCopySucceeds:     true,
			expectedResult:       true,
		},
		{
			name:                 "resource version not in store, deepCopy fails",
			storeResourceVersion: "",
			k8sResourceVersion:   "100", // should be ignored due to deepCopy failure
			deepCopySucceeds:     false,
			expectedResult:       true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			// Create test objects
			gatewayNSName := types.NamespacedName{Name: "test-gateway", Namespace: "default"}

			deployment := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:            "test-deployment",
					Namespace:       "default",
					ResourceVersion: test.k8sResourceVersion,
				},
			}

			// Create store with mock behavior
			store := newStore(nil, "", "", "", "", "", "nginx")
			if test.storeResourceVersion != "" {
				// Set up the store to return the expected resource version
				store.nginxResources[gatewayNSName] = &NginxResources{
					Deployment: metav1.ObjectMeta{
						Name:            "test-deployment",
						Namespace:       "default",
						ResourceVersion: test.storeResourceVersion,
					},
				}
			}

			// Create fake k8s client
			var fakeClient client.Client
			if test.k8sGetError == nil {
				fakeClient = fake.NewClientBuilder().
					WithScheme(createScheme()).
					WithObjects(deployment).
					Build()
			} else {
				// Empty client that will return errors
				fakeClient = fake.NewClientBuilder().
					WithScheme(createScheme()).
					Build()
			}

			// Create test object that may fail deepCopy
			var testObj client.Object
			if test.deepCopySucceeds {
				testObj = deployment
			} else {
				// Create a mock object that fails deepCopy type assertion
				testObj = &mockObject{
					ObjectMeta: metav1.ObjectMeta{
						Name:            "test-deployment",
						Namespace:       "default",
						ResourceVersion: test.k8sResourceVersion,
					},
				}
			}

			// Create handler
			provisioner, _, _ := defaultNginxProvisioner()
			labelSelector := metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}
			handler, err := newEventHandler(store, provisioner, fakeClient, labelSelector, "nginx")
			g.Expect(err).ToNot(HaveOccurred())

			result := handler.hasResourceVersionChanged(t.Context(), provisioner.cfg.logger(), gatewayNSName, testObj)
			g.Expect(result).To(Equal(test.expectedResult))
		})
	}
}

// mockObject is a test helper that fails the client.Object type assertion in deepCopy.
type mockObject struct {
	metav1.ObjectMeta
}

func (m *mockObject) GetObjectKind() schema.ObjectKind { return &mockObjectKind{} }
func (m *mockObject) DeepCopyObject() runtime.Object   { return &nonClientObject{} }

// nonClientObject is returned by mockObject.DeepCopyObject() and doesn't implement client.Object.
type nonClientObject struct{}

func (n *nonClientObject) GetObjectKind() schema.ObjectKind { return &mockObjectKind{} }
func (n *nonClientObject) DeepCopyObject() runtime.Object   { return &nonClientObject{} }

// mockObjectKind implements schema.ObjectKind for testing.
type mockObjectKind struct{}

func (m *mockObjectKind) SetGroupVersionKind(_ schema.GroupVersionKind) {}
func (m *mockObjectKind) GroupVersionKind() schema.GroupVersionKind     { return schema.GroupVersionKind{} }

func TestHandleEventBatch_MetricsServiceUpsert(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	provisioner, fakeClient, _ := defaultNginxProvisioner()
	store := provisioner.store
	provisioner.serviceMonitorInstalled = true
	provisioner.cfg.StatusQueue = status.NewQueue()
	provisioner.baseLabelSelector = metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}

	labelSelector := metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}
	handler, err := newEventHandler(store, provisioner, provisioner.k8sClient, labelSelector, "nginx")
	g.Expect(err).ToNot(HaveOccurred())

	ctx := t.Context()
	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
		Spec:       gatewayv1.GatewaySpec{Listeners: []gatewayv1.Listener{{Port: 80}}},
	}
	handler.HandleEventBatch(ctx, logr.Discard(), events.EventBatch{&events.UpsertEvent{Resource: gateway}})
	store.registerResourceInGatewayConfig(
		client.ObjectKeyFromObject(gateway),
		&graph.Gateway{
			Source: gateway,
			Valid:  true,
			Listeners: []*graph.Listener{
				{Name: "listener-80", Source: gatewayv1.Listener{Port: 80}},
			},
			EffectiveNginxProxy: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						ServiceMonitor: &ngfAPIv1alpha2.ServiceMonitorSpec{Enable: true},
					},
				},
			},
		},
	)

	// A user edits the metrics Service, e.g. changing it to a LoadBalancer.
	metricsSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw-nginx-metrics",
			Namespace: "default",
			Labels: map[string]string{
				"app":                   "nginx",
				controller.GatewayLabel: "gw",
				metricsServiceLabel:     "true",
			},
		},
		Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
	}
	g.Expect(fakeClient.Create(ctx, metricsSvc)).To(Succeed())

	// The store holds the version NGF last applied, which the user's edit has moved past.
	applied := metricsSvc.DeepCopy()
	applied.ResourceVersion = "applied"
	store.registerResourceInGatewayConfig(client.ObjectKeyFromObject(gateway), applied)

	handler.HandleEventBatch(ctx, logr.Discard(), events.EventBatch{&events.UpsertEvent{Resource: metricsSvc}})

	// The metrics Service is reconciled back to headless ClusterIP.
	got := &corev1.Service{}
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(metricsSvc), got)).To(Succeed())
	g.Expect(got.Spec.Type).To(Equal(corev1.ServiceTypeClusterIP))
	g.Expect(got.Spec.Ports).To(ConsistOf(HaveField("Name", "metrics")))

	// The traffic Service was not reconciled from this event, and the store still tracks them separately.
	g.Expect(fakeClient.Get(ctx, types.NamespacedName{Name: "gw-nginx", Namespace: "default"}, &corev1.Service{})).
		ToNot(Succeed())
	res := store.getNginxResourcesForGateway(client.ObjectKeyFromObject(gateway))
	g.Expect(res.MetricsService.Name).To(Equal("gw-nginx-metrics"))
	g.Expect(res.Service.Name).To(BeEmpty())

	// The metrics Service is not the Gateway's address source, so no Gateway status update is queued.
	dequeueCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	g.Expect(provisioner.cfg.StatusQueue.Dequeue(dequeueCtx)).To(BeNil())

	// A user deletes the metrics Service; it is recreated.
	g.Expect(fakeClient.Delete(ctx, got)).To(Succeed())
	handler.HandleEventBatch(ctx, logr.Discard(), events.EventBatch{&events.DeleteEvent{
		Type:           &corev1.Service{},
		NamespacedName: client.ObjectKeyFromObject(metricsSvc),
	}})
	recreated := &corev1.Service{}
	g.Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(metricsSvc), recreated)).To(Succeed())
	g.Expect(recreated.Spec.ClusterIP).To(Equal(corev1.ClusterIPNone))
}

// setupMetricsServiceTest provisions a Gateway and returns a handler sharing the provisioner's store, plus
// a record of the names of objects the provisioner deletes.
func setupMetricsServiceTest(
	t *testing.T,
	nProxyCfg *graph.EffectiveNginxProxy,
) (*eventHandler, *NginxProvisioner, client.Client, *graph.Gateway, *[]string) {
	t.Helper()
	g := NewWithT(t)

	source := &gatewayv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"}}
	provisioner, fakeClient, _ := defaultNginxProvisioner(source)
	provisioner.serviceMonitorInstalled = true
	provisioner.cfg.Plus = false
	provisioner.cfg.PlusUsageConfig = nil
	provisioner.cfg.StatusQueue = status.NewQueue()
	provisioner.baseLabelSelector = metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}

	withWatch, ok := fakeClient.(client.WithWatch)
	g.Expect(ok).To(BeTrue())

	var deleted []string
	provisioner.k8sClient = interceptor.NewClient(withWatch, interceptor.Funcs{
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			deleted = append(deleted, obj.GetName())
			return c.Delete(ctx, obj, opts...)
		},
	})

	handler, err := newEventHandler(
		provisioner.store,
		provisioner,
		fakeClient,
		provisioner.baseLabelSelector,
		provisioner.cfg.GCName,
	)
	g.Expect(err).ToNot(HaveOccurred())
	handler.store.updateGateway(source)

	gateway := &graph.Gateway{
		Source:              source,
		Valid:               true,
		Listeners:           []*graph.Listener{{Name: "l", Source: gatewayv1.Listener{Port: 80}}},
		EffectiveNginxProxy: nProxyCfg,
	}
	g.Expect(provisioner.RegisterGateway(t.Context(), gateway, "gw-nginx")).To(Succeed())

	return handler, provisioner, fakeClient, gateway, &deleted
}

// TestMetricsServiceIdentifiedByName verifies that editing the metrics label never makes the provisioner
// confuse the Gateway's traffic Service with its metrics Service.
func TestMetricsServiceIdentifiedByName(t *testing.T) {
	t.Parallel()

	gwNSName := types.NamespacedName{Name: "gw", Namespace: "default"}
	trafficKey := types.NamespacedName{Name: "gw-nginx", Namespace: "default"}
	metricsKey := types.NamespacedName{Name: "gw-nginx-metrics", Namespace: "default"}

	serviceMonitor := func(enable bool) *graph.EffectiveNginxProxy {
		return &graph.EffectiveNginxProxy{Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Deployment: &ngfAPIv1alpha2.DeploymentSpec{
				ServiceMonitor: &ngfAPIv1alpha2.ServiceMonitorSpec{Enable: enable},
			},
		}}
	}

	tests := []struct {
		nProxyCfg *graph.EffectiveNginxProxy
		edit      func(svc *corev1.Service)
		name      string
		editKey   types.NamespacedName
	}{
		{
			name:      "metrics label removed from the metrics Service",
			nProxyCfg: serviceMonitor(true),
			editKey:   metricsKey,
			edit:      func(svc *corev1.Service) { delete(svc.Labels, metricsServiceLabel) },
		},
		{
			name:      "metrics label added to the traffic Service",
			nProxyCfg: serviceMonitor(false),
			editKey:   trafficKey,
			edit:      func(svc *corev1.Service) { svc.Labels[metricsServiceLabel] = "true" },
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			handler, provisioner, fakeClient, gateway, deleted := setupMetricsServiceTest(t, test.nProxyCfg)
			wantMetricsService := handler.store.getNginxResourcesForGateway(gwNSName).MetricsService.Name

			svc := &corev1.Service{}
			g.Expect(fakeClient.Get(t.Context(), test.editKey, svc)).To(Succeed())
			test.edit(svc)
			g.Expect(fakeClient.Update(t.Context(), svc)).To(Succeed())
			handler.HandleEventBatch(t.Context(), logr.Discard(), events.EventBatch{&events.UpsertEvent{Resource: svc}})

			res := handler.store.getNginxResourcesForGateway(gwNSName)
			g.Expect(res.Service.Name).To(Equal("gw-nginx"))
			g.Expect(res.MetricsService.Name).To(Equal(wantMetricsService))

			// Only the traffic Service is a source of Gateway addresses.
			dequeueCtx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			if item := provisioner.cfg.StatusQueue.Dequeue(dequeueCtx); item != nil {
				g.Expect(item.GatewayService.Name).To(Equal("gw-nginx"))
			}

			// An unrelated Gateway change with no ServiceMonitor must never delete the traffic Service.
			updated := *gateway
			updated.EffectiveNginxProxy = serviceMonitor(false)
			updated.Listeners = append(
				slices.Clone(gateway.Listeners),
				&graph.Listener{Name: "l2", Source: gatewayv1.Listener{Port: 8080}},
			)
			g.Expect(provisioner.RegisterGateway(t.Context(), &updated, "gw-nginx")).To(Succeed())
			g.Expect(*deleted).ToNot(ContainElement("gw-nginx"))
			g.Expect(fakeClient.Get(t.Context(), trafficKey, &corev1.Service{})).To(Succeed())
		})
	}
}

func TestMetricsServiceLabelPatchedOntoTrafficService(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	nProxyCfg := &graph.EffectiveNginxProxy{Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
		Service: &ngfAPIv1alpha2.ServiceSpec{Patches: []ngfAPIv1alpha2.Patch{{
			Value: &apiextv1.JSON{Raw: []byte(
				`{"metadata":{"labels":{"gateway.nginx.org/metrics-service":"true","gateway.nginx.org/traffic-service":null}}}`,
			)},
		}}},
	}}
	handler, provisioner, fakeClient, gateway, deleted := setupMetricsServiceTest(t, nProxyCfg)

	// The patch cannot make the ServiceMonitor select the traffic Service, or stop the IngressLink selecting it.
	svc := &corev1.Service{}
	g.Expect(fakeClient.Get(t.Context(), types.NamespacedName{Name: "gw-nginx", Namespace: "default"}, svc)).
		To(Succeed())
	g.Expect(svc.Labels).ToNot(HaveKey(metricsServiceLabel))
	g.Expect(svc.Labels).To(HaveKeyWithValue(trafficServiceLabel, "true"))

	res := handler.store.getNginxResourcesForGateway(types.NamespacedName{Name: "gw", Namespace: "default"})
	g.Expect(res.Service.Name).To(Equal("gw-nginx"))
	g.Expect(res.MetricsService.Name).To(BeEmpty())

	updated := *gateway
	updated.Listeners = append(
		slices.Clone(gateway.Listeners),
		&graph.Listener{Name: "l2", Source: gatewayv1.Listener{Port: 8080}},
	)
	g.Expect(provisioner.RegisterGateway(t.Context(), &updated, "gw-nginx")).To(Succeed())
	g.Expect(*deleted).ToNot(ContainElement("gw-nginx"))
}
