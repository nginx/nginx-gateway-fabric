package controller

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
	v1 "k8s.io/api/core/v1"
	discoveryV1 "k8s.io/api/discovery/v1"
	apiErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	k8sEvents "k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	inference "sigs.k8s.io/gateway-api-inference-extension/api/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/licensing/licensingfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/metrics/collectors"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/agentfakes"
	agentgrpcfakes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/grpcfakes"
	ngxConfig "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/configfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/provisioner/provisionerfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/statefakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status/statusfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/events"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf/fetch"
	wafPoller "github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf/poller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf/poller/pollerfakes"
)

var _ = Describe("eventHandler", func() {
	var (
		baseGraph         *graph.Graph
		handler           *eventHandlerImpl
		fakeProcessor     *statefakes.ChangeProcessorMock
		fakeGenerator     *configfakes.GeneratorMock
		fakeNginxUpdater  *agentfakes.NginxUpdaterMock
		fakeProvisioner   *provisionerfakes.ProvisionerMock
		fakeStatusUpdater *statusfakes.GroupUpdaterMock
		fakeEventRecorder *k8sEvents.FakeRecorder
		fakeK8sClient     client.WithWatch
		queue             *status.Queue
		namespace         = "nginx-gateway"
		configName        = "nginx-gateway-config"
		zapLogLevelSetter zapLogLevelSetter
		ctx               context.Context
		cancel            context.CancelFunc
	)

	expectReconfig := func(expectedConf dataplane.Configuration, expectedFiles ngxConfig.GenerateResult) {
		Expect(fakeProcessor.ProcessCalls()).Should(HaveLen(1))

		Expect(fakeGenerator.GenerateCalls()).Should(HaveLen(1))
		generateCall := fakeGenerator.GenerateCalls()[0]
		Expect(generateCall.Configuration).Should(Equal(expectedConf))

		nginxImageCalls := fakeProvisioner.NginxImageCalls()
		Expect(nginxImageCalls).Should(HaveLen(1))
		Expect(nginxImageCalls[0].ResourceName).To(Equal(controller.CreateNginxResourceName("gateway", "nginx")))

		updateConfigCalls := fakeNginxUpdater.UpdateConfigCalls()
		Expect(updateConfigCalls).Should(HaveLen(1))
		Expect(expectedFiles.ConfigApplyFiles).To(Equal(updateConfigCalls[0].ConfigApplyFiles))
		Expect(expectedFiles.ContentUpdateFiles).To(Equal(updateConfigCalls[0].ContentUpdateFiles))

		Eventually(
			func() int {
				return len(fakeStatusUpdater.UpdateGroupCalls())
			},
		).Should(Equal(2))
		firstUpdate := fakeStatusUpdater.UpdateGroupCalls()[0]
		Expect(firstUpdate.Name).To(Equal(groupAllExceptGateways))
		Expect(firstUpdate.Reqs).To(BeEmpty())

		secondUpdate := fakeStatusUpdater.UpdateGroupCalls()[1]
		Expect(secondUpdate.Name).To(Equal(groupGateways))
		Expect(secondUpdate.Reqs).To(HaveLen(1))

		Eventually(
			func() int {
				return len(fakeProvisioner.RegisterGatewayCalls())
			},
		).Should(Equal(1))
	}

	BeforeEach(func() {
		ctx, cancel = context.WithCancel(context.Background()) //nolint:fatcontext // ignore for test

		baseGraph = &graph.Graph{
			Gateways: map[types.NamespacedName]*graph.Gateway{
				{Namespace: "test", Name: "gateway"}: {
					Valid: true,
					Source: &gatewayv1.Gateway{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "gateway",
							Namespace: "test",
						},
					},
					Listeners: []*graph.Listener{
						{},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway", "nginx"),
					},
				},
			},
		}

		currentGraph := baseGraph
		fakeProcessor = &statefakes.ChangeProcessorMock{
			ForceRebuildFunc: func() {},
		}
		fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
			return currentGraph
		}
		fakeProcessor.GetLatestGraphFunc = func() *graph.Graph {
			return currentGraph
		}
		fakeGenerator = &configfakes.GeneratorMock{
			GenerateFunc: func(logr.Logger, dataplane.Configuration, ngxConfig.Overrides) ngxConfig.GenerateResult {
				return ngxConfig.GenerateResult{}
			},
		}
		fakeNginxUpdater = &agentfakes.NginxUpdaterMock{
			UpdateConfigFunc: func(
				*agent.Deployment,
				[]agent.File,
				[]agent.File,
				[]v1.VolumeMount,
				[]string,
			) bool {
				return true
			},
			UpdateUpstreamServersFunc: func(*agent.Deployment, dataplane.Configuration) {},
		}
		fakeProvisioner = &provisionerfakes.ProvisionerMock{}
		fakeProvisioner.RegisterGatewayFunc = func(context.Context, *graph.Gateway, string) error {
			return nil
		}
		fakeProvisioner.NginxImageFunc = func(*graph.Gateway, string) string {
			return "nginx:test"
		}
		fakeStatusUpdater = &statusfakes.GroupUpdaterMock{
			UpdateGroupFunc: func(context.Context, logr.Logger, string, ...status.UpdateRequest) {},
		}
		fakeEventRecorder = k8sEvents.NewFakeRecorder(1)
		zapLogLevelSetter = newZapLogLevelSetter(zap.NewAtomicLevel())
		queue = status.NewQueue()

		gatewaySvc := &v1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "test",
				Name:      "gateway-nginx",
			},
			Spec: v1.ServiceSpec{
				ClusterIP: "1.2.3.4",
			},
		}
		fakeK8sClient = fake.NewClientBuilder().WithScheme(scheme).WithObjects(gatewaySvc).Build()

		handler = newEventHandlerImpl(eventHandlerConfig{
			ctx:              ctx,
			k8sClient:        fakeK8sClient,
			processor:        fakeProcessor,
			generator:        fakeGenerator,
			logLevelSetter:   zapLogLevelSetter,
			nginxUpdater:     fakeNginxUpdater,
			nginxProvisioner: fakeProvisioner,
			statusUpdater:    fakeStatusUpdater,
			eventRecorder:    fakeEventRecorder,
			deployCtxCollector: &licensingfakes.CollectorMock{
				CollectFunc: func(context.Context, logr.Logger) (dataplane.DeploymentContext, error) {
					return dataplane.DeploymentContext{}, nil
				},
			},
			graphBuiltHealthChecker: newGraphBuiltHealthChecker(),
			statusQueue:             queue,
			nginxDeployments:        agent.NewDeploymentStore(&agentgrpcfakes.ConnectionsTrackerMock{}),
			controlConfigNSName:     types.NamespacedName{Namespace: namespace, Name: configName},
			gatewayPodConfig: config.GatewayPodConfig{
				ServiceName: "nginx-gateway",
				Namespace:   "nginx-gateway",
			},
			gatewayClassName: "nginx",
			metricsCollector: collectors.NewControllerNoopCollector(),
		})
		Expect(handler.cfg.graphBuiltHealthChecker.ready).To(BeFalse())
		handler.leader = true
	})

	AfterEach(func() {
		cancel()
	})

	Describe("Secret label filtering", func() {
		var filter *secretLabelFilter

		BeforeEach(func() {
			var err error
			filter, err = newSecretLabelFilter(config.Config{
				SecretLabelSelector: "gateway.nginx.org/watch=true",
				GatewayPodConfig:    config.GatewayPodConfig{Namespace: namespace},
			})
			Expect(err).NotTo(HaveOccurred())
			handler.cfg.secretFilter = filter
		})

		It("replaces disallowed Secret upserts with deletes before processing", func() {
			unlabeled := &v1.Secret{
				ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "cert"},
			}
			labeled := &v1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: namespace,
					Name:      "labeled-cert",
					Labels:    map[string]string{"gateway.nginx.org/watch": "true"},
				},
			}

			handler.HandleEventBatch(ctx, logr.Discard(), events.EventBatch{
				&events.UpsertEvent{Resource: unlabeled},
				&events.UpsertEvent{Resource: labeled},
			})

			calls := fakeProcessor.ProcessCalls()
			Expect(calls).To(HaveLen(1))

			batch := calls[0].Batch
			Expect(batch).To(HaveLen(2))

			delEvent, ok := batch[0].(*events.DeleteEvent)
			Expect(ok).To(BeTrue())
			Expect(delEvent.NamespacedName).To(Equal(types.NamespacedName{Namespace: namespace, Name: "cert"}))

			upsertEvent, ok := batch[1].(*events.UpsertEvent)
			Expect(ok).To(BeTrue())
			Expect(upsertEvent.Resource.GetName()).To(Equal("labeled-cert"))
		})
	})

	Describe("Process the Gateway API resources events", func() {
		fakeCfgResult := ngxConfig.GenerateResult{
			ConfigApplyFiles: []agent.File{
				{
					Meta: &pb.FileMeta{
						Name: "test.conf",
					},
				},
			},
		}

		checkProcessEventExpectations := func(batch events.EventBatch) {
			Expect(fakeProcessor.ProcessCalls()).Should(HaveLen(1))
			Expect(fakeProcessor.ProcessCalls()[0].Batch).Should(Equal(batch))
		}

		BeforeEach(func() {
			fakeGenerator.GenerateFunc = func(
				logr.Logger,
				dataplane.Configuration,
				ngxConfig.Overrides,
			) ngxConfig.GenerateResult {
				return fakeCfgResult
			}
		})

		AfterEach(func() {
			Expect(handler.cfg.graphBuiltHealthChecker.ready).To(BeTrue())
		})

		When("a batch has one event", func() {
			It("should process Upsert", func() {
				e := &events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}}
				batch := []any{e}

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				dcfg := dataplane.GetDefaultConfiguration(logr.Discard(), &graph.Graph{}, &graph.Gateway{})

				checkProcessEventExpectations(batch)
				expectReconfig(dcfg, fakeCfgResult)
				config := handler.GetLatestConfiguration()
				Expect(config).To(HaveLen(1))
				Expect(helpers.Diff(config[0], &dcfg)).To(BeEmpty())
			})
			It("should process Delete", func() {
				e := &events.DeleteEvent{
					Type:           &gatewayv1.HTTPRoute{},
					NamespacedName: types.NamespacedName{Namespace: "test", Name: "route"},
				}
				batch := []any{e}

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				dcfg := dataplane.GetDefaultConfiguration(logr.Discard(), &graph.Graph{}, &graph.Gateway{})

				checkProcessEventExpectations(batch)
				expectReconfig(dcfg, fakeCfgResult)
				config := handler.GetLatestConfiguration()
				Expect(config).To(HaveLen(1))
				Expect(helpers.Diff(config[0], &dcfg)).To(BeEmpty())
			})

			It("should not build anything if Gateway isn't set", func() {
				fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
					return &graph.Graph{}
				}

				e := &events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}}
				batch := []any{e}

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				checkProcessEventExpectations(batch)
				Expect(fakeProvisioner.RegisterGatewayCalls()).Should(BeEmpty())
				Expect(fakeGenerator.GenerateCalls()).Should(BeEmpty())
				// status update for GatewayClass should still occur
				Eventually(
					func() int {
						return len(fakeStatusUpdater.UpdateGroupCalls())
					},
				).Should(Equal(1))
			})
			It("should not build anything if graph is nil", func() {
				fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
					return nil
				}

				e := &events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}}
				batch := []any{e}

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				checkProcessEventExpectations(batch)
				Expect(fakeProvisioner.RegisterGatewayCalls()).Should(BeEmpty())
				Expect(fakeGenerator.GenerateCalls()).Should(BeEmpty())
				// status update for GatewayClass should not occur
				Eventually(
					func() int {
						return len(fakeStatusUpdater.UpdateGroupCalls())
					},
				).Should(Equal(0))
			})
			It("should update gateway class even if gateway is invalid", func() {
				fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
					return &graph.Graph{
						Gateways: map[types.NamespacedName]*graph.Gateway{
							{Namespace: "test", Name: "gateway"}: {
								Valid: false,
								Source: &gatewayv1.Gateway{
									ObjectMeta: metav1.ObjectMeta{
										Name:      "gateway",
										Namespace: "test",
									},
								},
								Listeners: []*graph.Listener{
									{},
								},
							},
						},
					}
				}

				e := &events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}}
				batch := []any{e}

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				checkProcessEventExpectations(batch)
				// status update should still occur for GatewayClasses
				Eventually(
					func() int {
						return len(fakeStatusUpdater.UpdateGroupCalls())
					},
				).Should(Equal(1))
			})
			It("should handle gateway with no listeners", func() {
				fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
					return &graph.Graph{
						Gateways: map[types.NamespacedName]*graph.Gateway{
							{Namespace: "test", Name: "gateway"}: {
								Valid: true,
								Source: &gatewayv1.Gateway{
									ObjectMeta: metav1.ObjectMeta{
										Name:      "gateway",
										Namespace: "test",
									},
								},
								Listeners: []*graph.Listener{},
								DeploymentName: types.NamespacedName{
									Namespace: "test",
									Name:      controller.CreateNginxResourceName("gateway", "nginx"),
								},
							},
						},
					}
				}

				e := &events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}}
				batch := []any{e}

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				checkProcessEventExpectations(batch)

				// Provisioner should still be called to deprovision resources
				Eventually(
					func() int {
						return len(fakeProvisioner.RegisterGatewayCalls())
					},
				).Should(Equal(1))

				// Generator should not be called since no listeners
				Expect(fakeGenerator.GenerateCalls()).Should(BeEmpty())

				// Status update should occur
				Eventually(
					func() int {
						return len(fakeStatusUpdater.UpdateGroupCalls())
					},
				).Should(Equal(2))

				// Verify that status updates were made for both all-except-gateways and gateways groups
				Expect(fakeStatusUpdater.UpdateGroupCalls()[0].Name).To(Equal(groupAllExceptGateways))

				Expect(fakeStatusUpdater.UpdateGroupCalls()[1].Name).To(Equal(groupGateways))
			})
		})

		When("a batch has multiple events", func() {
			It("should process events", func() {
				upsertEvent := &events.UpsertEvent{Resource: &gatewayv1.Gateway{}}
				deleteEvent := &events.DeleteEvent{
					Type:           &gatewayv1.HTTPRoute{},
					NamespacedName: types.NamespacedName{Namespace: "test", Name: "route"},
				}
				batch := []any{upsertEvent, deleteEvent}

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				checkProcessEventExpectations(batch)

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				dcfg := dataplane.GetDefaultConfiguration(logr.Discard(), &graph.Graph{}, &graph.Gateway{})

				config := handler.GetLatestConfiguration()
				Expect(config).To(HaveLen(1))
				Expect(helpers.Diff(config[0], &dcfg)).To(BeEmpty())
			})
		})
	})

	When("receiving control plane configuration updates", func() {
		cfg := func(level ngfAPI.ControllerLogLevel) *ngfAPI.NginxGateway {
			return &ngfAPI.NginxGateway{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: namespace,
					Name:      configName,
				},
				Spec: ngfAPI.NginxGatewaySpec{
					Logging: &ngfAPI.Logging{
						Level: helpers.GetPointer(level),
					},
				},
			}
		}

		BeforeEach(func() {
			fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
				return &graph.Graph{}
			}
		})

		It("handles a valid config", func() {
			batch := []any{&events.UpsertEvent{Resource: cfg(ngfAPI.ControllerLogLevelError)}}
			handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

			Expect(handler.GetLatestConfiguration()).To(BeEmpty())

			Eventually(
				func() int {
					return len(fakeStatusUpdater.UpdateGroupCalls())
				},
			).Should(BeNumerically(">", 1))

			update := fakeStatusUpdater.UpdateGroupCalls()[0]
			Expect(update.Name).To(Equal(groupControlPlane))
			Expect(update.Reqs).To(HaveLen(1))

			Expect(zapLogLevelSetter.Enabled(zap.DebugLevel)).To(BeFalse())
			Expect(zapLogLevelSetter.Enabled(zap.ErrorLevel)).To(BeTrue())
		})

		It("handles an invalid config", func() {
			batch := []any{&events.UpsertEvent{Resource: cfg(ngfAPI.ControllerLogLevel("invalid"))}}
			handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

			Expect(handler.GetLatestConfiguration()).To(BeEmpty())

			Eventually(
				func() int {
					return len(fakeStatusUpdater.UpdateGroupCalls())
				},
			).Should(BeNumerically(">", 1))

			update := fakeStatusUpdater.UpdateGroupCalls()[0]
			Expect(update.Name).To(Equal(groupControlPlane))
			Expect(update.Reqs).To(HaveLen(1))

			var event string
			Eventually(fakeEventRecorder.Events).Should(Receive(&event))
			Expect(event).To(Equal(
				"Warning UpdateFailed Failed to update control plane configuration: logging.level: Unsupported value: " +
					"\"invalid\": supported values: \"info\", \"debug\", \"error\"",
			))
			Expect(zapLogLevelSetter.Enabled(zap.InfoLevel)).To(BeTrue())
		})

		It("handles a deleted config", func() {
			batch := []any{
				&events.DeleteEvent{
					Type: &ngfAPI.NginxGateway{},
					NamespacedName: types.NamespacedName{
						Namespace: namespace,
						Name:      configName,
					},
				},
			}
			handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

			Expect(handler.GetLatestConfiguration()).To(BeEmpty())

			Eventually(
				func() int {
					return len(fakeStatusUpdater.UpdateGroupCalls())
				},
			).Should(BeNumerically(">", 1))

			update := fakeStatusUpdater.UpdateGroupCalls()[0]
			Expect(update.Name).To(Equal(groupControlPlane))
			Expect(update.Reqs).To(BeEmpty())

			var event string
			Eventually(fakeEventRecorder.Events).Should(Receive(&event))
			Expect(event).To(Equal("Warning ResourceDeleted NginxGateway configuration was deleted; using defaults"))
			Expect(zapLogLevelSetter.Enabled(zap.InfoLevel)).To(BeTrue())
		})
	})

	Context("NGINX Plus API calls", func() {
		e := &events.UpsertEvent{Resource: &discoveryV1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "nginx-gateway",
				Namespace: "nginx-gateway",
			},
		}}
		batch := []any{e}

		BeforeEach(func() {
			fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
				return &graph.Graph{
					Gateways: map[types.NamespacedName]*graph.Gateway{
						{}: {
							Source: &gatewayv1.Gateway{
								ObjectMeta: metav1.ObjectMeta{
									Namespace: "test",
									Name:      "gateway",
								},
							},
							Listeners: []*graph.Listener{
								{},
							},
							Valid: true,
						},
					},
				}
			}
		})

		When("running NGINX Plus", func() {
			It("should call the NGINX Plus API", func() {
				handler.cfg.plus = true

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				dcfg := dataplane.GetDefaultConfiguration(logr.Discard(), &graph.Graph{}, &graph.Gateway{})
				dcfg.NginxPlus = dataplane.NginxPlus{AllowedAddresses: []string{"127.0.0.1"}}

				config := handler.GetLatestConfiguration()
				Expect(config).To(HaveLen(1))
				Expect(helpers.Diff(config[0], &dcfg)).To(BeEmpty())

				Expect(fakeGenerator.GenerateCalls()).Should(HaveLen(1))
				Expect(fakeNginxUpdater.UpdateUpstreamServersCalls()).To(HaveLen(1))
			})
		})

		When("not running NGINX Plus", func() {
			It("should not call the NGINX Plus API", func() {
				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				dcfg := dataplane.GetDefaultConfiguration(logr.Discard(), &graph.Graph{}, &graph.Gateway{})

				config := handler.GetLatestConfiguration()
				Expect(config).To(HaveLen(1))
				Expect(helpers.Diff(config[0], &dcfg)).To(BeEmpty())

				Expect(fakeGenerator.GenerateCalls()).Should(HaveLen(1))
				Expect(fakeNginxUpdater.UpdateConfigCalls()).To(HaveLen(1))
				Expect(fakeNginxUpdater.UpdateUpstreamServersCalls()).To(BeEmpty())
			})
		})

		When("a configRetry scheduler is configured", func() {
			var retryEventCh chan any

			BeforeEach(func() {
				retryEventCh = make(chan any, 1)
				handler.cfg.configRetry = newConfigRetryScheduler(ctx, retryEventCh)
				handler.cfg.configRetry.backoff.Duration = time.Millisecond
			})

			It("schedules a retry for a Deployment with a config apply error", func() {
				depNsName := types.NamespacedName{}
				deployment := handler.cfg.nginxDeployments.LoadOrStore(ctx, depNsName, "gateway")
				deployment.SetLatestConfigError(errors.New("apply failed"))

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				Eventually(retryEventCh).Should(Receive(Equal(events.ConfigRetryEvent{Deployment: depNsName})))

				// The retried apply succeeds: the retry state is cleared without panicking.
				deployment.SetLatestConfigError(nil)
				Expect(func() {
					handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
				}).ToNot(Panic())
				Expect(handler.cfg.configRetry.retries).To(BeEmpty())
			})

			It("cancels a pending retry when only a business error remains", func() {
				depNsName := types.NamespacedName{}
				deployment := handler.cfg.nginxDeployments.LoadOrStore(ctx, depNsName, "gateway")
				handler.cfg.configRetry.backoff.Duration = time.Hour
				handler.cfg.configRetry.Reconcile(depNsName, errors.New("apply failed"))
				deployment.SetLatestUpstreamError(errors.New("existing upstream error"))

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
				Expect(handler.cfg.configRetry.retries).ToNot(HaveKey(depNsName))

				deployment.SetLatestUpstreamError(nil)
				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
				Expect(handler.cfg.configRetry.retries).ToNot(HaveKey(depNsName))
			})

			It("does not rearm a fired retry after configuration recovers", func() {
				depNsName := types.NamespacedName{}
				deployment := handler.cfg.nginxDeployments.LoadOrStore(ctx, depNsName, "gateway")
				deployment.SetLatestConfigError(errors.New("apply failed"))
				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
				Eventually(retryEventCh).Should(Receive(Equal(events.ConfigRetryEvent{Deployment: depNsName})))

				deployment.SetLatestConfigError(nil)
				deployment.SetLatestUpstreamError(errors.New("upstream failed"))
				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
				Consistently(retryEventCh).ShouldNot(Receive())
				Expect(handler.cfg.configRetry.retries).To(BeEmpty())

				deployment.SetLatestUpstreamError(nil)
				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
				Expect(handler.cfg.configRetry.retries).To(BeEmpty())
			})

			It("keeps initial replay registration ordered after retry reconciliation", func() {
				depNsName := types.NamespacedName{}
				deployment := handler.cfg.nginxDeployments.LoadOrStore(ctx, depNsName, "gateway")
				scheduler := handler.cfg.configRetry
				scheduler.backoff.Duration = time.Hour

				// Hold the scheduler mutex so the handler cannot complete its
				// retry decision while we check the initial subscriber's lock.
				scheduler.mu.Lock()
				updated := make(chan struct{})
				done := make(chan struct{})
				fakeNginxUpdater.UpdateConfigFunc = func(
					*agent.Deployment, []agent.File, []agent.File, []v1.VolumeMount, []string,
				) bool {
					close(updated)
					return true
				}
				go func() {
					defer close(done)
					handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
				}()
				defer func() {
					scheduler.mu.Unlock()
					Eventually(done).Should(BeClosed())
				}()
				Eventually(updated).Should(BeClosed())
				Consistently(func() bool {
					if deployment.FileLock.TryRLock() {
						deployment.FileLock.RUnlock()
						return true
					}
					return false
				}, 100*time.Millisecond).Should(BeFalse())
			})

			It("does not start a new periodic retry for an ordinary upstream-only error", func() {
				depNsName := types.NamespacedName{}
				deployment := handler.cfg.nginxDeployments.LoadOrStore(ctx, depNsName, "gateway")
				deployment.SetLatestUpstreamError(errors.New("persistent upstream business error"))

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
				Expect(handler.cfg.configRetry.retries).To(BeEmpty())
				Consistently(retryEventCh).ShouldNot(Receive())
			})

			It("does not schedule a retry for a Deployment without a config apply error", func() {
				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				Consistently(retryEventCh).ShouldNot(Receive())
				Expect(handler.cfg.configRetry.retries).To(BeEmpty())
			})

			It("stops retries for Deployments that are no longer in the graph", func() {
				depNsName := types.NamespacedName{Namespace: "test", Name: "removed"}
				handler.cfg.configRetry.Reconcile(depNsName, errors.New("apply failed"))
				Expect(handler.cfg.configRetry.retries).To(HaveKey(depNsName))

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				Expect(handler.cfg.configRetry.retries).ToNot(HaveKey(depNsName))
			})

			It("stops retries for Gateways that skip config generation", func() {
				depNsName := types.NamespacedName{
					Namespace: "test",
					Name:      controller.CreateNginxResourceName("gateway", "nginx"),
				}
				handler.cfg.configRetry.Reconcile(depNsName, errors.New("apply failed"))

				fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
					return &graph.Graph{
						Gateways: map[types.NamespacedName]*graph.Gateway{
							{Namespace: "test", Name: "gateway"}: {
								Valid: true,
								Source: &gatewayv1.Gateway{
									ObjectMeta: metav1.ObjectMeta{Name: "gateway", Namespace: "test"},
								},
								// No listeners: config generation is skipped for this Gateway.
								Listeners:      nil,
								DeploymentName: depNsName,
							},
						},
					}
				}

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				Expect(handler.cfg.configRetry.retries).To(BeEmpty())
			})

			It("stops all retries when the last Gateway is deleted", func() {
				depNsName := types.NamespacedName{
					Namespace: "test",
					Name:      controller.CreateNginxResourceName("gateway", "nginx"),
				}
				handler.cfg.configRetry.backoff.Duration = time.Hour
				handler.cfg.configRetry.Reconcile(depNsName, errors.New("apply failed"))
				Expect(handler.cfg.configRetry.retries).To(HaveKey(depNsName))

				fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
					return &graph.Graph{}
				}

				handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

				Expect(handler.cfg.configRetry.retries).To(BeEmpty())
				Consistently(retryEventCh).ShouldNot(Receive())
			})
		})
	})

	It("should not treat a no-op UpdateConfig as an NGINX config push", func() {
		fakeGenerator.GenerateFunc = func(
			logr.Logger,
			dataplane.Configuration,
			ngxConfig.Overrides,
		) ngxConfig.GenerateResult {
			return ngxConfig.GenerateResult{
				ConfigApplyFiles: []agent.File{
					{
						Meta: &pb.FileMeta{
							Name: "test.conf",
						},
					},
				},
			}
		}
		fakeNginxUpdater.UpdateConfigFunc = func(
			*agent.Deployment,
			[]agent.File,
			[]agent.File,
			[]v1.VolumeMount,
			[]string,
		) bool {
			return false
		}

		gwNSName := types.NamespacedName{Namespace: "test", Name: "gateway"}
		priorErr := errors.New("prior reload error")
		handler.latestReloadResults[gwNSName] = graph.NginxReloadResult{Error: priorErr}

		handler.HandleEventBatch(context.Background(), logr.Discard(), []any{
			&events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}},
		})

		Eventually(func() int {
			return len(fakeProvisioner.RegisterGatewayCalls())
		}).Should(Equal(1))
		Eventually(func() int {
			return len(fakeStatusUpdater.UpdateGroupCalls())
		}).Should(BeNumerically(">=", 1))

		Expect(fakeNginxUpdater.UpdateConfigCalls()).To(HaveLen(1))
		// waitForStatusUpdates must not clear a prior reload error when nothing was pushed.
		Expect(handler.latestReloadResults[gwNSName].Error).To(Equal(priorErr))
	})

	It("should update status when receiving a queue event", func() {
		obj := &status.QueueObject{
			UpdateType: status.UpdateAll,
			Deployment: status.Deployment{
				NamespacedName: types.NamespacedName{
					Namespace: "test",
					Name:      controller.CreateNginxResourceName("gateway", "nginx"),
				},
				GatewayName: "gateway",
			},
			Error: errors.New("status error"),
		}
		queue.Enqueue(obj)

		Eventually(
			func() int {
				return len(fakeStatusUpdater.UpdateGroupCalls())
			},
		).Should(Equal(2))

		gwNSName := types.NamespacedName{Namespace: "test", Name: "gateway"}
		Expect(handler.latestReloadResults[gwNSName].Error).To(HaveOccurred())
		Expect(handler.latestReloadResults[gwNSName].Error.Error()).To(Equal("status error"))
	})

	// Regression test: every graph rebuild constructs brand-new graph.Gateway structs from
	// scratch, so a failed config apply's Programmed=False status must not depend on any
	// in-place mutation of a graph.Gateway surviving across rebuilds/snapshots. If it did,
	// the very next, unrelated status update (for a different reason entirely) would silently
	// reset the Gateway back to looking healthy even though nginx is still running stale config.
	It("persists a Gateway's failed reload status across an unrelated status update", func() {
		gwNSName := types.NamespacedName{Namespace: "test", Name: "gateway"}
		depNSName := types.NamespacedName{
			Namespace: "test",
			Name:      controller.CreateNginxResourceName("gateway", "nginx"),
		}

		// GetLatestGraph is stubbed to return a freshly-constructed Gateway on every call,
		// mirroring production behavior where ChangeProcessorImpl.GetLatestGraph() returns an
		// independent snapshot/clone of the graph each time, not the same long-lived object.
		newBaseGraph := func() *graph.Graph {
			return &graph.Graph{
				Gateways: map[types.NamespacedName]*graph.Gateway{
					gwNSName: {
						Valid: true,
						Source: &gatewayv1.Gateway{
							ObjectMeta: metav1.ObjectMeta{Name: "gateway", Namespace: "test"},
						},
						Listeners:      []*graph.Listener{{}},
						DeploymentName: depNSName,
					},
				},
			}
		}
		fakeProcessor.GetLatestGraphFunc = func() *graph.Graph { return newBaseGraph() }

		// First: a failed config apply for our Gateway.
		queue.Enqueue(&status.QueueObject{
			UpdateType:        status.UpdateAll,
			NginxConfigPushed: true,
			Error:             errors.New("config apply failed"),
			Deployment: status.Deployment{
				NamespacedName: depNSName,
				GatewayName:    "gateway",
			},
		})

		Eventually(func() int {
			return len(fakeStatusUpdater.UpdateGroupCalls())
		}).Should(Equal(2))

		findProgrammedCondition := func(callIndex int) *metav1.Condition {
			call := fakeStatusUpdater.UpdateGroupCalls()[callIndex]
			if call.Name != groupGateways {
				return nil
			}
			for _, req := range call.Reqs {
				gw := &gatewayv1.Gateway{}
				req.Setter(gw)
				for _, c := range gw.Status.Conditions {
					if c.Type == string(gatewayv1.GatewayConditionProgrammed) {
						cond := c
						return &cond
					}
				}
			}
			return nil
		}

		cond := findProgrammedCondition(1)
		Expect(cond).ToNot(BeNil())
		Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		Expect(cond.Message).To(ContainSubstring("config apply failed"))

		// Second: a completely unrelated, status-only update for the same Gateway (e.g. a WAF
		// poll callback finishing, per the NginxConfigPushed doc comment on QueueObject) --
		// NginxConfigPushed is false and there's no error, so this must NOT be treated as
		// "the config apply succeeded" and must not clear the Programmed=False condition set
		// above.
		queue.Enqueue(&status.QueueObject{
			UpdateType: status.UpdateAll,
			Deployment: status.Deployment{
				NamespacedName: depNSName,
				GatewayName:    "gateway",
			},
		})

		Eventually(func() int {
			return len(fakeStatusUpdater.UpdateGroupCalls())
		}).Should(Equal(4))

		cond = findProgrammedCondition(3)
		Expect(cond).ToNot(BeNil())
		Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		Expect(cond.Message).To(ContainSubstring("config apply failed"))
	})

	It("should clear statuses for resources dropped from the graph", func() {
		routeNsName := types.NamespacedName{Namespace: "test", Name: "orphaned-route"}
		graphWithRoute := &graph.Graph{
			Gateways: baseGraph.Gateways,
			Routes: map[graph.RouteKey]*graph.L7Route{
				{
					NamespacedName: routeNsName,
					RouteType:      graph.RouteTypeHTTP,
				}: {
					RouteType: graph.RouteTypeHTTP,
					Source: &gatewayv1.HTTPRoute{
						ObjectMeta: metav1.ObjectMeta{
							Namespace:  routeNsName.Namespace,
							Name:       routeNsName.Name,
							Generation: 1,
						},
					},
				},
			},
		}
		graphWithoutRoute := &graph.Graph{
			Gateways: baseGraph.Gateways,
		}
		Expect(fakeK8sClient.Create(context.Background(), &gatewayv1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:  routeNsName.Namespace,
				Name:       routeNsName.Name,
				Generation: 1,
			},
		})).To(Succeed())

		handler.prepareDroppedStatusRequests(graphWithRoute)
		Expect(handler.consumeDroppedStatusRequests()).To(BeEmpty())

		handler.prepareDroppedStatusRequests(graphWithoutRoute)
		droppedReqs := handler.consumeDroppedStatusRequests()
		Expect(droppedReqs).To(HaveLen(1))
		handler.updateStatuses(context.Background(), graphWithoutRoute, nil, droppedReqs)
		Expect(fakeStatusUpdater.UpdateGroupCalls()).To(HaveLen(1))

		Expect(fakeStatusUpdater.UpdateGroupCalls()[0].Name).To(Equal(groupAllExceptGateways))

		reqs := droppedReqs
		found := false
		for _, req := range reqs {
			if req.NsName == routeNsName {
				found = true
				break
			}
		}
		Expect(found).To(BeTrue())
	})

	It("should update Gateway status when receiving a queue event", func() {
		obj := &status.QueueObject{
			UpdateType: status.UpdateGateway,
			Deployment: status.Deployment{
				NamespacedName: types.NamespacedName{
					Namespace: "test",
					Name:      controller.CreateNginxResourceName("gateway", "nginx"),
				},
				GatewayName: "gateway",
			},
			GatewayService: &v1.Service{},
		}
		queue.Enqueue(obj)

		Eventually(
			func() int {
				return len(fakeStatusUpdater.UpdateGroupCalls())
			},
		).Should(Equal(1))
	})

	It("should update nginx conf only when leader", func() {
		e := &events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}}
		batch := []any{e}
		readyChannel := handler.cfg.graphBuiltHealthChecker.getReadyCh()

		fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
			return &graph.Graph{
				Gateways: map[types.NamespacedName]*graph.Gateway{
					{}: {
						Source: &gatewayv1.Gateway{
							ObjectMeta: metav1.ObjectMeta{
								Namespace: "test",
								Name:      "gateway",
							},
						},
						Listeners: []*graph.Listener{
							{},
						},
						Valid: true,
					},
				},
			}
		}

		Expect(handler.cfg.graphBuiltHealthChecker.readyCheck(nil)).ToNot(Succeed())
		handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

		dcfg := dataplane.GetDefaultConfiguration(logr.Discard(), &graph.Graph{}, &graph.Gateway{})
		config := handler.GetLatestConfiguration()
		Expect(config).To(HaveLen(1))
		Expect(helpers.Diff(config[0], &dcfg)).To(BeEmpty())

		Expect(readyChannel).To(BeClosed())

		Expect(handler.cfg.graphBuiltHealthChecker.readyCheck(nil)).To(Succeed())
	})

	It("should create a headless Service for each referenced InferencePool", func() {
		namespace := "test-ns"
		poolName1 := "pool1"
		poolName2 := "pool2"
		poolUID1 := types.UID("uid1")
		poolUID2 := types.UID("uid2")

		pool1 := &inference.InferencePool{
			ObjectMeta: metav1.ObjectMeta{
				Name:      poolName1,
				Namespace: namespace,
				UID:       poolUID1,
			},
			Spec: inference.InferencePoolSpec{
				Selector: inference.LabelSelector{
					MatchLabels: map[inference.LabelKey]inference.LabelValue{"app": "foo"},
				},
				TargetPorts: []inference.Port{
					{Number: 8081},
				},
			},
		}

		g := &graph.Graph{
			Gateways: map[types.NamespacedName]*graph.Gateway{
				{}: {
					Source: &gatewayv1.Gateway{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "gateway",
						},
					},
					Valid: true,
				},
			},
			ReferencedInferencePools: map[types.NamespacedName]*graph.ReferencedInferencePool{
				{Namespace: namespace, Name: poolName1}: {Source: pool1},
				{Namespace: namespace, Name: poolName2}: {
					Source: &inference.InferencePool{
						ObjectMeta: metav1.ObjectMeta{
							Name:      poolName2,
							Namespace: namespace,
							UID:       poolUID2,
						},
						Spec: inference.InferencePoolSpec{
							Selector: inference.LabelSelector{
								MatchLabels: map[inference.LabelKey]inference.LabelValue{"app": "bar"},
							},
							TargetPorts: []inference.Port{
								{Number: 9090},
							},
						},
					},
				},
			},
		}

		fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
			return g
		}

		e := &events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}}
		batch := []any{e}

		handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

		// Check Service for pool1
		svc1 := &v1.Service{}
		svcName1 := controller.CreateInferencePoolServiceName(poolName1)
		err := fakeK8sClient.Get(context.Background(), types.NamespacedName{Name: svcName1, Namespace: namespace}, svc1)
		Expect(err).ToNot(HaveOccurred())
		Expect(svc1.Spec.ClusterIP).To(Equal(v1.ClusterIPNone))
		Expect(svc1.Spec.Selector).To(HaveKeyWithValue("app", "foo"))
		Expect(svc1.Spec.Ports).To(HaveLen(1))
		Expect(svc1.Spec.Ports[0].Port).To(Equal(int32(8081)))
		Expect(svc1.OwnerReferences).To(HaveLen(1))
		Expect(svc1.OwnerReferences[0].Name).To(Equal(poolName1))
		Expect(svc1.OwnerReferences[0].UID).To(Equal(poolUID1))

		// Check Service for pool2
		svc2 := &v1.Service{}
		svcName2 := controller.CreateInferencePoolServiceName(poolName2)
		err = fakeK8sClient.Get(context.Background(), types.NamespacedName{Name: svcName2, Namespace: namespace}, svc2)
		Expect(err).ToNot(HaveOccurred())
		Expect(svc2.Spec.ClusterIP).To(Equal(v1.ClusterIPNone))
		Expect(svc2.Spec.Selector).To(HaveKeyWithValue("app", "bar"))
		Expect(svc2.Spec.Ports).To(HaveLen(1))
		Expect(svc2.Spec.Ports[0].Port).To(Equal(int32(9090)))
		Expect(svc2.OwnerReferences).To(HaveLen(1))
		Expect(svc2.OwnerReferences[0].Name).To(Equal(poolName2))
		Expect(svc2.OwnerReferences[0].UID).To(Equal(poolUID2))

		// Now update pool1's selector and ensure the Service selector is updated
		updatedSelector := map[inference.LabelKey]inference.LabelValue{"app": "baz"}
		pool1.Spec.Selector.MatchLabels = updatedSelector

		// Simulate the updated pool in the graph
		g.ReferencedInferencePools[types.NamespacedName{Namespace: namespace, Name: poolName1}].Source = pool1
		fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
			return g
		}

		e = &events.UpsertEvent{Resource: &inference.InferencePool{}}
		batch = []any{e}
		handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

		// Check that the Service selector was updated
		svc1 = &v1.Service{}
		err = fakeK8sClient.Get(context.Background(), types.NamespacedName{Name: svcName1, Namespace: namespace}, svc1)
		Expect(err).ToNot(HaveOccurred())
		Expect(svc1.Spec.Selector).To(HaveKeyWithValue("app", "baz"))
	})

	It("should return cleanup requests for inference pools that are no longer referenced", func() {
		pool1 := types.NamespacedName{Namespace: "test-ns", Name: "pool1"}
		pool2 := types.NamespacedName{Namespace: "test-ns", Name: "pool2"}

		firstGraph := &graph.Graph{
			ReferencedInferencePools: map[types.NamespacedName]*graph.ReferencedInferencePool{
				pool1: {},
				pool2: {},
			},
		}
		secondGraph := &graph.Graph{
			ReferencedInferencePools: map[types.NamespacedName]*graph.ReferencedInferencePool{
				pool2: {},
			},
		}

		Expect(handler.inferencePoolCleanupRequests(firstGraph)).To(BeEmpty())
		Expect(handler.inferencePoolCleanupRequests(secondGraph)).To(Equal(map[types.NamespacedName]struct{}{
			pool1: {},
		}))
		Expect(handler.inferencePoolCleanupRequests(&graph.Graph{})).To(Equal(map[types.NamespacedName]struct{}{
			pool2: {},
		}))
	})

	It("should panic for an unknown event type", func() {
		e := &struct{}{}

		handle := func() {
			batch := []any{e}
			handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
		}

		Expect(handle).Should(Panic())

		Expect(handler.GetLatestConfiguration()).To(BeEmpty())
	})

	It("should withhold config push and enqueue status update when WAF bundle is pending", func() {
		gwNsName := types.NamespacedName{Namespace: "test", Name: "gateway"}
		pendingGraph := &graph.Graph{
			Gateways: map[types.NamespacedName]*graph.Gateway{
				gwNsName: {
					Valid: true,
					Source: &gatewayv1.Gateway{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: gwNsName.Namespace,
							Name:      gwNsName.Name,
						},
					},
					DeploymentName: types.NamespacedName{Namespace: "test", Name: "gateway-nginx"},
				},
			},
			NGFPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): {
					Source: makeWAFPolicy(false),
					WAFState: &graph.PolicyWAFState{
						BundlePending: true,
					},
					TargetRefs: []graph.PolicyTargetRef{
						{Kind: kinds.Gateway, Nsname: gwNsName},
					},
				},
			},
		}

		fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
			return pendingGraph
		}
		fakeProcessor.GetLatestGraphFunc = func() *graph.Graph {
			return pendingGraph
		}

		e := &events.UpsertEvent{Resource: &gatewayv1.Gateway{}}
		handler.HandleEventBatch(context.Background(), logr.Discard(), []any{e})

		Expect(fakeNginxUpdater.UpdateConfigCalls()).To(BeEmpty())
		// Status update is consumed by waitForStatusUpdates and triggers UpdateGroup.
		// Use Eventually because waitForStatusUpdates runs in a separate goroutine.
		Eventually(func() int { return len(fakeStatusUpdater.UpdateGroupCalls()) }).Should(BeNumerically(">=", 1))
	})

	It("should push config when WAF bundle is pending and fail-open is enabled", func() {
		gwNsName := types.NamespacedName{Namespace: "test", Name: "gateway"}
		pendingGraph := &graph.Graph{
			Gateways: map[types.NamespacedName]*graph.Gateway{
				gwNsName: {
					Valid: true,
					Source: &gatewayv1.Gateway{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: gwNsName.Namespace,
							Name:      gwNsName.Name,
						},
					},
					DeploymentName: types.NamespacedName{Namespace: "test", Name: "gateway-nginx"},
					Listeners: []*graph.Listener{
						{
							Name:        "http",
							GatewayName: gwNsName,
							Source: gatewayv1.Listener{
								Name:     "http",
								Protocol: gatewayv1.HTTPProtocolType,
								Port:     80,
							},
							Routes: map[graph.RouteKey]*graph.L7Route{},
							Valid:  true,
						},
					},
					EffectiveNginxProxy: &graph.EffectiveNginxProxy{
						WAF: &v1alpha2.WAFSpec{
							Enable:         helpers.GetPointer(true),
							BundleFailOpen: helpers.GetPointer(true),
						},
					},
				},
			},
			NGFPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): {
					Source: makeWAFPolicy(false),
					Valid:  true,
					WAFState: &graph.PolicyWAFState{
						BundlePending: true,
					},
					TargetRefs: []graph.PolicyTargetRef{
						{Kind: kinds.Gateway, Nsname: gwNsName},
					},
				},
			},
		}

		fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
			return pendingGraph
		}
		fakeProcessor.GetLatestGraphFunc = func() *graph.Graph {
			return pendingGraph
		}

		e := &events.UpsertEvent{Resource: &gatewayv1.Gateway{}}
		handler.HandleEventBatch(context.Background(), logr.Discard(), []any{e})

		Expect(fakeNginxUpdater.UpdateConfigCalls()).To(HaveLen(1))
	})

	It("should withhold config push when WAF bundle is pending and fail-open is explicitly false", func() {
		gwNsName := types.NamespacedName{Namespace: "test", Name: "gateway"}
		pendingGraph := &graph.Graph{
			Gateways: map[types.NamespacedName]*graph.Gateway{
				gwNsName: {
					Valid: true,
					Source: &gatewayv1.Gateway{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: gwNsName.Namespace,
							Name:      gwNsName.Name,
						},
					},
					DeploymentName: types.NamespacedName{Namespace: "test", Name: "gateway-nginx"},
					EffectiveNginxProxy: &graph.EffectiveNginxProxy{
						WAF: &v1alpha2.WAFSpec{
							Enable:         helpers.GetPointer(true),
							BundleFailOpen: helpers.GetPointer(false),
						},
					},
					Listeners: []*graph.Listener{
						{
							Name:        "http",
							GatewayName: gwNsName,
							Source: gatewayv1.Listener{
								Name:     "http",
								Protocol: gatewayv1.HTTPProtocolType,
								Port:     80,
							},
							Routes: map[graph.RouteKey]*graph.L7Route{},
							Valid:  true,
						},
					},
				},
			},
			NGFPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): {
					Source: makeWAFPolicy(false),
					Valid:  true,
					WAFState: &graph.PolicyWAFState{
						BundlePending: true,
					},
					TargetRefs: []graph.PolicyTargetRef{
						{Kind: kinds.Gateway, Nsname: gwNsName},
					},
				},
			},
		}

		fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
			return pendingGraph
		}
		fakeProcessor.GetLatestGraphFunc = func() *graph.Graph {
			return pendingGraph
		}

		e := &events.UpsertEvent{Resource: &gatewayv1.Gateway{}}
		handler.HandleEventBatch(context.Background(), logr.Discard(), []any{e})

		Expect(fakeNginxUpdater.UpdateConfigCalls()).To(BeEmpty())
		Eventually(func() int { return len(fakeStatusUpdater.UpdateGroupCalls()) }).Should(BeNumerically(">=", 1))
	})

	It("should handle WAFBundleReconcileEvent without panicking and mark processor dirty", func() {
		e := events.WAFBundleReconcileEvent{
			PolicyNsName: types.NamespacedName{Namespace: "default", Name: "my-waf-policy"},
		}

		handle := func() {
			batch := []any{e}
			handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
		}

		Expect(handle).ShouldNot(Panic())
		Expect(fakeProcessor.ForceRebuildCalls()).To(HaveLen(1))
	})

	It("should handle ZoneSizeReevaluateEvent without panicking and mark processor dirty", func() {
		e := events.ZoneSizeReevaluateEvent{}

		handle := func() {
			batch := []any{e}
			handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
		}

		Expect(handle).ShouldNot(Panic())
		Expect(fakeProcessor.ForceRebuildCalls()).To(HaveLen(1))
	})

	It("should handle ConfigRetryEvent by marking the processor dirty", func() {
		e := events.ConfigRetryEvent{
			Deployment: types.NamespacedName{Namespace: "default", Name: "my-nginx"},
		}

		handle := func() {
			batch := []any{e}
			handler.HandleEventBatch(context.Background(), logr.Discard(), batch)
		}

		Expect(handle).ShouldNot(Panic())
		Expect(fakeProcessor.ForceRebuildCalls()).To(HaveLen(1))
	})

	It("should process events with volume mounts from Deployment", func() {
		// Create a gateway with EffectiveNginxProxy containing Deployment VolumeMounts
		gatewayWithVolumeMounts := &graph.Graph{
			Gateways: map[types.NamespacedName]*graph.Gateway{
				{Namespace: "test", Name: "gateway"}: {
					Valid: true,
					Source: &gatewayv1.Gateway{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "gateway",
							Namespace: "test",
						},
					},
					Listeners: []*graph.Listener{
						{},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway", "nginx"),
					},
					EffectiveNginxProxy: &graph.EffectiveNginxProxy{
						Kubernetes: &v1alpha2.KubernetesSpec{
							Deployment: &v1alpha2.DeploymentSpec{
								Container: v1alpha2.ContainerSpec{
									VolumeMounts: []v1.VolumeMount{
										{
											Name:      "test-volume",
											MountPath: "/etc/test",
										},
									},
								},
							},
						},
					},
				},
			},
		}

		fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
			return gatewayWithVolumeMounts
		}

		e := &events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}}
		batch := []any{e}

		handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

		// Verify that UpdateConfig was called with the volume mounts
		updateConfigCalls := fakeNginxUpdater.UpdateConfigCalls()
		Expect(updateConfigCalls).Should(HaveLen(1))
		Expect(updateConfigCalls[0].VolumeMounts).To(HaveLen(1))
		Expect(updateConfigCalls[0].VolumeMounts[0].Name).To(Equal("test-volume"))
		Expect(updateConfigCalls[0].VolumeMounts[0].MountPath).To(Equal("/etc/test"))
	})

	It("should process events with volume mounts from DaemonSet", func() {
		// Create a gateway with EffectiveNginxProxy containing DaemonSet VolumeMounts
		gatewayWithVolumeMounts := &graph.Graph{
			Gateways: map[types.NamespacedName]*graph.Gateway{
				{Namespace: "test", Name: "gateway"}: {
					Valid: true,
					Source: &gatewayv1.Gateway{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "gateway",
							Namespace: "test",
						},
					},
					Listeners: []*graph.Listener{
						{},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway", "nginx"),
					},
					EffectiveNginxProxy: &graph.EffectiveNginxProxy{
						Kubernetes: &v1alpha2.KubernetesSpec{
							DaemonSet: &v1alpha2.DaemonSetSpec{
								Container: v1alpha2.ContainerSpec{
									VolumeMounts: []v1.VolumeMount{
										{
											Name:      "daemon-volume",
											MountPath: "/var/daemon",
										},
									},
								},
							},
						},
					},
				},
			},
		}

		fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
			return gatewayWithVolumeMounts
		}

		e := &events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}}
		batch := []any{e}

		handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

		// Verify that UpdateConfig was called with the volume mounts
		updateConfigCalls := fakeNginxUpdater.UpdateConfigCalls()
		Expect(updateConfigCalls).Should(HaveLen(1))
		Expect(updateConfigCalls[0].VolumeMounts).To(HaveLen(1))
		Expect(updateConfigCalls[0].VolumeMounts[0].Name).To(Equal("daemon-volume"))
		Expect(updateConfigCalls[0].VolumeMounts[0].MountPath).To(Equal("/var/daemon"))
	})

	It("should resolve mounted file names from a Secret-backed volume", func() {
		customIncludes := &v1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "test",
				Name:      "custom-includes",
			},
			Data: map[string][]byte{
				"http-custom.conf":   []byte("# http snippet"),
				"server-custom.conf": []byte("# server snippet"),
			},
		}

		gatewaySvc := &v1.Service{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "gateway-nginx"},
			Spec:       v1.ServiceSpec{ClusterIP: "1.2.3.4"},
		}
		handler.cfg.k8sClient = fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(gatewaySvc, customIncludes).
			Build()

		gatewayWithVolumeMounts := &graph.Graph{
			Gateways: map[types.NamespacedName]*graph.Gateway{
				{Namespace: "test", Name: "gateway"}: {
					Valid: true,
					Source: &gatewayv1.Gateway{
						ObjectMeta: metav1.ObjectMeta{Name: "gateway", Namespace: "test"},
					},
					Listeners: []*graph.Listener{{}},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway", "nginx"),
					},
					EffectiveNginxProxy: &graph.EffectiveNginxProxy{
						Kubernetes: &v1alpha2.KubernetesSpec{
							Deployment: &v1alpha2.DeploymentSpec{
								Container: v1alpha2.ContainerSpec{
									VolumeMounts: []v1.VolumeMount{
										{
											Name:      "custom-includes",
											MountPath: "/etc/nginx/custom-includes",
											ReadOnly:  true,
										},
									},
								},
								Pod: v1alpha2.PodSpec{
									Volumes: []v1.Volume{
										{
											Name: "custom-includes",
											VolumeSource: v1.VolumeSource{
												Secret: &v1.SecretVolumeSource{
													SecretName: "custom-includes",
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		}

		fakeProcessor.ProcessFunc = func(context.Context, logr.Logger, events.EventBatch) *graph.Graph {
			return gatewayWithVolumeMounts
		}

		e := &events.UpsertEvent{Resource: &gatewayv1.HTTPRoute{}}
		batch := []any{e}

		handler.HandleEventBatch(context.Background(), logr.Discard(), batch)

		updateConfigCalls := fakeNginxUpdater.UpdateConfigCalls()
		Expect(updateConfigCalls).Should(HaveLen(1))
		Expect(updateConfigCalls[0].MountedFileNames).To(ConsistOf(
			"/etc/nginx/custom-includes/http-custom.conf",
			"/etc/nginx/custom-includes/server-custom.conf",
		))
	})
})

var _ = Describe("getGatewayAddresses", func() {
	It("gets gateway addresses from a Service", func() {
		fakeClient := fake.NewFakeClient()

		// no Service exists yet, should get error and no Address
		gateway := &graph.Gateway{
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "test",
				},
				Spec: gatewayv1.GatewaySpec{
					Addresses: []gatewayv1.GatewaySpecAddress{
						{
							Type:  helpers.GetPointer(gatewayv1.IPAddressType),
							Value: "192.0.2.1",
						},
						{
							Type:  helpers.GetPointer(gatewayv1.IPAddressType),
							Value: "192.0.2.3",
						},
					},
				},
			},
			Listeners: []*graph.Listener{
				{},
			},
		}

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		addrs, err := getGatewayAddresses(ctx, fakeClient, nil, gateway, "nginx")
		Expect(err).To(HaveOccurred())
		Expect(addrs).To(BeNil())

		// LoadBalancer Service
		service := v1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "gateway-nginx",
				Namespace: "test-ns",
			},
			Spec: v1.ServiceSpec{
				Type:              v1.ServiceTypeLoadBalancer,
				LoadBalancerClass: helpers.GetPointer("test-ctlr"),
			},
			Status: v1.ServiceStatus{
				LoadBalancer: v1.LoadBalancerStatus{
					Ingress: []v1.LoadBalancerIngress{
						{
							IP: "34.35.36.37",
						},
						{
							Hostname: "myhost",
						},
					},
				},
			},
		}

		Expect(fakeClient.Create(context.Background(), &service)).To(Succeed())

		addrs, err = getGatewayAddresses(context.Background(), fakeClient, &service, gateway, "nginx")
		Expect(err).ToNot(HaveOccurred())
		// When spec.addresses has IP-type entries and the Service is LoadBalancer,
		// both the requested spec IPs and any provider-assigned load balancer IPs
		// and hostnames are included in the Gateway status addresses.
		Expect(addrs).To(HaveLen(4))
		Expect(addrs[0].Value).To(Equal("192.0.2.1"))
		Expect(addrs[1].Value).To(Equal("192.0.2.3"))
		Expect(addrs[2].Value).To(Equal("34.35.36.37"))
		Expect(addrs[3].Value).To(Equal("myhost"))

		Expect(fakeClient.Delete(context.Background(), &service)).To(Succeed())

		// ClusterIP Service
		service = v1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "gateway-nginx",
				Namespace: "test-ns",
			},
			Spec: v1.ServiceSpec{
				Type:      v1.ServiceTypeClusterIP,
				ClusterIP: "12.13.14.15",
			},
		}

		Expect(fakeClient.Create(context.Background(), &service)).To(Succeed())

		addrs, err = getGatewayAddresses(context.Background(), fakeClient, &service, gateway, "nginx")
		Expect(err).ToNot(HaveOccurred())
		// for ClusterIP services, don't return its address when spec.addresses has IP-type entries.
		// Spec addresses are still reported to the Gateway's status.
		Expect(addrs).To(HaveLen(2))
		Expect(addrs[0].Value).To(Equal("192.0.2.1"))
		Expect(addrs[1].Value).To(Equal("192.0.2.3"))

		// Gateway with no spec.addresses set.
		gateway = &graph.Gateway{
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "test",
				},
				Spec: gatewayv1.GatewaySpec{
					Addresses: []gatewayv1.GatewaySpecAddress{},
				},
			},
			Listeners: []*graph.Listener{
				{},
			},
		}

		addrs, err = getGatewayAddresses(context.Background(), fakeClient, &service, gateway, "nginx")
		Expect(err).ToNot(HaveOccurred())
		// ClusterIP addresses are reported to the Gateway's status when no spec.addresses are set.
		Expect(addrs).To(HaveLen(1))
		Expect(addrs[0].Value).To(Equal("12.13.14.15"))
	})

	It("does not poll for LoadBalancer Ingress entries when the Gateway has an empty IPAddress", func() {
		gateway := &graph.Gateway{
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gw-empty-addr",
					Namespace: "test",
				},
				Spec: gatewayv1.GatewaySpec{
					Addresses: []gatewayv1.GatewaySpecAddress{
						{
							Type:  helpers.GetPointer(gatewayv1.IPAddressType),
							Value: "",
						},
					},
				},
			},
			Listeners: []*graph.Listener{
				{},
			},
		}

		svcName := controller.CreateNginxResourceName("gw-empty-addr", "nginx")
		service := &v1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Name:      svcName,
				Namespace: "test",
			},
			Spec: v1.ServiceSpec{
				Type: v1.ServiceTypeLoadBalancer,
			},
			Status: v1.ServiceStatus{
				LoadBalancer: v1.LoadBalancerStatus{},
			},
		}

		fakeClient := fake.NewFakeClient(service)

		addrs, err := getGatewayAddresses(context.Background(), fakeClient, nil, gateway, "nginx")
		Expect(err).ToNot(HaveOccurred())
		Expect(addrs).To(BeEmpty())
	})
})

var _ = Describe("getGatewayAddressesForStatus", func() {
	It("uses the Service's ClusterIP when the spec IPAddress is empty on a ClusterIP Service", func() {
		specAddresses := []gatewayv1.GatewaySpecAddress{
			{
				Type:  helpers.GetPointer(gatewayv1.IPAddressType),
				Value: "",
			},
		}

		svc := &v1.Service{
			Spec: v1.ServiceSpec{
				Type:      v1.ServiceTypeClusterIP,
				ClusterIP: "10.0.0.1",
			},
		}

		addrs := getGatewayAddressesForStatus(svc, specAddresses)
		Expect(addrs).To(HaveLen(1))
		Expect(addrs[0].Value).To(Equal("10.0.0.1"))
		Expect(*addrs[0].Type).To(Equal(gatewayv1.IPAddressType))
	})

	It("uses the LoadBalancer IP when the Gateway has an empty IPAddress", func() {
		specAddresses := []gatewayv1.GatewaySpecAddress{
			{
				Type:  helpers.GetPointer(gatewayv1.IPAddressType),
				Value: "",
			},
		}

		svc := &v1.Service{
			Spec: v1.ServiceSpec{
				Type: v1.ServiceTypeLoadBalancer,
			},
			Status: v1.ServiceStatus{
				LoadBalancer: v1.LoadBalancerStatus{
					Ingress: []v1.LoadBalancerIngress{
						{IP: "34.35.36.37"},
					},
				},
			},
		}

		addrs := getGatewayAddressesForStatus(svc, specAddresses)
		Expect(addrs).To(HaveLen(1))
		Expect(addrs[0].Value).To(Equal("34.35.36.37"))
		Expect(*addrs[0].Type).To(Equal(gatewayv1.IPAddressType))
	})

	It("returns no addresses when the Gateway has an empty IPAddress and the LoadBalancer has no IP yet", func() {
		specAddresses := []gatewayv1.GatewaySpecAddress{
			{
				Type:  helpers.GetPointer(gatewayv1.IPAddressType),
				Value: "",
			},
		}

		svc := &v1.Service{
			Spec: v1.ServiceSpec{
				Type: v1.ServiceTypeLoadBalancer,
			},
			Status: v1.ServiceStatus{
				LoadBalancer: v1.LoadBalancerStatus{},
			},
		}

		addrs := getGatewayAddressesForStatus(svc, specAddresses)
		Expect(addrs).To(BeEmpty())
	})

	It("includes both the explicit IP and the ClusterIP when the Gateway also has an empty IPAddress", func() {
		specAddresses := []gatewayv1.GatewaySpecAddress{
			{
				Type:  helpers.GetPointer(gatewayv1.IPAddressType),
				Value: "192.0.2.1",
			},
			{
				Type:  helpers.GetPointer(gatewayv1.IPAddressType),
				Value: "",
			},
		}

		svc := &v1.Service{
			Spec: v1.ServiceSpec{
				Type:      v1.ServiceTypeClusterIP,
				ClusterIP: "10.0.0.1",
			},
		}

		addrs := getGatewayAddressesForStatus(svc, specAddresses)
		Expect(addrs).To(HaveLen(2))
		Expect(addrs[0].Value).To(Equal("192.0.2.1"))
		Expect(addrs[1].Value).To(Equal("10.0.0.1"))
	})

	It("truncates addresses to 16 entries", func() {
		// Build 15 spec addresses + 2 LB ingress IPs + 1 LB hostname = 18 total unique entries.
		// The function should return only the first 16.
		specAddresses := make([]gatewayv1.GatewaySpecAddress, 15)
		for i := range specAddresses {
			specAddresses[i] = gatewayv1.GatewaySpecAddress{
				Type:  helpers.GetPointer(gatewayv1.IPAddressType),
				Value: fmt.Sprintf("10.0.0.%d", i+1),
			}
		}

		svc := &v1.Service{
			Spec: v1.ServiceSpec{
				Type: v1.ServiceTypeLoadBalancer,
			},
			Status: v1.ServiceStatus{
				LoadBalancer: v1.LoadBalancerStatus{
					Ingress: []v1.LoadBalancerIngress{
						{IP: "34.35.36.37"},
						{IP: "34.35.36.38"},
						{Hostname: "extra-hostname"},
					},
				},
			},
		}

		addrs := getGatewayAddressesForStatus(svc, specAddresses)
		Expect(addrs).To(HaveLen(maxGatewayStatusAddresses))

		// First 15 should be the spec IPs
		for i := range 15 {
			Expect(addrs[i].Value).To(Equal(fmt.Sprintf("10.0.0.%d", i+1)))
			Expect(*addrs[i].Type).To(Equal(gatewayv1.IPAddressType))
		}
		// 16th should be the first LB ingress IP
		Expect(addrs[15].Value).To(Equal("34.35.36.37"))
		Expect(*addrs[15].Type).To(Equal(gatewayv1.IPAddressType))
	})
})

var _ = Describe("getDeploymentContext", func() {
	When("nginx plus is false", func() {
		It("doesn't set the deployment context", func() {
			handler := eventHandlerImpl{}

			depCtx, err := handler.getDeploymentContext(context.Background())
			Expect(err).ToNot(HaveOccurred())
			Expect(depCtx).To(Equal(dataplane.DeploymentContext{}))
		})
	})

	When("nginx plus is true", func() {
		var ctx context.Context
		var cancel context.CancelFunc

		BeforeEach(func() {
			ctx, cancel = context.WithCancel(context.Background()) //nolint:fatcontext
		})

		AfterEach(func() {
			cancel()
		})

		It("returns deployment context", func() {
			expDepCtx := dataplane.DeploymentContext{
				Integration:      "ngf",
				ClusterID:        helpers.GetPointer("cluster-id"),
				InstallationID:   helpers.GetPointer("installation-id"),
				ClusterNodeCount: helpers.GetPointer(1),
			}

			handler := newEventHandlerImpl(eventHandlerConfig{
				ctx:         ctx,
				statusQueue: status.NewQueue(),
				plus:        true,
				deployCtxCollector: &licensingfakes.CollectorMock{
					CollectFunc: func(_ context.Context, _ logr.Logger) (dataplane.DeploymentContext, error) {
						return expDepCtx, nil
					},
				},
			})

			dc, err := handler.getDeploymentContext(context.Background())
			Expect(err).ToNot(HaveOccurred())
			Expect(dc).To(Equal(expDepCtx))
		})
		It("returns error if it occurs", func() {
			expErr := errors.New("collect error")

			handler := newEventHandlerImpl(eventHandlerConfig{
				ctx:         ctx,
				statusQueue: status.NewQueue(),
				plus:        true,
				deployCtxCollector: &licensingfakes.CollectorMock{
					CollectFunc: func(_ context.Context, _ logr.Logger) (dataplane.DeploymentContext, error) {
						return dataplane.DeploymentContext{}, expErr
					},
				},
			})

			dc, err := handler.getDeploymentContext(context.Background())
			Expect(err).To(MatchError(expErr))
			Expect(dc).To(Equal(dataplane.DeploymentContext{}))
		})
	})
})

var _ = Describe("ensureInferencePoolServices", func() {
	var (
		handler           *eventHandlerImpl
		fakeK8sClient     client.Client
		fakeEventRecorder *k8sEvents.FakeRecorder
		namespace         = "test-ns"
		poolName          = "my-inference-pool"
		poolUID           = types.UID("pool-uid")
	)

	BeforeEach(func() {
		fakeK8sClient = fake.NewClientBuilder().WithScheme(scheme).Build()
		fakeEventRecorder = k8sEvents.NewFakeRecorder(1)
		handler = newEventHandlerImpl(eventHandlerConfig{
			ctx:           context.Background(),
			k8sClient:     fakeK8sClient,
			statusQueue:   status.NewQueue(),
			eventRecorder: fakeEventRecorder,
			runtimeLogger: config.RuntimeLogger{Logger: logr.Discard()},
		})
		// Set as leader so ensureInferencePoolServices will run
		handler.leader = true
	})

	It("creates a headless Service for a referenced InferencePool with multiple ports", func() {
		pools := map[types.NamespacedName]*graph.ReferencedInferencePool{
			{Namespace: namespace, Name: poolName}: {
				Source: &inference.InferencePool{
					ObjectMeta: metav1.ObjectMeta{
						Name:      poolName,
						Namespace: namespace,
						UID:       poolUID,
					},
					Spec: inference.InferencePoolSpec{
						Selector: inference.LabelSelector{
							MatchLabels: map[inference.LabelKey]inference.LabelValue{"app": "foo"},
						},
						TargetPorts: []inference.Port{
							{Number: 8080},
							{Number: 8443},
							{Number: 9090},
						},
					},
				},
			},
		}

		handler.ensureInferencePoolServices(context.Background(), pools)

		// The Service should have been created with multiple ports
		svc := &v1.Service{}
		svcName := controller.CreateInferencePoolServiceName(poolName)
		err := fakeK8sClient.Get(context.Background(), types.NamespacedName{Name: svcName, Namespace: namespace}, svc)
		Expect(err).ToNot(HaveOccurred())
		Expect(svc.Spec.ClusterIP).To(Equal(v1.ClusterIPNone))
		Expect(svc.Spec.Selector).To(HaveKeyWithValue("app", "foo"))
		Expect(svc.Spec.Ports).To(HaveLen(3))
		Expect(svc.Spec.Ports[0].Port).To(Equal(int32(8080)))
		Expect(svc.Spec.Ports[1].Port).To(Equal(int32(8443)))
		Expect(svc.Spec.Ports[2].Port).To(Equal(int32(9090)))
		Expect(svc.OwnerReferences).To(HaveLen(1))
		Expect(svc.OwnerReferences[0].Name).To(Equal(poolName))
		Expect(svc.OwnerReferences[0].UID).To(Equal(poolUID))
	})

	It("creates a headless Service for a referenced InferencePool", func() {
		pools := map[types.NamespacedName]*graph.ReferencedInferencePool{
			{Namespace: namespace, Name: poolName}: {
				Source: &inference.InferencePool{
					ObjectMeta: metav1.ObjectMeta{
						Name:      poolName,
						Namespace: namespace,
						UID:       poolUID,
					},
					Spec: inference.InferencePoolSpec{
						Selector: inference.LabelSelector{
							MatchLabels: map[inference.LabelKey]inference.LabelValue{"app": "foo"},
						},
						TargetPorts: []inference.Port{
							{Number: 8080},
						},
					},
				},
			},
		}

		handler.ensureInferencePoolServices(context.Background(), pools)

		// The Service should have been created
		svc := &v1.Service{}
		svcName := controller.CreateInferencePoolServiceName(poolName)
		err := fakeK8sClient.Get(context.Background(), types.NamespacedName{Name: svcName, Namespace: namespace}, svc)
		Expect(err).ToNot(HaveOccurred())
		Expect(svc.Spec.ClusterIP).To(Equal(v1.ClusterIPNone))
		Expect(svc.Spec.Selector).To(HaveKeyWithValue("app", "foo"))
		Expect(svc.Spec.Ports).To(HaveLen(1))
		Expect(svc.Spec.Ports[0].Port).To(Equal(int32(8080)))
		Expect(svc.OwnerReferences).To(HaveLen(1))
		Expect(svc.OwnerReferences[0].Name).To(Equal(poolName))
		Expect(svc.OwnerReferences[0].UID).To(Equal(poolUID))
	})

	It("sets AppProtocol on Service ports when pool specifies h2c", func() {
		pools := map[types.NamespacedName]*graph.ReferencedInferencePool{
			{Namespace: namespace, Name: poolName}: {
				Source: &inference.InferencePool{
					ObjectMeta: metav1.ObjectMeta{
						Name:      poolName,
						Namespace: namespace,
						UID:       poolUID,
					},
					Spec: inference.InferencePoolSpec{
						Selector: inference.LabelSelector{
							MatchLabels: map[inference.LabelKey]inference.LabelValue{"app": "foo"},
						},
						TargetPorts: []inference.Port{
							{Number: 3001},
						},
						AppProtocol: inference.AppProtocolH2C,
					},
				},
			},
		}

		handler.ensureInferencePoolServices(context.Background(), pools)

		svc := &v1.Service{}
		svcName := controller.CreateInferencePoolServiceName(poolName)
		err := fakeK8sClient.Get(context.Background(), types.NamespacedName{Name: svcName, Namespace: namespace}, svc)
		Expect(err).ToNot(HaveOccurred())
		Expect(svc.Spec.Ports).To(HaveLen(1))
		Expect(svc.Spec.Ports[0].Port).To(Equal(int32(3001)))
		Expect(svc.Spec.Ports[0].AppProtocol).ToNot(BeNil())
		Expect(*svc.Spec.Ports[0].AppProtocol).To(Equal(string(inference.AppProtocolH2C)))
	})

	It("does not set AppProtocol on Service ports when pool uses default http", func() {
		pools := map[types.NamespacedName]*graph.ReferencedInferencePool{
			{Namespace: namespace, Name: poolName}: {
				Source: &inference.InferencePool{
					ObjectMeta: metav1.ObjectMeta{
						Name:      poolName,
						Namespace: namespace,
						UID:       poolUID,
					},
					Spec: inference.InferencePoolSpec{
						Selector: inference.LabelSelector{
							MatchLabels: map[inference.LabelKey]inference.LabelValue{"app": "foo"},
						},
						TargetPorts: []inference.Port{
							{Number: 8080},
						},
						AppProtocol: inference.AppProtocolHTTP,
					},
				},
			},
		}

		handler.ensureInferencePoolServices(context.Background(), pools)

		svc := &v1.Service{}
		svcName := controller.CreateInferencePoolServiceName(poolName)
		err := fakeK8sClient.Get(context.Background(), types.NamespacedName{Name: svcName, Namespace: namespace}, svc)
		Expect(err).ToNot(HaveOccurred())
		Expect(svc.Spec.Ports).To(HaveLen(1))
		Expect(svc.Spec.Ports[0].Port).To(Equal(int32(8080)))
		Expect(svc.Spec.Ports[0].AppProtocol).To(BeNil())
	})

	It("does nothing if not leader", func() {
		handler.leader = false
		pools := map[types.NamespacedName]*graph.ReferencedInferencePool{
			{Namespace: namespace, Name: poolName}: {
				Source: &inference.InferencePool{
					ObjectMeta: metav1.ObjectMeta{
						Name:      poolName,
						Namespace: namespace,
						UID:       poolUID,
					},
					Spec: inference.InferencePoolSpec{
						Selector: inference.LabelSelector{
							MatchLabels: map[inference.LabelKey]inference.LabelValue{"app": "foo"},
						},
						TargetPorts: []inference.Port{
							{Number: 8080},
						},
					},
				},
			},
		}

		handler.ensureInferencePoolServices(context.Background(), pools)
		svc := &v1.Service{}
		svcName := controller.CreateInferencePoolServiceName(poolName)
		err := fakeK8sClient.Get(context.Background(), types.NamespacedName{Name: svcName, Namespace: namespace}, svc)
		Expect(err).To(HaveOccurred())
	})

	It("skips pools with nil Source", func() {
		pools := map[types.NamespacedName]*graph.ReferencedInferencePool{
			{Namespace: namespace, Name: poolName}: {
				Source: nil,
			},
		}
		handler.ensureInferencePoolServices(context.Background(), pools)
		// Should not panic or create anything
		svc := &v1.Service{}
		svcName := controller.CreateInferencePoolServiceName(poolName)
		err := fakeK8sClient.Get(context.Background(), types.NamespacedName{Name: svcName, Namespace: namespace}, svc)
		Expect(err).To(HaveOccurred())
	})

	It("emits an event if Service creation fails", func() {
		// Use a client that will fail on CreateOrUpdate
		handler.cfg.k8sClient = &badFakeClient{}
		handler.leader = true

		pools := map[types.NamespacedName]*graph.ReferencedInferencePool{
			{Namespace: namespace, Name: poolName}: {
				Source: &inference.InferencePool{
					ObjectMeta: metav1.ObjectMeta{
						Name:      poolName,
						Namespace: namespace,
						UID:       poolUID,
					},
					Spec: inference.InferencePoolSpec{
						Selector: inference.LabelSelector{
							MatchLabels: map[inference.LabelKey]inference.LabelValue{"app": "foo"},
						},
						TargetPorts: []inference.Port{
							{Number: 8080},
						},
					},
				},
			},
		}

		handler.ensureInferencePoolServices(context.Background(), pools)
		Eventually(func() int { return len(fakeEventRecorder.Events) }).Should(BeNumerically(">=", 1))
		event := <-fakeEventRecorder.Events
		Expect(event).To(ContainSubstring("ServiceCreateOrUpdateFailed"))
	})
})

// badFakeClient always returns an error on Create or Update.
type badFakeClient struct {
	client.Client
}

func (*badFakeClient) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return apiErrors.NewNotFound(v1.Resource("service"), "not-found")
}

func (*badFakeClient) Create(context.Context, client.Object, ...client.CreateOption) error {
	return errors.New("create error")
}

func (*badFakeClient) Update(context.Context, client.Object, ...client.UpdateOption) error {
	return errors.New("update error")
}

func (*badFakeClient) Scheme() *runtime.Scheme {
	return scheme
}

var wafGVK = schema.GroupVersionKind{
	Group:   ngfAPI.GroupName,
	Kind:    kinds.WAFPolicy,
	Version: "v1alpha1",
}

func wafPolicyKey(name string) graph.PolicyKey {
	return graph.PolicyKey{
		NsName: types.NamespacedName{Namespace: "default", Name: name},
		GVK:    wafGVK,
	}
}

func makeWAFPolicy(pollingEnabled bool) *ngfAPI.WAFPolicy {
	spec := ngfAPI.WAFPolicySpec{
		Type: ngfAPI.PolicySourceTypeHTTP,
		TargetRefs: []gatewayv1.LocalPolicyTargetReference{
			{
				Group: gatewayv1.Group(gatewayv1.GroupName),
				Kind:  gatewayv1.Kind(kinds.Gateway),
				Name:  "my-gateway",
			},
		},
		PolicySource: &ngfAPI.PolicySource{
			HTTPSource: &ngfAPI.HTTPBundleSource{URL: "http://example.com/policy.tgz"},
		},
	}
	if pollingEnabled {
		spec.PolicySource.Polling = &ngfAPI.BundlePolling{
			Enabled: true,
		}
	}

	return &ngfAPI.WAFPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "waf-policy"},
		Spec:       spec,
	}
}

func TestReconcileWAFPollers(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: "default", Name: "my-gateway"}
	depName := types.NamespacedName{Namespace: "nginx-gateway", Name: "nginx"}

	validGateway := &graph.Gateway{
		Source: &gatewayv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Namespace: gwNsName.Namespace, Name: gwNsName.Name},
		},
		DeploymentName: depName,
		Valid:          true,
	}

	policyNsName := types.NamespacedName{Namespace: "default", Name: "waf-policy"}

	wafSpec := &ngfAPI.WAFPolicySpec{
		Type: ngfAPI.PolicySourceTypeHTTP,
		TargetRefs: []gatewayv1.LocalPolicyTargetReference{
			{
				Group: gatewayv1.Group(gatewayv1.GroupName),
				Kind:  gatewayv1.Kind(kinds.Gateway),
				Name:  "my-gateway",
			},
		},
		PolicySource: &ngfAPI.PolicySource{
			HTTPSource: &ngfAPI.HTTPBundleSource{URL: "http://example.com/policy.tgz"},
			Polling:    &ngfAPI.BundlePolling{Enabled: true},
		},
	}

	tests := []struct {
		ngfPolicies             map[graph.PolicyKey]*graph.Policy
		gateways                map[types.NamespacedName]*graph.Gateway
		expectInitialChecksums  map[graph.WAFBundleKey]string
		expectSourceAuth        *fetch.BundleAuth
		name                    string
		expectReconcileCount    int
		expectStopPollerCount   int
		expectStopNotInCount    int
		expectActivePolicyCount int
		nilManager              bool
	}{
		{
			name: "valid policy with polling enabled starts poller",
			ngfPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): {
					Source: makeWAFPolicy(true),
					Valid:  true,
					TargetRefs: []graph.PolicyTargetRef{
						{Kind: kinds.Gateway, Nsname: gwNsName},
					},
					WAFState: &graph.PolicyWAFState{
						Bundles: map[graph.WAFBundleKey]*graph.WAFBundleData{
							graph.PolicyBundleKey(*wafSpec): {Checksum: "abc123"},
						},
					},
				},
			},
			gateways:                map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			expectReconcileCount:    1,
			expectStopPollerCount:   0,
			expectStopNotInCount:    1,
			expectActivePolicyCount: 1,
		},
		{
			name: "invalid policy stops poller",
			ngfPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): {
					Source: makeWAFPolicy(true),
					Valid:  false,
				},
			},
			gateways:                map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			expectReconcileCount:    0,
			expectStopPollerCount:   1,
			expectStopNotInCount:    1,
			expectActivePolicyCount: 0,
		},
		{
			name: "policy with polling disabled stops poller",
			ngfPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): {
					Source: makeWAFPolicy(false),
					Valid:  true,
					TargetRefs: []graph.PolicyTargetRef{
						{Kind: kinds.Gateway, Nsname: gwNsName},
					},
				},
			},
			gateways:                map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			expectReconcileCount:    0,
			expectStopPollerCount:   1,
			expectStopNotInCount:    1,
			expectActivePolicyCount: 0,
		},
		{
			name: "policy with no target deployments stops poller",
			ngfPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): {
					Source: makeWAFPolicy(true),
					Valid:  true,
					TargetRefs: []graph.PolicyTargetRef{
						{Kind: kinds.Gateway, Nsname: gwNsName},
					},
				},
			},
			gateways:                map[types.NamespacedName]*graph.Gateway{}, // no gateways
			expectReconcileCount:    0,
			expectStopPollerCount:   1,
			expectStopNotInCount:    1,
			expectActivePolicyCount: 0,
		},
		{
			name:                    "empty graph stops all pollers",
			ngfPolicies:             map[graph.PolicyKey]*graph.Policy{},
			gateways:                map[types.NamespacedName]*graph.Gateway{},
			expectReconcileCount:    0,
			expectStopPollerCount:   0,
			expectStopNotInCount:    1,
			expectActivePolicyCount: 0,
		},
		{
			name: "non-WAF policy is ignored",
			ngfPolicies: map[graph.PolicyKey]*graph.Policy{
				{
					NsName: types.NamespacedName{Namespace: "default", Name: "csp"},
					GVK: schema.GroupVersionKind{
						Group:   ngfAPI.GroupName,
						Kind:    "ClientSettingsPolicy",
						Version: "v1alpha1",
					},
				}: {
					Source: &ngfAPI.ClientSettingsPolicy{},
					Valid:  true,
				},
			},
			gateways:                map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			expectReconcileCount:    0,
			expectStopPollerCount:   0,
			expectStopNotInCount:    1,
			expectActivePolicyCount: 0,
		},
		{
			name:       "nil wafPollerManager is a no-op",
			nilManager: true,
			ngfPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): {
					Source: makeWAFPolicy(true),
					Valid:  true,
				},
			},
		},
		{
			name: "passes initial checksums to poller config",
			ngfPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): {
					Source: makeWAFPolicy(true),
					Valid:  true,
					TargetRefs: []graph.PolicyTargetRef{
						{Kind: kinds.Gateway, Nsname: gwNsName},
					},
					WAFState: &graph.PolicyWAFState{
						Bundles: map[graph.WAFBundleKey]*graph.WAFBundleData{
							graph.PolicyBundleKey(*wafSpec): {Checksum: "sha256-abc"},
						},
					},
				},
			},
			gateways:                map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			expectReconcileCount:    1,
			expectStopNotInCount:    1,
			expectActivePolicyCount: 1,
			expectInitialChecksums:  map[graph.WAFBundleKey]string{graph.PolicyBundleKey(*wafSpec): "sha256-abc"},
		},
		{
			name: "passes resolved auth to poller config",
			ngfPolicies: func() map[graph.PolicyKey]*graph.Policy {
				p := makeWAFPolicy(true)
				p.Spec.PolicySource.Auth = &ngfAPI.BundleAuth{
					SecretRef: ngfAPI.LocalObjectReference{Name: "my-secret"},
				}
				return map[graph.PolicyKey]*graph.Policy{
					wafPolicyKey("waf-policy"): {
						Source: p,
						Valid:  true,
						TargetRefs: []graph.PolicyTargetRef{
							{Kind: kinds.Gateway, Nsname: gwNsName},
						},
						WAFState: &graph.PolicyWAFState{
							ResolvedAuth: &fetch.BundleAuth{
								Username: "user",
								Password: "pass",
							},
						},
					},
				}
			}(),
			gateways:                map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			expectReconcileCount:    1,
			expectStopNotInCount:    1,
			expectActivePolicyCount: 1,
			expectSourceAuth:        &fetch.BundleAuth{Username: "user", Password: "pass"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			var fakeManager *pollerfakes.FakePollerManager
			var mgr wafPoller.Manager
			if !tt.nilManager {
				fakeManager = &pollerfakes.FakePollerManager{}
				mgr = fakeManager
			}

			handler := &eventHandlerImpl{
				cfg: eventHandlerConfig{
					wafPollerManager: mgr,
				},
			}

			gr := &graph.Graph{
				NGFPolicies: tt.ngfPolicies,
				Gateways:    tt.gateways,
			}

			handler.reconcileWAFPollers(context.Background(), gr)

			if tt.nilManager {
				return
			}

			g.Expect(fakeManager.ReconcilePollerCallCount()).To(Equal(tt.expectReconcileCount))
			g.Expect(fakeManager.StopPollerCallCount()).To(Equal(tt.expectStopPollerCount))
			g.Expect(fakeManager.StopPollersNotInCallCount()).To(Equal(tt.expectStopNotInCount))

			if tt.expectStopNotInCount > 0 {
				activePolicies := fakeManager.StopPollersNotInArgsForCall(0)
				g.Expect(activePolicies).To(HaveLen(tt.expectActivePolicyCount))
			}

			if tt.expectReconcileCount > 0 {
				_, cfg := fakeManager.ReconcilePollerArgsForCall(0)
				g.Expect(cfg.PolicyNsName).To(Equal(policyNsName))
				g.Expect(cfg.Sources).NotTo(BeEmpty())
				g.Expect(cfg.TargetDeployments).To(ConsistOf(depName))

				for k, v := range tt.expectInitialChecksums {
					g.Expect(cfg.InitialChecksums).To(HaveKeyWithValue(k, v))
				}
				if tt.expectSourceAuth != nil {
					g.Expect(cfg.Sources[0].Request.Auth).To(Equal(tt.expectSourceAuth))
				}
			}
		})
	}
}

func TestMergeWAFPollErrors(t *testing.T) {
	t.Parallel()

	wafSpec := &ngfAPI.WAFPolicySpec{
		Type: ngfAPI.PolicySourceTypeN1C,
		TargetRefs: []gatewayv1.LocalPolicyTargetReference{
			{
				Group: gatewayv1.Group(gatewayv1.GroupName),
				Kind:  gatewayv1.Kind(kinds.Gateway),
				Name:  "my-gateway",
			},
		},
		PolicySource: &ngfAPI.PolicySource{
			N1CSource: &ngfAPI.N1CBundleSource{URL: "http://example.com/policy.tgz"},
			Polling:   &ngfAPI.BundlePolling{Enabled: true},
		},
	}

	policyNsName := types.NamespacedName{Namespace: "default", Name: "waf-policy"}
	bundleKey := graph.PolicyBundleKey(*wafSpec)

	tests := []struct {
		pollErrors      map[types.NamespacedName]wafPoller.PollError
		policy          *graph.Policy
		name            string
		expectCondCount int
		nilManager      bool
		useEmptyGraph   bool
	}{
		{
			name: "adds stale-bundle warning when bundle exists",
			pollErrors: map[types.NamespacedName]wafPoller.PollError{
				policyNsName: {
					BundleKey:         bundleKey,
					BundleDescription: "policy bundle",
					Err:               errors.New("fetch timeout"),
				},
			},
			policy: &graph.Policy{
				Source: makeWAFPolicy(true),
				Valid:  true,
				WAFState: &graph.PolicyWAFState{
					Bundles: map[graph.WAFBundleKey]*graph.WAFBundleData{
						bundleKey: {Checksum: "abc123"},
					},
				},
			},
			expectCondCount: 1,
		},
		{
			name: "skips warning when no bundle exists (initial fetch failed)",
			pollErrors: map[types.NamespacedName]wafPoller.PollError{
				policyNsName: {
					BundleKey: bundleKey,
					Err:       errors.New("fetch timeout"),
				},
			},
			policy: &graph.Policy{
				Source: makeWAFPolicy(true),
				Valid:  true,
				WAFState: &graph.PolicyWAFState{
					Bundles: map[graph.WAFBundleKey]*graph.WAFBundleData{}, // no bundle for this key
				},
			},
			expectCondCount: 0,
		},
		{
			name: "skips warning when WAFState is nil",
			pollErrors: map[types.NamespacedName]wafPoller.PollError{
				policyNsName: {
					BundleKey: bundleKey,
					Err:       errors.New("fetch timeout"),
				},
			},
			policy: &graph.Policy{
				Source:   makeWAFPolicy(true),
				Valid:    true,
				WAFState: nil,
			},
			expectCondCount: 0,
		},
		{
			name: "skips warning for invalid policy",
			pollErrors: map[types.NamespacedName]wafPoller.PollError{
				policyNsName: {
					BundleKey: bundleKey,
					Err:       errors.New("fetch timeout"),
				},
			},
			policy: &graph.Policy{
				Source: makeWAFPolicy(true),
				Valid:  false,
				WAFState: &graph.PolicyWAFState{
					Bundles: map[graph.WAFBundleKey]*graph.WAFBundleData{
						bundleKey: {Checksum: "abc123"},
					},
				},
			},
			expectCondCount: 0,
		},
		{
			name:       "no errors means no conditions added",
			pollErrors: nil,
			policy: &graph.Policy{
				Source: makeWAFPolicy(true),
				Valid:  true,
				WAFState: &graph.PolicyWAFState{
					Bundles: map[graph.WAFBundleKey]*graph.WAFBundleData{
						bundleKey: {Checksum: "abc123"},
					},
				},
			},
			expectCondCount: 0,
		},
		{
			name:       "nil wafPollerManager is a no-op",
			nilManager: true,
			policy: &graph.Policy{
				Source: makeWAFPolicy(true),
				Valid:  true,
			},
		},
		{
			name:          "skips when policy is not in graph",
			useEmptyGraph: true,
			pollErrors: map[types.NamespacedName]wafPoller.PollError{
				policyNsName: {
					BundleKey: bundleKey,
					Err:       errors.New("fetch timeout"),
				},
			},
			policy: &graph.Policy{
				Source: makeWAFPolicy(true),
				Valid:  true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			var fakeManager *pollerfakes.FakePollerManager
			var mgr wafPoller.Manager
			if !tt.nilManager {
				fakeManager = &pollerfakes.FakePollerManager{}
				fakeManager.GetAllPollErrorsReturns(tt.pollErrors)
				mgr = fakeManager
			}

			handler := &eventHandlerImpl{
				cfg: eventHandlerConfig{
					wafPollerManager: mgr,
				},
			}

			ngfPolicies := map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): tt.policy,
			}
			if tt.useEmptyGraph {
				ngfPolicies = map[graph.PolicyKey]*graph.Policy{}
			}

			gr := &graph.Graph{
				NGFPolicies: ngfPolicies,
			}

			handler.mergeWAFPollErrors(gr)

			if tt.nilManager || tt.useEmptyGraph {
				return
			}

			g.Expect(tt.policy.Conditions).To(HaveLen(tt.expectCondCount))

			if tt.expectCondCount > 0 {
				cond := tt.policy.Conditions[0]
				expectedCond := conditions.NewPolicyProgrammedStaleBundleWarning("policy bundle", "fetch timeout")
				g.Expect(cond).To(Equal(expectedCond))
			}
		})
	}

	t.Run("idempotent on repeated calls", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		fakeManager := &pollerfakes.FakePollerManager{}
		fakeManager.GetAllPollErrorsReturns(map[types.NamespacedName]wafPoller.PollError{
			policyNsName: {BundleKey: bundleKey, BundleDescription: "policy bundle", Err: errors.New("fetch timeout")},
		})

		handler := &eventHandlerImpl{
			cfg: eventHandlerConfig{wafPollerManager: fakeManager},
		}

		policy := &graph.Policy{
			Source: makeWAFPolicy(true),
			Valid:  true,
			WAFState: &graph.PolicyWAFState{
				Bundles: map[graph.WAFBundleKey]*graph.WAFBundleData{
					bundleKey: {Checksum: "abc123"},
				},
			},
		}

		gr := &graph.Graph{
			NGFPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): policy,
			},
		}

		// Call three times to simulate repeated status updates on the same graph.
		handler.mergeWAFPollErrors(gr)
		handler.mergeWAFPollErrors(gr)
		handler.mergeWAFPollErrors(gr)

		g.Expect(policy.Conditions).To(HaveLen(1))
	})

	t.Run("upserts condition with updated message", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		fakeManager := &pollerfakes.FakePollerManager{}

		handler := &eventHandlerImpl{
			cfg: eventHandlerConfig{wafPollerManager: fakeManager},
		}

		policy := &graph.Policy{
			Source: makeWAFPolicy(true),
			Valid:  true,
			WAFState: &graph.PolicyWAFState{
				Bundles: map[graph.WAFBundleKey]*graph.WAFBundleData{
					bundleKey: {Checksum: "abc123"},
				},
			},
		}

		gr := &graph.Graph{
			NGFPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf-policy"): policy,
			},
		}

		// First call with one error message.
		fakeManager.GetAllPollErrorsReturns(map[types.NamespacedName]wafPoller.PollError{
			policyNsName: {BundleKey: bundleKey, BundleDescription: "policy bundle", Err: errors.New("timeout")},
		})
		handler.mergeWAFPollErrors(gr)

		// Second call with a different error message.
		fakeManager.GetAllPollErrorsReturns(map[types.NamespacedName]wafPoller.PollError{
			policyNsName: {BundleKey: bundleKey, BundleDescription: "policy bundle", Err: errors.New("connection refused")},
		})
		handler.mergeWAFPollErrors(gr)

		g.Expect(policy.Conditions).To(HaveLen(1))
		expectedCond := conditions.NewPolicyProgrammedStaleBundleWarning("policy bundle", "connection refused")
		g.Expect(policy.Conditions[0]).To(Equal(expectedCond))
	})
}

func TestReconcileAPResourceFinalizers(t *testing.T) {
	t.Parallel()

	g := NewWithT(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	policyNsName := types.NamespacedName{Namespace: "default", Name: "ap-policy"}
	logConfNsName := types.NamespacedName{Namespace: "default", Name: "ap-logconf"}

	apPolicy := kinds.NewAPPolicyObject()
	apPolicy.SetNamespace(policyNsName.Namespace)
	apPolicy.SetName(policyNsName.Name)

	apLogConf := kinds.NewAPLogConfObject()
	apLogConf.SetNamespace(logConfNsName.Namespace)
	apLogConf.SetName(logConfNsName.Name)

	fakeK8sClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(apPolicy, apLogConf).
		Build()

	handler := newEventHandlerImpl(eventHandlerConfig{
		ctx:         ctx,
		k8sClient:   fakeK8sClient,
		statusQueue: status.NewQueue(),
		plmEnabled:  true,
	})
	handler.leader = true

	// expectFinalizer fetches the object from the fake client and asserts finalizer presence.
	expectFinalizer := func(
		nsName types.NamespacedName,
		newObj func() *unstructured.Unstructured,
		present bool,
	) {
		t.Helper()
		obj := newObj()
		g.Expect(fakeK8sClient.Get(ctx, nsName, obj)).To(Succeed())
		matcher := ContainElement(apResourceFinalizer)
		if present {
			g.Expect(obj.GetFinalizers()).To(matcher)
		} else {
			g.Expect(obj.GetFinalizers()).NotTo(matcher)
		}
	}

	// Step 1: reconcile with referenced resources → finalizers should be added.
	handler.reconcileAPResourceFinalizers(ctx, logr.Discard(), &graph.Graph{
		ReferencedAPPolicies: map[types.NamespacedName]*unstructured.Unstructured{
			policyNsName: apPolicy,
		},
		ReferencedAPLogConfs: map[types.NamespacedName]*unstructured.Unstructured{
			logConfNsName: apLogConf,
		},
	})

	expectFinalizer(policyNsName, kinds.NewAPPolicyObject, true)
	expectFinalizer(logConfNsName, kinds.NewAPLogConfObject, true)

	// Step 2: simulate a restart/leader failover. A fresh handler with an empty in-memory
	// finalizedAPResources map must still discover and remove stale finalizers from the cluster.
	restartedHandler := newEventHandlerImpl(eventHandlerConfig{
		ctx:         ctx,
		k8sClient:   fakeK8sClient,
		statusQueue: status.NewQueue(),
		plmEnabled:  true,
	})
	restartedHandler.leader = true
	restartedHandler.reconcileAPResourceFinalizers(ctx, logr.Discard(), &graph.Graph{})

	expectFinalizer(policyNsName, kinds.NewAPPolicyObject, false)
	expectFinalizer(logConfNsName, kinds.NewAPLogConfObject, false)
	g.Expect(restartedHandler.finalizedAPResources).To(BeEmpty())
}

func TestMergeWAFBundleUpdates(t *testing.T) {
	t.Parallel()

	wafSpec := &ngfAPI.WAFPolicySpec{
		Type: ngfAPI.PolicySourceTypeNIM,
		TargetRefs: []gatewayv1.LocalPolicyTargetReference{
			{
				Group: gatewayv1.Group(gatewayv1.GroupName),
				Kind:  gatewayv1.Kind(kinds.Gateway),
				Name:  "my-gateway",
			},
		},
		PolicySource: &ngfAPI.PolicySource{
			NIMSource: &ngfAPI.NIMBundleSource{URL: "http://example.com/policy.tgz"},
			Polling:   &ngfAPI.BundlePolling{Enabled: true},
		},
	}

	policyNsName := types.NamespacedName{Namespace: "default", Name: "waf-policy"}
	bundleKey := graph.PolicyBundleKey(*wafSpec)
	checksum := "abc123"
	updatedAt := metav1.Now()

	pendingCond := conditions.NewPolicyNotProgrammedBundlePending("waiting for bundle")
	staleCond := conditions.NewPolicyProgrammedStaleBundleWarning("policy bundle", "previous fetch failed")

	tests := []struct {
		bundleUpdates     map[types.NamespacedName]wafPoller.BundleUpdate
		pollErrors        map[types.NamespacedName]wafPoller.PollError
		policy            *graph.Policy
		expectCond        *conditions.Condition
		name              string
		initialConditions []conditions.Condition
		expectCondCount   int
		repeatCalls       int
		nilManager        bool
	}{
		{
			name: "adds BundleUpdated condition when update is present",
			bundleUpdates: map[types.NamespacedName]wafPoller.BundleUpdate{
				policyNsName: {BundleDescription: "policy bundle", Checksum: checksum, UpdatedAt: updatedAt},
			},
			policy:          &graph.Policy{Source: makeWAFPolicy(true), Valid: true},
			expectCondCount: 1,
			expectCond: helpers.GetPointer(
				conditions.NewPolicyProgrammedBundleUpdated("policy bundle", checksum, updatedAt),
			),
		},
		{
			name: "does not overwrite Programmed=False condition",
			bundleUpdates: map[types.NamespacedName]wafPoller.BundleUpdate{
				policyNsName: {Checksum: checksum, UpdatedAt: updatedAt},
			},
			policy: &graph.Policy{
				Source:     makeWAFPolicy(true),
				Valid:      true,
				Conditions: []conditions.Condition{pendingCond},
			},
			expectCondCount: 1,
			expectCond:      &pendingCond,
		},
		{
			name: "does not overwrite StaleBundleWarning condition",
			bundleUpdates: map[types.NamespacedName]wafPoller.BundleUpdate{
				policyNsName: {Checksum: checksum, UpdatedAt: updatedAt},
			},
			policy: &graph.Policy{
				Source:     makeWAFPolicy(true),
				Valid:      true,
				Conditions: []conditions.Condition{staleCond},
			},
			expectCondCount: 1,
			expectCond:      &staleCond,
		},
		{
			name: "poll errors take precedence over bundle updates",
			bundleUpdates: map[types.NamespacedName]wafPoller.BundleUpdate{
				policyNsName: {BundleDescription: "policy bundle", Checksum: checksum, UpdatedAt: updatedAt},
			},
			pollErrors: map[types.NamespacedName]wafPoller.PollError{
				policyNsName: {BundleKey: bundleKey, BundleDescription: "policy bundle", Err: errors.New("fetch timeout")},
			},
			policy: &graph.Policy{
				Source: makeWAFPolicy(true),
				Valid:  true,
				WAFState: &graph.PolicyWAFState{
					Bundles: map[graph.WAFBundleKey]*graph.WAFBundleData{bundleKey: {Checksum: checksum}},
				},
			},
			expectCondCount: 1,
			expectCond: helpers.GetPointer(
				conditions.NewPolicyProgrammedStaleBundleWarning("policy bundle", "fetch timeout"),
			),
		},
		{
			name: "idempotent on repeated calls",
			bundleUpdates: map[types.NamespacedName]wafPoller.BundleUpdate{
				policyNsName: {Checksum: checksum, UpdatedAt: updatedAt},
			},
			policy:          &graph.Policy{Source: makeWAFPolicy(true), Valid: true},
			expectCondCount: 1,
			repeatCalls:     3,
		},
		{
			name:            "nil manager is a no-op",
			nilManager:      true,
			policy:          &graph.Policy{Source: makeWAFPolicy(true), Valid: true},
			expectCondCount: 0,
		},
		{
			name: "skips invalid policy",
			bundleUpdates: map[types.NamespacedName]wafPoller.BundleUpdate{
				policyNsName: {Checksum: checksum, UpdatedAt: updatedAt},
			},
			policy:          &graph.Policy{Source: makeWAFPolicy(true), Valid: false},
			expectCondCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			var mgr wafPoller.Manager
			if !tt.nilManager {
				fakeManager := &pollerfakes.FakePollerManager{}
				fakeManager.GetAllBundleUpdatesReturns(tt.bundleUpdates)
				fakeManager.GetAllPollErrorsReturns(tt.pollErrors)
				mgr = fakeManager
			}

			handler := &eventHandlerImpl{cfg: eventHandlerConfig{wafPollerManager: mgr}}

			gr := &graph.Graph{
				NGFPolicies: map[graph.PolicyKey]*graph.Policy{wafPolicyKey("waf-policy"): tt.policy},
			}

			calls := max(tt.repeatCalls, 1)
			for range calls {
				// Apply in the same order as waitForStatusUpdates: bundle updates first, errors second.
				handler.mergeWAFBundleUpdates(gr)
				if len(tt.pollErrors) > 0 {
					handler.mergeWAFPollErrors(gr)
				}
			}

			g.Expect(tt.policy.Conditions).To(HaveLen(tt.expectCondCount))
			if tt.expectCond != nil {
				g.Expect(tt.policy.Conditions[0]).To(Equal(*tt.expectCond))
			}
		})
	}
}

func TestCollectPolicyTargetDeployments(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: "default", Name: "my-gateway"}
	gw2NsName := types.NamespacedName{Namespace: "default", Name: "my-gateway-2"}
	depName := types.NamespacedName{Namespace: "nginx-gateway", Name: "nginx"}
	dep2Name := types.NamespacedName{Namespace: "nginx-gateway", Name: "nginx-2"}
	routeNsName := types.NamespacedName{Namespace: "default", Name: "my-route"}

	validGateway := &graph.Gateway{
		Source: &gatewayv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Namespace: gwNsName.Namespace, Name: gwNsName.Name},
		},
		DeploymentName: depName,
		Valid:          true,
	}
	validGateway2 := &graph.Gateway{
		Source: &gatewayv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Namespace: gw2NsName.Namespace, Name: gw2NsName.Name},
		},
		DeploymentName: dep2Name,
		Valid:          true,
	}
	invalidGateway := &graph.Gateway{
		Source: &gatewayv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Namespace: gwNsName.Namespace, Name: gwNsName.Name},
		},
		DeploymentName: depName,
		Valid:          false,
	}

	tests := []struct {
		name               string
		gateways           map[types.NamespacedName]*graph.Gateway
		routes             map[graph.RouteKey]*graph.L7Route
		targetRefs         []graph.PolicyTargetRef
		invalidForGateways map[types.NamespacedName]struct{}
		expected           []types.NamespacedName
	}{
		{
			name: "direct gateway target",
			targetRefs: []graph.PolicyTargetRef{
				{Kind: kinds.Gateway, Nsname: gwNsName},
			},
			gateways: map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			expected: []types.NamespacedName{depName},
		},
		{
			name: "invalid gateway returns no deployments",
			targetRefs: []graph.PolicyTargetRef{
				{Kind: kinds.Gateway, Nsname: gwNsName},
			},
			gateways: map[types.NamespacedName]*graph.Gateway{gwNsName: invalidGateway},
			expected: nil,
		},
		{
			name: "missing gateway returns no deployments",
			targetRefs: []graph.PolicyTargetRef{
				{Kind: kinds.Gateway, Nsname: gwNsName},
			},
			gateways: map[types.NamespacedName]*graph.Gateway{},
			expected: nil,
		},
		{
			name: "HTTPRoute target follows parentRef to gateway",
			targetRefs: []graph.PolicyTargetRef{
				{Kind: kinds.HTTPRoute, Nsname: routeNsName},
			},
			gateways: map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			routes: map[graph.RouteKey]*graph.L7Route{
				{NamespacedName: routeNsName, RouteType: graph.RouteTypeHTTP}: {
					Valid: true,
					ParentRefs: []graph.ParentRef{
						{Kind: kinds.Gateway, NamespacedName: gwNsName, GatewayNsName: gwNsName},
					},
				},
			},
			expected: []types.NamespacedName{depName},
		},
		{
			name: "deduplicates deployments",
			targetRefs: []graph.PolicyTargetRef{
				{Kind: kinds.Gateway, Nsname: gwNsName},
				{Kind: kinds.Gateway, Nsname: gwNsName}, // same gateway twice
			},
			gateways: map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			expected: []types.NamespacedName{depName},
		},
		{
			name: "multiple gateways return multiple deployments",
			targetRefs: []graph.PolicyTargetRef{
				{Kind: kinds.Gateway, Nsname: gwNsName},
				{Kind: kinds.Gateway, Nsname: gw2NsName},
			},
			gateways: map[types.NamespacedName]*graph.Gateway{
				gwNsName:  validGateway,
				gw2NsName: validGateway2,
			},
			expected: []types.NamespacedName{depName, dep2Name},
		},
		{
			name:       "no target refs returns nil",
			targetRefs: nil,
			gateways:   map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			expected:   nil,
		},
		{
			name: "skips direct gateway target in invalidForGateways",
			targetRefs: []graph.PolicyTargetRef{
				{Kind: kinds.Gateway, Nsname: gwNsName},
			},
			gateways:           map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			invalidForGateways: map[types.NamespacedName]struct{}{gwNsName: {}},
			expected:           nil,
		},
		{
			name: "skips route-derived gateway in invalidForGateways",
			targetRefs: []graph.PolicyTargetRef{
				{Kind: kinds.HTTPRoute, Nsname: routeNsName},
			},
			gateways: map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			routes: map[graph.RouteKey]*graph.L7Route{
				{NamespacedName: routeNsName, RouteType: graph.RouteTypeHTTP}: {
					Valid: true,
					ParentRefs: []graph.ParentRef{
						{Kind: kinds.Gateway, NamespacedName: gwNsName, GatewayNsName: gwNsName},
					},
				},
			},
			invalidForGateways: map[types.NamespacedName]struct{}{gwNsName: {}},
			expected:           nil,
		},
		{
			name: "filters only the invalid gateway from multiple targets",
			targetRefs: []graph.PolicyTargetRef{
				{Kind: kinds.Gateway, Nsname: gwNsName},
				{Kind: kinds.Gateway, Nsname: gw2NsName},
			},
			gateways: map[types.NamespacedName]*graph.Gateway{
				gwNsName:  validGateway,
				gw2NsName: validGateway2,
			},
			invalidForGateways: map[types.NamespacedName]struct{}{gwNsName: {}},
			expected:           []types.NamespacedName{dep2Name},
		},
		{
			name: "nil invalidForGateways does not filter anything",
			targetRefs: []graph.PolicyTargetRef{
				{Kind: kinds.Gateway, Nsname: gwNsName},
			},
			gateways:           map[types.NamespacedName]*graph.Gateway{gwNsName: validGateway},
			invalidForGateways: nil,
			expected:           []types.NamespacedName{depName},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gr := &graph.Graph{
				Gateways: tt.gateways,
				Routes:   tt.routes,
			}

			result := collectPolicyTargetDeployments(gr, tt.targetRefs, tt.invalidForGateways)

			if tt.expected == nil {
				g.Expect(result).To(BeNil())
			} else {
				g.Expect(result).To(ConsistOf(tt.expected))
			}
		})
	}
}

func TestGatewayHasPendingWAFBundle(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: "default", Name: "my-gateway"}
	gw := &graph.Gateway{
		Valid: true,
		Source: &gatewayv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: gwNsName.Namespace,
				Name:      gwNsName.Name,
			},
		},
		DeploymentName: types.NamespacedName{Namespace: "default", Name: "nginx-dep"},
	}

	makeWAFPolicy := func(
		pending bool,
		targetKind gatewayv1.Kind,
		targetNsName types.NamespacedName,
		invalidForGateways ...types.NamespacedName,
	) *graph.Policy {
		var wafState *graph.PolicyWAFState
		if pending {
			wafState = &graph.PolicyWAFState{BundlePending: true}
		} else {
			wafState = &graph.PolicyWAFState{BundlePending: false}
		}
		invalid := make(map[types.NamespacedName]struct{}, len(invalidForGateways))
		for _, ns := range invalidForGateways {
			invalid[ns] = struct{}{}
		}
		return &graph.Policy{
			Source:             &ngfAPI.WAFPolicy{},
			WAFState:           wafState,
			InvalidForGateways: invalid,
			TargetRefs: []graph.PolicyTargetRef{
				{Kind: targetKind, Nsname: targetNsName},
			},
		}
	}

	tests := []struct {
		policies   map[graph.PolicyKey]*graph.Policy
		routes     map[graph.RouteKey]*graph.L7Route
		name       string
		expPending bool
	}{
		{
			name:       "no policies returns false",
			policies:   map[graph.PolicyKey]*graph.Policy{},
			expPending: false,
		},
		{
			name: "pending policy targeting gateway directly returns true",
			policies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf"): makeWAFPolicy(true, kinds.Gateway, gwNsName),
			},
			expPending: true,
		},
		{
			name: "non-pending policy targeting gateway returns false",
			policies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf"): makeWAFPolicy(false, kinds.Gateway, gwNsName),
			},
			expPending: false,
		},
		{
			name: "pending policy targeting a different gateway returns false",
			policies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf"): makeWAFPolicy(
					true, kinds.Gateway,
					types.NamespacedName{Namespace: "default", Name: "other-gw"},
				),
			},
			expPending: false,
		},
		{
			name: "pending policy targeting HTTPRoute attached to gateway returns true",
			policies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf"): makeWAFPolicy(
					true, kinds.HTTPRoute,
					types.NamespacedName{Namespace: "default", Name: "my-route"},
				),
			},
			routes: map[graph.RouteKey]*graph.L7Route{
				{NamespacedName: types.NamespacedName{Namespace: "default", Name: "my-route"}, RouteType: graph.RouteTypeHTTP}: {
					Valid: true,
					ParentRefs: []graph.ParentRef{
						{Kind: kinds.Gateway, NamespacedName: gwNsName, GatewayNsName: gwNsName},
					},
				},
			},
			expPending: true,
		},
		{
			name: "nil WAFState returns false",
			policies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf"): {
					Source:     &ngfAPI.WAFPolicy{},
					WAFState:   nil,
					TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway, Nsname: gwNsName}},
				},
			},
			expPending: false,
		},
		{
			name: "pending policy with gateway in InvalidForGateways returns false",
			policies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf"): makeWAFPolicy(true, kinds.Gateway, gwNsName, gwNsName),
			},
			expPending: false,
		},
		{
			name: "pending policy via route with gateway in InvalidForGateways returns false",
			policies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("waf"): makeWAFPolicy(
					true, kinds.HTTPRoute,
					types.NamespacedName{Namespace: "default", Name: "my-route"},
					gwNsName,
				),
			},
			routes: map[graph.RouteKey]*graph.L7Route{
				{
					NamespacedName: types.NamespacedName{Namespace: "default", Name: "my-route"},
					RouteType:      graph.RouteTypeHTTP,
				}: {
					Valid: true,
					ParentRefs: []graph.ParentRef{
						{Kind: kinds.Gateway, NamespacedName: gwNsName, GatewayNsName: gwNsName},
					},
				},
			},
			expPending: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gr := &graph.Graph{
				NGFPolicies: tt.policies,
				Routes:      tt.routes,
			}

			g.Expect(gatewayHasPendingWAFBundle(gr, gw)).To(Equal(tt.expPending))
		})
	}
}

func TestFindWAFPolicyKey(t *testing.T) {
	t.Parallel()

	nsName := types.NamespacedName{Namespace: "default", Name: "waf-policy"}
	key := wafPolicyKey("waf-policy")

	tests := []struct {
		name         string
		ngfPolicies  map[graph.PolicyKey]*graph.Policy
		searchNsName types.NamespacedName
		expectFound  bool
	}{
		{
			name: "finds existing WAF policy",
			ngfPolicies: map[graph.PolicyKey]*graph.Policy{
				key: {Source: makeWAFPolicy(true)},
			},
			searchNsName: nsName,
			expectFound:  true,
		},
		{
			name:         "returns nil for empty graph",
			ngfPolicies:  map[graph.PolicyKey]*graph.Policy{},
			searchNsName: nsName,
			expectFound:  false,
		},
		{
			name: "does not match non-WAF policy with same name",
			ngfPolicies: map[graph.PolicyKey]*graph.Policy{
				{
					NsName: nsName,
					GVK: schema.GroupVersionKind{
						Group:   ngfAPI.GroupName,
						Kind:    "ClientSettingsPolicy",
						Version: "v1alpha1",
					},
				}: {Source: &ngfAPI.ClientSettingsPolicy{}},
			},
			searchNsName: nsName,
			expectFound:  false,
		},
		{
			name: "does not match WAF policy with different name",
			ngfPolicies: map[graph.PolicyKey]*graph.Policy{
				wafPolicyKey("other-policy"): {
					Source: &ngfAPI.WAFPolicy{
						ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "other-policy"},
					},
				},
			},
			searchNsName: nsName,
			expectFound:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gr := &graph.Graph{
				NGFPolicies: tt.ngfPolicies,
			}

			result := findWAFPolicyKey(gr, tt.searchNsName)

			if tt.expectFound {
				g.Expect(result).NotTo(BeNil())
				g.Expect(result.NsName).To(Equal(tt.searchNsName))
				g.Expect(result.GVK.Kind).To(Equal(kinds.WAFPolicy))
			} else {
				g.Expect(result).To(BeNil())
			}
		})
	}
}

func gatewayWithIngressLink(nsName types.NamespacedName, glCfg *ngfAPI.GatewayLinkConfig) *graph.Gateway {
	gw := &graph.Gateway{
		Source: &gatewayv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Namespace: nsName.Namespace, Name: nsName.Name},
		},
	}
	if glCfg != nil {
		gw.ExternalLoadBalancer = &ngfAPI.ExternalLoadBalancer{
			Spec: ngfAPI.ExternalLoadBalancerSpec{GatewayLink: glCfg},
		}
	}
	return gw
}

func TestGetExternalLoadBalancerAddresses(t *testing.T) {
	t.Parallel()

	nsName := types.NamespacedName{Namespace: "default", Name: "gw"}

	t.Run("cached IngressLink address takes priority", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		h := &eventHandlerImpl{ingressLinkAddresses: map[types.NamespacedName]string{nsName: "1.2.3.4"}}
		gw := gatewayWithIngressLink(nsName, &ngfAPI.GatewayLinkConfig{VirtualServerAddress: helpers.GetPointer("10.0.0.1")})

		addrs := h.getExternalLoadBalancerAddresses(gw)
		g.Expect(addrs).To(HaveLen(1))
		g.Expect(addrs[0].Value).To(Equal("1.2.3.4"))
	})

	t.Run("static virtualServerAddress used when no cached address", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		h := &eventHandlerImpl{ingressLinkAddresses: map[types.NamespacedName]string{}}
		gw := gatewayWithIngressLink(nsName, &ngfAPI.GatewayLinkConfig{VirtualServerAddress: helpers.GetPointer("10.0.0.1")})

		addrs := h.getExternalLoadBalancerAddresses(gw)
		g.Expect(addrs).To(HaveLen(1))
		g.Expect(addrs[0].Value).To(Equal("10.0.0.1"))
	})

	t.Run("falls back to existing status addresses for IPAM case", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		h := &eventHandlerImpl{ingressLinkAddresses: map[types.NamespacedName]string{}}
		gw := gatewayWithIngressLink(nsName, &ngfAPI.GatewayLinkConfig{IPAMLabel: helpers.GetPointer("prod")})
		gw.Source.Status.Addresses = []gatewayv1.GatewayStatusAddress{
			{Type: helpers.GetPointer(gatewayv1.IPAddressType), Value: "9.9.9.9"},
		}

		addrs := h.getExternalLoadBalancerAddresses(gw)
		g.Expect(addrs).To(HaveLen(1))
		g.Expect(addrs[0].Value).To(Equal("9.9.9.9"))
	})
}

func TestPruneIngressLinkAddresses(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	live := types.NamespacedName{Namespace: "default", Name: "live"}
	stale := types.NamespacedName{Namespace: "default", Name: "stale"}

	h := &eventHandlerImpl{
		ingressLinkAddresses: map[types.NamespacedName]string{
			live:  "1.1.1.1",
			stale: "2.2.2.2",
		},
	}

	gr := &graph.Graph{
		Gateways: map[types.NamespacedName]*graph.Gateway{
			live: gatewayWithIngressLink(live, nil),
		},
	}

	h.pruneIngressLinkAddresses(gr)

	g.Expect(h.ingressLinkAddresses).To(HaveKey(live))
	g.Expect(h.ingressLinkAddresses).ToNot(HaveKey(stale))
}

func TestPruneLatestReloadResults(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	live := types.NamespacedName{Namespace: "default", Name: "live"}
	stale := types.NamespacedName{Namespace: "default", Name: "stale"}

	h := &eventHandlerImpl{
		latestReloadResults: map[types.NamespacedName]graph.NginxReloadResult{
			live:  {Error: errors.New("live error")},
			stale: {Error: errors.New("stale error")},
		},
	}

	gr := &graph.Graph{
		Gateways: map[types.NamespacedName]*graph.Gateway{
			live: gatewayWithIngressLink(live, nil),
		},
	}

	h.pruneLatestReloadResults(gr)

	g.Expect(h.latestReloadResults).To(HaveKey(live))
	g.Expect(h.latestReloadResults).ToNot(HaveKey(stale))
}

func TestGetLatestConfigurationReturnsSnapshots(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	nsName := types.NamespacedName{Namespace: "default", Name: "gw"}
	handler := &eventHandlerImpl{
		latestConfigurations: map[types.NamespacedName]*dataplane.Configuration{
			nsName: {
				WorkerProcesses: "auto",
				Upstreams: []dataplane.Upstream{{
					Name:      "test-upstream",
					Endpoints: []resolver.Endpoint{{Address: "10.0.0.1", Port: 8080}},
				}},
			},
		},
	}

	configs := handler.GetLatestConfiguration()
	configs[0].WorkerProcesses = "1"
	configs[0].Upstreams[0].Endpoints[0].Address = "10.0.0.2"

	latest := handler.GetLatestConfiguration()
	g.Expect(latest).To(HaveLen(1))
	g.Expect(latest[0].WorkerProcesses).To(Equal("auto"))
	g.Expect(latest[0].Upstreams[0].Endpoints[0].Address).To(Equal("10.0.0.1"))
}

func TestEmptyUpstreamsByGateway(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	gw1NsName := types.NamespacedName{Namespace: "test", Name: "gw-1"}
	gw2NsName := types.NamespacedName{Namespace: "test", Name: "gw-2"}

	handler := &eventHandlerImpl{
		latestConfigurations: map[types.NamespacedName]*dataplane.Configuration{
			gw1NsName: {
				Upstreams: []dataplane.Upstream{
					{
						Name:      "test_svc-1_80",
						Endpoints: []resolver.Endpoint{{Address: "10.0.0.1", Port: 8080}},
					},
					{Name: "test_svc-2_80"},
				},
				// Stream upstreams are not reported since they are not served from the 503 socket.
				StreamUpstreams: []dataplane.Upstream{{Name: "test_svc-3_443"}},
			},
			gw2NsName: {
				Upstreams: []dataplane.Upstream{
					{
						Name:      "test_svc-1_80",
						Endpoints: []resolver.Endpoint{{Address: "10.0.0.1", Port: 8080}},
					},
				},
			},
		},
	}

	g.Expect(handler.emptyUpstreamsByGateway()).To(Equal(
		map[types.NamespacedName]map[string]struct{}{
			gw1NsName: {"test_svc-2_80": {}},
		},
	))
}

var _ = Describe("updateStatuses with empty upstreams", func() {
	var (
		handler           *eventHandlerImpl
		fakeStatusUpdater *statusfakes.GroupUpdaterMock
		gwNsName          = types.NamespacedName{Namespace: "test", Name: "gateway"}
		routeNsName       = types.NamespacedName{Namespace: "test", Name: "route"}
	)

	lastRouteRequest := func() *status.UpdateRequest {
		var reqs []status.UpdateRequest

		for _, call := range fakeStatusUpdater.UpdateGroupCalls() {
			if call.Name == groupAllExceptGateways {
				reqs = call.Reqs
			}
		}
		Expect(reqs).ToNot(BeEmpty())

		for i, req := range reqs {
			if _, ok := req.ResourceType.(*gatewayv1.HTTPRoute); ok {
				return &reqs[i]
			}
		}
		Fail("no HTTPRoute status request")
		return nil
	}

	BeforeEach(func() {
		gwSvc := &v1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: gwNsName.Namespace,
				Name:      controller.CreateNginxResourceName(gwNsName.Name, "nginx"),
			},
			Spec: v1.ServiceSpec{
				ClusterIP: "1.2.3.4",
			},
		}
		fakeK8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(gwSvc).Build()
		fakeStatusUpdater = &statusfakes.GroupUpdaterMock{
			UpdateGroupFunc: func(context.Context, logr.Logger, string, ...status.UpdateRequest) {},
		}
		handler = newEventHandlerImpl(eventHandlerConfig{
			ctx:              context.Background(),
			k8sClient:        fakeK8sClient,
			statusUpdater:    fakeStatusUpdater,
			eventRecorder:    k8sEvents.NewFakeRecorder(10),
			runtimeLogger:    config.RuntimeLogger{Logger: logr.Discard()},
			statusQueue:      status.NewQueue(),
			gatewayClassName: "nginx",
		})
	})

	It("should report NoReadyEndpoints on routes whose upstream has no endpoints", func() {
		hr := &gatewayv1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:  routeNsName.Namespace,
				Name:       routeNsName.Name,
				Generation: 1,
			},
		}
		gw := &graph.Gateway{
			Valid:  true,
			Source: &gatewayv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: gwNsName.Namespace, Name: gwNsName.Name}},
			Listeners: []*graph.Listener{
				{},
			},
		}
		gr := &graph.Graph{
			Gateways: map[types.NamespacedName]*graph.Gateway{gwNsName: gw},
			Routes: map[graph.RouteKey]*graph.L7Route{
				graph.CreateRouteKey(hr): {
					Valid:     true,
					RouteType: graph.RouteTypeHTTP,
					Source:    hr,
					ParentRefs: []graph.ParentRef{
						{
							Idx:            0,
							Attachment:     &graph.ParentRefAttachmentStatus{Attached: true},
							Kind:           kinds.Gateway,
							NamespacedName: gwNsName,
							GatewayNsName:  gwNsName,
						},
					},
					Spec: graph.L7RouteSpec{
						Rules: []graph.RouteRule{
							{
								ValidMatches: true,
								Filters:      graph.RouteRuleFilters{Valid: true},
								BackendRefs: []graph.BackendRef{
									{
										SvcNsName:   types.NamespacedName{Namespace: "test", Name: "svc"},
										ServicePort: v1.ServicePort{Port: 80},
										Valid:       true,
									},
								},
							},
						},
					},
				},
			},
		}

		handler.setLatestConfiguration(gw, &dataplane.Configuration{
			Upstreams: []dataplane.Upstream{{Name: "test_svc_80"}},
		})

		handler.updateStatuses(context.Background(), gr, gw, nil)

		findCond := func(condType string) *metav1.Condition {
			hrWithStatus := &gatewayv1.HTTPRoute{}
			Expect(lastRouteRequest().Setter(hrWithStatus)).To(BeTrue())
			Expect(hrWithStatus.Status.Parents).To(HaveLen(1))

			for i, cond := range hrWithStatus.Status.Parents[0].Conditions {
				if cond.Type == condType {
					return &hrWithStatus.Status.Parents[0].Conditions[i]
				}
			}
			return nil
		}

		checkStatus := func(expNoReadyEndpoints bool) {
			resolvedRefs := findCond(string(gatewayv1.RouteConditionResolvedRefs))
			Expect(resolvedRefs).ToNot(BeNil())
			Expect(resolvedRefs.Status).To(Equal(metav1.ConditionTrue))
			Expect(resolvedRefs.Reason).To(Equal(string(gatewayv1.RouteReasonResolvedRefs)))

			noReadyEndpoints := findCond(string(conditions.RouteNoReadyEndpoints))
			if expNoReadyEndpoints {
				Expect(noReadyEndpoints).ToNot(BeNil())
				Expect(noReadyEndpoints.Status).To(Equal(metav1.ConditionTrue))
				Expect(noReadyEndpoints.Reason).To(Equal(string(conditions.RouteReasonNoReadyEndpoints)))
				Expect(noReadyEndpoints.Message).To(Equal("Service(s) test/svc:80 have no ready endpoints"))
			} else {
				Expect(noReadyEndpoints).To(BeNil())
			}
		}

		checkStatus(true)

		// Once the backend has endpoints again, the condition is removed from the route status.
		handler.setLatestConfiguration(gw, &dataplane.Configuration{
			Upstreams: []dataplane.Upstream{
				{
					Name:      "test_svc_80",
					Endpoints: []resolver.Endpoint{{Address: "10.0.0.1", Port: 8080}},
				},
			},
		})

		handler.updateStatuses(context.Background(), gr, gw, nil)

		checkStatus(false)
	})
})

func TestLogProxyCacheZoneChange(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: "test", Name: "gw"}
	gateway := &graph.Gateway{
		Source: &gatewayv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Namespace: gwNsName.Namespace, Name: gwNsName.Name},
		},
	}

	cfgWithZone := func(zone string) *dataplane.Configuration {
		return &dataplane.Configuration{
			BaseHTTPConfig: dataplane.BaseHTTPConfig{Cache: &dataplane.CacheConfig{ZoneName: zone}},
		}
	}

	tests := []struct {
		prevCfg   *dataplane.Configuration
		newCfg    *dataplane.Configuration
		gateway   *graph.Gateway
		name      string
		expectLog bool
	}{
		{
			name:      "zone changed",
			prevCfg:   cfgWithZone("nginx_gateway_cache_1_2"),
			newCfg:    cfgWithZone("nginx_gateway_cache_2_2"),
			gateway:   gateway,
			expectLog: true,
		},
		{
			name:      "zone changed from default",
			prevCfg:   cfgWithZone("nginx_gateway_cache_default"),
			newCfg:    cfgWithZone("nginx_gateway_cache_1_2"),
			gateway:   gateway,
			expectLog: true,
		},
		{
			name:    "zone unchanged",
			prevCfg: cfgWithZone("nginx_gateway_cache_1_2"),
			newCfg:  cfgWithZone("nginx_gateway_cache_1_2"),
			gateway: gateway,
		},
		{
			name:    "no previous configuration",
			newCfg:  cfgWithZone("nginx_gateway_cache_1_2"),
			gateway: gateway,
		},
		{
			name:    "cache added",
			prevCfg: &dataplane.Configuration{},
			newCfg:  cfgWithZone("nginx_gateway_cache_1_2"),
			gateway: gateway,
		},
		{
			name:    "cache removed",
			prevCfg: cfgWithZone("nginx_gateway_cache_1_2"),
			newCfg:  &dataplane.Configuration{},
			gateway: gateway,
		},
		{
			name:    "nil gateway",
			prevCfg: cfgWithZone("nginx_gateway_cache_1_2"),
			newCfg:  cfgWithZone("nginx_gateway_cache_2_2"),
		},
		{
			name:    "nil new configuration",
			prevCfg: cfgWithZone("nginx_gateway_cache_1_2"),
			gateway: gateway,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			var logs []string
			logger := funcr.New(func(_, args string) {
				logs = append(logs, args)
			}, funcr.Options{})

			h := &eventHandlerImpl{
				latestConfigurations: map[types.NamespacedName]*dataplane.Configuration{},
			}
			if test.prevCfg != nil {
				h.latestConfigurations[gwNsName] = test.prevCfg
			}

			h.logProxyCacheZoneChange(logger, test.gateway, test.newCfg)

			if !test.expectLog {
				g.Expect(logs).To(BeEmpty())
				return
			}

			g.Expect(logs).To(HaveLen(1))
			g.Expect(logs[0]).To(ContainSubstring("Proxy cache levels changed; NGINX will use a new, empty cache"))
			g.Expect(logs[0]).To(ContainSubstring(`"gateway"="test/gw"`))
			g.Expect(logs[0]).To(ContainSubstring(
				fmt.Sprintf(`"previousZone"=%q`, test.prevCfg.BaseHTTPConfig.Cache.ZoneName),
			))
			g.Expect(logs[0]).To(ContainSubstring(
				fmt.Sprintf(`"newZone"=%q`, test.newCfg.BaseHTTPConfig.Cache.ZoneName),
			))
		})
	}
}
