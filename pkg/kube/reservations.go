package kube

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

const (
	reservationCleanInterval = 2 * time.Minute
	drainTimeoutSeconds      = 30 * 60 // 30 minutes: force-delete CQ if drain exceeds this
)

// Labels the plugin puts on the Kueue/HardwareProfile objects it manages.
const (
	labelPrefix     = "gpubooking.openshift.io/"
	labelUntil      = labelPrefix + "until"       // booking end, unix seconds
	labelNamespace  = labelPrefix + "namespace"   // namespace a ClusterQueue reserves quota for
	labelDraining   = labelPrefix + "draining"    // "true" once HoldAndDrain is set
	labelDrainStart = labelPrefix + "drain-start" // drain start, unix seconds
	labelOwner      = labelPrefix + "owner"       // optional namespace owner display name

	// ponytail: objects created by earlier releases carry this prefix. Active
	// ones are relabeled on the next sync (server-side apply drops the old keys);
	// stale ones are still found by k8sListWithLabel and labelValue. Remove after
	// a release or two, once upgraded clusters have cleaned up.
	legacyLabelPrefix = "rhai-tmm.dev/"
)

// labelValue returns the value of a plugin label, falling back to its legacy key.
func labelValue(labels map[string]string, key string) string {
	if v, ok := labels[key]; ok {
		return v
	}
	return labels[legacyLabelPrefix+strings.TrimPrefix(key, labelPrefix)]
}

// sanitizeK8sName converts a username (e.g. "Alice.Smith@example.com") into a
// valid namespace name fragment (DNS-1123 label: lowercase letters, digits and
// dashes) by stripping the @domain suffix and replacing other characters.
func sanitizeK8sName(name string) string {
	name = strings.ToLower(name)
	if idx := strings.Index(name, "@"); idx >= 0 {
		name = name[:idx]
	}
	var b strings.Builder
	for _, c := range name {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			b.WriteRune(c)
		} else {
			b.WriteRune('-')
		}
	}
	result := strings.Trim(b.String(), "-")
	if len(result) > 63 {
		result = strings.Trim(result[:63], "-")
	}
	return result
}

var ReservationSyncEnabled = true

// syncState tracks coalesced sync requests:
//
//	0 = idle, 1 = running, 2 = running + re-run requested
var syncState int32

// TriggerSyncReservations requests a reservation sync without blocking the caller.
// Multiple rapid calls are coalesced — at most one goroutine runs at a time, but
// if a new trigger arrives while running, a follow-up sync is guaranteed.
func TriggerSyncReservations() {
	if !ReservationSyncEnabled || k8sHost == "" || k8sToken == "" {
		return
	}
	for {
		state := atomic.LoadInt32(&syncState)
		switch state {
		case 0: // idle → start running
			if atomic.CompareAndSwapInt32(&syncState, 0, 1) {
				go func() {
					for {
						SyncReservations()
						// Try to go idle; if re-run was requested (state==2), loop again
						if atomic.CompareAndSwapInt32(&syncState, 1, 0) {
							return
						}
						// state was 2 (re-run requested), reset to 1 and loop
						atomic.StoreInt32(&syncState, 1)
					}
				}()
				return
			}
		case 1: // running → request re-run
			if atomic.CompareAndSwapInt32(&syncState, 1, 2) {
				return
			}
		case 2: // re-run already requested, nothing to do
			return
		}
	}
}

// userReservation is the quota reserved for one namespace right now: the sum
// of the active user bookings of its owner and the system bookings that
// target it. Its ClusterQueue is named after the namespace.
type userReservation struct {
	Namespace string
	Resources map[string]int
	CPU       int
	Memory    int
	Until     int64
}

// bookingNamespace returns the namespace a booking applies to: the owner's
// user namespace for user bookings, the owner itself (the target namespace)
// for system bookings.
func bookingNamespace(owner string, isSystem bool) string {
	if isSystem {
		return owner
	}
	return UserNamespace(owner)
}

func InitReservationSync() {
	if k8sHost == "" || k8sToken == "" {
		slog.Info("reservation sync: not running in-cluster, disabling")
		return
	}
	slog.Info("reservation sync: enabled", "cleaner_interval", "2m")
	go reservationCleanerLoop()
}

func reservationCleanerLoop() {
	time.Sleep(10 * time.Second)
	for {
		// The cleaner trusts the sync to have refreshed the `until` labels of
		// extended or re-booked reservations; without a completed sync it could
		// drain a reservation that is still active.
		if ReservationSyncEnabled && SyncReservations() {
			if err := cleanExpiredReservations(); err != nil {
				slog.Error("reservation cleaner error", "error", err)
			}
		}
		time.Sleep(reservationCleanInterval)
	}
}

// syncMu serializes the reservation sync and the expiry cleaner: the cleaner
// loop and booking-triggered syncs run on different goroutines, and an older
// snapshot of the bookings must not drain a queue another sync just applied.
var syncMu sync.Mutex

// SyncReservations reconciles Kueue objects with the active bookings. It
// returns false when it could not read the bookings or the plugin's queues.
func SyncReservations() bool {
	if k8sHost == "" || k8sToken == "" || !ReservationSyncEnabled {
		return false
	}
	syncMu.Lock()
	defer syncMu.Unlock()

	reservations, err := getActiveReservations()
	if err != nil {
		slog.Error("reservation sync failed", "error", err)
		return false
	}

	if ManageBaseline {
		if err := ensureBaseline(); err != nil {
			slog.Error("reservation sync: failed to ensure Kueue baseline", "error", err)
		}
	}

	queues, err := listManagedClusterQueues()
	if err != nil {
		slog.Error("reservation sync: failed to list ClusterQueues", "error", err)
		return false
	}
	// Plugin ClusterQueues not named after their namespace: the
	// "system-<ns>" queues of earlier releases.
	oldQueues := map[string][]k8sResourceItem{}
	managed := map[string]bool{}
	for _, item := range queues {
		managed[item.Name] = true
		if ns := namespaceForCQ(item.Name, item.Labels); item.Name != ns {
			oldQueues[ns] = append(oldQueues[ns], item)
		}
	}

	booked := map[string]bool{}
	var holding []userReservation // reservations whose quota a ClusterQueue holds
	for _, res := range reservations {
		booked[res.Namespace] = true
		if old := oldQueues[res.Namespace]; len(old) > 0 {
			// Kueue finds an admitted workload's ClusterQueue through its
			// LocalQueue, so the old queue only drains while the namespace's
			// `reserved` LocalQueue still points at it. The new queue and
			// LocalQueue are created on a later sync, once the old queue is gone.
			for _, item := range old {
				retireClusterQueue(item, res.Namespace, false)
			}
			holding = append(holding, res)
			continue
		}
		if err := applyUserReservation(res); err != nil {
			slog.Error("reservation sync: failed to apply reservation", "namespace", res.Namespace, "error", err)
			// The quota stays held when the namespace's queue already exists
			// (transient failure); it is only released when nothing holds it.
			if managed[res.Namespace] {
				holding = append(holding, res)
			}
			continue
		}
		holding = append(holding, res)
	}

	removeStaleReservations(queues, booked)

	if err := applyCohortRemaining(holding); err != nil {
		slog.Error("reservation sync: failed to update cohort", "error", err)
	}

	if len(reservations) > 0 {
		slog.Info("reservation sync: applied reservations", "count", len(holding), "active", len(reservations))
	}
	return true
}

// listManagedClusterQueues lists the plugin's ClusterQueues, including
// draining ones that may have lost their until label.
func listManagedClusterQueues() ([]k8sResourceItem, error) {
	const path = "/apis/kueue.x-k8s.io/v1beta1/clusterqueues"
	items, err := k8sListWithLabel(path, labelUntil)
	if err != nil {
		return nil, fmt.Errorf("listing labeled ClusterQueues: %w", err)
	}
	draining, err := k8sListWithLabel(path, labelDraining)
	if err != nil {
		return nil, fmt.Errorf("listing draining ClusterQueues: %w", err)
	}
	seen := map[string]bool{}
	for _, item := range items {
		seen[item.Name] = true
	}
	for _, item := range draining {
		if !seen[item.Name] {
			items = append(items, item)
		}
	}
	return items, nil
}

// retireClusterQueue drains a ClusterQueue and deletes it once nothing is
// admitted on it. Kueue finds an admitted workload's ClusterQueue through its
// LocalQueue, so the namespace's `reserved` LocalQueue keeps pointing at the
// queue until then: that is what lets HoldAndDrain evict the workloads (they
// re-queue and wait as pending). Used for expired or cancelled reservations
// and for the "system-<ns>" queues of earlier releases. With
// cleanupNamespace, the namespace's LocalQueue and HardwareProfiles are
// deleted with the queue (namespace no longer booked). Returns true once the
// queue is deleted.
func retireClusterQueue(item k8sResourceItem, ns string, cleanupNamespace bool) bool {
	if labelValue(item.Labels, labelDraining) != "true" {
		// Hardware profiles go now so the dashboard stops offering the
		// reservation; the LocalQueue stays for the drain.
		drainClusterQueue(item.Name, ns, cleanupNamespace)
		return false
	}
	// Evicted workloads stay pending on this queue while the LocalQueue points
	// at it, so only admitted/reserving workloads hold the deletion back.
	running, _, err := clusterQueueWorkloads(item.Name)
	if err != nil {
		slog.Error("reservation drain: cannot read ClusterQueue workloads", "clusterqueue", item.Name, "error", err)
		return false
	}
	if running > 0 {
		if !drainTimedOut(item) {
			slog.Info("reservation drain: waiting for workloads to drain", "clusterqueue", item.Name, "namespace", ns, "admitted_or_reserving_workloads", running)
			return false
		}
		// Kueue keeps a ClusterQueue with admitted workloads in Terminating
		// until they finish.
		slog.Warn("reservation drain: ClusterQueue still has workloads after the drain timeout; it stays until they finish or are removed, and a new reservation for the namespace waits for it",
			"clusterqueue", item.Name, "namespace", ns, "admitted_or_reserving_workloads", running)
	}
	if err := k8sDeletePath("/apis/kueue.x-k8s.io/v1beta1/clusterqueues/" + item.Name); err != nil {
		slog.Error("reservation drain: failed to delete ClusterQueue", "clusterqueue", item.Name, "error", err)
		return false
	}
	if running == 0 {
		slog.Info("reservation drain: deleted drained ClusterQueue", "clusterqueue", item.Name, "namespace", ns)
	}
	if cleanupNamespace {
		deleteNamespaceReservationObjects(ns)
	}
	return true
}

func getActiveReservations() ([]userReservation, error) {
	return getActiveReservationsAt(time.Now().UTC())
}

func getActiveReservationsAt(now time.Time) ([]userReservation, error) {
	db := database.DB()
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	tomorrow := now.AddDate(0, 0, 1).Format("2006-01-02")

	rows, err := db.Query(
		`SELECT user, resource, slot_index, date, start_hour, end_hour, utc_offset, booking_type
		 FROM bookings WHERE date BETWEEN ? AND ? AND source = ?`,
		yesterday, tomorrow, database.SourceReserved,
	)
	if err != nil {
		return nil, fmt.Errorf("querying reservations: %w", err)
	}
	defer rows.Close()

	// One reservation per target namespace: user and system bookings that
	// apply to the same namespace share its ClusterQueue and LocalQueue.
	userMap := map[string]map[string]map[int]bool{}
	userMaxUtcEnd := map[string]time.Time{}
	for rows.Next() {
		var user, resource, date string
		var slotIndex, startHour, endHour int
		var utcOffset float64
		var bookingType string
		if err := rows.Scan(&user, &resource, &slotIndex, &date, &startHour, &endHour, &utcOffset, &bookingType); err != nil {
			continue
		}
		if !database.IsGPUResource(resource) {
			continue
		}

		base, err := time.Parse("2006-01-02", date)
		if err != nil {
			continue
		}
		utcStart := base.Add(time.Duration((float64(startHour) - utcOffset) * float64(time.Hour)))
		utcEnd := base.Add(time.Duration((float64(endHour) - utcOffset) * float64(time.Hour)))

		if now.Before(utcStart) || !now.Before(utcEnd) {
			continue
		}

		key := bookingNamespace(user, bookingType == database.BookingTypeSystem)
		if _, ok := userMap[key]; !ok {
			userMap[key] = map[string]map[int]bool{}
		}
		if _, ok := userMap[key][resource]; !ok {
			userMap[key][resource] = map[int]bool{}
		}
		userMap[key][resource][slotIndex] = true

		if utcEnd.After(userMaxUtcEnd[key]) {
			userMaxUtcEnd[key] = utcEnd
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating reservation rows: %w", err)
	}

	var reservations []userReservation
	for key, resourceSlots := range userMap {
		resources := map[string]int{}
		cfg := database.GetGPUConfig()
		for _, spec := range cfg.Resources {
			resources[spec.Type] = 0
		}
		for resource, slots := range resourceSlots {
			resources[resource] = len(slots)
		}

		until := userMaxUtcEnd[key]

		res := userReservation{
			Namespace: key,
			Resources: resources,
			Until:     until.Unix(),
		}
		for gpuRes, count := range resources {
			spec, ok := database.GPUSpecByType(gpuRes)
			if !ok {
				continue
			}
			cfg := database.GetGPUConfig()
			share := float64(count) * spec.Share
			cpu := int(math.Ceil(share * float64(cfg.TotalCPU)))
			if cpu < 2 {
				cpu = 2
			}
			mem := int(math.Ceil(share * float64(cfg.TotalMemory)))
			if mem < 8 {
				mem = 8
			}
			res.CPU += cpu
			res.Memory += mem
		}
		reservations = append(reservations, res)
	}

	return reservations, nil
}

func normalizedResourceID(resource string) string {
	parts := strings.Split(resource, "/")
	short := parts[len(parts)-1]

	// For MIG types like "mig-3g.71gb", simplify to "mig-71gb"
	if strings.HasPrefix(short, "mig-") {
		if dotIdx := strings.LastIndex(short, "."); dotIdx >= 0 {
			short = "mig-" + short[dotIdx+1:]
		}
	}

	return short
}

func applyUserReservation(res userReservation) error {
	ns := res.Namespace
	cqName := res.Namespace
	untilStr := strconv.FormatInt(res.Until, 10)

	coveredResources := []string{"cpu", "memory"}
	quotaResources := []map[string]any{
		{"name": "cpu", "nominalQuota": strconv.Itoa(res.CPU)},
		{"name": "memory", "nominalQuota": fmt.Sprintf("%dGi", res.Memory)},
	}
	cfg := database.GetGPUConfig()
	for _, spec := range cfg.Resources {
		coveredResources = append(coveredResources, spec.Type)
		count := res.Resources[spec.Type]
		quotaResources = append(quotaResources, map[string]any{
			"name": spec.Type, "nominalQuota": strconv.Itoa(count),
		})
	}

	// ClusterQueues are named after their namespace: never take over a
	// ClusterQueue the plugin did not create.
	if foreign, err := UnmanagedClusterQueueExists(cqName); err != nil {
		return fmt.Errorf("checking ClusterQueue %s: %w", cqName, err)
	} else if foreign {
		return fmt.Errorf("ClusterQueue %s exists and is not managed by the plugin", cqName)
	}

	if NamespaceProvisioning {
		if err := provisionNamespace(ns); err != nil {
			slog.Error("reservation sync: failed to provision namespace", "namespace", ns, "error", err)
		}
	}

	// The ClusterQueue records its namespace so the drain/cleanup paths can
	// find the LocalQueue/HardwareProfiles to remove.
	cqLabels := map[string]string{
		labelUntil:     untilStr,
		labelNamespace: ns,
	}

	cq := map[string]any{
		"apiVersion": "kueue.x-k8s.io/v1beta1",
		"kind":       "ClusterQueue",
		"metadata": map[string]any{
			"name":   cqName,
			"labels": cqLabels,
		},
		"spec": map[string]any{
			"cohort": "unreserved",
			"namespaceSelector": map[string]any{
				"matchLabels": map[string]string{
					"kubernetes.io/metadata.name": ns,
				},
			},
			"preemption": map[string]any{
				"borrowWithinCohort": map[string]any{
					"policy": "Never",
				},
				"reclaimWithinCohort": "Any",
				"withinClusterQueue":  "Never",
			},
			"flavorFungibility": map[string]any{
				"whenCanBorrow":  "Borrow",
				"whenCanPreempt": "TryNextFlavor",
			},
			"queueingStrategy": "BestEffortFIFO",
			"stopPolicy":       "None",
			"resourceGroups": []map[string]any{
				{
					"coveredResources": coveredResources,
					"flavors": []map[string]any{
						{
							"name":      database.FlavorName(),
							"resources": quotaResources,
						},
					},
				},
			},
		},
	}
	if err := k8sApply("/apis/kueue.x-k8s.io/v1beta1/clusterqueues/"+cqName, cq); err != nil {
		return fmt.Errorf("applying ClusterQueue %s: %w", cqName, err)
	}

	lq := map[string]any{
		"apiVersion": "kueue.x-k8s.io/v1beta1",
		"kind":       "LocalQueue",
		"metadata": map[string]any{
			"name":      "reserved",
			"namespace": ns,
			"labels": map[string]string{
				labelUntil: untilStr,
			},
		},
		"spec": map[string]any{
			"clusterQueue": cqName,
		},
	}
	lqPath := fmt.Sprintf("/apis/kueue.x-k8s.io/v1beta1/namespaces/%s/localqueues/reserved", ns)
	// LocalQueue.spec.clusterQueue is immutable: replace a `reserved`
	// LocalQueue still pointing at another ClusterQueue (e.g. the
	// "system-<ns>" queue of earlier releases).
	if body, err := K8sGet(lqPath); err == nil {
		var existing struct {
			Spec struct {
				ClusterQueue string `json:"clusterQueue"`
			} `json:"spec"`
		}
		if json.Unmarshal(body, &existing) == nil && existing.Spec.ClusterQueue != "" && existing.Spec.ClusterQueue != cqName {
			if err := k8sDeletePath(lqPath); err != nil {
				slog.Error("reservation sync: failed to replace LocalQueue", "namespace", ns, "clusterqueue", existing.Spec.ClusterQueue, "error", err)
			}
		}
	}
	if err := k8sApply(lqPath, lq); err != nil {
		slog.Error("reservation sync: failed to apply LocalQueue", "namespace", ns, "error", err)
	}

	for gpuRes, count := range res.Resources {
		normalized := normalizedResourceID(gpuRes)
		profileName := "reserved-" + normalized

		defaultCPU := min(2, res.CPU)
		defaultMemGi := min(8, res.Memory)

		identifiers := []map[string]any{
			{
				"identifier":   "cpu",
				"displayName":  "CPU",
				"resourceType": "CPU",
				"minCount":     "250m",
				"maxCount":     res.CPU,
				"defaultCount": defaultCPU,
			},
			{
				"identifier":   "memory",
				"displayName":  "Memory",
				"resourceType": "Memory",
				"minCount":     "250Mi",
				"maxCount":     fmt.Sprintf("%dGi", res.Memory),
				"defaultCount": fmt.Sprintf("%dGi", defaultMemGi),
			},
			{
				"identifier":   gpuRes,
				"displayName":  strings.ToUpper(normalized),
				"resourceType": "Accelerator",
				"minCount":     1,
				"maxCount":     count,
				"defaultCount": 1,
			},
		}

		hp := map[string]any{
			"apiVersion": "infrastructure.opendatahub.io/v1",
			"kind":       "HardwareProfile",
			"metadata": map[string]any{
				"name":      profileName,
				"namespace": ns,
				"labels": map[string]string{
					labelUntil: untilStr,
				},
				"annotations": map[string]string{
					"opendatahub.io/dashboard-feature-visibility": "[]",
					"opendatahub.io/disabled":                     "false",
					"opendatahub.io/display-name":                 "Reserved " + strings.ToUpper(normalized),
					"opendatahub.io/managed":                      "false",
					"opendatahub.io/description":                  fmt.Sprintf("Your reserved quota of %d %s", count, gpuRes),
				},
			},
			"spec": map[string]any{
				"identifiers": identifiers,
				"scheduling": map[string]any{
					"type": "Queue",
					"kueue": map[string]any{
						"localQueueName": "reserved",
						"priorityClass":  "None",
					},
				},
			},
		}

		if err := k8sApply(
			fmt.Sprintf("/apis/infrastructure.opendatahub.io/v1/namespaces/%s/hardwareprofiles/%s", ns, profileName),
			hp,
		); err != nil {
			slog.Error("reservation sync: failed to apply HardwareProfile", "namespace", ns, "profile", profileName, "error", err)
		}
	}

	return nil
}

func applyCohortRemaining(reservations []userReservation) error {
	cfg := database.GetGPUConfig()
	if len(cfg.Resources) == 0 {
		return nil
	}
	remainingCPU := cfg.TotalCPU
	remainingMem := cfg.TotalMemory
	remainingGPUs := map[string]int{}
	for _, spec := range cfg.Resources {
		remainingGPUs[spec.Type] = spec.Count
	}

	for _, res := range reservations {
		remainingCPU -= res.CPU
		remainingMem -= res.Memory
		for gpuRes, count := range res.Resources {
			remainingGPUs[gpuRes] -= count
		}
	}

	coveredResources := []string{"cpu", "memory"}
	quotaResources := []map[string]any{
		{"name": "cpu", "nominalQuota": strconv.Itoa(remainingCPU)},
		{"name": "memory", "nominalQuota": fmt.Sprintf("%dGi", remainingMem)},
	}
	for res, count := range remainingGPUs {
		coveredResources = append(coveredResources, res)
		quotaResources = append(quotaResources, map[string]any{
			"name": res, "nominalQuota": strconv.Itoa(count),
		})
	}

	cohort := map[string]any{
		"apiVersion": "kueue.x-k8s.io/v1beta1",
		"kind":       "Cohort",
		"metadata": map[string]any{
			"name": "unreserved",
		},
		"spec": map[string]any{
			"resourceGroups": []map[string]any{
				{
					"coveredResources": coveredResources,
					"flavors": []map[string]any{
						{
							"name":      database.FlavorName(),
							"resources": quotaResources,
						},
					},
				},
			},
		},
	}

	return k8sApply("/apis/kueue.x-k8s.io/v1beta1/cohorts/unreserved", cohort)
}

// removeStaleReservations drains or deletes the plugin ClusterQueues of
// namespaces without an active booking, with their LocalQueue and
// HardwareProfiles. Queues of booked namespaces are left to the sync (old
// queues are retired there).
func removeStaleReservations(queues []k8sResourceItem, booked map[string]bool) {
	hasOwnQueue := map[string]bool{}
	for _, item := range queues {
		hasOwnQueue[item.Name] = true
	}
	for _, item := range queues {
		ns := namespaceForCQ(item.Name, item.Labels)
		if booked[item.Name] || booked[ns] {
			continue
		}

		// The namespace objects go with the queue unless another queue named
		// after the namespace owns them (an old queue next to a current one:
		// that queue's own cleanup handles them).
		cleanupNamespace := item.Name == ns || !hasOwnQueue[ns]
		workloads, err := getClusterQueueWorkloadCount(item.Name)
		if err != nil {
			slog.Error("reservation sync: cannot read ClusterQueue workloads", "clusterqueue", item.Name, "error", err)
			continue
		}
		if labelValue(item.Labels, labelDraining) != "true" && workloads == 0 {
			// Nothing to drain — delete immediately
			deleteClusterQueue(item.Name, ns, cleanupNamespace)
			slog.Info("reservation sync: removed stale reservation", "clusterqueue", item.Name)
			continue
		}
		retireClusterQueue(item, ns, cleanupNamespace)
	}
}

func cleanExpiredReservations() error {
	syncMu.Lock()
	defer syncMu.Unlock()
	now := time.Now().UTC().Unix()

	items, err := listManagedClusterQueues()
	if err != nil {
		return err
	}

	var expired, active, draining int
	for _, item := range items {
		// Old queues not named after their namespace are retired by
		// SyncReservations (which knows whether the namespace is booked).
		if item.Name != namespaceForCQ(item.Name, item.Labels) {
			continue
		}

		ns := namespaceForCQ(item.Name, item.Labels)

		// Already draining — delete once nothing is admitted on it
		if labelValue(item.Labels, labelDraining) == "true" {
			if retireClusterQueue(item, ns, true) {
				expired++
			} else {
				draining++
			}
			continue
		}

		untilStr := labelValue(item.Labels, labelUntil)
		if untilStr == "" {
			continue
		}
		until, err := strconv.ParseInt(untilStr, 10, 64)
		if err != nil {
			continue
		}
		if until < now {
			workloads, err := getClusterQueueWorkloadCount(item.Name)
			if err != nil {
				slog.Error("reservation cleaner: cannot read ClusterQueue workloads", "clusterqueue", item.Name, "error", err)
				continue
			}
			if workloads == 0 {
				deleteClusterQueue(item.Name, ns, true)
				slog.Info("reservation cleaner: deleted expired reservation", "clusterqueue", item.Name, "until", untilStr)
				expired++
			} else {
				retireClusterQueue(item, ns, true)
				draining++
			}
		} else {
			active++
		}
	}

	if expired > 0 || draining > 0 {
		slog.Info("reservation cleaner: summary", "expired", expired, "draining", draining, "active", active)
	}

	return nil
}

// getClusterQueueWorkloadCount returns the number of admitted, reserving and
// pending workloads on a ClusterQueue (0 if it doesn't exist).
func getClusterQueueWorkloadCount(name string) (int, error) {
	running, pending, err := clusterQueueWorkloads(name)
	return running + pending, err
}

// clusterQueueWorkloads returns the admitted + reserving and the pending
// workload counts of a ClusterQueue; both are 0 if it doesn't exist. Any other
// failure is an error, never "no workloads": callers delete queues on zero.
func clusterQueueWorkloads(name string) (running, pending int, err error) {
	status, body, err := k8sRequest("GET", "/apis/kueue.x-k8s.io/v1beta1/clusterqueues/"+name, "", nil, k8sToken)
	if err != nil {
		return 0, 0, err
	}
	switch {
	case status == http.StatusNotFound:
		return 0, 0, nil
	case status != http.StatusOK:
		return 0, 0, fmt.Errorf("getting ClusterQueue %s returned %d: %s", name, status, truncateBody(body))
	}
	var cq struct {
		Status struct {
			AdmittedWorkloads  int `json:"admittedWorkloads"`
			PendingWorkloads   int `json:"pendingWorkloads"`
			ReservingWorkloads int `json:"reservingWorkloads"`
		} `json:"status"`
	}
	if err := json.Unmarshal(body, &cq); err != nil {
		return 0, 0, fmt.Errorf("parsing ClusterQueue %s: %w", name, err)
	}
	return cq.Status.AdmittedWorkloads + cq.Status.ReservingWorkloads, cq.Status.PendingWorkloads, nil
}

// UnmanagedClusterQueueExists reports whether a ClusterQueue with this name
// exists without the plugin's labels (created by someone else, e.g.
// `unreserved`). Reservation queues are named after their namespace, so such
// a namespace cannot get a reservation.
func UnmanagedClusterQueueExists(name string) (bool, error) {
	status, body, err := k8sRequest("GET", "/apis/kueue.x-k8s.io/v1beta1/clusterqueues/"+name, "", nil, k8sToken)
	if err != nil {
		return false, err
	}
	switch {
	case status == http.StatusNotFound:
		return false, nil
	case status != http.StatusOK:
		return false, fmt.Errorf("getting ClusterQueue %s returned %d: %s", name, status, truncateBody(body))
	}
	var cq struct {
		Metadata struct {
			Labels map[string]string `json:"labels"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(body, &cq); err != nil {
		return false, fmt.Errorf("parsing ClusterQueue %s: %w", name, err)
	}
	return labelValue(cq.Metadata.Labels, labelUntil) == "" && labelValue(cq.Metadata.Labels, labelDraining) == "", nil
}

// namespaceForCQ derives the Kubernetes namespace holding a ClusterQueue's
// LocalQueue and HardwareProfiles from its namespace label. ClusterQueues
// created before every CQ carried the label fall back to the name: the
// "system-" prefix stripped for system bookings of earlier releases, the name
// itself otherwise.
func namespaceForCQ(name string, labels map[string]string) string {
	if ns := labelValue(labels, labelNamespace); ns != "" {
		return ns
	}
	if ns, ok := strings.CutPrefix(name, "system-"); ok {
		return ns
	}
	return name
}

// drainClusterQueue sets stopPolicy=HoldAndDrain and adds draining labels.
// With deleteProfiles, it also deletes the namespace's reserved
// HardwareProfiles so the dashboard stops offering the reservation. The
// `reserved` LocalQueue is kept: Kueue only evicts the queue's workloads
// while their LocalQueue still points at it (see retireClusterQueue).
func drainClusterQueue(cqName, ns string, deleteProfiles bool) {
	nowStr := strconv.FormatInt(time.Now().UTC().Unix(), 10)

	labels := map[string]string{
		labelDraining:   "true",
		labelDrainStart: nowStr,
	}
	// Preserve the until label so cleanExpiredReservations can still find this
	// CQ, and the namespace label so the cleanup paths know its namespace
	body, err := K8sGet(fmt.Sprintf("/apis/kueue.x-k8s.io/v1beta1/clusterqueues/%s", cqName))
	if err == nil {
		var existing struct {
			Metadata struct {
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
		}
		if json.Unmarshal(body, &existing) == nil {
			for _, key := range []string{labelUntil, labelNamespace} {
				if v := labelValue(existing.Metadata.Labels, key); v != "" {
					labels[key] = v
				}
			}
		}
	}

	patch := map[string]any{
		"apiVersion": "kueue.x-k8s.io/v1beta1",
		"kind":       "ClusterQueue",
		"metadata": map[string]any{
			"name":   cqName,
			"labels": labels,
		},
		"spec": map[string]any{
			"stopPolicy": "HoldAndDrain",
		},
	}
	if err := k8sApply("/apis/kueue.x-k8s.io/v1beta1/clusterqueues/"+cqName, patch); err != nil {
		slog.Error("reservation drain: failed to set HoldAndDrain", "clusterqueue", cqName, "error", err)
		return
	}

	if deleteProfiles {
		deleteReservedHardwareProfiles(ns)
	}

	slog.Info("reservation drain: initiated HoldAndDrain", "clusterqueue", cqName)
}

// drainTimedOut reports whether a draining ClusterQueue has exceeded the
// drain timeout. A missing or invalid drain-start label counts as timed out,
// so such a queue cannot wait forever.
func drainTimedOut(item k8sResourceItem) bool {
	drainStart, err := strconv.ParseInt(labelValue(item.Labels, labelDrainStart), 10, 64)
	return err != nil || time.Now().UTC().Unix()-drainStart > drainTimeoutSeconds
}

// deleteClusterQueue deletes a ClusterQueue and, with cleanupNamespace, the
// namespace's LocalQueue and HardwareProfiles.
func deleteClusterQueue(cqName, ns string, cleanupNamespace bool) {
	if cleanupNamespace {
		deleteNamespaceReservationObjects(ns)
	}

	if err := k8sDeletePath(fmt.Sprintf(
		"/apis/kueue.x-k8s.io/v1beta1/clusterqueues/%s", cqName,
	)); err != nil {
		slog.Error("reservation cleanup: failed to delete ClusterQueue", "clusterqueue", cqName, "error", err)
	}
}

// deleteNamespaceReservationObjects deletes the `reserved` LocalQueue and the
// plugin's HardwareProfiles in a namespace.
func deleteNamespaceReservationObjects(ns string) {
	deleteReservedHardwareProfiles(ns)

	if err := k8sDeletePath(fmt.Sprintf(
		"/apis/kueue.x-k8s.io/v1beta1/namespaces/%s/localqueues/reserved", ns,
	)); err != nil {
		slog.Error("reservation cleanup: failed to delete LocalQueue", "namespace", ns, "error", err)
	}
}

// deleteReservedHardwareProfiles deletes the plugin's HardwareProfiles in a
// namespace.
func deleteReservedHardwareProfiles(ns string) {
	hpItems, err := k8sListWithLabel(
		fmt.Sprintf("/apis/infrastructure.opendatahub.io/v1/namespaces/%s/hardwareprofiles", ns),
		labelUntil,
	)
	if err == nil {
		for _, hp := range hpItems {
			if err := k8sDeletePath(fmt.Sprintf(
				"/apis/infrastructure.opendatahub.io/v1/namespaces/%s/hardwareprofiles/%s", ns, hp.Name,
			)); err != nil {
				slog.Error("reservation cleanup: failed to delete HardwareProfile", "namespace", ns, "profile", hp.Name, "error", err)
			}
		}
	}
}

func k8sApply(path string, manifest map[string]any) error {
	body, err := json.Marshal(manifest)
	if err != nil {
		return fmt.Errorf("marshaling manifest: %w", err)
	}

	u := k8sHost + path + "?fieldManager=booking-app&force=true"
	req, err := http.NewRequest("PATCH", u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+k8sToken)
	req.Header.Set("Content-Type", "application/apply-patch+yaml")
	req.Header.Set("Accept", "application/json")

	resp, err := k8sHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("k8s apply %s: %w", path, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("k8s apply %s returned %d: %s", path, resp.StatusCode, truncateBody(respBody))
	}

	return nil
}

func k8sDeletePath(path string) error {
	req, err := http.NewRequest("DELETE", k8sHost+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+k8sToken)
	req.Header.Set("Accept", "application/json")

	resp, err := k8sHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("k8s delete %s: %w", path, err)
	}
	defer resp.Body.Close()
	io.ReadAll(resp.Body)

	if resp.StatusCode >= 300 && resp.StatusCode != 404 {
		return fmt.Errorf("k8s delete %s returned %d", path, resp.StatusCode)
	}

	return nil
}

type k8sResourceItem struct {
	Name      string
	Namespace string
	Labels    map[string]string
}

// k8sListWithLabel lists objects carrying the plugin label labelKey, including
// objects that still carry its legacy-prefixed form.
func k8sListWithLabel(basePath, labelKey string) ([]k8sResourceItem, error) {
	items, err := k8sListBySelector(basePath, labelKey)
	if err != nil {
		return nil, err
	}
	legacy, err := k8sListBySelector(basePath, legacyLabelPrefix+strings.TrimPrefix(labelKey, labelPrefix))
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		seen[item.Namespace+"/"+item.Name] = true
	}
	for _, item := range legacy {
		if !seen[item.Namespace+"/"+item.Name] {
			items = append(items, item)
		}
	}
	return items, nil
}

func k8sListBySelector(basePath, labelKey string) ([]k8sResourceItem, error) {
	path := fmt.Sprintf("%s?labelSelector=%s", basePath, url.QueryEscape(labelKey))
	body, err := K8sGet(path)
	if err != nil {
		return nil, err
	}

	var result struct {
		Items []struct {
			Metadata struct {
				Name      string            `json:"name"`
				Namespace string            `json:"namespace"`
				Labels    map[string]string `json:"labels"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("parsing list response: %w", err)
	}

	items := make([]k8sResourceItem, len(result.Items))
	for i, item := range result.Items {
		items[i] = k8sResourceItem{
			Name:      item.Metadata.Name,
			Namespace: item.Metadata.Namespace,
			Labels:    item.Metadata.Labels,
		}
	}
	return items, nil
}

func truncateBody(body []byte) string {
	s := string(body)
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}
