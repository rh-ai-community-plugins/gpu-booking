package kube

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

func setupTestDB(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := database.Init(filepath.Join(dir, "test.db")); err != nil {
		t.Fatalf("Init test DB: %v", err)
	}
	t.Cleanup(database.Close)
}

func insertBookingWithType(t *testing.T, bookingType, id, user, resource string, slotIndex int, date string, startHour, endHour int, utcOffset float64) {
	t.Helper()
	db := database.DB()
	_, err := db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		id, user, "", resource, slotIndex, date, "full", "now", database.SourceReserved, "", startHour, endHour, utcOffset, bookingType,
	)
	if err != nil {
		t.Fatalf("insertBooking %s: %v", id, err)
	}
}

func insertBooking(t *testing.T, id, user, resource string, slotIndex int, date string, startHour, endHour int, utcOffset float64) {
	t.Helper()
	insertBookingWithType(t, database.BookingTypeUser, id, user, resource, slotIndex, date, startHour, endHour, utcOffset)
}

func TestActiveReservations_UTC_FullDay(t *testing.T) {
	setupTestDB(t)

	// UTC user books a full day for "2026-05-04" with offset=0.
	// Active window: May 4 00:00 UTC to May 5 00:00 UTC.
	insertBooking(t, "b1", "alice", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)

	// At May 4 12:00 UTC — should be active.
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 reservation, got %d", len(res))
	}
	if res[0].Namespace != "user-alice" {
		t.Errorf("namespace = %q, want user-alice", res[0].Namespace)
	}
	if res[0].Resources["nvidia.com/gpu"] != 1 {
		t.Errorf("gpu count = %d, want 1", res[0].Resources["nvidia.com/gpu"])
	}
}

func TestActiveReservations_UTC_FullDay_Expired(t *testing.T) {
	setupTestDB(t)

	// UTC user books May 4 full day. At May 5 01:00 it's expired.
	insertBooking(t, "b1", "alice", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)

	now := time.Date(2026, 5, 5, 1, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("expected 0 reservations (expired), got %d", len(res))
	}
}

func TestActiveReservations_AEST_FullDay(t *testing.T) {
	setupTestDB(t)

	// AEST user (UTC+10) books "2026-05-04" full day (local hours 0-24).
	// UTC active window: May 3 14:00 UTC to May 4 14:00 UTC.
	insertBooking(t, "b1", "bob", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 10)

	// At May 3 22:00 UTC (= May 4 08:00 AEST) — should be active.
	now := time.Date(2026, 5, 3, 22, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("AEST booking should be active at May 3 22:00 UTC, got %d reservations", len(res))
	}
	if res[0].Namespace != "user-bob" {
		t.Errorf("namespace = %q, want user-bob", res[0].Namespace)
	}
}

func TestActiveReservations_AEST_NotYetActive(t *testing.T) {
	setupTestDB(t)

	// AEST user (UTC+10) books "2026-05-04" full day.
	// UTC start is May 3 14:00. At May 3 13:00 it shouldn't be active yet.
	insertBooking(t, "b1", "bob", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 10)

	now := time.Date(2026, 5, 3, 13, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("AEST booking should NOT be active at May 3 13:00 UTC, got %d", len(res))
	}
}

func TestActiveReservations_EST_FullDay(t *testing.T) {
	setupTestDB(t)

	// EST user (UTC-5) books "2026-05-04" full day (local hours 0-24).
	// UTC active window: May 4 05:00 UTC to May 5 05:00 UTC.
	insertBooking(t, "b1", "carol", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, -5)

	// At May 4 10:00 UTC (= May 4 05:00 EST) — should be active.
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("EST booking should be active at May 4 10:00 UTC, got %d", len(res))
	}

	// At May 4 04:00 UTC (= May 3 23:00 EST) — should NOT be active yet.
	now = time.Date(2026, 5, 4, 4, 0, 0, 0, time.UTC)
	res, err = getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("EST booking should NOT be active at May 4 04:00 UTC, got %d", len(res))
	}
}

func TestActiveReservations_PartialDay_CrossMidnight(t *testing.T) {
	setupTestDB(t)

	// AEST user (UTC+10) books 9am-5pm local on May 4.
	// UTC: start = (9 - 10) = -1h from May 4 midnight UTC = May 3 23:00 UTC
	//      end   = (17 - 10) = 7h from May 4 midnight UTC = May 4 07:00 UTC
	insertBooking(t, "b1", "dave", "nvidia.com/gpu", 0, "2026-05-04", 9, 17, 10)

	// At May 4 03:00 UTC (= May 4 13:00 AEST) — should be active.
	now := time.Date(2026, 5, 4, 3, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("partial-day AEST booking should be active at May 4 03:00 UTC, got %d", len(res))
	}

	// At May 3 22:00 UTC (= before 9am AEST, which is 23:00 UTC) — NOT active.
	now = time.Date(2026, 5, 3, 22, 0, 0, 0, time.UTC)
	res, err = getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("partial-day should NOT be active at May 3 22:00 UTC, got %d", len(res))
	}

	// At May 4 07:30 UTC (= after 5pm AEST which is 07:00 UTC) — NOT active.
	now = time.Date(2026, 5, 4, 7, 30, 0, 0, time.UTC)
	res, err = getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("partial-day should NOT be active at May 4 07:30 UTC, got %d", len(res))
	}
}

func TestActiveReservations_MultipleUsers_DifferentTZ(t *testing.T) {
	setupTestDB(t)

	// AEST user full day May 4: UTC window May 3 14:00 – May 4 14:00
	insertBooking(t, "b1", "aest-user", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 10)
	// EST user full day May 4: UTC window May 4 05:00 – May 5 05:00
	insertBooking(t, "b2", "est-user", "nvidia.com/gpu", 1, "2026-05-04", 0, 24, -5)

	// At May 4 10:00 UTC — both should be active (AEST window: 14:00-14:00, EST: 05:00-05:00)
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 2 {
		t.Fatalf("expected 2 reservations (both active), got %d", len(res))
	}

	// At May 4 15:00 UTC — only EST should be active (AEST expired at 14:00)
	now = time.Date(2026, 5, 4, 15, 0, 0, 0, time.UTC)
	res, err = getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 reservation (only EST), got %d", len(res))
	}
	if res[0].Namespace != "user-est-user" {
		t.Errorf("expected user-est-user, got %q", res[0].Namespace)
	}
}

func TestActiveReservations_MultipleSlots_SameUser(t *testing.T) {
	setupTestDB(t)

	// Same user books 2 GPU slots for the same day.
	insertBooking(t, "b1", "alice", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)
	insertBooking(t, "b2", "alice", "nvidia.com/gpu", 1, "2026-05-04", 0, 24, 0)

	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 reservation (one user), got %d", len(res))
	}
	if res[0].Resources["nvidia.com/gpu"] != 2 {
		t.Errorf("gpu count = %d, want 2", res[0].Resources["nvidia.com/gpu"])
	}
}

func TestActiveReservations_UntilTimestamp(t *testing.T) {
	setupTestDB(t)

	// AEST user full day May 4, offset +10.
	// UTC end = May 4 00:00 + (24-10)h = May 4 14:00 UTC
	insertBooking(t, "b1", "bob", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 10)

	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 reservation, got %d", len(res))
	}

	expectedUntil := time.Date(2026, 5, 4, 14, 0, 0, 0, time.UTC).Unix()
	if res[0].Until != expectedUntil {
		t.Errorf("until = %d, want %d (May 4 14:00 UTC)", res[0].Until, expectedUntil)
	}
}

func TestActiveReservations_ConsumedBookingsIgnored(t *testing.T) {
	setupTestDB(t)

	db := database.DB()
	// Insert a consumed booking (should be ignored by getActiveReservationsAt)
	_, err := db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"c1", "kueue-user", "", "nvidia.com/gpu", 0, "2026-05-04", "full", "now", database.SourceConsumed, "", 0, 24, 0, database.BookingTypeUser,
	)
	if err != nil {
		t.Fatalf("insert consumed: %v", err)
	}

	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("consumed bookings should be ignored, got %d reservations", len(res))
	}
}

func TestActiveReservations_Empty(t *testing.T) {
	setupTestDB(t)

	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("expected 0 reservations, got %d", len(res))
	}
}

func TestActiveReservations_SystemBooking(t *testing.T) {
	setupTestDB(t)

	// Admin-created system booking for the demo-maas namespace.
	// Active window: May 4 00:00 UTC to May 5 00:00 UTC (utcOffset 0).
	insertBookingWithType(t, database.BookingTypeSystem, "b1", "demo-maas", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)

	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 reservation, got %d", len(res))
	}
	if res[0].Namespace != "demo-maas" {
		t.Errorf("namespace = %q, want demo-maas (target namespace)", res[0].Namespace)
	}
	if res[0].Resources["nvidia.com/gpu"] != 1 {
		t.Errorf("gpu count = %d, want 1", res[0].Resources["nvidia.com/gpu"])
	}
}

func TestActiveReservations_UserAndSystemSeparate(t *testing.T) {
	setupTestDB(t)

	// A user booking and a system booking for different namespaces stay
	// separate reservations.
	insertBooking(t, "b1", "alice", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 0)
	insertBookingWithType(t, database.BookingTypeSystem, "b2", "demo-maas", "nvidia.com/gpu", 1, "2026-05-04", 0, 24, 0)

	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 2 {
		t.Fatalf("expected 2 reservations (user + system), got %d", len(res))
	}

	found := map[string]userReservation{}
	for _, r := range res {
		found[r.Namespace] = r
	}
	if _, ok := found["user-alice"]; !ok {
		t.Errorf("expected a user-alice reservation, got %+v", res)
	}
	if _, ok := found["demo-maas"]; !ok {
		t.Errorf("expected a demo-maas reservation, got %+v", res)
	}
}

func TestActiveReservations_UserAndSystemSameNamespaceMerged(t *testing.T) {
	setupTestDB(t)

	// Alice books 1 GPU for herself (user-alice) until 18:00; a project admin
	// books 2 more GPUs for user-alice (system booking) for the whole day.
	insertBooking(t, "b1", "alice", "nvidia.com/gpu", 0, "2026-05-04", 0, 18, 0)
	insertBookingWithType(t, database.BookingTypeSystem, "b2", "user-alice", "nvidia.com/gpu", 1, "2026-05-04", 0, 24, 0)
	insertBookingWithType(t, database.BookingTypeSystem, "b3", "user-alice", "nvidia.com/gpu", 2, "2026-05-04", 0, 24, 0)

	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 reservation for user-alice, got %d: %+v", len(res), res)
	}
	r := res[0]
	if r.Namespace != "user-alice" {
		t.Errorf("namespace = %q, want user-alice", r.Namespace)
	}
	if r.Resources["nvidia.com/gpu"] != 3 {
		t.Errorf("gpu count = %d, want 3 (summed)", r.Resources["nvidia.com/gpu"])
	}
	if want := time.Date(2026, 5, 5, 0, 0, 0, 0, time.UTC).Unix(); r.Until != want {
		t.Errorf("until = %d, want %d (latest end)", r.Until, want)
	}

	// CPU/memory are the sum over the merged slots, same as one booking of 3.
	setupTestDB(t)
	for i, id := range []string{"c1", "c2", "c3"} {
		insertBooking(t, id, "alice", "nvidia.com/gpu", i, "2026-05-04", 0, 24, 0)
	}
	single, err := getActiveReservationsAt(now)
	if err != nil || len(single) != 1 {
		t.Fatalf("getActiveReservationsAt: %v, %d reservations", err, len(single))
	}
	if r.CPU != single[0].CPU || r.Memory != single[0].Memory {
		t.Errorf("cpu/memory = %d/%d, want %d/%d", r.CPU, r.Memory, single[0].CPU, single[0].Memory)
	}
}

func TestNamespaceForCQ(t *testing.T) {
	// User CQ: name equals namespace
	if got := namespaceForCQ("user-alice", nil); got != "user-alice" {
		t.Errorf("namespaceForCQ(user CQ) = %q, want user-alice", got)
	}

	// User CQ: namespace from the namespace label (custom name template)
	if got := namespaceForCQ("alice-gpu", map[string]string{labelNamespace: "alice-gpu"}); got != "alice-gpu" {
		t.Errorf("namespaceForCQ(user CQ, label) = %q, want alice-gpu", got)
	}

	// System CQ: namespace from the namespace label
	if got := namespaceForCQ("system-maas", map[string]string{labelNamespace: "demo-maas"}); got != "demo-maas" {
		t.Errorf("namespaceForCQ(system CQ, label) = %q, want demo-maas", got)
	}

	// System CQ created by an earlier release: legacy label still honored
	if got := namespaceForCQ("system-maas", map[string]string{"rhai-tmm.dev/namespace": "demo-maas"}); got != "demo-maas" {
		t.Errorf("namespaceForCQ(system CQ, legacy label) = %q, want demo-maas", got)
	}

	// System CQ without label: falls back to prefix strip
	if got := namespaceForCQ("system-demo-maas", nil); got != "demo-maas" {
		t.Errorf("namespaceForCQ(system CQ, no label) = %q, want demo-maas", got)
	}
}

func TestSanitizeK8sName(t *testing.T) {
	cases := map[string]string{
		"cluster-admin@redhat.com": "cluster-admin",
		"alice":                    "alice",
		"User@EXAMPLE.com":         "user",
		"a_b":                      "a-b",
		"-weird-":                  "weird",
		"Alice.Smith@example.com":  "alice-smith",
	}
	for in, want := range cases {
		if got := sanitizeK8sName(in); got != want {
			t.Errorf("sanitizeK8sName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestActiveReservations_IST_HalfHourOffset(t *testing.T) {
	setupTestDB(t)

	// IST user (UTC+5.5) books "2026-05-04" full day (local hours 0-24).
	// UTC active window: May 3 18:30 UTC to May 4 18:30 UTC.
	insertBooking(t, "b1", "priya", "nvidia.com/gpu", 0, "2026-05-04", 0, 24, 5.5)

	// At May 3 22:00 UTC (= May 4 03:30 IST) — should be active.
	now := time.Date(2026, 5, 3, 22, 0, 0, 0, time.UTC)
	res, err := getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("IST booking should be active at May 3 22:00 UTC, got %d reservations", len(res))
	}
	if res[0].Namespace != "user-priya" {
		t.Errorf("namespace = %q, want user-priya", res[0].Namespace)
	}

	// At May 3 18:00 UTC (30 minutes before UTC window opens) — should NOT be active.
	now = time.Date(2026, 5, 3, 18, 0, 0, 0, time.UTC)
	res, err = getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("IST booking should NOT be active at May 3 18:00 UTC (before 18:30 start), got %d", len(res))
	}

	// Verify Until timestamp = May 4 18:30 UTC.
	now = time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	res, err = getActiveReservationsAt(now)
	if err != nil {
		t.Fatalf("getActiveReservationsAt: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 reservation, got %d", len(res))
	}
	expectedUntil := time.Date(2026, 5, 4, 18, 30, 0, 0, time.UTC).Unix()
	if res[0].Until != expectedUntil {
		t.Errorf("until = %d (%s), want %d (May 4 18:30 UTC)",
			res[0].Until, time.Unix(res[0].Until, 0).UTC(), expectedUntil)
	}
}

func TestApplyUserReservation_CQNamedAfterNamespace(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	applied := map[string]map[string]any{}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var manifest map[string]any
		json.Unmarshal(body, &manifest)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Method == "PATCH" && manifest["kind"] != nil {
			applied[manifest["kind"].(string)+" "+r.URL.Path] = manifest
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/apis/kueue.x-k8s.io/v1beta1/clusterqueues/") {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{}`))
			return
		}
		// demo-maas still has the LocalQueue of the old system-demo-maas queue.
		if r.Method == "GET" && r.URL.Path == "/apis/kueue.x-k8s.io/v1beta1/namespaces/demo-maas/localqueues/reserved" {
			w.Write([]byte(`{"metadata":{"name":"reserved"},"spec":{"clusterQueue":"system-demo-maas"}}`))
			return
		}
		w.Write([]byte(`{"metadata":{}}`))
	}))
	defer ts.Close()

	origHost, origToken, origClient := k8sHost, k8sToken, k8sHTTPClient
	k8sHost, k8sToken, k8sHTTPClient = ts.URL, "test-token", ts.Client()
	defer func() { k8sHost, k8sToken, k8sHTTPClient = origHost, origToken, origClient }()

	for _, ns := range []string{"demo-maas", "user-alice"} {
		res := userReservation{
			Namespace: ns,
			Resources: map[string]int{"nvidia.com/gpu": 1},
			CPU:       2,
			Memory:    8,
			Until:     time.Now().Add(time.Hour).Unix(),
		}
		if err := applyUserReservation(res, nil); err != nil {
			t.Fatalf("applyUserReservation(%s): %v", ns, err)
		}

		cq, ok := applied["ClusterQueue /apis/kueue.x-k8s.io/v1beta1/clusterqueues/"+ns]
		if !ok {
			t.Fatalf("no ClusterQueue %s applied", ns)
		}
		labels := cq["metadata"].(map[string]any)["labels"].(map[string]any)
		if labels[labelNamespace] != ns {
			t.Errorf("CQ %s namespace label = %v, want %s", ns, labels[labelNamespace], ns)
		}
		lq, ok := applied["LocalQueue /apis/kueue.x-k8s.io/v1beta1/namespaces/"+ns+"/localqueues/reserved"]
		if !ok {
			t.Fatalf("no LocalQueue applied in %s", ns)
		}
		if got := lq["spec"].(map[string]any)["clusterQueue"]; got != ns {
			t.Errorf("LQ in %s clusterQueue = %v, want %s", ns, got, ns)
		}
	}

	// The old LocalQueue (immutable clusterQueue) is deleted before the new
	// one is applied; user-alice's (no clusterQueue reported) is not.
	lqDelete := "DELETE /apis/kueue.x-k8s.io/v1beta1/namespaces/demo-maas/localqueues/reserved"
	lqApply := "PATCH /apis/kueue.x-k8s.io/v1beta1/namespaces/demo-maas/localqueues/reserved"
	delIdx, applyIdx := -1, -1
	for i, c := range calls {
		if c == lqDelete && delIdx < 0 {
			delIdx = i
		}
		if c == lqApply {
			applyIdx = i
		}
		if c == "DELETE /apis/kueue.x-k8s.io/v1beta1/namespaces/user-alice/localqueues/reserved" {
			t.Errorf("user-alice LocalQueue should not be deleted")
		}
	}
	if delIdx < 0 || applyIdx < delIdx {
		t.Errorf("expected %q before %q, calls: %v", lqDelete, lqApply, calls)
	}
}

func TestApplyUserReservation_RefusesForeignClusterQueue(t *testing.T) {
	var mu sync.Mutex
	var patched []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PATCH" {
			mu.Lock()
			patched = append(patched, r.URL.Path)
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		// An unlabeled ClusterQueue named like the namespace already exists.
		w.Write([]byte(`{"metadata":{"name":"unreserved","labels":{"team":"x"}}}`))
	}))
	defer ts.Close()
	origHost, origToken, origClient := k8sHost, k8sToken, k8sHTTPClient
	k8sHost, k8sToken, k8sHTTPClient = ts.URL, "test-token", ts.Client()
	defer func() { k8sHost, k8sToken, k8sHTTPClient = origHost, origToken, origClient }()

	err := applyUserReservation(userReservation{Namespace: "unreserved", Resources: map[string]int{"nvidia.com/gpu": 1}, CPU: 2, Memory: 8, Until: time.Now().Add(time.Hour).Unix()}, nil)
	if err == nil {
		t.Fatal("expected an error for a ClusterQueue not managed by the plugin")
	}
	if len(patched) != 0 {
		t.Errorf("nothing should be applied, got PATCH %v", patched)
	}
}

// fakeKueue is a small stateful Kueue API: ClusterQueues (labels, stop
// policy, admitted workloads), `reserved` LocalQueues (clusterQueue is
// immutable, like in Kueue) and HardwareProfiles. Every call is recorded.
type fakeKueue struct {
	mu        sync.Mutex
	cqs       map[string]map[string]string // name -> labels
	stop      map[string]string            // name -> spec.stopPolicy
	running   map[string]int               // name -> admitted workloads
	pending   map[string]int               // name -> pending workloads
	failPatch map[string]bool              // ClusterQueue names whose apply fails
	lqs       map[string]string            // namespace -> clusterQueue
	cohortGPU string
	calls     []string
}

func newFakeKueue(t *testing.T) *fakeKueue {
	t.Helper()
	f := &fakeKueue{cqs: map[string]map[string]string{}, stop: map[string]string{}, running: map[string]int{}, pending: map[string]int{}, failPatch: map[string]bool{}, lqs: map[string]string{}}
	ts := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(ts.Close)
	origHost, origToken, origClient := k8sHost, k8sToken, k8sHTTPClient
	k8sHost, k8sToken, k8sHTTPClient = ts.URL, "test-token", ts.Client()
	t.Cleanup(func() { k8sHost, k8sToken, k8sHTTPClient = origHost, origToken, origClient })
	return f
}

func (f *fakeKueue) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	json.Unmarshal(raw, &body)
	w.Header().Set("Content-Type", "application/json")

	const cqBase = "/apis/kueue.x-k8s.io/v1beta1/clusterqueues"
	path := r.URL.Path
	switch {
	case path == cqBase && r.Method == "GET":
		sel := r.URL.Query().Get("labelSelector")
		var items []string
		for name, labels := range f.cqs {
			if _, ok := labels[sel]; ok {
				lj, _ := json.Marshal(labels)
				items = append(items, fmt.Sprintf(`{"metadata":{"name":%q,"labels":%s}}`, name, lj))
			}
		}
		fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
	case strings.HasPrefix(path, cqBase+"/"):
		name := strings.TrimPrefix(path, cqBase+"/")
		labels, exists := f.cqs[name]
		switch r.Method {
		case "GET":
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				w.Write([]byte(`{}`))
				return
			}
			lj, _ := json.Marshal(labels)
			fmt.Fprintf(w, `{"metadata":{"name":%q,"labels":%s},"status":{"admittedWorkloads":%d,"pendingWorkloads":%d}}`, name, lj, f.running[name], f.pending[name])
		case "PATCH":
			if f.failPatch[name] {
				w.WriteHeader(http.StatusInternalServerError)
				w.Write([]byte(`{}`))
				return
			}
			newLabels := map[string]string{}
			for k, v := range body["metadata"].(map[string]any)["labels"].(map[string]any) {
				newLabels[k] = v.(string)
			}
			f.cqs[name] = newLabels
			f.stop[name], _ = body["spec"].(map[string]any)["stopPolicy"].(string)
			w.Write([]byte(`{}`))
		case "DELETE":
			delete(f.cqs, name)
			w.Write([]byte(`{}`))
		}
	case strings.HasSuffix(path, "/localqueues/reserved"):
		ns := strings.Split(path, "/")[5]
		cq, exists := f.lqs[ns]
		switch r.Method {
		case "GET":
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				w.Write([]byte(`{}`))
				return
			}
			fmt.Fprintf(w, `{"spec":{"clusterQueue":%q}}`, cq)
		case "PATCH":
			want := body["spec"].(map[string]any)["clusterQueue"].(string)
			if exists && cq != want {
				w.WriteHeader(http.StatusUnprocessableEntity)
				w.Write([]byte(`{"message":"spec.clusterQueue: field is immutable"}`))
				return
			}
			f.lqs[ns] = want
			w.Write([]byte(`{}`))
		case "DELETE":
			delete(f.lqs, ns)
			w.Write([]byte(`{}`))
		}
	case strings.HasSuffix(path, "/hardwareprofiles") && r.Method == "GET":
		w.Write([]byte(`{"items":[{"metadata":{"name":"reserved-gpu"}}]}`))
	case path == "/apis/kueue.x-k8s.io/v1beta1/cohorts/unreserved":
		for _, rg := range body["spec"].(map[string]any)["resourceGroups"].([]any) {
			for _, fl := range rg.(map[string]any)["flavors"].([]any) {
				for _, res := range fl.(map[string]any)["resources"].([]any) {
					if m := res.(map[string]any); m["name"] == "nvidia.com/gpu" {
						f.cohortGPU = m["nominalQuota"].(string)
					}
				}
			}
		}
		w.Write([]byte(`{}`))
	default:
		w.Write([]byte(`{}`))
	}
}

// takeCalls returns and clears the recorded calls.
func (f *fakeKueue) takeCalls() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := strings.Join(f.calls, "\n")
	f.calls = nil
	return c
}

func syncTestSetup(t *testing.T) {
	t.Helper()
	setupTestDB(t)
	origBaseline, origProv := ManageBaseline, NamespaceProvisioning
	ManageBaseline, NamespaceProvisioning = false, false
	t.Cleanup(func() { ManageBaseline, NamespaceProvisioning = origBaseline, origProv })
}

func TestSyncReservations_MigratesOldSystemQueue(t *testing.T) {
	syncTestSetup(t)
	today := time.Now().UTC().Format("2006-01-02")
	insertBookingWithType(t, database.BookingTypeSystem, "b1", "demo-maas", "nvidia.com/gpu", 0, today, 0, 24, 0)
	spec, _ := database.GPUSpecByType("nvidia.com/gpu")
	wantCohort := strconv.Itoa(spec.Count - 1)

	f := newFakeKueue(t)
	future := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	// State left by 0.2: system-demo-maas with running workloads, the
	// namespace's LocalQueue on it.
	f.cqs["system-demo-maas"] = map[string]string{labelUntil: future, labelNamespace: "demo-maas"}
	f.running["system-demo-maas"] = 2
	f.lqs["demo-maas"] = "system-demo-maas"

	noNamespaceDeletes := func(step, calls string) {
		t.Helper()
		if strings.Contains(calls, "DELETE /apis/infrastructure.opendatahub.io/v1/namespaces/demo-maas/hardwareprofiles") {
			t.Errorf("%s: demo-maas HardwareProfiles deleted:\n%s", step, calls)
		}
	}

	// Sync 1: drain the old queue; LocalQueue stays on it, no new queue yet.
	SyncReservations()
	calls := f.takeCalls()
	if f.stop["system-demo-maas"] != "HoldAndDrain" || f.cqs["system-demo-maas"][labelDraining] != "true" {
		t.Fatalf("sync 1: system-demo-maas not draining: stop=%q labels=%v", f.stop["system-demo-maas"], f.cqs["system-demo-maas"])
	}
	if f.lqs["demo-maas"] != "system-demo-maas" {
		t.Errorf("sync 1: LocalQueue points at %q, want system-demo-maas until it drains", f.lqs["demo-maas"])
	}
	if f.cqs["system-demo-maas"][labelNamespace] != "demo-maas" {
		t.Errorf("sync 1: draining queue lost its namespace label: %v", f.cqs["system-demo-maas"])
	}
	if _, ok := f.cqs["demo-maas"]; ok {
		t.Error("sync 1: new demo-maas queue created before the old one drained")
	}
	if f.cohortGPU != wantCohort {
		t.Errorf("sync 1: cohort GPU quota = %s, want %s (reservation still counted)", f.cohortGPU, wantCohort)
	}
	noNamespaceDeletes("sync 1", calls)

	// Sync 2 and the cleaner: still running workloads, nothing changes.
	SyncReservations()
	if err := cleanExpiredReservations(); err != nil {
		t.Fatal(err)
	}
	calls = f.takeCalls()
	if _, ok := f.cqs["system-demo-maas"]; !ok || f.lqs["demo-maas"] != "system-demo-maas" {
		t.Fatalf("sync 2: old queue/LocalQueue changed while draining: cqs=%v lq=%q", f.cqs, f.lqs["demo-maas"])
	}
	noNamespaceDeletes("sync 2", calls)

	// Sync 3: Kueue evicted the workloads, the old queue is deleted.
	f.running["system-demo-maas"] = 0
	SyncReservations()
	calls = f.takeCalls()
	if _, ok := f.cqs["system-demo-maas"]; ok {
		t.Fatal("sync 3: drained system-demo-maas not deleted")
	}
	noNamespaceDeletes("sync 3", calls)

	// Sync 4: new queue, LocalQueue recreated on it.
	SyncReservations()
	calls = f.takeCalls()
	if labels, ok := f.cqs["demo-maas"]; !ok || labels[labelNamespace] != "demo-maas" {
		t.Fatalf("sync 4: demo-maas queue = %v, want created with its namespace label", labels)
	}
	if f.lqs["demo-maas"] != "demo-maas" {
		t.Errorf("sync 4: LocalQueue points at %q, want demo-maas", f.lqs["demo-maas"])
	}
	if !strings.Contains(calls, "DELETE /apis/kueue.x-k8s.io/v1beta1/namespaces/demo-maas/localqueues/reserved") {
		t.Errorf("sync 4: old LocalQueue should be recreated, calls:\n%s", calls)
	}
	if f.cohortGPU != wantCohort {
		t.Errorf("sync 4: cohort GPU quota = %s, want %s", f.cohortGPU, wantCohort)
	}
	noNamespaceDeletes("sync 4", calls)
}

func TestSyncReservations_FailedApplyAndStaleQueues(t *testing.T) {
	syncTestSetup(t)
	today := time.Now().UTC().Format("2006-01-02")
	insertBookingWithType(t, database.BookingTypeSystem, "b1", "team-a", "nvidia.com/gpu", 0, today, 0, 24, 0)
	spec, _ := database.GPUSpecByType("nvidia.com/gpu")

	f := newFakeKueue(t)
	future := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	// team-a: booked, but an admin-made ClusterQueue already has its name.
	f.cqs["team-a"] = map[string]string{"owner": "admin"}
	// team-y: old system queue, namespace no longer booked.
	f.cqs["system-team-y"] = map[string]string{labelUntil: future, labelNamespace: "team-y"}
	f.lqs["team-y"] = "system-team-y"

	SyncReservations()
	calls := f.takeCalls()

	if len(f.cqs["team-a"]) != 1 || f.cqs["team-a"]["owner"] != "admin" {
		t.Errorf("foreign team-a queue modified: %v", f.cqs["team-a"])
	}
	if strings.Contains(calls, "namespaces/team-a/") {
		t.Errorf("nothing should be applied in team-a, calls:\n%s", calls)
	}
	if f.cohortGPU != strconv.Itoa(spec.Count) {
		t.Errorf("cohort GPU quota = %s, want %d (failed reservation not subtracted)", f.cohortGPU, spec.Count)
	}
	for _, want := range []string{
		"DELETE /apis/kueue.x-k8s.io/v1beta1/namespaces/team-y/localqueues/reserved",
		"DELETE /apis/infrastructure.opendatahub.io/v1/namespaces/team-y/hardwareprofiles/reserved-gpu",
		"DELETE /apis/kueue.x-k8s.io/v1beta1/clusterqueues/system-team-y",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing %q, calls:\n%s", want, calls)
		}
	}
}

func TestSyncReservations_BookingEndsDuringMigration(t *testing.T) {
	syncTestSetup(t)
	today := time.Now().UTC().Format("2006-01-02")
	insertBookingWithType(t, database.BookingTypeSystem, "b1", "demo-maas", "nvidia.com/gpu", 0, today, 0, 24, 0)

	f := newFakeKueue(t)
	future := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	f.cqs["system-demo-maas"] = map[string]string{labelUntil: future, labelNamespace: "demo-maas"}
	f.running["system-demo-maas"] = 1
	f.lqs["demo-maas"] = "system-demo-maas"

	SyncReservations() // drain starts, LocalQueue kept
	if f.cqs["system-demo-maas"][labelDraining] != "true" || f.lqs["demo-maas"] != "system-demo-maas" {
		t.Fatalf("sync 1: want draining old queue with the LocalQueue on it, cqs=%v lq=%q", f.cqs, f.lqs["demo-maas"])
	}

	// The booking is cancelled while the old queue drains.
	if _, err := database.DB().Exec("DELETE FROM bookings WHERE id = 'b1'"); err != nil {
		t.Fatal(err)
	}
	SyncReservations() // still one admitted workload: wait, keep everything
	calls := f.takeCalls()
	if _, ok := f.cqs["system-demo-maas"]; !ok || strings.Contains(calls, "DELETE /apis/kueue.x-k8s.io/v1beta1/namespaces/demo-maas/") {
		t.Fatalf("sync 2: nothing should be deleted while a workload is admitted, calls:\n%s", calls)
	}

	// Workloads evicted; re-queued ones stay pending and must not block.
	f.running["system-demo-maas"] = 0
	f.pending["system-demo-maas"] = 3
	SyncReservations()
	calls = f.takeCalls()
	if _, ok := f.cqs["system-demo-maas"]; ok {
		t.Error("sync 3: drained old queue not deleted (pending workloads must not hold it)")
	}
	if _, ok := f.lqs["demo-maas"]; ok {
		t.Error("sync 3: orphaned demo-maas LocalQueue not deleted")
	}
	if !strings.Contains(calls, "DELETE /apis/infrastructure.opendatahub.io/v1/namespaces/demo-maas/hardwareprofiles/reserved-gpu") {
		t.Errorf("sync 3: demo-maas HardwareProfiles not deleted, calls:\n%s", calls)
	}
}

func TestSyncReservations_WarnsOnStuckOldQueue(t *testing.T) {
	syncTestSetup(t)
	today := time.Now().UTC().Format("2006-01-02")
	insertBookingWithType(t, database.BookingTypeSystem, "b1", "demo-maas", "nvidia.com/gpu", 0, today, 0, 24, 0)

	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(orig) })

	f := newFakeKueue(t)
	future := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	started := strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)
	f.cqs["system-demo-maas"] = map[string]string{labelUntil: future, labelNamespace: "demo-maas", labelDraining: "true", labelDrainStart: started}
	f.running["system-demo-maas"] = 1
	f.lqs["demo-maas"] = "system-demo-maas"

	SyncReservations()
	var warn string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "level=WARN") && strings.Contains(line, "clusterqueue=system-demo-maas") {
			warn = line
		}
	}
	if warn == "" || !strings.Contains(warn, "namespace=demo-maas") || !strings.Contains(warn, "admitted_or_reserving_workloads=1") {
		t.Errorf("want a WARN naming the stuck queue, namespace and workload count, log:\n%s", buf.String())
	}
	if _, ok := f.cqs["demo-maas"]; ok {
		t.Error("new queue must wait for the old one")
	}
}

func TestSyncReservations_TransientApplyFailureKeepsQuota(t *testing.T) {
	syncTestSetup(t)
	today := time.Now().UTC().Format("2006-01-02")
	insertBookingWithType(t, database.BookingTypeSystem, "b1", "team-a", "nvidia.com/gpu", 0, today, 0, 24, 0)
	spec, _ := database.GPUSpecByType("nvidia.com/gpu")

	f := newFakeKueue(t)
	future := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	f.cqs["team-a"] = map[string]string{labelUntil: future, labelNamespace: "team-a"}
	f.lqs["team-a"] = "team-a"
	f.failPatch["team-a"] = true

	SyncReservations()
	if f.cohortGPU != strconv.Itoa(spec.Count-1) {
		t.Errorf("cohort GPU quota = %s, want %d (existing team-a queue still holds the reservation)", f.cohortGPU, spec.Count-1)
	}
	if _, ok := f.cqs["team-a"]; !ok || f.lqs["team-a"] != "team-a" {
		t.Errorf("team-a queue/LocalQueue must be kept, cqs=%v lqs=%v", f.cqs, f.lqs)
	}
}

func TestCleanExpiredReservations_SkipsOldQueues(t *testing.T) {
	f := newFakeKueue(t)
	past := strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)
	// Expired legacy system queue (no namespace label): retired by the sync,
	// not here. Expired user-bob queue: cleaned with its namespace objects.
	f.cqs["system-demo-maas"] = map[string]string{labelUntil: past}
	f.lqs["demo-maas"] = "system-demo-maas"
	f.cqs["user-bob"] = map[string]string{labelUntil: past, labelNamespace: "user-bob"}
	f.lqs["user-bob"] = "user-bob"

	if err := cleanExpiredReservations(); err != nil {
		t.Fatalf("cleanExpiredReservations: %v", err)
	}
	calls := f.takeCalls()
	if _, ok := f.cqs["system-demo-maas"]; !ok || strings.Contains(calls, "namespaces/demo-maas/") {
		t.Errorf("system-demo-maas and demo-maas objects must be left to the sync, calls:\n%s", calls)
	}
	if _, ok := f.cqs["user-bob"]; ok {
		t.Error("expired user-bob queue not deleted")
	}
	if _, ok := f.lqs["user-bob"]; ok {
		t.Error("expired user-bob LocalQueue not deleted")
	}
}

func TestK8sListWithLabel_IncludesLegacyLabel(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("labelSelector") {
		case labelUntil:
			w.Write([]byte(`{"items":[{"metadata":{"name":"user-alice","labels":{"gpubooking.openshift.io/until":"1"}}},
				{"metadata":{"name":"user-both","labels":{"gpubooking.openshift.io/until":"2","rhai-tmm.dev/until":"2"}}}]}`))
		case "rhai-tmm.dev/until":
			w.Write([]byte(`{"items":[{"metadata":{"name":"user-bob","labels":{"rhai-tmm.dev/until":"3"}}},
				{"metadata":{"name":"user-both","labels":{"gpubooking.openshift.io/until":"2","rhai-tmm.dev/until":"2"}}}]}`))
		default:
			t.Errorf("unexpected labelSelector %q", r.URL.Query().Get("labelSelector"))
			w.Write([]byte(`{"items":[]}`))
		}
	}))
	defer ts.Close()

	origHost, origToken, origClient := k8sHost, k8sToken, k8sHTTPClient
	k8sHost, k8sToken, k8sHTTPClient = ts.URL, "test-token", ts.Client()
	defer func() { k8sHost, k8sToken, k8sHTTPClient = origHost, origToken, origClient }()

	items, err := k8sListWithLabel("/apis/kueue.x-k8s.io/v1beta1/clusterqueues", labelUntil)
	if err != nil {
		t.Fatalf("k8sListWithLabel: %v", err)
	}
	got := map[string]string{}
	for _, item := range items {
		got[item.Name] = labelValue(item.Labels, labelUntil)
	}
	want := map[string]string{"user-alice": "1", "user-both": "2", "user-bob": "3"}
	if len(items) != len(want) {
		t.Fatalf("got %d items (%v), want %d", len(items), got, len(want))
	}
	for name, until := range want {
		if got[name] != until {
			t.Errorf("%s: until = %q, want %q", name, got[name], until)
		}
	}
}

func TestNamespaceOwner(t *testing.T) {
	tests := []struct {
		name string
		meta k8sNamespaceMetadata
		want string
	}{
		{"owner label", k8sNamespaceMetadata{Labels: map[string]string{labelOwner: "alice"}, Annotations: map[string]string{"openshift.io/requester": "bob"}}, "alice"},
		{"legacy owner label", k8sNamespaceMetadata{Labels: map[string]string{"rhai-tmm.dev/owner": "alice"}}, "alice"},
		{"openshift requester", k8sNamespaceMetadata{Annotations: map[string]string{"openshift.io/requester": "bob"}}, "bob"},
		{"namespace name", k8sNamespaceMetadata{}, "team-ns"},
	}
	for _, tt := range tests {
		if got := namespaceOwner("team-ns", tt.meta); got != tt.want {
			t.Errorf("%s: namespaceOwner = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// An expired reservation with running workloads drains through its LocalQueue:
// Kueue only evicts while the LocalQueue still points at the stopped queue, so
// the drain keeps the LocalQueue (and removes only the hardware profiles) until
// nothing is admitted; then the queue and LocalQueue go together.
func TestCleanExpiredReservations_DrainKeepsLocalQueueUntilEvicted(t *testing.T) {
	f := newFakeKueue(t)
	past := strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)
	f.cqs["user-bob"] = map[string]string{labelUntil: past, labelNamespace: "user-bob"}
	f.lqs["user-bob"] = "user-bob"
	f.running["user-bob"] = 2

	// Run 1: drain starts.
	if err := cleanExpiredReservations(); err != nil {
		t.Fatalf("run 1: %v", err)
	}
	calls := f.takeCalls()
	if f.stop["user-bob"] != "HoldAndDrain" || f.cqs["user-bob"][labelDraining] != "true" {
		t.Fatalf("run 1: queue not set to HoldAndDrain, labels=%v stop=%q", f.cqs["user-bob"], f.stop["user-bob"])
	}
	if f.lqs["user-bob"] != "user-bob" {
		t.Error("run 1: reserved LocalQueue deleted at drain start; Kueue could not evict the workloads")
	}
	if !strings.Contains(calls, "DELETE /apis/infrastructure.opendatahub.io/v1/namespaces/user-bob/hardwareprofiles/reserved-gpu") {
		t.Errorf("run 1: reserved hardware profiles not removed at drain start, calls:\n%s", calls)
	}

	// Run 2: workloads still admitted: wait.
	if err := cleanExpiredReservations(); err != nil {
		t.Fatalf("run 2: %v", err)
	}
	if _, ok := f.cqs["user-bob"]; !ok || f.lqs["user-bob"] != "user-bob" {
		t.Fatal("run 2: queue or LocalQueue deleted while workloads are admitted")
	}

	// Run 3: workloads evicted and re-queued as pending: delete everything.
	f.running["user-bob"] = 0
	f.pending["user-bob"] = 2
	if err := cleanExpiredReservations(); err != nil {
		t.Fatalf("run 3: %v", err)
	}
	if _, ok := f.cqs["user-bob"]; ok {
		t.Error("run 3: drained queue not deleted (pending workloads must not hold it)")
	}
	if _, ok := f.lqs["user-bob"]; ok {
		t.Error("run 3: reserved LocalQueue not deleted with the queue")
	}
}

// A cancelled booking (namespace no longer booked) drains the same way.
func TestSyncReservations_CancelledBookingDrainKeepsLocalQueue(t *testing.T) {
	syncTestSetup(t)
	f := newFakeKueue(t)
	future := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	f.cqs["team-a"] = map[string]string{labelUntil: future, labelNamespace: "team-a"}
	f.lqs["team-a"] = "team-a"
	f.running["team-a"] = 1

	SyncReservations() // no bookings: team-a is stale, drain starts
	if f.stop["team-a"] != "HoldAndDrain" {
		t.Fatalf("sync 1: queue not set to HoldAndDrain, stop=%q", f.stop["team-a"])
	}
	if f.lqs["team-a"] != "team-a" {
		t.Error("sync 1: reserved LocalQueue deleted at drain start")
	}

	f.running["team-a"] = 0
	SyncReservations()
	if _, ok := f.cqs["team-a"]; ok {
		t.Error("sync 2: drained queue not deleted")
	}
	if _, ok := f.lqs["team-a"]; ok {
		t.Error("sync 2: reserved LocalQueue not deleted with the queue")
	}
}

// A failed status read must never count as "no workloads": nothing is deleted.
func TestRetireClusterQueue_WorkloadReadErrorDeletesNothing(t *testing.T) {
	reqs, mu := fakeAPIServer(t, map[string]struct {
		status int
		body   string
	}{
		"GET /apis/kueue.x-k8s.io/v1beta1/clusterqueues/team-a": {500, `{}`},
	})
	item := k8sResourceItem{Name: "team-a", Labels: map[string]string{labelDraining: "true", labelNamespace: "team-a", labelDrainStart: "1"}}
	if retireClusterQueue(item, "team-a", true) {
		t.Error("retireClusterQueue reported the queue deleted after a failed read")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, r := range *reqs {
		if r.Method == "DELETE" {
			t.Errorf("unexpected DELETE %s after a failed workload read", r.Path)
		}
	}
}

func TestDrainTimedOut(t *testing.T) {
	now := time.Now().UTC().Unix()
	cases := map[string]struct {
		start string
		want  bool
	}{
		"recent":  {strconv.FormatInt(now-60, 10), false},
		"expired": {strconv.FormatInt(now-drainTimeoutSeconds-60, 10), true},
		"missing": {"", true},
		"invalid": {"soon", true},
	}
	for name, c := range cases {
		labels := map[string]string{}
		if c.start != "" {
			labels[labelDrainStart] = c.start
		}
		if got := drainTimedOut(k8sResourceItem{Labels: labels}); got != c.want {
			t.Errorf("%s: drainTimedOut = %v, want %v", name, got, c.want)
		}
	}
}

func TestReservedProfileName_MIG(t *testing.T) {
	spec := func(flavor, res string) database.GPUResourceSpec {
		return database.GPUResourceSpec{Flavor: flavor, Resource: res, Type: res}
	}
	cfg := &database.GPUConfig{Resources: []database.GPUResourceSpec{
		spec("a100", "nvidia.com/gpu"),
		spec("a100", "nvidia.com/mig-3g.20gb"),
		spec("a100", "nvidia.com/mig-4g.20gb"),
		spec("a100", "nvidia.com/mig-1g.5gb"),
		spec("a100", "nvidia.com/mig-1g.5gb.me"),
		spec("a100", "nvidia.com/mig-1g.5gb-me"),
		spec("a100", "nvidia.com/mig-1g.5gb.me.all"),
		spec("h100", "nvidia.com/mig-3g.20gb"), // other flavor: no collision
	}}
	want := map[int]string{
		0: "reserved-gpu",
		1: "reserved-mig-3g-20gb",
		2: "reserved-mig-4g-20gb",
		3: "reserved-mig-5gb", // suffixed variants do not count
		4: "reserved-mig-1g-5gb-me",
		5: "reserved-mig-1g-5gb-no-me",
		6: "reserved-mig-1g-5gb-me-all",
		7: "reserved-mig-20gb", // unchanged name
	}
	seen := map[string]bool{}
	for i, w := range want {
		got := reservedProfileName(cfg, cfg.Resources[i], false)
		if got != w {
			t.Errorf("%s: got %q want %q", cfg.Resources[i].Resource, got, w)
		}
		if i != 7 && seen[got] {
			t.Errorf("duplicate name %q", got)
		}
		seen[got] = true
	}
	lone := &database.GPUConfig{Resources: []database.GPUResourceSpec{spec("a100", "nvidia.com/mig-3g.40gb")}}
	if got := reservedProfileName(lone, lone.Resources[0], true); got != "reserved-a100-mig-40gb" {
		t.Errorf("got %q", got)
	}
}
