package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	filesHelper "github.com/nginx/agent/v3/pkg/files"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/broadcast"
	agentgrpc "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc"
)

// ignoreFiles is a list of static or base files that live in the
// nginx container that should not be touched by the agent. Any files
// that we add directly into the container should be added here.
var ignoreFiles = []string{
	"/etc/nginx/nginx.conf",
	"/etc/nginx/mime.types",
	"/etc/nginx/grpc-error-locations.conf",
	"/etc/nginx/grpc-error-pages.conf",
	"/usr/share/nginx/html/50x.html",
	"/usr/share/nginx/html/dashboard.html",
	"/usr/share/nginx/html/index.html",
	"/usr/share/nginx/html/nginx-modules-reference.pdf",
}

const fileMode = "0644"

// zoneSizeShrinkThresholdFraction is the fraction of the endpoint count an auto-sized upstream's
// zone was last sized for that its current endpoint count must fall to (or below) before the
// zone becomes eligible to shrink.
const zoneSizeShrinkThresholdFraction = 0.25

// zoneSizeShrinkCooldown is how long an auto-sized upstream's endpoint count must remain at or
// below the shrink threshold before its zone is actually shrunk.
const zoneSizeShrinkCooldown = 2 * time.Minute

// zoneSizeState tracks the current effective zone size for an upstream using automatic sizing.
type zoneSizeState struct {
	// belowThresholdAt is the time at which the upstream's endpoint count first dropped to (or
	// below) the shrink threshold, since the size was last changed.
	belowThresholdAt time.Time
	// sizeBytes is the current effective zone size, in bytes.
	sizeBytes int64
	// endpointCount is the baseline endpoint count used to decide whether sizeBytes is
	// eligible to shrink.
	endpointCount int
}

// shrinkThreshold returns the number of endpoints at or below which an upstream whose zone was
// last sized for endpointCount becomes eligible to shrink (zoneSizeShrinkThresholdFraction of
// endpointCount).
func shrinkThreshold(endpointCount int) int {
	threshold := int(float64(endpointCount) * zoneSizeShrinkThresholdFraction)
	if threshold == 0 && endpointCount > 1 {
		threshold = 1
	}
	return threshold
}

// setPending marks the state as having just dropped to (or below) the shrink threshold at now,
// starting (or restarting) the cooldown before it becomes eligible to shrink.
func (s *zoneSizeState) setPending(now time.Time) {
	s.belowThresholdAt = now
}

// clearPending marks the state as not currently eligible to shrink, canceling any in-progress
// cooldown.
func (s *zoneSizeState) clearPending() {
	s.belowThresholdAt = time.Time{}
}

// pendingSince reports whether the state is currently tracking a below-threshold period, and if
// so, since when.
func (s *zoneSizeState) pendingSince() (time.Time, bool) {
	return s.belowThresholdAt, !s.belowThresholdAt.IsZero()
}

// Deployment represents an nginx Deployment. It contains its own nginx configuration files,
// a broadcaster for sending those files to all of its pods that are subscribed, and errors
// that may have occurred while applying configuration.
type Deployment struct {
	// A failed apply invalidates this version so the desired configuration is resent.
	// Protected by errLock.
	appliedConfigVersion string
	// Protected by FileLock.
	configVersion  string
	fileOverviews  []*pb.File
	configFileHash string
	// Captured with fileOverviews so a successful apply records the exact
	// sent file snapshot even when latestFileNames changes independently.
	pendingConfigFileHash string
	// Latest configuration apply result used to publish status and reconcile
	// configuration retries after updating nginx.
	latestConfigError error
	// timedOutPods keeps errors across disconnects. A successful reconnect clears
	// its own connection key. A replacement with a different key clears old
	// errors on the next clean broadcast; without subscribers, keep the error.
	timedOutPods map[string]error
	// lastTimeoutErr stores the most recently recorded push timeout error alongside timeoutSeq
	// so API request polling can detect timeouts from the current broadcast without being
	// poisoned by retained config timeouts from earlier pushes.
	lastTimeoutErr error
	broadcaster    broadcast.Broadcaster
	// error that is set when at least one upstream API call failed for a Pod.
	// This is needed because subsequent API calls within the same update event could succeed,
	// and therefore the previous error would be lost in the podUpstreamErrors map. It's used to preserve
	// the error for when we write status after fully updating nginx.
	latestUpstreamError error
	// zoneSizeOverrides is a map of upstream names to their current effective zone size state.
	zoneSizeOverrides map[string]*zoneSizeState
	// podStatuses tracks each pod's most recent configuration apply or content
	// update result, independently of any acknowledged Plus API response.
	podStatuses map[string]error
	// podUpstreamErrors tracks Plus API response errors for the current request.
	// Protected by errLock, like podStatuses.
	podUpstreamErrors map[string]error
	imageVersion      string
	// gatewayName is the name of the Gateway associated with this Deployment.
	gatewayName      string
	nginxPlusActions []*pb.NGINXPlusAction

	// configApplyFiles are files whose changes trigger a
	// ConfigApplyRequest to the agent, triggers an NGINX reload.
	configApplyFiles []File
	// contentUpdateFiles are files whose changes trigger a
	// ContentUpdateRequest to the agent, updating file contents without an NGINX reload.
	contentUpdateFiles []File

	latestFileNames []string
	// mountedFileNames are file names that the control plane has deterministically resolved from
	// user-provided volume mounts (e.g. the data keys of a Secret or ConfigMap backing a volume).
	mountedFileNames []string
	volumeMounts     []v1.VolumeMount
	timeoutSeq       uint64

	FileLock            sync.RWMutex
	errLock             sync.RWMutex
	zoneLock            sync.RWMutex
	latestFileNamesLock sync.RWMutex
	filesLock           sync.RWMutex
}

// newDeployment returns a new Deployment object.
func newDeployment(broadcaster broadcast.Broadcaster, gatewayName string) *Deployment {
	return &Deployment{
		broadcaster:       broadcaster,
		podStatuses:       make(map[string]error),
		gatewayName:       gatewayName,
		zoneSizeOverrides: make(map[string]*zoneSizeState),
	}
}

// GetGatewayName returns the name of the Gateway associated with this deployment.
func (d *Deployment) GetGatewayName() string {
	return d.gatewayName
}

// GetBroadcaster returns the deployment's broadcaster.
func (d *Deployment) GetBroadcaster() broadcast.Broadcaster {
	return d.broadcaster
}

func (d *Deployment) ensureBroadcaster(ctx context.Context) {
	d.FileLock.Lock()
	defer d.FileLock.Unlock()

	if d.broadcaster == nil {
		d.broadcaster = broadcast.NewDeploymentBroadcaster(ctx)
	}
}

// SetImageVersion sets the deployment's image version.
func (d *Deployment) SetImageVersion(imageVersion string) {
	d.FileLock.Lock()
	defer d.FileLock.Unlock()

	d.imageVersion = imageVersion
}

// SetLatestFileNames updates the list of file names reported by the agent via UpdateOverview.
// It uses its own lock so UpdateOverview RPCs are never blocked by FileLock during config pushes.
func (d *Deployment) SetLatestFileNames(fileNames []string) {
	d.latestFileNamesLock.Lock()
	defer d.latestFileNamesLock.Unlock()

	d.latestFileNames = slices.Clone(fileNames)
}

// GetLatestFileNames returns the latest list of file names reported by the agent.
func (d *Deployment) GetLatestFileNames() []string {
	d.latestFileNamesLock.RLock()
	defer d.latestFileNamesLock.RUnlock()

	return slices.Clone(d.latestFileNames)
}

// SetLatestConfigError sets the latest config apply error for the deployment.
func (d *Deployment) SetLatestConfigError(err error) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	d.latestConfigError = err
}

// SetLatestUpstreamError sets the latest upstream update error for the deployment.
func (d *Deployment) SetLatestUpstreamError(err error) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	d.latestUpstreamError = err
}

// GetLatestConfigError gets the latest config apply error for the deployment.
func (d *Deployment) GetLatestConfigError() error {
	d.errLock.RLock()
	defer d.errLock.RUnlock()

	return d.latestConfigError
}

// GetLatestUpstreamError gets the latest upstream update error for the deployment.
func (d *Deployment) GetLatestUpstreamError() error {
	d.errLock.RLock()
	defer d.errLock.RUnlock()

	return d.getLatestUpstreamError()
}

// getLatestUpstreamError combines the last desired update result and current
// pod-specific replay/API failures. Caller holds errLock.
func (d *Deployment) getLatestUpstreamError() error {
	errs := make([]error, 0, len(d.podUpstreamErrors)+1)
	if d.latestUpstreamError != nil {
		errs = append(errs, d.latestUpstreamError)
	}
	for _, err := range d.podUpstreamErrors {
		if err != nil && !errors.Is(d.latestUpstreamError, err) {
			errs = append(errs, err)
		}
	}
	if len(errs) == 1 {
		return errs[0]
	}
	return errors.Join(errs...)
}

// beginUpstreamUpdate starts a new desired update, superseding previous
// pod-specific replay results. Failed prior updates force a resend even
// when the desired actions equal the cached actions.
func (d *Deployment) beginUpstreamUpdate() bool {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	retry := d.getLatestUpstreamError() != nil
	d.latestUpstreamError = nil
	clear(d.podUpstreamErrors)
	return retry
}

// RecordConfigApplyResult returns the current configuration error, and records configVersion as
// applied only if there is none. Call it after sending a config; a version that is not recorded
// is resent the next time it is seen.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) RecordConfigApplyResult(configVersion string) error {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	err := d.getConfigurationStatus()
	if err == nil {
		d.appliedConfigVersion = configVersion
		d.updateConfigFileHash()
	} else {
		d.appliedConfigVersion = ""
	}

	return err
}

// InvalidateAppliedConfigVersion clears the applied configuration version so the current desired
// configuration is resent on the next update. Call it when a Pod fails to apply a configuration
// that was previously recorded as applied, for example when a reconnecting Pod fails its initial
// config apply after another Pod already applied the same version.
func (d *Deployment) InvalidateAppliedConfigVersion() {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	d.appliedConfigVersion = ""
}

// RecordPodPushTimeout records a config push timeout error for a pod and invalidates the applied
// configuration version so the error is preserved even after the timed-out pod disconnects.
func (d *Deployment) RecordPodPushTimeout(pod string, err error) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	d.recordPodPushTimeout(pod, err)
}

// recordPodPushTimeout assumes errLock is held.
func (d *Deployment) recordPodPushTimeout(pod string, err error) {
	if d.timedOutPods == nil {
		d.timedOutPods = make(map[string]error)
	}
	d.timeoutSeq++
	d.timedOutPods[pod] = err
	d.lastTimeoutErr = err
	d.appliedConfigVersion = ""
}

// recordConfigPushTimeout records the failed push and publishes its aggregate
// status while holding errLock, preventing a reconnect from reordering the updates.
// The publish callback must not call back into Deployment.
func (d *Deployment) recordConfigPushTimeout(pod string, err error, publish func(error)) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	d.podStatuses[pod] = err
	d.recordPodPushTimeout(pod, err)
	d.latestConfigError = d.getConfigurationStatus()
	publish(errors.Join(d.latestConfigError, d.getLatestUpstreamError()))
}

// recordUpstreamResponse records a Plus API response without changing config
// apply status or clearing a retained acknowledgment timeout.
func (d *Deployment) recordUpstreamResponse(pod string, err error) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	d.recordUpstreamError(pod, err)
}

// recordUpstreamError assumes errLock is held.
func (d *Deployment) recordUpstreamError(pod string, err error) {
	if err == nil {
		delete(d.podUpstreamErrors, pod)
		return
	}
	if d.podUpstreamErrors == nil {
		d.podUpstreamErrors = make(map[string]error)
	}
	d.podUpstreamErrors[pod] = err
}

func (d *Deployment) recordSubscriptionResponse(pod string, err error, clearTimeout bool) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	d.podStatuses[pod] = err
	if clearTimeout && err == nil {
		delete(d.timedOutPods, pod)
	}
}

// recordPodErrorStatus publishes while holding errLock. The publish callback must
// not call back into Deployment.
func (d *Deployment) recordPodErrorStatus(pod string, err error, publish func(error)) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	d.podStatuses[pod] = err
	publish(errors.Join(d.getConfigurationStatus(), d.getLatestUpstreamError()))
}

// finishInitialConfig applies and publishes the pod result atomically with retry
// reconciliation so a healthy reconnect cannot cancel another pod's timeout.
// The callbacks must not call back into Deployment.
func (d *Deployment) finishInitialConfig(
	pod string,
	applyErr, upstreamErr, deferredReplayErr error,
	publish, reconcile func(error),
) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	// Initial config replays cached actions, not a failed desired upstream update.
	if applyErr == nil && upstreamErr == nil && deferredReplayErr == nil && d.latestUpstreamError == nil {
		delete(d.timedOutPods, pod)
	}
	d.podStatuses[pod] = applyErr
	d.recordUpstreamError(pod, upstreamErr)
	if deferredReplayErr != nil {
		// The configuration request completed, but cached upstream replay
		// did not. Keep that failure in the existing upstream retry state,
		// not the per-pod config status or missing-ack timeout map.
		d.latestUpstreamError = errors.Join(d.latestUpstreamError, deferredReplayErr)
	}
	d.latestConfigError = d.getConfigurationStatus()

	if applyErr != nil {
		d.appliedConfigVersion = ""
	}

	// A successful reconnect cannot publish a healthy Gateway while another
	// pod's desired upstream update or deferred replay remains incomplete.
	upstreamStatus := d.getLatestUpstreamError()
	combinedErr := errors.Join(d.latestConfigError, upstreamStatus)
	publish(combinedErr)
	if deferredReplayErr != nil {
		reconcile(combinedErr)
		return
	}
	if applyErr != nil {
		reconcile(applyErr)
	} else if d.latestConfigError == nil && d.latestUpstreamError == nil {
		reconcile(nil)
	}
}

// ClearPodPushTimeout clears any recorded config push timeout error for the given pod.
func (d *Deployment) ClearPodPushTimeout(pod string) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	delete(d.timedOutPods, pod)
}

// SendConfig broadcasts a configuration message to subscribed agents while preserving any
// prior timeout errors unless the broadcast is acknowledged with a clean configuration status.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) SendConfig(msg broadcast.NginxAgentMessage) bool {
	beforeTimeoutSeq := d.getTimeoutSeq()
	applied := d.GetBroadcaster().Send(msg)
	d.errLock.Lock()
	defer d.errLock.Unlock()

	if !applied {
		// The desired files changed without an acknowledged apply. A revert to the
		// last applied version must rebuild the overviews and resend those files.
		d.appliedConfigVersion = ""
	}
	// A clean acknowledged broadcast proves earlier timeouts no longer block
	// configuration delivery. Keep them in a single map until that happens.
	if applied && d.getCurrentPushStatus(d.podStatuses, beforeTimeoutSeq) == nil {
		clear(d.timedOutPods)
	}

	return applied
}

// SetPodErrorStatus sets the error status of a Pod in this Deployment if applying the config failed.
func (d *Deployment) SetPodErrorStatus(pod string, err error) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	d.podStatuses[pod] = err
}

// RemovePodStatus deletes a pod from the pod status map.
func (d *Deployment) RemovePodStatus(podName string) {
	d.errLock.Lock()
	defer d.errLock.Unlock()

	delete(d.podStatuses, podName)
	delete(d.podUpstreamErrors, podName)
}

// GetConfigurationStatus returns the current config status for this Deployment. It combines
// the most recent errors (if they exist) for all Pods in the Deployment into a single error.
func (d *Deployment) GetConfigurationStatus() error {
	d.errLock.RLock()
	defer d.errLock.RUnlock()

	return d.getConfigurationStatus()
}

// getConfigurationStatus returns the combined Pod config errors.
func (d *Deployment) getConfigurationStatus() error {
	errs := make([]error, 0, len(d.podStatuses)+len(d.timedOutPods))
	for _, err := range d.podStatuses {
		if err != nil {
			errs = append(errs, err)
		}
	}
	for _, err := range d.timedOutPods {
		if err != nil && !slices.Contains(errs, err) {
			errs = append(errs, err)
		}
	}

	if len(errs) == 1 {
		return errs[0]
	}

	return errors.Join(errs...)
}

// getTimeoutSeq returns the monotonic push-timeout sequence number.
func (d *Deployment) getTimeoutSeq() uint64 {
	d.errLock.RLock()
	defer d.errLock.RUnlock()

	return d.timeoutSeq
}

// getAPIRequestStatus returns errors from Plus API responses plus any timeout recorded
// since beforeTimeoutSeq, ignoring retained config push timeouts from earlier broadcasts.
func (d *Deployment) getAPIRequestStatus(beforeTimeoutSeq uint64) error {
	d.errLock.RLock()
	defer d.errLock.RUnlock()

	return d.getCurrentPushStatus(d.podUpstreamErrors, beforeTimeoutSeq)
}

// getCurrentPushStatus describes the current broadcast, excluding earlier retained
// timeouts. Caller holds errLock.
func (d *Deployment) getCurrentPushStatus(podErrors map[string]error, beforeTimeoutSeq uint64) error {
	errs := make([]error, 0, len(podErrors)+1)
	for _, err := range podErrors {
		if err != nil {
			errs = append(errs, err)
		}
	}
	if d.timeoutSeq != beforeTimeoutSeq && d.lastTimeoutErr != nil && !slices.Contains(errs, d.lastTimeoutErr) {
		errs = append(errs, d.lastTimeoutErr)
	}

	if len(errs) == 1 {
		return errs[0]
	}

	return errors.Join(errs...)
}

// GetZoneSizeOverrides returns a copy of the current zone size overrides for this Deployment,
// keyed by upstream name, with values in bytes.
func (d *Deployment) GetZoneSizeOverrides() map[string]int64 {
	d.zoneLock.RLock()
	defer d.zoneLock.RUnlock()

	overrides := make(map[string]int64, len(d.zoneSizeOverrides))
	for name, state := range d.zoneSizeOverrides {
		overrides[name] = state.sizeBytes
	}

	return overrides
}

// SetZoneSizeOverride records the current effective zone size, in bytes, for the given upstream
// name, along with the endpoint count that justifies it.
func (d *Deployment) SetZoneSizeOverride(upstreamName string, size int64, endpointCount int) {
	d.zoneLock.Lock()
	defer d.zoneLock.Unlock()

	if d.zoneSizeOverrides == nil {
		d.zoneSizeOverrides = make(map[string]*zoneSizeState)
	}

	d.zoneSizeOverrides[upstreamName] = &zoneSizeState{
		sizeBytes:     size,
		endpointCount: endpointCount,
	}
}

// PruneZoneSizeOverrides removes any zone size overrides for upstreams that are not present in
// validUpstreamNames.
func (d *Deployment) PruneZoneSizeOverrides(validUpstreamNames map[string]struct{}) {
	d.zoneLock.Lock()
	defer d.zoneLock.Unlock()

	for name := range d.zoneSizeOverrides {
		if _, ok := validUpstreamNames[name]; !ok {
			delete(d.zoneSizeOverrides, name)
		}
	}
}

// ZoneSizeShrinker is a function type used to determine the next size for an upstream's zone,
// given its current size. It returns the next size and a boolean indicating whether shrinking is possible.
type ZoneSizeShrinker func(currentSize int64) (next int64, ok bool)

// ZoneSizeShrink describes a single upstream whose zone size was just shrunk by
// ShrinkEligibleZoneSizes.
type ZoneSizeShrink struct {
	// UpstreamName is the name of the upstream whose zone was shrunk.
	UpstreamName string
	// OldSizeBytes is the zone size, in bytes, before this shrink.
	OldSizeBytes int64
	// NewSizeBytes is the zone size, in bytes, after this shrink.
	NewSizeBytes int64
}

// ShrinkEligibleZoneSizes checks every upstream this Deployment currently has a zone size override
// for against its current endpoint count, and shrinks any whose endpoint count has remained at or
// below zoneSizeShrinkThresholdFraction of the count that justified its current size for at least
// zoneSizeShrinkCooldown.
// Returns one ZoneSizeShrink per upstream that was actually shrunk.
func (d *Deployment) ShrinkEligibleZoneSizes(
	now time.Time,
	currentEndpoints map[string]int,
	eligibleZones map[string]struct{},
	shrink ZoneSizeShrinker,
) []ZoneSizeShrink {
	d.zoneLock.Lock()
	defer d.zoneLock.Unlock()

	var shrunk []ZoneSizeShrink

	for name, state := range d.zoneSizeOverrides {
		endpoints, ok := currentEndpoints[name]
		if !ok {
			continue
		}

		if _, ok := eligibleZones[name]; !ok {
			continue
		}

		if oldSize, newSize, ok := evaluateZoneShrink(state, now, endpoints, shrink); ok {
			shrunk = append(shrunk, ZoneSizeShrink{
				UpstreamName: name,
				OldSizeBytes: oldSize,
				NewSizeBytes: newSize,
			})
		}
	}

	return shrunk
}

// evaluateZoneShrink checks a single upstream's zoneSizeState against its current endpoint
// count, advancing (or clearing) its cooldown tracking and shrinking it in place if eligible.
// Returns the size before and after, and whether a shrink actually happened.
func evaluateZoneShrink(
	state *zoneSizeState,
	now time.Time,
	endpoints int,
	shrink ZoneSizeShrinker,
) (oldSize, newSize int64, shrunk bool) {
	// If not below the shrink threshold, clear any pending shrink and exit early.
	if endpoints > shrinkThreshold(state.endpointCount) {
		state.clearPending()
		return 0, 0, false
	}

	// If not currently pending, start the pending timer and exit early.
	pendingSince, pending := state.pendingSince()
	if !pending {
		state.setPending(now)
		return 0, 0, false
	}

	// If already pending, check if the cooldown has elapsed.
	if now.Sub(pendingSince) < zoneSizeShrinkCooldown {
		return 0, 0, false
	}

	// Attempt to shrink the zone now that the cooldown has elapsed.
	next, canShrink := shrink(state.sizeBytes)
	if !canShrink {
		state.clearPending()
		return 0, 0, false
	}

	oldSize = state.sizeBytes
	state.sizeBytes = next

	state.endpointCount = max(1, state.endpointCount/2)

	// Re-check eligibility against the newly halved threshold immediately
	// and re-arm the pending timer if still eligible.
	if endpoints <= shrinkThreshold(state.endpointCount) {
		state.setPending(now)
	} else {
		state.clearPending()
	}

	return oldSize, next, true
}

// HasPendingZoneShrink reports whether any upstream's zone size is currently eligible to shrink.
func (d *Deployment) HasPendingZoneShrink(now time.Time) bool {
	d.zoneLock.RLock()
	defer d.zoneLock.RUnlock()

	for _, state := range d.zoneSizeOverrides {
		if pendingSince, pending := state.pendingSince(); pending && now.Sub(pendingSince) >= zoneSizeShrinkCooldown {
			return true
		}
	}

	return false
}

/*
The following functions for the Deployment object are UNLOCKED, meaning that they are unsafe.
Callers of these functions MUST ensure the FileLock is set before calling.

These functions are called as part of the ConfigApply or APIRequest processes. These entire processes
are locked by the caller, hence why the functions themselves do not set the locks.
*/

// GetFileOverviews returns the current list of fileOverviews and configVersion for the deployment.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) GetFileOverviews() ([]*pb.File, string) {
	return d.fileOverviews, d.configVersion
}

// GetNGINXPlusActions returns the current NGINX Plus API Actions for the deployment.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) GetNGINXPlusActions() []*pb.NGINXPlusAction {
	return slices.Clone(d.nginxPlusActions)
}

// GetFile gets the requested file for the deployment and returns its contents.
// It is synchronized by filesLock and safe to call concurrently without holding FileLock.
func (d *Deployment) GetFile(name, hash string) ([]byte, string, bool) {
	d.filesLock.RLock()
	defer d.filesLock.RUnlock()

	for _, files := range [][]File{d.configApplyFiles, d.contentUpdateFiles} {
		for _, file := range files {
			if name == file.Meta.GetName() {
				if hash == file.Meta.GetHash() {
					return file.Contents, file.Meta.GetHash(), true
				}
				return nil, file.Meta.GetHash(), false
			}
		}
	}

	return nil, "", false
}

// SetFiles updates the nginx files and fileOverviews for the deployment and returns the message to send.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) SetFiles(
	configApplyFiles, contentUpdateFiles []File,
	volumeMounts []v1.VolumeMount,
	mountedFileNames []string,
) *broadcast.NginxAgentMessage {
	d.filesLock.Lock()
	d.configApplyFiles = configApplyFiles
	d.contentUpdateFiles = contentUpdateFiles
	d.filesLock.Unlock()
	d.volumeMounts = volumeMounts
	d.mountedFileNames = mountedFileNames

	return d.rebuildFileOverviews()
}

// SetNGINXPlusActions updates the deployment's latest NGINX Plus Actions to perform if using NGINX Plus.
// Used by a Subscriber when it first connects.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) SetNGINXPlusActions(actions []*pb.NGINXPlusAction) {
	d.nginxPlusActions = actions
}

// UpdateWAFBundle replaces or inserts a WAF bundle file in the deployment's file list.
// It finds an existing file by its full path and replaces its contents and metadata,
// or appends a new file entry if the bundle does not yet exist.
// Returns a broadcast message if the config version changed (i.e. the bundle contents differ
// from what was previously stored), or nil if nothing changed.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) UpdateWAFBundle(bundlePath string, data []byte) *broadcast.NginxAgentMessage {
	newHash := filesHelper.GenerateHash(data)
	newMeta := &pb.FileMeta{
		Name:        bundlePath,
		Hash:        newHash,
		Permissions: fileMode,
		Size:        int64(len(data)),
	}

	d.filesLock.Lock()
	found := false
	for i, f := range d.configApplyFiles {
		if f.Meta.GetName() == bundlePath {
			d.configApplyFiles[i] = File{
				Meta:     newMeta,
				Contents: data,
			}
			found = true
			break
		}
	}

	if !found {
		d.configApplyFiles = append(d.configApplyFiles, File{
			Meta:     newMeta,
			Contents: data,
		})
	}
	d.filesLock.Unlock()

	return d.rebuildFileOverviews()
}

// RemoveWAFBundle removes a WAF bundle file from the deployment's file list.
// Returns a broadcast message if the config version changed, or nil if the bundle
// was not found or nothing changed.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) RemoveWAFBundle(bundlePath string) *broadcast.NginxAgentMessage {
	d.filesLock.Lock()
	found := false
	for i, f := range d.configApplyFiles {
		if f.Meta.GetName() == bundlePath {
			d.configApplyFiles = append(d.configApplyFiles[:i], d.configApplyFiles[i+1:]...)
			found = true
			break
		}
	}
	d.filesLock.Unlock()
	if found {
		return d.rebuildFileOverviews()
	}
	return nil
}

// rebuildFileOverviews regenerates the file overviews and config version from the current
// file list. Returns a broadcast message if the config version changed.
// If the hash of the config files hasn't changed, a ContentUpdateRequest will be sent.
// This informs the agent that only the contents of certain files have changed.
// Otherwise a ConfigApplyRequest will be sent.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) rebuildFileOverviews() *broadcast.NginxAgentMessage {
	fileOverviews := make([]*pb.File, 0, len(d.configApplyFiles)+len(d.contentUpdateFiles))
	for _, f := range d.configApplyFiles {
		fileOverviews = append(fileOverviews, &pb.File{FileMeta: f.Meta})
	}

	for _, f := range d.contentUpdateFiles {
		fileOverviews = append(fileOverviews, &pb.File{FileMeta: f.Meta})
	}

	// Add unmanaged files so agent doesn't touch them.
	unmanagedFiles := d.buildUnmanagedFiles()
	fileOverviews = append(fileOverviews, unmanagedFiles...)

	newConfigVersion := filesHelper.GenerateConfigVersion(fileOverviews)

	d.errLock.RLock()
	appliedConfigVersion := d.appliedConfigVersion
	d.errLock.RUnlock()

	if appliedConfigVersion == newConfigVersion {
		// files have not changed since the last successful apply, nothing to send
		return nil
	}

	newConfigFileHash := filesHelper.GenerateConfigVersion(d.buildConfigFileOverviews(unmanagedFiles))

	d.configVersion = newConfigVersion
	d.fileOverviews = fileOverviews
	d.pendingConfigFileHash = newConfigFileHash

	// If config files haven't changed and we have a previous config file hash,
	// use ContentUpdateRequest to avoid a reload.
	if appliedConfigVersion != "" && d.configFileHash != "" &&
		d.configFileHash == newConfigFileHash {
		return &broadcast.NginxAgentMessage{
			Type:          broadcast.ContentUpdateRequest,
			FileOverviews: fileOverviews,
			ConfigVersion: d.configVersion,
		}
	}

	return &broadcast.NginxAgentMessage{
		Type:          broadcast.ConfigApplyRequest,
		FileOverviews: fileOverviews,
		ConfigVersion: d.configVersion,
	}
}

// updateConfigFileHash recalculates and stores the config file hash from the current file overviews.
// Should be called after a successful apply to record what config files were last applied.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) updateConfigFileHash() {
	if d.pendingConfigFileHash != "" {
		d.configFileHash = d.pendingConfigFileHash
		return
	}
	d.configFileHash = filesHelper.GenerateConfigVersion(d.buildConfigFileOverviews(d.buildUnmanagedFiles()))
}

// buildConfigFileOverviews builds the list of config file overviews including unmanaged files.
// Passing the unmanagedFiles snapshot computed in rebuildFileOverviews ensures the hash matches
// the exact file set sent to agents even when UpdateOverview updates latestFileNames concurrently.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) buildConfigFileOverviews(unmanagedFiles []*pb.File) []*pb.File {
	configFileOverviews := make([]*pb.File, 0, len(d.configApplyFiles)+len(unmanagedFiles))
	for _, f := range d.configApplyFiles {
		configFileOverviews = append(configFileOverviews, &pb.File{FileMeta: f.Meta})
	}

	configFileOverviews = append(configFileOverviews, unmanagedFiles...)

	return configFileOverviews
}

// buildUnmanagedFiles builds the list of unmanaged files from volume mounts and static ignore files.
// The deployment FileLock MUST already be locked before calling this function.
func (d *Deployment) buildUnmanagedFiles() []*pb.File {
	fileIgnoreSet := make(map[string]struct{})
	latestFileNames := d.GetLatestFileNames()

	for _, f := range d.mountedFileNames {
		fileIgnoreSet[f] = struct{}{}
	}

	for _, vm := range d.volumeMounts {
		for _, f := range latestFileNames {
			if strings.HasPrefix(f, vm.MountPath) {
				fileIgnoreSet[f] = struct{}{}
			}
		}
	}

	for _, f := range ignoreFiles {
		fileIgnoreSet[f] = struct{}{}
	}

	unmanagedFiles := make([]*pb.File, 0, len(fileIgnoreSet))
	for f := range fileIgnoreSet {
		unmanagedFiles = append(unmanagedFiles, &pb.File{
			FileMeta: &pb.FileMeta{
				Name:        f,
				Permissions: fileMode,
			},
			Unmanaged: true,
		})
	}

	return unmanagedFiles
}

//go:generate go tool moq -skip-ensure -pkg agentfakes -out agentfakes/fake_deployment_storer.go . DeploymentStorer

// DeploymentStorer is an interface to store Deployments.
type DeploymentStorer interface {
	Get(types.NamespacedName) *Deployment
	LoadOrStore(context.Context, types.NamespacedName, string) *Deployment
	Remove(types.NamespacedName)
}

// DeploymentStore holds a map of all Deployments.
type DeploymentStore struct {
	connTracker agentgrpc.ConnectionsTracker
	deployments sync.Map
}

// NewDeploymentStore returns a new instance of a DeploymentStore.
func NewDeploymentStore(connTracker agentgrpc.ConnectionsTracker) *DeploymentStore {
	return &DeploymentStore{
		connTracker: connTracker,
	}
}

// Get returns the desired deployment from the store.
func (d *DeploymentStore) Get(nsName types.NamespacedName) *Deployment {
	val, ok := d.deployments.Load(nsName)
	if !ok {
		return nil
	}

	deployment, ok := val.(*Deployment)
	if !ok {
		panic(fmt.Sprintf("expected Deployment, got type %T", val))
	}

	return deployment
}

// LoadOrStore returns the existing value for the key if present.
// Otherwise, it stores and returns the given value.
func (d *DeploymentStore) LoadOrStore(
	ctx context.Context,
	nsName types.NamespacedName,
	gatewayName string,
) *Deployment {
	deployment := newDeployment(nil, gatewayName)
	actual, _ := d.deployments.LoadOrStore(nsName, deployment)

	storedDeployment, ok := actual.(*Deployment)
	if !ok {
		panic(fmt.Sprintf("expected Deployment, got type %T", actual))
	}
	storedDeployment.ensureBroadcaster(ctx)
	return storedDeployment
}

// StoreWithBroadcaster creates a new Deployment with the supplied broadcaster and stores it.
// Used in unit tests to provide a mock broadcaster.
func (d *DeploymentStore) StoreWithBroadcaster(
	nsName types.NamespacedName,
	broadcaster broadcast.Broadcaster,
	gatewayName string,
) *Deployment {
	deployment := newDeployment(broadcaster, gatewayName)
	d.deployments.Store(nsName, deployment)

	return deployment
}

// Remove the deployment from the store.
func (d *DeploymentStore) Remove(nsName types.NamespacedName) {
	d.deployments.Delete(nsName)
}

// Range calls f sequentially for each Deployment currently in the store.
func (d *DeploymentStore) Range(f func(types.NamespacedName, *Deployment) bool) {
	d.deployments.Range(func(key, value any) bool {
		nsName, ok := key.(types.NamespacedName)
		if !ok {
			return false
		}

		deployment, ok := value.(*Deployment)
		if !ok {
			return false
		}

		return f(nsName, deployment)
	})
}
