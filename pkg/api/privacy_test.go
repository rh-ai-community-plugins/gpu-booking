package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
	"github.com/rh-ai-community-plugins/gpu-booking/pkg/kube"
)

func setPrivacy(t *testing.T, p database.Privacy) {
	t.Helper()
	if err := database.SetPrivacy(context.Background(), &p.HideNamespaces, &p.HideUsers, &p.HideDescriptions); err != nil {
		t.Fatalf("SetPrivacy: %v", err)
	}
}

func insertRow(t *testing.T, b database.Booking) {
	t.Helper()
	if _, err := database.DB().Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		b.ID, b.User, b.Email, "nvidia.com/gpu", b.SlotIndex, b.Date, "full", "now", b.Source, b.Description, 0, 24, 0, b.BookingType,
	); err != nil {
		t.Fatalf("insert: %v", err)
	}
}

func TestRedactBooking(t *testing.T) {
	ns := database.Privacy{HideNamespaces: true}
	users := database.Privacy{HideUsers: true}
	descs := database.Privacy{HideDescriptions: true}
	all := database.Privacy{HideNamespaces: true, HideUsers: true, HideDescriptions: true}

	const opaque = "<opaque>"
	userRow := database.Booking{ID: "booking-1", User: "alice", Source: "reserved", Description: "training", BookingType: "user"}
	legacyEmail := userRow
	legacyEmail.Email = "alice@example.com"
	saRow := userRow
	saRow.User = "system:serviceaccount:team-x:bot"
	sysRow := database.Booking{ID: "booking-2", User: "team-x", Email: "alice", Source: "reserved", Description: "serving", BookingType: "system"}
	sysPersonal := sysRow
	sysPersonal.User = "user-alice"
	sysOwnNS := sysRow
	sysOwnNS.User = "user-testuser"
	external := database.Booking{ID: "external_team-x_l4~nvidia.com~gpu_s0_2026-01-02", User: "alice", Source: "external", Description: "team-x", BookingType: "user"}
	noRequester := external
	noRequester.User = "team-x"
	consumed := database.Booking{ID: "kueue_user-alice_l4~nvidia.com~gpu_s0_2026-01-02", User: "alice", Source: "consumed", BookingType: "user"}
	consumedNoRequester := consumed
	consumedNoRequester.User = "user-alice"
	legacyConsumed := consumedNoRequester
	legacyConsumed.ID = "kueue-user-alice-mig3g-s0-2026-01-02"
	unknownID := consumedNoRequester
	unknownID.ID = "x"

	with := func(b database.Booking, id, user, email, desc string) database.Booking {
		b.ID, b.User, b.Email, b.Description = id, user, email, desc
		return b
	}
	tests := []struct {
		name    string
		privacy database.Privacy
		in      database.Booking
		want    database.Booking
	}{
		{"visible user row", database.Privacy{}, legacyEmail, legacyEmail},
		{"visible external row", database.Privacy{}, external, external},
		{"visible row with unknown ID", database.Privacy{}, unknownID, unknownID},

		{"user row, namespaces", ns, userRow, userRow},
		{"user row, users", users, legacyEmail, with(userRow, "booking-1", hiddenUser, "", "training")},
		{"user row, descriptions", descs, userRow, with(userRow, "booking-1", "alice", "", "")},
		{"service account, namespaces", ns, saRow, with(saRow, "booking-1", hiddenUser, "", "training")},

		{"system row, namespaces", ns, sysRow, with(sysRow, "booking-2", hiddenNamespace, "alice", "serving")},
		{"system row, users", users, sysRow, with(sysRow, "booking-2", "team-x", "", "serving")},
		{"system row of a personal namespace, users", users, sysPersonal, with(sysRow, "booking-2", hiddenNamespace, "", "serving")},
		{"system row, descriptions", descs, sysRow, with(sysRow, "booking-2", "team-x", "alice", "")},
		{"system row of the viewer's namespace, namespaces", ns, sysOwnNS, sysOwnNS},
		{"system row of the viewer's namespace, all", all, sysOwnNS, with(sysRow, "booking-2", "user-testuser", "", "")},
		{"system row, all", all, sysRow, with(sysRow, "booking-2", hiddenNamespace, "", "")},

		{"external row, namespaces", ns, external, with(external, opaque, "alice", "", "")},
		{"external row, users", users, external, with(external, external.ID, hiddenUser, "", "team-x")},
		{"external row, descriptions", descs, external, external},
		{"external row without requester, namespaces", ns, noRequester, with(external, opaque, hiddenNamespace, "", "")},
		{"external row without requester, users", users, noRequester, noRequester},
		{"consumed row, users", users, consumed, with(consumed, opaque, hiddenUser, "", "")},
		{"consumed row without requester, users", users, consumedNoRequester, with(consumed, opaque, hiddenNamespace, "", "")},
		{"consumed row, descriptions", descs, consumed, consumed},
		{"legacy consumed row, namespaces", ns, legacyConsumed, with(legacyConsumed, opaque, hiddenNamespace, "", "")},
		{"unknown ID, users", users, unknownID, with(unknownID, opaque, hiddenNamespace, "", "")},
		{"unknown ID, namespaces", ns, unknownID, with(unknownID, opaque, hiddenNamespace, "", "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			red := redactor{tt.privacy, "testuser", "user-testuser"}
			got := red.booking(tt.in)
			if tt.want.ID == opaque {
				if !strings.HasPrefix(got.ID, "hidden-") || got.ID != red.booking(tt.in).ID {
					t.Errorf("ID = %q, want a stable opaque ID", got.ID)
				}
				got.ID = opaque
			}
			if got != tt.want {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}

	other := consumed
	other.ID = "kueue_user-alice_l4~nvidia.com~gpu_s1_2026-01-02"
	red := redactor{all, "testuser", "user-testuser"}
	if red.booking(consumed).ID == red.booking(other).ID {
		t.Error("different rows share an opaque ID")
	}
}

func TestRedactBookingOwnRows(t *testing.T) {
	red := redactor{database.Privacy{HideNamespaces: true, HideUsers: true, HideDescriptions: true}, "testuser", "user-testuser"}
	for name, b := range map[string]database.Booking{
		"user booking":              {ID: "booking-1", User: "testuser", Source: "reserved", Description: "d", BookingType: "user"},
		"booking created by viewer": {ID: "booking-2", User: "team-x", Email: "testuser", Source: "reserved", Description: "d", BookingType: "system"},
		"sync row, requester":       {ID: "external_team-x_gpu_s0_2026-01-02", User: "testuser", Source: "external", Description: "team-x", BookingType: "user"},
		"sync row, own namespace":   {ID: "kueue_user-testuser_gpu_s0_2026-01-02", User: "user-testuser", Source: "consumed", BookingType: "user"},
	} {
		if got := red.booking(b); got != b {
			t.Errorf("%s: got %+v, want it untouched", name, got)
		}
	}

	for name, b := range map[string]database.Booking{
		"system booking of a namespace named like the viewer": {ID: "booking-3", User: "testuser", Email: "bob", Source: "reserved", BookingType: "system"},
		"reserved booking with an empty email":                {ID: "booking-4", User: "bob", Source: "reserved", BookingType: "user"},
	} {
		if red.booking(b).User == b.User {
			t.Errorf("%s: not redacted", name)
		}
	}

	// Without an own namespace, an unknown one is still hidden.
	if !(redactor{red.Privacy, "---", ""}).hidesNamespace("") {
		t.Error("unknown namespace shown to a viewer without a namespace")
	}

	// A viewer without a name owns nothing.
	noName := redactor{red.Privacy, "", kube.UserNamespace("")}
	if got := noName.booking(database.Booking{ID: "booking-5", User: "bob", Source: "reserved"}); got.User != hiddenUser {
		t.Errorf("viewer without a name sees %q", got.User)
	}
}

func TestRedactNamespaceTemplateUsernameOnly(t *testing.T) {
	old := kube.UserNamespaceTemplate
	kube.UserNamespaceTemplate = "{username}"
	defer func() { kube.UserNamespaceTemplate = old }()

	red := redactor{database.Privacy{HideUsers: true}, "testuser", "testuser"}
	if !red.hidesNamespace("team-x") {
		t.Error("any namespace can be personal with this template: want it hidden")
	}
}

func TestRedactWorkload(t *testing.T) {
	w := kube.PreemptedWorkload{Name: "job-alice", Namespace: "team-x", Owner: "alice", Reason: "Preempted", Message: "preempted by alice", Timestamp: "t"}
	personal := w
	personal.Namespace = "user-alice"
	noRequester := w
	noRequester.Owner = "team-x"
	redacted := func(ns, owner string) kube.PreemptedWorkload {
		return kube.PreemptedWorkload{Namespace: ns, Owner: owner, Reason: "Preempted", Timestamp: "t"}
	}
	ownOwner, ownNS := w, w
	ownOwner.Owner = "testuser"
	ownNS.Namespace = "user-testuser"
	noMessage := func(w kube.PreemptedWorkload) kube.PreemptedWorkload {
		w.Message = ""
		return w
	}
	tests := []struct {
		name    string
		privacy database.Privacy
		in      kube.PreemptedWorkload
		want    kube.PreemptedWorkload
	}{
		{"visible", database.Privacy{HideDescriptions: true}, w, w},
		{"namespaces", database.Privacy{HideNamespaces: true}, w, redacted(hiddenNamespace, "alice")},
		{"users", database.Privacy{HideUsers: true}, w, redacted("team-x", hiddenUser)},
		{"users, personal namespace", database.Privacy{HideUsers: true}, personal, redacted(hiddenNamespace, hiddenUser)},
		{"no requester, namespaces", database.Privacy{HideNamespaces: true}, noRequester, redacted(hiddenNamespace, hiddenNamespace)},
		{"no requester, users", database.Privacy{HideUsers: true}, noRequester, redacted("team-x", "team-x")},
		{"own owner, visible", database.Privacy{HideDescriptions: true}, ownOwner, ownOwner},
		{"own owner, namespaces", database.Privacy{HideNamespaces: true}, ownOwner, noMessage(ownOwner)},
		{"own owner, users", database.Privacy{HideUsers: true}, ownOwner, noMessage(ownOwner)},
		{"own namespace, namespaces", database.Privacy{HideNamespaces: true}, ownNS, noMessage(ownNS)},
		{"own namespace, users", database.Privacy{HideUsers: true}, ownNS, noMessage(ownNS)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (redactor{tt.privacy, "testuser", "user-testuser"}).workload(tt.in); got != tt.want {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestPreemptedWorkloadsRedaction(t *testing.T) {
	setupTestDB(t)
	setPrivacy(t, database.Privacy{HideUsers: true, HideNamespaces: true})
	old := listPreemptedWorkloadsFn
	defer func() { listPreemptedWorkloadsFn = old }()
	listPreemptedWorkloadsFn = func() ([]kube.PreemptedWorkload, error) {
		return []kube.PreemptedWorkload{{Name: "secret-job", Namespace: "secret-ns", Owner: "secret-user", Message: "secret-msg"}}, nil
	}
	body := func(user *UserInfo) string {
		w := httptest.NewRecorder()
		PreemptedWorkloadsHandler(w, reqWithUser(httptest.NewRequest(http.MethodGet, "/workloads/preempted", nil), user))
		return w.Body.String()
	}
	if got := body(testUser()); strings.Contains(got, "secret") {
		t.Errorf("leak: %s", got)
	}
	if got := body(testAdmin()); strings.Count(got, "secret") != 4 {
		t.Errorf("admin response redacted: %s", got)
	}
}

func getBookings(t *testing.T, user *UserInfo) (body string, active map[string]string) {
	t.Helper()
	w := httptest.NewRecorder()
	GetBookings(w, reqWithUser(httptest.NewRequest(http.MethodGet, "/bookings", nil), user))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	body = w.Body.String()
	var resp struct {
		ActiveReservations map[string]string `json:"activeReservations"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	return body, resp.ActiveReservations
}

func TestGetBookingsRedaction(t *testing.T) {
	setupTestDB(t)
	today := time.Now().UTC().Format("2006-01-02")
	rows := []database.Booking{
		{ID: "booking-1", User: "alice", Description: "secret-desc", Source: "reserved", BookingType: "user"},
		{ID: "booking-2", User: "team-x", Email: "alice", Source: "reserved", BookingType: "system"},
		{ID: "booking-3", User: "testuser", Source: "reserved", BookingType: "user"},
		{ID: "booking-4", User: "team-x", Email: "testuser", Source: "reserved", BookingType: "system"},
		{ID: "booking-5", User: "team-y", Email: "alice", Source: "reserved", BookingType: "system"},
		{ID: "booking-6", User: "user-testuser", Email: "alice", Source: "reserved", BookingType: "system"},
		{ID: "external_team-z_gpu_s6_" + today, User: "alice", Description: "team-z", Source: "external", BookingType: "user"},
	}
	for i, b := range rows {
		b.SlotIndex, b.Date = i, today
		insertRow(t, b)
	}

	everyone := map[string]string{"alice": "user-alice", "testuser": "user-testuser", "team-x": "team-x", "team-y": "team-y", "user-testuser": "user-testuser"}
	// testuser keeps their own entries, whoever else booked for team-x or their namespace.
	own := map[string]string{"testuser": "user-testuser", "team-x": "team-x", "user-testuser": "user-testuser"}
	tests := []struct {
		name    string
		privacy database.Privacy
		active  map[string]string
		hidden  []string
	}{
		{"visible", database.Privacy{}, everyone, nil},
		{"namespaces", database.Privacy{HideNamespaces: true}, own, []string{"user-alice", "team-y", "team-z"}},
		{"users", database.Privacy{HideUsers: true}, map[string]string{"testuser": "user-testuser", "team-x": "team-x", "team-y": "team-y", "user-testuser": "user-testuser"}, []string{"alice"}},
		{"descriptions", database.Privacy{HideDescriptions: true}, everyone, []string{"secret-desc"}},
		{"all", database.Privacy{HideNamespaces: true, HideUsers: true, HideDescriptions: true}, own, []string{"alice", "team-y", "team-z", "secret-desc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setPrivacy(t, tt.privacy)
			body, active := getBookings(t, testUser())
			if !reflect.DeepEqual(active, tt.active) {
				t.Errorf("activeReservations = %v, want %v", active, tt.active)
			}
			for _, s := range tt.hidden {
				if strings.Contains(body, s) {
					t.Errorf("%q leaks: %s", s, body)
				}
			}

			body, active = getBookings(t, testAdmin())
			if !reflect.DeepEqual(active, everyone) || strings.Contains(body, "idden") || !strings.Contains(body, "secret-desc") {
				t.Errorf("admin response redacted: %s", body)
			}
		})
	}
}

func TestPrivacyReadFailureHidesEverything(t *testing.T) {
	setupTestDB(t)
	insertRow(t, database.Booking{ID: "booking-1", User: "alice", Description: "secret-desc", Date: time.Now().UTC().Format("2006-01-02"), Source: "reserved", BookingType: "user"})
	if _, err := database.DB().Exec("DROP TABLE settings"); err != nil {
		t.Fatal(err)
	}
	if got, want := readPrivacy(context.Background()), (database.Privacy{HideNamespaces: true, HideUsers: true, HideDescriptions: true}); got != want {
		t.Errorf("privacy = %+v, want %+v", got, want)
	}
	if body, active := getBookings(t, testUser()); len(active) != 0 || strings.Contains(body, "alice") || strings.Contains(body, "secret-desc") {
		t.Errorf("leak: %s", body)
	}
}

func postPrivacy(user *UserInfo, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	AdminPrivacyHandler(w, reqWithUser(httptest.NewRequest(http.MethodPost, "/admin/privacy", strings.NewReader(body)), user))
	return w
}

func TestAdminPrivacy(t *testing.T) {
	setupTestDB(t)

	if w := postPrivacy(testUser(), `{"hideUsers":true}`); w.Code != http.StatusForbidden {
		t.Errorf("non-admin: status = %d, want %d", w.Code, http.StatusForbidden)
	}
	if w := postPrivacy(testAdmin(), "{bad"); w.Code != http.StatusBadRequest {
		t.Errorf("invalid JSON: status = %d, want %d", w.Code, http.StatusBadRequest)
	}

	steps := []struct {
		body string
		want database.Privacy
	}{
		{`{}`, database.Privacy{}},
		{`{"hideUsers":true}`, database.Privacy{HideUsers: true}},
		{`{"hideNamespaces":true,"hideDescriptions":true}`, database.Privacy{HideNamespaces: true, HideUsers: true, HideDescriptions: true}},
		{`{"hideUsers":false}`, database.Privacy{HideNamespaces: true, HideDescriptions: true}},
	}
	for _, s := range steps {
		w := postPrivacy(testAdmin(), s.body)
		var got database.Privacy
		json.NewDecoder(w.Body).Decode(&got)
		if w.Code != http.StatusOK || got != s.want {
			t.Errorf("POST %s: status %d, privacy %+v, want %+v", s.body, w.Code, got, s.want)
		}
	}

	// The settings survive a restart and show in GET /admin.
	database.Close()
	if err := database.OpenDB(database.DBFilePath); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	AdminListBookings(w, reqWithUser(httptest.NewRequest(http.MethodGet, "/admin", nil), testAdmin()))
	var resp struct {
		Privacy database.Privacy `json:"privacy"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if want := (database.Privacy{HideNamespaces: true, HideDescriptions: true}); resp.Privacy != want {
		t.Errorf("GET /admin privacy = %+v, want %+v", resp.Privacy, want)
	}

	// Another database (an import) brings its own settings.
	if err := database.OpenDB(filepath.Join(t.TempDir(), "other.db")); err != nil {
		t.Fatal(err)
	}
	if got := readPrivacy(context.Background()); got != (database.Privacy{}) {
		t.Errorf("privacy of a new database = %+v, want everything visible", got)
	}
	hide := true
	if err := database.SetPrivacy(context.Background(), nil, &hide, nil); err != nil {
		t.Fatal(err)
	}
	if got := readPrivacy(context.Background()); got != (database.Privacy{HideUsers: true}) {
		t.Errorf("privacy = %+v, want only users hidden", got)
	}
}

func TestAdminPrivacyReadBackFailure(t *testing.T) {
	setupTestDB(t)
	// A NULL value: nothing to write for {}, but the read fails.
	if _, err := database.DB().Exec("DROP TABLE settings; CREATE TABLE settings (key TEXT, value TEXT); INSERT INTO settings VALUES ('hide_users', NULL)"); err != nil {
		t.Fatal(err)
	}
	w := postPrivacy(testAdmin(), `{}`)
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "hideUsers") {
		t.Errorf("status = %d, body %s, want 500 and no settings", w.Code, w.Body)
	}
}

// Guessing the ID of a hidden sync row, or a namespace, confirms nothing.
func TestHiddenNamesAreNotConfirmed(t *testing.T) {
	setupTestDB(t)
	const id = "kueue_team-x_gpu_s0_2026-01-02"
	insertRow(t, database.Booking{ID: id, User: "team-x", Date: "2026-01-02", Source: "consumed", BookingType: "user"})
	oldExists, oldAdmin := namespaceExistsFn, namespaceAdminFn
	defer func() { namespaceExistsFn, namespaceAdminFn = oldExists, oldAdmin }()
	namespaceExistsFn = func(ns string) (bool, error) { return ns == "team-x", nil }
	namespaceAdminFn = func(_ context.Context, u *UserInfo, _ string) (bool, error) { return u.IsAdmin, nil }

	cancel := func(user *UserInfo) int {
		w := httptest.NewRecorder()
		DeleteBooking(w, reqWithUser(httptest.NewRequest(http.MethodDelete, "/bookings?id="+id, nil), user))
		return w.Code
	}
	bulk := func() string {
		w := httptest.NewRecorder()
		BulkCancelHandler(w, reqWithUser(httptest.NewRequest(http.MethodDelete, "/bookings/bulk/cancel", strings.NewReader(`{"ids":["`+id+`"]}`)), testUser()))
		return w.Body.String()
	}
	target := func(ns string) int {
		_, status := validateSystemBookingTarget(context.Background(), testUser(), ns)
		return status
	}

	if got := cancel(testUser()); got != http.StatusForbidden {
		t.Errorf("visible: cancel = %d", got)
	}
	if got := bulk(); !strings.Contains(got, "consumed_booking") {
		t.Errorf("visible: bulk cancel = %s", got)
	}
	if got := target("missing"); got != http.StatusBadRequest {
		t.Errorf("visible: missing target = %d", got)
	}

	setPrivacy(t, database.Privacy{HideNamespaces: true})
	if got := cancel(testUser()); got != http.StatusNotFound {
		t.Errorf("hidden: cancel = %d", got)
	}
	if got := cancel(testAdmin()); got != http.StatusForbidden {
		t.Errorf("admin: cancel = %d", got)
	}
	if got := bulk(); !strings.Contains(got, "not_found") {
		t.Errorf("hidden: bulk cancel = %s", got)
	}
	if m, e := target("missing"), target("team-x"); m != http.StatusForbidden || e != http.StatusForbidden {
		t.Errorf("hidden: missing target = %d, existing = %d, want both 403", m, e)
	}
}
