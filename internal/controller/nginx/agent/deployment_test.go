package agent

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	. "github.com/onsi/gomega"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/broadcast"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/broadcast/broadcastfakes"
	agentgrpcfakes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc/grpcfakes"
)

const autoStartZoneSizeBytes int64 = 64 * 1024

func TestNewDeployment(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "gateway")
	g.Expect(deployment).ToNot(BeNil())

	g.Expect(deployment.GetBroadcaster()).ToNot(BeNil())
	g.Expect(deployment.GetFileOverviews()).To(BeEmpty())
	g.Expect(deployment.GetNGINXPlusActions()).To(BeEmpty())
	g.Expect(deployment.GetLatestConfigError()).ToNot(HaveOccurred())
	g.Expect(deployment.GetLatestUpstreamError()).ToNot(HaveOccurred())
	g.Expect(deployment.gatewayName).To(Equal("gateway"))
}

func TestSetAndGetFiles(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	files := []File{
		{
			Meta: &pb.FileMeta{
				Name: "test.conf",
				Hash: "12345",
			},
			Contents: []byte("test content"),
		},
	}

	msg := deployment.SetFiles(files, nil, []v1.VolumeMount{}, nil)
	fileOverviews, configVersion := deployment.GetFileOverviews()

	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
	g.Expect(msg.ConfigVersion).To(Equal(configVersion))
	g.Expect(msg.FileOverviews).To(HaveLen(9)) // 1 file + 8 ignored files
	g.Expect(fileOverviews).To(Equal(msg.FileOverviews))

	file, _, found := deployment.GetFile("test.conf", "12345")
	g.Expect(found).To(BeTrue())
	g.Expect(file).To(Equal([]byte("test content")))

	invalidFile, _, found := deployment.GetFile("invalid", "12345")
	g.Expect(found).To(BeFalse())
	g.Expect(invalidFile).To(BeNil())
	wrongHashFile, _, found := deployment.GetFile("test.conf", "invalid")
	g.Expect(found).To(BeFalse())
	g.Expect(wrongHashFile).To(BeNil())

	// Setting the same files again before confirming the previous apply succeeded should still
	// return a message, so that a failed apply is retried instead of silently dropped.
	msg = deployment.SetFiles(files, nil, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())

	// Once the apply is confirmed, setting the same files again should return nil.
	g.Expect(deployment.RecordConfigApplyResult(msg.ConfigVersion)).To(Succeed())
	msg = deployment.SetFiles(files, nil, []v1.VolumeMount{}, nil)
	g.Expect(msg).To(BeNil())

	// The ignored files come from a map, so the order is not stable across rebuilds.
	newFileOverviews, _ := deployment.GetFileOverviews()
	g.Expect(newFileOverviews).To(ConsistOf(fileOverviews))
}

func TestSetFiles_ContentUpdateRequest(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	configFile := File{
		Meta: &pb.FileMeta{
			Name:        "test.conf",
			Hash:        "config-hash-1",
			Permissions: "0644",
		},
		Contents: []byte("server {}"),
	}
	secretFile := File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test.pem",
			Hash:        "secret-hash-1",
			Permissions: "0640",
		},
		Contents: []byte("cert-data"),
	}

	// First apply: both config and content files, should be ConfigApplyRequest.
	msg := deployment.SetFiles([]File{configFile}, []File{secretFile}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))

	// Record successful apply.
	g.Expect(deployment.RecordConfigApplyResult(msg.ConfigVersion)).To(Succeed())

	// Update only the secret file, should be ContentUpdateRequest.
	updatedSecretFile := File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test.pem",
			Hash:        "secret-hash-2",
			Permissions: "0640",
		},
		Contents: []byte("new-cert-data"),
	}
	msg = deployment.SetFiles([]File{configFile}, []File{updatedSecretFile}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ContentUpdateRequest))

	// Record successful apply.
	g.Expect(deployment.RecordConfigApplyResult(msg.ConfigVersion)).To(Succeed())

	// Update both config and content files, should be ConfigApplyRequest.
	updatedConfigFile := File{
		Meta: &pb.FileMeta{
			Name:        "test.conf",
			Hash:        "config-hash-2",
			Permissions: "0644",
		},
		Contents: []byte("server { listen 80; }"),
	}
	updatedSecretFile2 := File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test.pem",
			Hash:        "secret-hash-3",
			Permissions: "0640",
		},
		Contents: []byte("newest-cert-data"),
	}
	msg = deployment.SetFiles([]File{updatedConfigFile}, []File{updatedSecretFile2}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))

	// Record successful apply.
	g.Expect(deployment.RecordConfigApplyResult(msg.ConfigVersion)).To(Succeed())

	// Update only config file, should be ConfigApplyRequest.
	updatedConfigFile2 := File{
		Meta: &pb.FileMeta{
			Name:        "test.conf",
			Hash:        "config-hash-3",
			Permissions: "0644",
		},
		Contents: []byte("server { listen 8080; }"),
	}
	msg = deployment.SetFiles([]File{updatedConfigFile2}, []File{updatedSecretFile2}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
}

func TestSetFiles_FirstApplyAlwaysConfigApplyRequest(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	// Even with only content update files, the first apply should always be ConfigApplyRequest
	// because the agent needs to do an initial config apply.
	secretFile := File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test.pem",
			Hash:        "secret-hash-1",
			Permissions: "0640",
		},
		Contents: []byte("cert-data"),
	}

	msg := deployment.SetFiles(nil, []File{secretFile}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
}

func TestSetFiles_ConfigApplyFileChangeTriggersConfigApply(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	configFile := File{
		Meta: &pb.FileMeta{
			Name:        "test.conf",
			Hash:        "config-hash-1",
			Permissions: "0644",
		},
		Contents: []byte("server {}"),
	}
	// Content update file (e.g. ssl_certificate PEM).
	pemFile := File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test.pem",
			Hash:        "pem-hash-1",
			Permissions: "0640",
		},
		Contents: []byte("cert-data"),
	}
	// Config apply file (e.g. ssl_client_certificate CA bundle).
	caFile := File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test-certbundle.crt",
			Hash:        "ca-hash-1",
			Permissions: "0640",
		},
		Contents: []byte("ca-cert-data"),
	}

	// First apply: all files, should be ConfigApplyRequest.
	msg := deployment.SetFiles([]File{configFile, caFile}, []File{pemFile}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
	g.Expect(deployment.RecordConfigApplyResult(msg.ConfigVersion)).To(Succeed())

	// Update only the PEM file, should be ContentUpdateRequest.
	updatedPemFile := File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test.pem",
			Hash:        "pem-hash-2",
			Permissions: "0640",
		},
		Contents: []byte("new-cert-data"),
	}
	msg = deployment.SetFiles([]File{configFile, caFile}, []File{updatedPemFile}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ContentUpdateRequest))
	g.Expect(deployment.RecordConfigApplyResult(msg.ConfigVersion)).To(Succeed())

	// Update only the CA bundle file, should be ConfigApplyRequest.
	updatedCAFile := File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test-certbundle.crt",
			Hash:        "ca-hash-2",
			Permissions: "0640",
		},
		Contents: []byte("new-ca-cert-data"),
	}
	msg = deployment.SetFiles([]File{configFile, updatedCAFile}, []File{updatedPemFile}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
}

func TestInvalidateAppliedConfigVersion(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
	files := []File{
		{
			Meta: &pb.FileMeta{
				Name: "test.conf",
				Hash: "12345",
			},
			Contents: []byte("test content"),
		},
	}

	msg := deployment.SetFiles(files, nil, []v1.VolumeMount{}, nil)
	g.Expect(deployment.RecordConfigApplyResult(msg.ConfigVersion)).To(Succeed())

	g.Expect(deployment.SetFiles(files, nil, []v1.VolumeMount{}, nil)).To(BeNil())

	deployment.InvalidateAppliedConfigVersion()

	msg = deployment.SetFiles(files, nil, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.ConfigVersion).ToNot(BeEmpty())
	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
}

func TestInvalidateAppliedConfigVersion_ContentUpdateRetryUsesConfigApply(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	configFile := File{
		Meta: &pb.FileMeta{
			Name:        "test.conf",
			Hash:        "config-hash-1",
			Permissions: "0644",
		},
		Contents: []byte("server {}"),
	}
	secretFile := File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test.pem",
			Hash:        "secret-hash-1",
			Permissions: "0640",
		},
		Contents: []byte("cert-data"),
	}

	// Initial apply with config + content files.
	msg := deployment.SetFiles([]File{configFile}, []File{secretFile}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
	g.Expect(deployment.RecordConfigApplyResult(msg.ConfigVersion)).To(Succeed())

	// Update only secret (content) file — should be ContentUpdateRequest.
	updatedSecretFile := File{
		Meta: &pb.FileMeta{
			Name:        "/etc/nginx/secrets/test.pem",
			Hash:        "secret-hash-2",
			Permissions: "0640",
		},
		Contents: []byte("new-cert-data"),
	}
	msg = deployment.SetFiles([]File{configFile}, []File{updatedSecretFile}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ContentUpdateRequest))

	// Simulate a Pod failing to apply — invalidate the applied version.
	deployment.InvalidateAppliedConfigVersion()

	// Retry with the same files: even though config files haven't changed,
	// the invalidated applied version must force a ConfigApplyRequest (not ContentUpdateRequest).
	msg = deployment.SetFiles([]File{configFile}, []File{updatedSecretFile}, []v1.VolumeMount{}, nil)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
}

func TestSetAndGetFiles_VolumeIgnoreFiles(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	// Set up latestFileNames that will match with volume mount paths
	deployment.latestFileNames = []string{
		"/var/log/nginx/access.log",
		"/var/log/nginx/error.log",
		"/etc/ssl/certs/cert.pem",
		"/etc/nginx/conf.d/default.conf", // This won't match any volume mount
		"/one/two/three/etc/ssl",         // This won't match any volume mount either
	}

	files := []File{
		{
			Meta: &pb.FileMeta{
				Name: "test.conf",
				Hash: "12345",
			},
			Contents: []byte("test content"),
		},
	}

	// Create volume mounts that will match some of the latestFileNames
	volumeMounts := []v1.VolumeMount{
		{
			Name:      "log-volume",
			MountPath: "/var/log/nginx",
		},
		{
			Name:      "ssl-volume",
			MountPath: "/etc/ssl",
		},
	}

	msg := deployment.SetFiles(files, nil, volumeMounts, nil)
	fileOverviews, configVersion := deployment.GetFileOverviews()

	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
	g.Expect(msg.ConfigVersion).To(Equal(configVersion))

	// Expected files: 1 managed file + 8 ignoreFiles + 3 volumeIgnoreFiles
	// (3 files from latestFileNames that match volume mount paths)
	g.Expect(msg.FileOverviews).To(HaveLen(12))
	g.Expect(fileOverviews).To(Equal(msg.FileOverviews))

	// Verify managed file
	file, _, found := deployment.GetFile("test.conf", "12345")
	g.Expect(found).To(BeTrue())
	g.Expect(file).To(Equal([]byte("test content")))

	// Check that volume ignore files are present in the unmanaged files
	unmanagedFiles := make([]string, 0)
	for _, overview := range msg.FileOverviews {
		if overview.Unmanaged {
			unmanagedFiles = append(unmanagedFiles, overview.FileMeta.Name)
		}
	}

	// Should contain files that match volume mount paths
	g.Expect(unmanagedFiles).To(ContainElement("/var/log/nginx/access.log"))
	g.Expect(unmanagedFiles).To(ContainElement("/var/log/nginx/error.log"))
	g.Expect(unmanagedFiles).To(ContainElement("/etc/ssl/certs/cert.pem"))

	// Should NOT contain file that doesn't match volume mount paths
	g.Expect(unmanagedFiles).ToNot(ContainElement("/etc/nginx/conf.d/default.conf"))
	g.Expect(unmanagedFiles).ToNot(ContainElement("/one/two/three/etc/ssl"))

	invalidFile, _, found := deployment.GetFile("invalid", "12345")
	g.Expect(found).To(BeFalse())
	g.Expect(invalidFile).To(BeNil())
	wrongHashFile, _, found := deployment.GetFile("test.conf", "invalid")
	g.Expect(found).To(BeFalse())
	g.Expect(wrongHashFile).To(BeNil())

	// Confirm the apply succeeded, then set the same files again -- should be a no-op.
	g.Expect(deployment.RecordConfigApplyResult(msg.ConfigVersion)).To(Succeed())
	msg = deployment.SetFiles(files, nil, volumeMounts, nil)
	g.Expect(msg).To(BeNil())

	newFileOverviews, _ := deployment.GetFileOverviews()
	g.Expect(newFileOverviews).To(Equal(fileOverviews))
}

func TestSetAndGetFiles_MountedFileNames(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	// Simulate a freshly restarted control plane: the agent has not reported any files yet.
	deployment.latestFileNames = nil

	files := []File{
		{
			Meta:     &pb.FileMeta{Name: "test.conf", Hash: "12345"},
			Contents: []byte("test content"),
		},
	}

	volumeMounts := []v1.VolumeMount{
		{
			Name:      "custom-includes",
			MountPath: "/etc/nginx/custom-includes",
			ReadOnly:  true,
		},
	}

	// Deterministically resolved from the backing Secret's data keys.
	mountedFileNames := []string{
		"/etc/nginx/custom-includes/http-custom.conf",
		"/etc/nginx/custom-includes/server-custom.conf",
	}

	msg := deployment.SetFiles(files, nil, volumeMounts, mountedFileNames)
	g.Expect(msg).ToNot(BeNil())
	g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))

	unmanagedFiles := make([]string, 0)
	for _, overview := range msg.FileOverviews {
		if overview.Unmanaged {
			unmanagedFiles = append(unmanagedFiles, overview.FileMeta.Name)
		}
	}

	// Despite latestFileNames being empty, the mounted files must be marked unmanaged so the
	// agent does not attempt to back them up (which fails on a read-only mount).
	g.Expect(unmanagedFiles).To(ContainElement("/etc/nginx/custom-includes/http-custom.conf"))
	g.Expect(unmanagedFiles).To(ContainElement("/etc/nginx/custom-includes/server-custom.conf"))
}

func TestSetNGINXPlusActions(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	actions := []*pb.NGINXPlusAction{
		{
			Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{},
		},
		{
			Action: &pb.NGINXPlusAction_UpdateStreamServers{},
		},
	}

	deployment.SetNGINXPlusActions(actions)
	g.Expect(deployment.GetNGINXPlusActions()).To(Equal(actions))

	returned := deployment.GetNGINXPlusActions()
	returned[0] = nil

	g.Expect(deployment.GetNGINXPlusActions()[0]).ToNot(BeNil())
}

func TestGetFile_EmptyContents(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
	deployment.configApplyFiles = []File{
		{
			Meta: &pb.FileMeta{
				Name: "empty.conf",
				Hash: "12345",
			},
			Contents: []byte{},
		},
	}

	file, hash, found := deployment.GetFile("empty.conf", "12345")

	g.Expect(found).To(BeTrue())
	g.Expect(hash).To(Equal("12345"))
	g.Expect(file).To(BeEmpty())
}

func TestSetPodErrorStatus(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	err := errors.New("test error")
	err2 := errors.New("test error 2")
	deployment.SetPodErrorStatus("test-pod", err)
	deployment.SetPodErrorStatus("test-pod2", err2)

	g.Expect(deployment.GetConfigurationStatus()).To(MatchError(ContainSubstring("test error")))
	g.Expect(deployment.GetConfigurationStatus()).To(MatchError(ContainSubstring("test error 2")))

	deployment.RemovePodStatus("test-pod")
	g.Expect(deployment.podStatuses).ToNot(HaveKey("test-pod"))
}

func TestSetLatestConfigError(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	err := errors.New("test error")
	deployment.SetLatestConfigError(err)
	g.Expect(deployment.GetLatestConfigError()).To(MatchError(err))
}

func TestSetLatestUpstreamError(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	err := errors.New("test error")
	deployment.SetLatestUpstreamError(err)
	g.Expect(deployment.GetLatestUpstreamError()).To(MatchError(err))
}

func TestZoneSizeOverrides(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	// starts empty
	g.Expect(deployment.GetZoneSizeOverrides()).To(BeEmpty())

	deployment.SetZoneSizeOverride("upstream-a", 1024*1024, 10)
	deployment.SetZoneSizeOverride("upstream-b", 2*1024*1024, 10)

	overrides := deployment.GetZoneSizeOverrides()
	g.Expect(overrides).To(HaveLen(2))
	g.Expect(overrides["upstream-a"]).To(Equal(int64(1024 * 1024)))
	g.Expect(overrides["upstream-b"]).To(Equal(int64(2 * 1024 * 1024)))

	// returned map is a copy; mutating it must not affect internal state
	overrides["upstream-a"] = 999
	g.Expect(deployment.GetZoneSizeOverrides()["upstream-a"]).To(Equal(int64(1024 * 1024)))

	// overwriting an existing override updates it
	deployment.SetZoneSizeOverride("upstream-a", 4*1024*1024, 10)
	g.Expect(deployment.GetZoneSizeOverrides()["upstream-a"]).To(Equal(int64(4 * 1024 * 1024)))
}

func TestPruneZoneSizeOverrides(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	deployment.SetZoneSizeOverride("upstream-a", 1024*1024, 10)
	deployment.SetZoneSizeOverride("upstream-b", 2*1024*1024, 10)
	deployment.SetZoneSizeOverride("upstream-c", 3*1024*1024, 10)

	deployment.PruneZoneSizeOverrides(map[string]struct{}{
		"upstream-a": {},
		"upstream-c": {},
	})

	overrides := deployment.GetZoneSizeOverrides()
	g.Expect(overrides).To(HaveLen(2))
	g.Expect(overrides).To(HaveKey("upstream-a"))
	g.Expect(overrides).To(HaveKey("upstream-c"))
	g.Expect(overrides).ToNot(HaveKey("upstream-b"))
}

func TestZoneSizeOverrides_Concurrent(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			deployment.SetZoneSizeOverride("upstream", int64(i), 10)
			_ = deployment.GetZoneSizeOverrides()
			deployment.PruneZoneSizeOverrides(map[string]struct{}{"upstream": {}})
		}(i)
	}
	wg.Wait()

	g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKey("upstream"))
}

func halvingShrinker(currentSize int64) (int64, bool) {
	if currentSize <= autoStartZoneSizeBytes {
		return currentSize, false
	}
	next := currentSize / 2
	if next < autoStartZoneSizeBytes {
		next = autoStartZoneSizeBytes
	}
	return next, true
}

func TestShrinkEligibleZoneSizes(t *testing.T) {
	t.Parallel()

	t.Run("does nothing for upstream not present in currentEndpoints", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
		deployment.SetZoneSizeOverride("up1", 4*1024*1024, 100)

		shrunk := deployment.ShrinkEligibleZoneSizes(
			time.Now(),
			map[string]int{},
			map[string]struct{}{"up1": {}},
			halvingShrinker,
		)

		g.Expect(shrunk).To(BeEmpty())
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", int64(4*1024*1024)))
	})

	t.Run("does not shrink when endpoints are above the threshold", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
		deployment.SetZoneSizeOverride("up1", 4*1024*1024, 100)

		shrunk := deployment.ShrinkEligibleZoneSizes(
			time.Now(),
			map[string]int{"up1": 30}, // above 25% of 100
			map[string]struct{}{"up1": {}},
			halvingShrinker,
		)

		g.Expect(shrunk).To(BeEmpty())
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", int64(4*1024*1024)))
		g.Expect(deployment.HasPendingZoneShrink(time.Now())).To(BeFalse())
	})

	t.Run("does not shrink immediately when endpoints drop below threshold; starts cooldown", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
		deployment.SetZoneSizeOverride("up1", 4*1024*1024, 100)

		now := time.Now()
		shrunk := deployment.ShrinkEligibleZoneSizes(
			now,
			map[string]int{"up1": 10}, // <= 25% of 100
			map[string]struct{}{"up1": {}},
			halvingShrinker,
		)

		g.Expect(shrunk).To(BeEmpty())
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", int64(4*1024*1024)))
		// Cooldown just started, not yet elapsed.
		g.Expect(deployment.HasPendingZoneShrink(now)).To(BeFalse())
	})

	t.Run("shrinks once the cooldown has elapsed while still below threshold", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
		deployment.SetZoneSizeOverride("up1", 4*1024*1024, 100)

		start := time.Now()
		deployment.ShrinkEligibleZoneSizes(
			start,
			map[string]int{"up1": 10},
			map[string]struct{}{"up1": {}},
			halvingShrinker,
		)

		later := start.Add(3 * time.Minute)
		g.Expect(deployment.HasPendingZoneShrink(later)).To(BeTrue())

		shrunk := deployment.ShrinkEligibleZoneSizes(
			later,
			map[string]int{"up1": 10},
			map[string]struct{}{"up1": {}},
			halvingShrinker,
		)

		g.Expect(shrunk).To(ConsistOf(ZoneSizeShrink{
			UpstreamName: "up1",
			OldSizeBytes: 4 * 1024 * 1024,
			NewSizeBytes: 2 * 1024 * 1024,
		}))
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", int64(2*1024*1024)))
		// New baseline resets the cooldown.
		g.Expect(deployment.HasPendingZoneShrink(later)).To(BeFalse())
	})

	t.Run("recovering above the threshold before the cooldown elapses cancels the shrink", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
		deployment.SetZoneSizeOverride("up1", 4*1024*1024, 100)

		start := time.Now()
		deployment.ShrinkEligibleZoneSizes(
			start,
			map[string]int{"up1": 10},
			map[string]struct{}{"up1": {}},
			halvingShrinker,
		)

		recovered := start.Add(1 * time.Minute)
		deployment.ShrinkEligibleZoneSizes(
			recovered,
			map[string]int{"up1": 50}, // back above threshold
			map[string]struct{}{"up1": {}},
			halvingShrinker,
		)

		later := start.Add(3 * time.Minute)
		g.Expect(deployment.HasPendingZoneShrink(later)).To(BeFalse())

		shrunk := deployment.ShrinkEligibleZoneSizes(
			later,
			map[string]int{"up1": 50},
			map[string]struct{}{"up1": {}},
			halvingShrinker,
		)
		g.Expect(shrunk).To(BeEmpty())
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", int64(4*1024*1024)))
	})

	t.Run("does not shrink below floor and clears pending tracking", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
		deployment.SetZoneSizeOverride("up1", autoStartZoneSizeBytes, 100)

		start := time.Now()
		deployment.ShrinkEligibleZoneSizes(
			start,
			map[string]int{"up1": 10},
			map[string]struct{}{"up1": {}},
			halvingShrinker,
		)

		later := start.Add(3 * time.Minute)
		shrunk := deployment.ShrinkEligibleZoneSizes(
			later,
			map[string]int{"up1": 10},
			map[string]struct{}{"up1": {}},
			halvingShrinker,
		)

		g.Expect(shrunk).To(BeEmpty())
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", autoStartZoneSizeBytes))
		g.Expect(deployment.HasPendingZoneShrink(later)).To(BeFalse())
	})

	t.Run("walks all the way down to the floor over successive cooldowns when endpoints stay low", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
		// Grew through 8 doublings to 16m. Asserts it unwinds all the way to the floor
		// across repeated cooldowns, not just a single shrink step.
		deployment.SetZoneSizeOverride("up1", 16*1024*1024, 100)

		now := time.Now()
		endpoints := map[string]int{"up1": 0}
		eligible := map[string]struct{}{"up1": {}}
		expectedSizes := []int64{
			8 * 1024 * 1024,
			4 * 1024 * 1024,
			2 * 1024 * 1024,
			1024 * 1024,
			512 * 1024,
			256 * 1024,
			128 * 1024,
			autoStartZoneSizeBytes,
		}

		for _, expected := range expectedSizes {
			// Cooldown for this step hasn't started yet (cleared by the prior shrink).
			shrunk := deployment.ShrinkEligibleZoneSizes(now, endpoints, eligible, halvingShrinker)
			g.Expect(shrunk).To(BeEmpty())

			// Once the cooldown elapses while still below threshold, the shrink happens.
			now = now.Add(3 * time.Minute)
			shrunk = deployment.ShrinkEligibleZoneSizes(now, endpoints, eligible, halvingShrinker)
			g.Expect(shrunk).To(HaveLen(1))
			g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", expected))
		}

		// Already at the floor: no further shrinking is possible, and pending tracking clears.
		now = now.Add(3 * time.Minute)
		deployment.ShrinkEligibleZoneSizes(now, endpoints, eligible, halvingShrinker)
		now = now.Add(3 * time.Minute)
		shrunk := deployment.ShrinkEligibleZoneSizes(now, endpoints, eligible, halvingShrinker)
		g.Expect(shrunk).To(BeEmpty())
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", autoStartZoneSizeBytes))
		g.Expect(deployment.HasPendingZoneShrink(now)).To(BeFalse())
	})

	t.Run("threshold floor prevents a small halved baseline from looking recovered", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
		// Baseline already halved to 2. Without flooring the threshold at 1, int(2*0.25)=0
		// and a single endpoint would look "recovered", permanently blocking further shrinks.
		deployment.SetZoneSizeOverride("up1", 2*1024*1024, 2)

		endpoints := map[string]int{"up1": 1}
		eligible := map[string]struct{}{"up1": {}}

		now := time.Now()
		shrunk := deployment.ShrinkEligibleZoneSizes(now, endpoints, eligible, halvingShrinker)
		g.Expect(shrunk).To(BeEmpty())
		g.Expect(deployment.HasPendingZoneShrink(now)).To(BeFalse()) // cooldown just started

		later := now.Add(3 * time.Minute)
		g.Expect(deployment.HasPendingZoneShrink(later)).To(BeTrue())

		shrunk = deployment.ShrinkEligibleZoneSizes(later, endpoints, eligible, halvingShrinker)
		g.Expect(shrunk).To(HaveLen(1))
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", int64(1024*1024)))
	})

	t.Run("baseline of 1 does not become eligible to shrink without an actual endpoint decrease", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
		deployment.SetZoneSizeOverride("up1", autoStartZoneSizeBytes, 1)

		endpoints := map[string]int{"up1": 1} // unchanged from the baseline of 1
		eligible := map[string]struct{}{"up1": {}}

		now := time.Now()
		shrunk := deployment.ShrinkEligibleZoneSizes(now, endpoints, eligible, halvingShrinker)
		g.Expect(shrunk).To(BeEmpty())
		// No cooldown should have started: the endpoint count never actually decreased.
		g.Expect(deployment.HasPendingZoneShrink(now)).To(BeFalse())

		later := now.Add(3 * time.Minute)
		g.Expect(deployment.HasPendingZoneShrink(later)).To(BeFalse())

		shrunk = deployment.ShrinkEligibleZoneSizes(later, endpoints, eligible, halvingShrinker)
		g.Expect(shrunk).To(BeEmpty())
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", autoStartZoneSizeBytes))

		// A genuine drop to 0 endpoints, however, must still become eligible.
		zeroEndpoints := map[string]int{"up1": 0}
		shrunk = deployment.ShrinkEligibleZoneSizes(later, zeroEndpoints, eligible, halvingShrinker)
		g.Expect(shrunk).To(BeEmpty())
		g.Expect(deployment.HasPendingZoneShrink(later)).To(BeFalse()) // cooldown just started

		evenLater := later.Add(3 * time.Minute)
		g.Expect(deployment.HasPendingZoneShrink(evenLater)).To(BeTrue())
	})

	t.Run(
		"ignores an upstream that still exists but is no longer eligible (e.g. ZoneSize changed away from auto)",
		func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
			deployment.SetZoneSizeOverride("up1", 4*1024*1024, 100)

			// up1 exists in currentEndpoints but is absent from eligible (e.g. ZoneSize changed
			// off "auto"). Must be skipped even though endpoint count would otherwise qualify it.
			start := time.Now()
			deployment.ShrinkEligibleZoneSizes(start, map[string]int{"up1": 10}, map[string]struct{}{}, halvingShrinker)

			later := start.Add(3 * time.Minute)
			shrunk := deployment.ShrinkEligibleZoneSizes(
				later,
				map[string]int{"up1": 10},
				map[string]struct{}{},
				halvingShrinker,
			)

			g.Expect(shrunk).To(BeEmpty())
			g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", int64(4*1024*1024)))
		})

	// Regression: a shrink must re-arm HasPendingZoneShrink if the upstream is still eligible,
	// otherwise the periodic ticker (the only thing that re-triggers ShrinkEligibleZoneSizes)
	// never fires again, stalling a multi-step shrink after the first step.
	t.Run("stays eligible for the ticker to discover across successive shrink steps", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
		// Grew through 3 doublings (64k->512k), baseline from 92 endpoints at last growth.
		deployment.SetZoneSizeOverride("up1", 512*1024, 92)

		endpoints := map[string]int{"up1": 5}
		eligible := map[string]struct{}{"up1": {}}

		now := time.Now()
		// First call: endpoints are below threshold (25% of 92 = 23), starts the cooldown.
		shrunk := deployment.ShrinkEligibleZoneSizes(now, endpoints, eligible, halvingShrinker)
		g.Expect(shrunk).To(BeEmpty())
		g.Expect(deployment.HasPendingZoneShrink(now)).To(BeFalse())

		// Ticker polls; HasPendingZoneShrink must flip true once the cooldown passes.
		later := now.Add(3 * time.Minute)
		g.Expect(deployment.HasPendingZoneShrink(later)).To(BeTrue())

		shrunk = deployment.ShrinkEligibleZoneSizes(later, endpoints, eligible, halvingShrinker)
		g.Expect(shrunk).To(HaveLen(1))
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", int64(256*1024)))

		// After the shrink, HasPendingZoneShrink must become true again on the next cooldown
		// so the ticker keeps firing; previously belowThresholdAt was always cleared on shrink,
		// which stalled multi-step walks indefinitely.
		stillLater := later.Add(3 * time.Minute)
		g.Expect(deployment.HasPendingZoneShrink(stillLater)).To(BeTrue())

		// Keeps walking down on each subsequent ticker-triggered call.
		shrunk = deployment.ShrinkEligibleZoneSizes(stillLater, endpoints, eligible, halvingShrinker)
		g.Expect(shrunk).To(HaveLen(1))
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", int64(128*1024)))

		g.Expect(deployment.HasPendingZoneShrink(stillLater.Add(3 * time.Minute))).To(BeTrue())
		shrunk = deployment.ShrinkEligibleZoneSizes(stillLater.Add(3*time.Minute), endpoints, eligible, halvingShrinker)
		g.Expect(shrunk).To(HaveLen(1))
		g.Expect(deployment.GetZoneSizeOverrides()).To(HaveKeyWithValue("up1", autoStartZoneSizeBytes))
	})
}

func TestHasPendingZoneShrink_NoOverrides(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "")
	g.Expect(deployment.HasPendingZoneShrink(time.Now())).To(BeFalse())
}

func TestDeploymentStore_Range(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := NewDeploymentStore(&agentgrpcfakes.ConnectionsTrackerMock{})

	nsName1 := types.NamespacedName{Namespace: "default", Name: "gw1"}
	nsName2 := types.NamespacedName{Namespace: "default", Name: "gw2"}

	dep1 := store.StoreWithBroadcaster(nsName1, &broadcastfakes.BroadcasterMock{}, "gw1")
	dep2 := store.StoreWithBroadcaster(nsName2, &broadcastfakes.BroadcasterMock{}, "gw2")

	visited := make(map[types.NamespacedName]*Deployment)
	store.Range(func(nsName types.NamespacedName, deployment *Deployment) bool {
		visited[nsName] = deployment
		return true
	})

	g.Expect(visited).To(HaveLen(2))
	g.Expect(visited[nsName1]).To(Equal(dep1))
	g.Expect(visited[nsName2]).To(Equal(dep2))
}

func TestDeploymentStore_Range_StopsEarly(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := NewDeploymentStore(&agentgrpcfakes.ConnectionsTrackerMock{})

	nsName1 := types.NamespacedName{Namespace: "default", Name: "gw1"}
	nsName2 := types.NamespacedName{Namespace: "default", Name: "gw2"}
	store.StoreWithBroadcaster(nsName1, &broadcastfakes.BroadcasterMock{}, "gw1")
	store.StoreWithBroadcaster(nsName2, &broadcastfakes.BroadcasterMock{}, "gw2")

	count := 0
	store.Range(func(types.NamespacedName, *Deployment) bool {
		count++
		return false
	})

	g.Expect(count).To(Equal(1))
}

func TestDeploymentStore_LoadOrStore_Concurrent(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	depStore := NewDeploymentStore(&agentgrpcfakes.ConnectionsTrackerMock{})
	nsName := types.NamespacedName{Name: "nginx", Namespace: "default"}

	const goroutines = 25
	results := make(chan *Deployment, goroutines)

	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- depStore.LoadOrStore(t.Context(), nsName, "gateway")
		}()
	}

	wg.Wait()
	close(results)

	var first *Deployment
	for dep := range results {
		if first == nil {
			first = dep
			continue
		}

		g.Expect(dep).To(BeIdenticalTo(first))
	}

	stored := depStore.Get(nsName)
	g.Expect(stored).To(BeIdenticalTo(first))
}

func TestUpdateWAFBundle(t *testing.T) {
	t.Parallel()

	const bundlePath = "/etc/app_protect/bundles/my-policy.tgz"

	tests := []struct {
		name           string
		setup          func(d *Deployment)
		data           []byte
		expectNil      bool
		expectNumFiles int
	}{
		{
			name:           "inserts new bundle into empty file list",
			data:           []byte("bundle-v1"),
			expectNumFiles: 1,
		},
		{
			name: "inserts new bundle alongside existing config files",
			setup: func(d *Deployment) {
				d.SetFiles([]File{
					{Meta: &pb.FileMeta{Name: "test.conf", Hash: "abc"}, Contents: []byte("conf")},
				}, nil, nil, nil)
			},
			data:           []byte("bundle-v1"),
			expectNumFiles: 2,
		},
		{
			name: "replaces existing bundle with new contents",
			setup: func(d *Deployment) {
				d.UpdateWAFBundle(bundlePath, []byte("bundle-v1"))
			},
			data:           []byte("bundle-v2"),
			expectNumFiles: 1,
		},
		{
			name: "returns nil when bundle contents are unchanged and previous apply succeeded",
			setup: func(d *Deployment) {
				msg := d.UpdateWAFBundle(bundlePath, []byte("bundle-v1"))
				_ = d.RecordConfigApplyResult(msg.ConfigVersion)
			},
			data:      []byte("bundle-v1"),
			expectNil: true,
		},
		{
			name: "retries when bundle contents are unchanged but previous apply was not confirmed",
			setup: func(d *Deployment) {
				d.UpdateWAFBundle(bundlePath, []byte("bundle-v1"))
				// Note: RecordConfigApplyResult is intentionally not called here, simulating a
				// failed apply/rollback on the agent. The next call with the same bundle
				// contents must still be retried, not treated as "no changes".
			},
			data:           []byte("bundle-v1"),
			expectNumFiles: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "gw")
			if tt.setup != nil {
				tt.setup(deployment)
			}

			msg := deployment.UpdateWAFBundle(bundlePath, tt.data)

			if tt.expectNil {
				g.Expect(msg).To(BeNil())
				return
			}

			g.Expect(msg).ToNot(BeNil())
			g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
			g.Expect(msg.ConfigVersion).ToNot(BeEmpty())

			// GetFile requires the correct hash; find it from the file overviews.
			overviews, _ := deployment.GetFileOverviews()
			var bundleHash string
			managedCount := 0
			for _, o := range overviews {
				if !o.Unmanaged {
					managedCount++
				}
				if o.FileMeta.GetName() == bundlePath {
					bundleHash = o.FileMeta.GetHash()
				}
			}
			g.Expect(managedCount).To(Equal(tt.expectNumFiles))
			g.Expect(bundleHash).ToNot(BeEmpty())

			contents, hash, found := deployment.GetFile(bundlePath, bundleHash)
			g.Expect(found).To(BeTrue())
			g.Expect(hash).To(Equal(bundleHash))
			g.Expect(contents).To(Equal(tt.data))
		})
	}
}

func TestRemoveWAFBundle(t *testing.T) {
	t.Parallel()

	const bundlePath = "/etc/app_protect/bundles/my-policy.tgz"

	tests := []struct {
		setup          func(d *Deployment)
		name           string
		expectNumFiles int
		expectNil      bool
	}{
		{
			name:      "returns nil when bundle does not exist",
			expectNil: true,
		},
		{
			name: "returns nil when file list has other files but not the target",
			setup: func(d *Deployment) {
				d.SetFiles([]File{
					{Meta: &pb.FileMeta{Name: "test.conf", Hash: "abc"}, Contents: []byte("conf")},
				}, nil, nil, nil)
			},
			expectNil: true,
		},
		{
			name: "removes bundle and changes config version",
			setup: func(d *Deployment) {
				d.UpdateWAFBundle(bundlePath, []byte("bundle-data"))
			},
			expectNumFiles: 0,
		},
		{
			name: "removes bundle but preserves other files",
			setup: func(d *Deployment) {
				d.SetFiles([]File{
					{Meta: &pb.FileMeta{Name: "test.conf", Hash: "abc"}, Contents: []byte("conf")},
				}, nil, nil, nil)
				d.UpdateWAFBundle(bundlePath, []byte("bundle-data"))
			},
			expectNumFiles: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			deployment := newDeployment(&broadcastfakes.BroadcasterMock{}, "gw")
			if tt.setup != nil {
				tt.setup(deployment)
			}

			msg := deployment.RemoveWAFBundle(bundlePath)

			if tt.expectNil {
				g.Expect(msg).To(BeNil())
				return
			}

			g.Expect(msg).ToNot(BeNil())
			g.Expect(msg.Type).To(Equal(broadcast.ConfigApplyRequest))
			g.Expect(msg.ConfigVersion).ToNot(BeEmpty())

			// Verify the bundle is gone.
			contents, hash, found := deployment.GetFile(bundlePath, "any")
			g.Expect(found).To(BeFalse())
			g.Expect(contents).To(BeNil())
			g.Expect(hash).To(BeEmpty())

			// Verify remaining managed file count.
			overviews, _ := deployment.GetFileOverviews()
			managedCount := 0
			for _, o := range overviews {
				if !o.Unmanaged {
					managedCount++
				}
			}
			g.Expect(managedCount).To(Equal(tt.expectNumFiles))
		})
	}
}

func TestDeploymentStore(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := NewDeploymentStore(&agentgrpcfakes.ConnectionsTrackerMock{})

	nsName := types.NamespacedName{Namespace: "default", Name: "test-deployment"}

	deployment := store.LoadOrStore(t.Context(), nsName, "gateway")
	g.Expect(deployment).ToNot(BeNil())

	fetchedDeployment := store.Get(nsName)
	g.Expect(fetchedDeployment).To(Equal(deployment))

	deployment = store.LoadOrStore(t.Context(), nsName, "gateway")
	g.Expect(fetchedDeployment).To(Equal(deployment))

	store.Remove(nsName)
	g.Expect(store.Get(nsName)).To(BeNil())
}

func TestDeployment_GetFileConcurrentWithSetFiles(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	d := newDeployment(nil, "gateway")
	fileA := File{
		Meta:     &pb.FileMeta{Name: "a.conf", Hash: "h1"},
		Contents: []byte("a"),
	}
	fileB := File{
		Meta:     &pb.FileMeta{Name: "b.conf", Hash: "h2"},
		Contents: []byte("b"),
	}
	d.SetFiles([]File{fileA}, nil, nil, nil)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 50 {
			d.SetFiles([]File{fileA, fileB}, nil, nil, nil)
			d.SetFiles([]File{fileA}, nil, nil, nil)
		}
	}()

	for range 50 {
		_, _, _ = d.GetFile("a.conf", "h1")
		_, _, _ = d.GetFile("b.conf", "h2")
	}
	<-done

	contents, _, found := d.GetFile("a.conf", "h1")
	g.Expect(found).To(BeTrue())
	g.Expect(contents).To(Equal([]byte("a")))
}

func TestSendConfig_PreservesPriorTimeoutsUntilCleanBroadcast(t *testing.T) {
	t.Parallel()

	t.Run("merges prior timeout when retry has no ack and records another error", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		priorTimeout := errors.New("pod1 timed out")
		retryErr := errors.New("pod2 apply failed")
		var d *Deployment
		d = newDeployment(&broadcastfakes.BroadcasterMock{
			SendFunc: func(broadcast.NginxAgentMessage) bool {
				d.SetPodErrorStatus("pod2", retryErr)
				return false
			},
		}, "gw")
		d.RecordPodPushTimeout("pod1", priorTimeout)

		g.Expect(d.SendConfig(broadcast.NginxAgentMessage{Type: broadcast.ConfigApplyRequest})).To(BeFalse())
		g.Expect(d.GetConfigurationStatus()).To(MatchError(ContainSubstring(priorTimeout.Error())))
		g.Expect(d.GetConfigurationStatus()).To(MatchError(ContainSubstring(retryErr.Error())))

		// Once pod2's newer error clears, pod1's prior timeout must still remain.
		d.SetPodErrorStatus("pod2", nil)
		g.Expect(d.GetConfigurationStatus()).To(MatchError(priorTimeout))
	})

	t.Run("merges prior timeout when retry is acked with failed apply and preserves newer timeout", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		priorTimeout := errors.New("pod1 timed out")
		newerPod1Timeout := errors.New("pod1 newer timeout")
		pod2Err := errors.New("pod2 failed apply")
		var d *Deployment
		d = newDeployment(&broadcastfakes.BroadcasterMock{
			SendFunc: func(broadcast.NginxAgentMessage) bool {
				d.SetPodErrorStatus("pod2", pod2Err)
				d.RecordPodPushTimeout("pod1", newerPod1Timeout)
				return true
			},
		}, "gw")
		d.RecordPodPushTimeout("pod1", priorTimeout)
		d.RecordPodPushTimeout("pod3", errors.New("pod3 timed out"))

		g.Expect(d.SendConfig(broadcast.NginxAgentMessage{Type: broadcast.ConfigApplyRequest})).To(BeTrue())
		statusErr := d.GetConfigurationStatus()
		g.Expect(statusErr).To(MatchError(ContainSubstring("pod1 newer timeout")))
		g.Expect(statusErr).To(MatchError(ContainSubstring("pod3 timed out")))
		g.Expect(statusErr).To(MatchError(ContainSubstring("pod2 failed apply")))
		g.Expect(statusErr.Error()).ToNot(ContainSubstring("pod1 timed out"))

		// Clearing pod2's error must not drop pod3's prior timeout.
		d.SetPodErrorStatus("pod2", nil)
		g.Expect(d.GetConfigurationStatus()).To(MatchError(ContainSubstring("pod3 timed out")))
	})

	t.Run("clears prior timeout when broadcast is acked with clean status", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		var d *Deployment
		d = newDeployment(&broadcastfakes.BroadcasterMock{
			SendFunc: func(broadcast.NginxAgentMessage) bool {
				d.SetPodErrorStatus("pod2", nil)
				return true
			},
		}, "gw")
		d.RecordPodPushTimeout("pod1", errors.New("pod1 timed out"))

		g.Expect(d.SendConfig(broadcast.NginxAgentMessage{Type: broadcast.ConfigApplyRequest})).To(BeTrue())
		g.Expect(d.GetConfigurationStatus()).ToNot(HaveOccurred())
	})
}

func TestSendConfig_RekeysEvictionDuringRetry(t *testing.T) {
	t.Parallel()

	for _, clearFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("clearFirst=%t", clearFirst), func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			const pod = "test/gw/pod"
			d := newDeployment(nil, "gw")
			d.hasBroadcasterOnTimeout = true
			d.RecordPodPushTimeout(broadcasterTimeoutPrefix+"sub", errBroadcasterAckTimeout)
			seq := d.getTimeoutSeq()

			evictionErr := errors.New("pod eviction timeout")
			d.broadcaster = &broadcastfakes.BroadcasterMock{
				SendFunc: func(broadcast.NginxAgentMessage) bool {
					// Run the late eviction callback after SendConfig has moved the entry.
					if clearFirst {
						d.ClearPodPushTimeout(pod)
					}
					d.RecordBroadcasterEvictionTimeout("sub", pod, evictionErr)
					return false
				},
			}
			d.FileLock.Lock()
			defer d.FileLock.Unlock()

			g.Expect(d.SendConfig(broadcast.NginxAgentMessage{Type: broadcast.ConfigApplyRequest})).To(BeFalse())
			g.Expect(d.getTimeoutSeq()).To(Equal(seq))
			if !clearFirst {
				g.Expect(d.GetConfigurationStatus()).To(MatchError(evictionErr))
				d.ClearPodPushTimeout(pod)
			}
			g.Expect(d.GetConfigurationStatus()).ToNot(HaveOccurred())
		})
	}
}

func TestRecordBroadcasterEvictionTimeout_WithOnTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	d := newDeployment(nil, "gw")
	d.ensureBroadcaster(t.Context())
	g.Expect(d.hasBroadcasterOnTimeout).To(BeTrue())

	// Simulate simultaneous broadcaster eviction of two pods via WithOnTimeout.
	d.RecordPodPushTimeout(broadcasterTimeoutPrefix+"sub-1", errBroadcasterAckTimeout)
	d.RecordPodPushTimeout(broadcasterTimeoutPrefix+"sub-2", errBroadcasterAckTimeout)
	seqAfterOnTimeout := d.getTimeoutSeq()

	errPodA := errors.New("podA eviction timeout")
	errPodB := errors.New("podB eviction timeout")
	d.RecordBroadcasterEvictionTimeout("sub-1", "test/gw/podA", errPodA)
	d.RecordBroadcasterEvictionTimeout("sub-2", "test/gw/podB", errPodB)

	// Upgrading synthetic broadcaster keys must not double-bump timeoutSeq.
	g.Expect(d.getTimeoutSeq()).To(Equal(seqAfterOnTimeout))
	// Both evicted pods must be retained independently; clearing podA must keep podB.
	d.ClearPodPushTimeout("test/gw/podA")
	g.Expect(d.GetConfigurationStatus()).To(MatchError(errPodB))
	d.ClearPodPushTimeout("test/gw/podB")
	g.Expect(d.GetConfigurationStatus()).ToNot(HaveOccurred())

	// After a clean SendConfig clears timedOutPods, a late eviction callback must be a no-op
	// and must not re-dirty timedOutPods or invalidate appliedConfigVersion.
	d.broadcaster = &broadcastfakes.BroadcasterMock{
		SendFunc: func(broadcast.NginxAgentMessage) bool { return true },
	}
	d.RecordPodPushTimeout(broadcasterTimeoutPrefix+"sub-3", errBroadcasterAckTimeout)
	g.Expect(d.SendConfig(broadcast.NginxAgentMessage{Type: broadcast.ConfigApplyRequest})).To(BeTrue())
	g.Expect(d.RecordConfigApplyResult("v1")).ToNot(HaveOccurred())

	seqBeforeLate := d.getTimeoutSeq()
	d.RecordBroadcasterEvictionTimeout("sub-3", "test/gw/podC", errors.New("late eviction"))
	g.Expect(d.getTimeoutSeq()).To(Equal(seqBeforeLate))
	g.Expect(d.GetConfigurationStatus()).ToNot(HaveOccurred())
	g.Expect(d.config.appliedVersion).To(Equal("v1"))
}
