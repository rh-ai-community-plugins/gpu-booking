package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

func TestCreateBooking(t *testing.T) {
	setupTestDB(t)

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	body := `{"resource":"nvidia.com/gpu","slotIndex":0,"date":"` + date + `","slotType":"full","description":"test","startHour":0,"endHour":24}`

	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	CreateBooking(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusCreated, w.Body.String())
	}

	var b database.Booking
	if err := json.NewDecoder(w.Body).Decode(&b); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if b.User != "testuser" {
		t.Errorf("User = %q, want testuser", b.User)
	}
	if b.Resource != "nvidia.com/gpu" {
		t.Errorf("Resource = %q, want nvidia.com/gpu", b.Resource)
	}
	if b.Source != database.SourceReserved {
		t.Errorf("Source = %q, want reserved", b.Source)
	}
}

func TestCreateBookingInvalidResource(t *testing.T) {
	setupTestDB(t)

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	body := `{"resource":"fake/gpu","slotIndex":0,"date":"` + date + `","slotType":"full"}`

	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	CreateBooking(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestCreateBookingInvalidSlotType(t *testing.T) {
	setupTestDB(t)

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	body := `{"resource":"nvidia.com/gpu","slotIndex":0,"date":"` + date + `","slotType":"partial"}`

	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	CreateBooking(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestCreateBookingInvalidSlotIndex(t *testing.T) {
	setupTestDB(t)

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	body := `{"resource":"nvidia.com/gpu","slotIndex":99,"date":"` + date + `","slotType":"full"}`

	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	CreateBooking(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestCreateBookingInvalidDate(t *testing.T) {
	setupTestDB(t)

	body := `{"resource":"nvidia.com/gpu","slotIndex":0,"date":"2020-01-01","slotType":"full"}`

	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	CreateBooking(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestCreateBookingConflict(t *testing.T) {
	setupTestDB(t)

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	body := `{"resource":"nvidia.com/gpu","slotIndex":0,"date":"` + date + `","slotType":"full"}`

	// First booking
	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()
	CreateBooking(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("first booking: status = %d", w.Code)
	}

	// Duplicate should conflict
	req = httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w = httptest.NewRecorder()
	CreateBooking(w, req)
	if w.Code != http.StatusConflict {
		t.Errorf("duplicate: status = %d, want %d", w.Code, http.StatusConflict)
	}
}

func TestCreateBookingDescriptionTruncation(t *testing.T) {
	setupTestDB(t)

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	longDesc := strings.Repeat("x", 200)
	body := `{"resource":"nvidia.com/gpu","slotIndex":0,"date":"` + date + `","slotType":"full","description":"` + longDesc + `"}`

	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	CreateBooking(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d", w.Code)
	}

	var b database.Booking
	json.NewDecoder(w.Body).Decode(&b)
	if len(b.Description) != 160 {
		t.Errorf("description length = %d, want 160", len(b.Description))
	}
}

func TestCreateBookingHourClamping(t *testing.T) {
	setupTestDB(t)

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	body := `{"resource":"nvidia.com/gpu","slotIndex":0,"date":"` + date + `","slotType":"full","startHour":-5,"endHour":99}`

	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	CreateBooking(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d", w.Code)
	}

	var b database.Booking
	json.NewDecoder(w.Body).Decode(&b)
	if b.StartHour != 0 {
		t.Errorf("StartHour = %d, want 0", b.StartHour)
	}
	if b.EndHour != 24 {
		t.Errorf("EndHour = %d, want 24", b.EndHour)
	}
}

func TestCreateBookingEvictsConsumed(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")

	// Insert a consumed booking directly
	_, err := db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"consumed-1", "kueue-user", "", "nvidia.com/gpu", 0, date, "full", "now", database.SourceConsumed, "", 0, 24, 0, database.BookingTypeUser,
	)
	if err != nil {
		t.Fatalf("insert consumed: %v", err)
	}

	body := `{"resource":"nvidia.com/gpu","slotIndex":0,"date":"` + date + `","slotType":"full"}`
	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	CreateBooking(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusCreated, w.Body.String())
	}

	// Consumed booking should be gone
	var count int
	db.QueryRow("SELECT COUNT(*) FROM bookings WHERE id = 'consumed-1'").Scan(&count)
	if count != 0 {
		t.Error("consumed booking should have been evicted")
	}
}

func TestCreateBookingInvalidJSON(t *testing.T) {
	setupTestDB(t)

	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader("{bad"))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	CreateBooking(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestGetBookings(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	today := time.Now().UTC().Format("2006-01-02")
	_, err := db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"booking-1", "testuser", "", "nvidia.com/gpu", 0, today, "full", "now", database.SourceReserved, "desc", 0, 24, 0, database.BookingTypeUser,
	)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/bookings", nil)
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	GetBookings(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}

	var resp struct {
		Bookings           []database.Booking `json:"bookings"`
		ActiveReservations map[string]string  `json:"activeReservations"`
		CurrentUser        string             `json:"currentUser"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Bookings) != 1 {
		t.Errorf("bookings count = %d, want 1", len(resp.Bookings))
	}
	if resp.CurrentUser != "testuser" {
		t.Errorf("currentUser = %q, want testuser", resp.CurrentUser)
	}
	if _, ok := resp.ActiveReservations["testuser"]; !ok {
		t.Error("expected testuser in activeReservations")
	}
}

// The active reservation shown in the UI must use the same sanitized name as
// the ClusterQueue the sync creates.
func TestGetBookingsActiveReservationSanitizedName(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	today := time.Now().UTC().Format("2006-01-02")
	_, err := db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"booking-1", "Alice.Smith@example.com", "", "nvidia.com/gpu", 0, today, "full", "now", database.SourceReserved, "desc", 0, 24, 0, database.BookingTypeUser,
	)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	req := reqWithUser(httptest.NewRequest(http.MethodGet, "/bookings", nil), testUser())
	w := httptest.NewRecorder()
	GetBookings(w, req)

	var resp struct {
		ActiveReservations map[string]string `json:"activeReservations"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := resp.ActiveReservations["Alice.Smith@example.com"]; got != "user-alice-smith" {
		t.Errorf("activeReservations = %q, want user-alice-smith", got)
	}
}

func TestGetBookingsEmpty(t *testing.T) {
	setupTestDB(t)

	req := httptest.NewRequest(http.MethodGet, "/bookings", nil)
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	GetBookings(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}

	var resp struct {
		Bookings []database.Booking `json:"bookings"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Bookings) != 0 {
		t.Errorf("bookings count = %d, want 0", len(resp.Bookings))
	}
}

func TestDeleteBooking(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	today := time.Now().Format("2006-01-02")
	db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"booking-1", "testuser", "", "nvidia.com/gpu", 0, today, "full", "now", database.SourceReserved, "", 0, 24, 0, database.BookingTypeUser,
	)

	req := httptest.NewRequest(http.MethodDelete, "/bookings?id=booking-1", nil)
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	DeleteBooking(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d; body = %s", w.Code, http.StatusOK, w.Body.String())
	}
}

func TestDeleteBookingNotFound(t *testing.T) {
	setupTestDB(t)

	req := httptest.NewRequest(http.MethodDelete, "/bookings?id=booking-999", nil)
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	DeleteBooking(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestDeleteBookingMissingID(t *testing.T) {
	setupTestDB(t)

	req := httptest.NewRequest(http.MethodDelete, "/bookings", nil)
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	DeleteBooking(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestDeleteBookingForbiddenOtherUser(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	today := time.Now().Format("2006-01-02")
	db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"booking-1", "alice", "", "nvidia.com/gpu", 0, today, "full", "now", database.SourceReserved, "", 0, 24, 0, database.BookingTypeUser,
	)

	req := httptest.NewRequest(http.MethodDelete, "/bookings?id=booking-1", nil)
	req = reqWithUser(req, &UserInfo{Username: "bob", IsAdmin: false})
	w := httptest.NewRecorder()

	DeleteBooking(w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
	}
}

func TestDeleteBookingAdminCanDeleteOthers(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	today := time.Now().Format("2006-01-02")
	db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"booking-1", "alice", "", "nvidia.com/gpu", 0, today, "full", "now", database.SourceReserved, "", 0, 24, 0, database.BookingTypeUser,
	)

	req := httptest.NewRequest(http.MethodDelete, "/bookings?id=booking-1", nil)
	req = reqWithUser(req, testAdmin())
	w := httptest.NewRecorder()

	DeleteBooking(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}
}

func TestDeleteBookingConsumedForbidden(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	today := time.Now().Format("2006-01-02")
	db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"booking-1", "testuser", "", "nvidia.com/gpu", 0, today, "full", "now", database.SourceConsumed, "", 0, 24, 0, database.BookingTypeUser,
	)

	req := httptest.NewRequest(http.MethodDelete, "/bookings?id=booking-1", nil)
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	DeleteBooking(w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
	}
}

func TestBulkCancelHandler(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	today := time.Now().Format("2006-01-02")
	for i := 0; i < 3; i++ {
		db.Exec(
			"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			"booking-"+string(rune('1'+i)), "testuser", "", "nvidia.com/gpu", i, today, "full", "now", database.SourceReserved, "", 0, 24, 0, database.BookingTypeUser,
		)
	}

	body := `{"ids":["booking-1","booking-2","booking-3"]}`
	req := httptest.NewRequest(http.MethodDelete, "/bookings/bulk/cancel", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkCancelHandler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d; body = %s", w.Code, w.Body.String())
	}

	var resp struct {
		Deleted []string `json:"deleted"`
		Errors  []string `json:"errors"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Deleted) != 3 {
		t.Errorf("deleted count = %d, want 3", len(resp.Deleted))
	}
}

func TestBulkCancelHandlerEmptyIDs(t *testing.T) {
	setupTestDB(t)

	body := `{"ids":[]}`
	req := httptest.NewRequest(http.MethodDelete, "/bookings/bulk/cancel", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkCancelHandler(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestBulkCancelHandlerInvalidID(t *testing.T) {
	setupTestDB(t)

	body := `{"ids":["bad; DROP TABLE bookings"]}`
	req := httptest.NewRequest(http.MethodDelete, "/bookings/bulk/cancel", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkCancelHandler(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestBulkBookingHandler(t *testing.T) {
	setupTestDB(t)

	start := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	end := time.Now().AddDate(0, 0, 2).Format("2006-01-02")
	body := `{"resources":{"nvidia.com/gpu":2},"startDate":"` + start + `","endDate":"` + end + `","description":"bulk test","startHour":0,"endHour":24}`

	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusCreated, w.Body.String())
	}

	var resp struct {
		Bookings []database.Booking `json:"bookings"`
		Errors   []string           `json:"errors"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	// 2 GPUs * 2 days = 4 bookings
	if len(resp.Bookings) != 4 {
		t.Errorf("bookings count = %d, want 4", len(resp.Bookings))
	}
}

func TestBulkBookingHandlerMissingFields(t *testing.T) {
	setupTestDB(t)

	body := `{"resources":{},"startDate":"","endDate":""}`
	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestBulkBookingHandlerInvalidDateRange(t *testing.T) {
	setupTestDB(t)

	body := `{"resources":{"nvidia.com/gpu":1},"startDate":"2025-04-30","endDate":"2025-04-28"}`
	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestDeleteBookingInvalidID(t *testing.T) {
	setupTestDB(t)

	req := httptest.NewRequest(http.MethodDelete, "/bookings?id=invalid;DROP+TABLE", nil)
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	DeleteBooking(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestBulkCancelHandlerMixedOwnership(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	today := time.Now().Format("2006-01-02")
	// testuser owns booking-1, alice owns booking-2
	db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"booking-1", "testuser", "", "nvidia.com/gpu", 0, today, "full", "now", database.SourceReserved, "", 0, 24, 0, database.BookingTypeUser,
	)
	db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"booking-2", "alice", "", "nvidia.com/gpu", 1, today, "full", "now", database.SourceReserved, "", 0, 24, 0, database.BookingTypeUser,
	)

	body := `{"ids":["booking-1","booking-2"]}`
	req := httptest.NewRequest(http.MethodDelete, "/bookings/bulk/cancel", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkCancelHandler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}

	var resp struct {
		Deleted []string `json:"deleted"`
		Errors  []string `json:"errors"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Deleted) != 1 {
		t.Errorf("deleted = %d, want 1 (own booking only)", len(resp.Deleted))
	}
	if len(resp.Errors) != 1 {
		t.Errorf("errors = %d, want 1 (forbidden for alice's booking)", len(resp.Errors))
	}
}

func TestBulkCancelHandlerConsumedBooking(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	today := time.Now().Format("2006-01-02")
	db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"booking-1", "testuser", "", "nvidia.com/gpu", 0, today, "full", "now", database.SourceConsumed, "", 0, 24, 0, database.BookingTypeUser,
	)

	body := `{"ids":["booking-1"]}`
	req := httptest.NewRequest(http.MethodDelete, "/bookings/bulk/cancel", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkCancelHandler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}

	var resp struct {
		Deleted []string `json:"deleted"`
		Errors  []string `json:"errors"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Deleted) != 0 {
		t.Errorf("deleted = %d, want 0", len(resp.Deleted))
	}
	if len(resp.Errors) != 1 {
		t.Errorf("errors = %d, want 1 (consumed_booking)", len(resp.Errors))
	}
}

func TestBulkCancelHandlerNotFound(t *testing.T) {
	setupTestDB(t)

	body := `{"ids":["booking-999"]}`
	req := httptest.NewRequest(http.MethodDelete, "/bookings/bulk/cancel", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkCancelHandler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}

	var resp struct {
		Deleted []string `json:"deleted"`
		Errors  []string `json:"errors"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Errors) != 1 {
		t.Errorf("errors = %d, want 1 (not_found)", len(resp.Errors))
	}
}

func TestBulkCancelHandlerInvalidJSON(t *testing.T) {
	setupTestDB(t)

	req := httptest.NewRequest(http.MethodDelete, "/bookings/bulk/cancel", strings.NewReader("{bad"))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkCancelHandler(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestBulkBookingHandlerEvictsConsumed(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	// Fill slot 0 with a consumed booking
	db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"consumed-1", "kueue-user", "", "nvidia.com/gpu", 0, date, "full", "now", database.SourceConsumed, "", 0, 24, 0, database.BookingTypeUser,
	)

	body := `{"resources":{"nvidia.com/gpu":1},"startDate":"` + date + `","endDate":"` + date + `","description":"","startHour":0,"endHour":24}`
	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d; body = %s", w.Code, w.Body.String())
	}

	// Consumed booking should be evicted
	var count int
	db.QueryRow("SELECT COUNT(*) FROM bookings WHERE id = 'consumed-1'").Scan(&count)
	if count != 0 {
		t.Error("consumed booking should have been evicted")
	}
}

func TestBulkBookingHandlerAllSlotsTaken(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	// Fill all 8 GPU slots with reserved bookings
	for i := range 8 {
		db.Exec(
			"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			fmt.Sprintf("existing-%d", i), "alice", "", "nvidia.com/gpu", i, date, "full", "now", database.SourceReserved, "", 0, 24, 0, database.BookingTypeUser,
		)
	}

	body := `{"resources":{"nvidia.com/gpu":1},"startDate":"` + date + `","endDate":"` + date + `","description":"","startHour":0,"endHour":24}`
	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusConflict {
		t.Errorf("status = %d, want %d", w.Code, http.StatusConflict)
	}
}

func TestBulkBookingHandlerPartialSlots(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	// Fill 7 of 8 slots
	for i := range 7 {
		db.Exec(
			"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			fmt.Sprintf("existing-%d", i), "alice", "", "nvidia.com/gpu", i, date, "full", "now", database.SourceReserved, "", 0, 24, 0, database.BookingTypeUser,
		)
	}

	// Request 3, only 1 available
	body := `{"resources":{"nvidia.com/gpu":3},"startDate":"` + date + `","endDate":"` + date + `","description":"","startHour":0,"endHour":24}`
	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d; body = %s", w.Code, w.Body.String())
	}

	var resp struct {
		Bookings []database.Booking `json:"bookings"`
		Errors   []string           `json:"errors"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Bookings) != 1 {
		t.Errorf("bookings = %d, want 1 (only 1 slot available)", len(resp.Bookings))
	}
	if len(resp.Errors) != 1 {
		t.Errorf("errors = %d, want 1 (partial availability)", len(resp.Errors))
	}
}

func TestBulkBookingHandlerInvalidJSON(t *testing.T) {
	setupTestDB(t)

	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader("{bad"))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestBulkBookingHandlerHourClamping(t *testing.T) {
	setupTestDB(t)

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	body := `{"resources":{"nvidia.com/gpu":1},"startDate":"` + date + `","endDate":"` + date + `","description":"","startHour":-10,"endHour":50}`
	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d", w.Code)
	}

	var resp struct {
		Bookings []database.Booking `json:"bookings"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Bookings) != 1 {
		t.Fatalf("bookings = %d, want 1", len(resp.Bookings))
	}
	if resp.Bookings[0].StartHour != 0 {
		t.Errorf("StartHour = %d, want 0", resp.Bookings[0].StartHour)
	}
	if resp.Bookings[0].EndHour != 24 {
		t.Errorf("EndHour = %d, want 24", resp.Bookings[0].EndHour)
	}
}

func TestBulkBookingHandlerDescriptionTruncation(t *testing.T) {
	setupTestDB(t)

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	longDesc := strings.Repeat("d", 200)
	body := `{"resources":{"nvidia.com/gpu":1},"startDate":"` + date + `","endDate":"` + date + `","description":"` + longDesc + `","startHour":0,"endHour":24}`
	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d", w.Code)
	}

	var resp struct {
		Bookings []database.Booking `json:"bookings"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Bookings[0].Description) != 160 {
		t.Errorf("description length = %d, want 160", len(resp.Bookings[0].Description))
	}
}

func TestBulkBookingHandlerInvalidResource(t *testing.T) {
	setupTestDB(t)

	start := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	body := `{"resources":{"fake/gpu":1},"startDate":"` + start + `","endDate":"` + start + `"}`
	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestCreateBookingHalfHourOffset(t *testing.T) {
	setupTestDB(t)

	// IST user (UTC+5.5) sends utcOffset: 5.5 — previously Math.round truncated this to 6.
	// Verify the float offset is accepted, stored, and returned correctly.
	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	body := `{"resource":"nvidia.com/gpu","slotIndex":0,"date":"` + date + `","slotType":"full","startHour":0,"endHour":24,"utcOffset":5.5}`

	req := httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	CreateBooking(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusCreated, w.Body.String())
	}

	var b database.Booking
	if err := json.NewDecoder(w.Body).Decode(&b); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if b.UtcOffset != 5.5 {
		t.Errorf("UtcOffset = %v, want 5.5", b.UtcOffset)
	}
}

func TestBulkBookingHalfHourOffset(t *testing.T) {
	setupTestDB(t)

	// Nepal (UTC+5.75) bulk booking with fractional offset.
	start := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	body := `{"resources":{"nvidia.com/gpu":1},"startDate":"` + start + `","endDate":"` + start + `","startHour":0,"endHour":24,"utcOffset":5.75}`

	req := httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body))
	req = reqWithUser(req, testUser())
	w := httptest.NewRecorder()

	BulkBookingHandler(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusCreated, w.Body.String())
	}

	var resp struct {
		Bookings []database.Booking `json:"bookings"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Bookings) == 0 {
		t.Fatal("expected at least one booking")
	}
	if resp.Bookings[0].UtcOffset != 5.75 {
		t.Errorf("UtcOffset = %v, want 5.75", resp.Bookings[0].UtcOffset)
	}
}

func TestBulkBookingHandlerPreferredSlotOverridesConsumed(t *testing.T) {
	setupTestDB(t)
	db := database.DB()

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	// Unit 0 is free, unit 2 is consumed: Override on unit 2 must replace it.
	db.Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		"consumed-2", "kueue-user", "", "nvidia.com/gpu", 2, date, "full", "now", database.SourceConsumed, "", 0, 24, 0, database.BookingTypeUser,
	)

	body := `{"resources":{"nvidia.com/gpu":1},"startDate":"` + date + `","endDate":"` + date + `","startHour":0,"endHour":24,"preferredSlots":{"nvidia.com/gpu":2}}`
	w := httptest.NewRecorder()
	BulkBookingHandler(w, reqWithUser(httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body)), testUser()))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d; body = %s", w.Code, w.Body.String())
	}
	var resp struct {
		Bookings []database.Booking `json:"bookings"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Bookings) != 1 || resp.Bookings[0].SlotIndex != 2 {
		t.Fatalf("bookings = %+v, want one booking on unit 2", resp.Bookings)
	}
	var n int
	db.QueryRow("SELECT COUNT(*) FROM bookings WHERE id = 'consumed-2'").Scan(&n)
	if n != 0 {
		t.Error("consumed booking on unit 2 was not replaced")
	}
}

func TestBulkBookingHandlerRejectsDatesOutsideWindow(t *testing.T) {
	setupTestDB(t)
	for _, date := range []string{
		time.Now().AddDate(0, 0, -3).Format("2006-01-02"),
		time.Now().AddDate(0, 0, BookingWindowDays+3).Format("2006-01-02"),
	} {
		body := `{"resources":{"nvidia.com/gpu":1},"startDate":"` + date + `","endDate":"` + date + `"}`
		w := httptest.NewRecorder()
		BulkBookingHandler(w, reqWithUser(httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body)), testUser()))
		if w.Code != http.StatusBadRequest {
			t.Errorf("date %s: status = %d, want 400; body = %s", date, w.Code, w.Body.String())
		}
	}
}

// insertExternal adds an external row: a GPU in use by a pod outside Kueue.
func insertExternal(t *testing.T, slot int, date string) string {
	t.Helper()
	id := fmt.Sprintf("external_serving_nvidia.com~gpu_s%d_%s", slot, date)
	if _, err := database.DB().Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		id, "serving-owner", "", "nvidia.com/gpu", slot, date, "full", "now", database.SourceExternal, "", 0, 24, 0, database.BookingTypeUser,
	); err != nil {
		t.Fatalf("insert external: %v", err)
	}
	return id
}

func externalExists(t *testing.T, id string) bool {
	t.Helper()
	var n int
	database.DB().QueryRow("SELECT COUNT(*) FROM bookings WHERE id = ? AND source = ?", id, database.SourceExternal).Scan(&n)
	return n == 1
}

func TestCreateBookingExternalSlotTaken(t *testing.T) {
	setupTestDB(t)
	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	id := insertExternal(t, 0, date)

	body := `{"resource":"nvidia.com/gpu","slotIndex":0,"date":"` + date + `","slotType":"full"}`
	w := httptest.NewRecorder()
	CreateBooking(w, reqWithUser(httptest.NewRequest(http.MethodPost, "/bookings", strings.NewReader(body)), testUser()))

	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "slot_taken") {
		t.Fatalf("status = %d, body = %s; want 409 slot_taken", w.Code, w.Body.String())
	}
	if !externalExists(t, id) {
		t.Error("external row evicted")
	}
}

func TestBulkBookingHandlerSkipsExternal(t *testing.T) {
	setupTestDB(t)
	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	id := insertExternal(t, 0, date)

	// The clicked unit (preferred) is the external one: the next unit is booked.
	body := `{"resources":{"nvidia.com/gpu":1},"preferredSlots":{"nvidia.com/gpu":0},"startDate":"` + date + `","endDate":"` + date + `","startHour":0,"endHour":24}`
	w := httptest.NewRecorder()
	BulkBookingHandler(w, reqWithUser(httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body)), testUser()))

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d; body = %s", w.Code, w.Body.String())
	}
	var resp struct {
		Bookings []database.Booking `json:"bookings"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Bookings) != 1 || resp.Bookings[0].SlotIndex != 1 {
		t.Errorf("bookings = %+v, want one on unit 1", resp.Bookings)
	}
	if !externalExists(t, id) {
		t.Error("external row evicted")
	}
}

func TestBulkBookingHandlerExternalFillsAll(t *testing.T) {
	setupTestDB(t)
	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	for i := range 8 {
		insertExternal(t, i, date)
	}

	body := `{"resources":{"nvidia.com/gpu":1},"startDate":"` + date + `","endDate":"` + date + `","startHour":0,"endHour":24}`
	w := httptest.NewRecorder()
	BulkBookingHandler(w, reqWithUser(httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body)), testUser()))

	if w.Code != http.StatusConflict {
		t.Errorf("status = %d, want %d", w.Code, http.StatusConflict)
	}
}

func TestDeleteBookingExternalForbidden(t *testing.T) {
	setupTestDB(t)
	id := insertExternal(t, 0, time.Now().Format("2006-01-02"))

	w := httptest.NewRecorder()
	DeleteBooking(w, reqWithUser(httptest.NewRequest(http.MethodDelete, "/bookings?id="+id, nil), testUser()))

	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "external_booking") {
		t.Errorf("status = %d, body = %s; want 403 external_booking", w.Code, w.Body.String())
	}
	if !externalExists(t, id) {
		t.Error("external row deleted")
	}
}

func TestBulkCancelHandlerExternalBooking(t *testing.T) {
	setupTestDB(t)
	id := insertExternal(t, 0, time.Now().Format("2006-01-02"))

	w := httptest.NewRecorder()
	BulkCancelHandler(w, reqWithUser(httptest.NewRequest(http.MethodDelete, "/bookings/bulk/cancel", strings.NewReader(`{"ids":["`+id+`"]}`)), testUser()))

	var resp struct {
		Deleted []string `json:"deleted"`
		Errors  []string `json:"errors"`
	}
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Deleted) != 0 || len(resp.Errors) != 1 || !strings.HasSuffix(resp.Errors[0], ": external_booking") {
		t.Errorf("resp = %+v, want one external_booking error", resp)
	}
	if !externalExists(t, id) {
		t.Error("external row deleted")
	}
}

func TestAdminDeleteBookingExternalRefused(t *testing.T) {
	setupTestDB(t)
	id := insertExternal(t, 0, time.Now().Format("2006-01-02"))

	w := httptest.NewRecorder()
	AdminDeleteBooking(w, reqWithUser(httptest.NewRequest(http.MethodDelete, "/admin/bookings?id="+id, nil), testAdmin()))

	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "external_booking") {
		t.Errorf("status = %d, body = %s; want 403 external_booking", w.Code, w.Body.String())
	}
	if !externalExists(t, id) {
		t.Error("external row deleted")
	}
}

func bulkEdit(t *testing.T, user *UserInfo, id, date string, count int) *httptest.ResponseRecorder {
	t.Helper()
	body := fmt.Sprintf(`{"resources":{"nvidia.com/gpu":%d},"startDate":"%s","endDate":"%s","description":"edited","startHour":0,"endHour":24,"replaceId":"%s"}`, count, date, date, id)
	w := httptest.NewRecorder()
	BulkBookingHandler(w, reqWithUser(httptest.NewRequest(http.MethodPost, "/bookings/bulk", strings.NewReader(body)), user))
	return w
}

func insertReserved(t *testing.T, id, owner, email string, slot int, date, bookingType string) {
	t.Helper()
	if _, err := database.DB().Exec(
		"INSERT INTO bookings ("+database.BookingColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		id, owner, email, "nvidia.com/gpu", slot, date, "full", "now", database.SourceReserved, "", 0, 24, 0, bookingType,
	); err != nil {
		t.Fatal(err)
	}
}

func countBookings(t *testing.T, where string, args ...any) int {
	t.Helper()
	var n int
	if err := database.DB().QueryRow("SELECT COUNT(*) FROM bookings WHERE "+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestBulkBookingHandlerEdit(t *testing.T) {
	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")

	t.Run("replaces the booking on a full day", func(t *testing.T) {
		setupTestDB(t)
		insertReserved(t, "booking-1", "testuser", "", 0, date, database.BookingTypeUser)
		for i := 1; i < 8; i++ {
			insertReserved(t, fmt.Sprintf("booking-%d", i+1), "alice", "", i, date, database.BookingTypeUser)
		}
		if w := bulkEdit(t, testUser(), "booking-1", date, 1); w.Code != http.StatusCreated {
			t.Fatalf("status = %d; body = %s", w.Code, w.Body.String())
		}
		if countBookings(t, "id = 'booking-1'") != 0 || countBookings(t, "user = 'testuser' AND description = 'edited'") != 1 {
			t.Error("original not replaced by the edited booking")
		}
	})

	t.Run("keeps the original when not everything fits", func(t *testing.T) {
		setupTestDB(t)
		insertReserved(t, "booking-1", "testuser", "", 0, date, database.BookingTypeUser)
		for i := 1; i < 7; i++ {
			insertReserved(t, fmt.Sprintf("booking-%d", i+1), "alice", "", i, date, database.BookingTypeUser)
		}
		// 2 units free once the original is released
		if w := bulkEdit(t, testUser(), "booking-1", date, 3); w.Code != http.StatusConflict {
			t.Fatalf("status = %d; body = %s", w.Code, w.Body.String())
		}
		if countBookings(t, "id = 'booking-1'") != 1 || countBookings(t, "user = 'testuser'") != 1 {
			t.Error("original booking changed by a refused edit")
		}
	})

	t.Run("keeps the original when nothing is requested", func(t *testing.T) {
		setupTestDB(t)
		insertReserved(t, "booking-1", "testuser", "", 0, date, database.BookingTypeUser)
		if w := bulkEdit(t, testUser(), "booking-1", date, 0); w.Code != http.StatusConflict {
			t.Fatalf("status = %d; body = %s", w.Code, w.Body.String())
		}
		if countBookings(t, "id = 'booking-1'") != 1 {
			t.Error("original booking removed")
		}
	})

	t.Run("refuses bookings that are not the user's own", func(t *testing.T) {
		setupTestDB(t)
		insertReserved(t, "booking-1", "alice", "", 0, date, database.BookingTypeUser)
		insertReserved(t, "booking-2", "team-a", "testuser", 1, date, database.BookingTypeSystem)
		insertReserved(t, "booking-3", "testuser", "", 2, date, database.BookingTypeUser)
		insertReserved(t, "booking-4", "testuser", "", 3, date, database.BookingTypeSystem)
		if _, err := database.DB().Exec("UPDATE bookings SET source = ? WHERE id = 'booking-3'", database.SourceConsumed); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			id   string
			user *UserInfo
		}{{"booking-3", testUser()}, {"booking-4", testUser()}, {"booking-1", testUser()}, {"booking-1", testAdmin()}, {"booking-2", testUser()}, {"booking-9", testUser()}} {
			if w := bulkEdit(t, tc.user, tc.id, date, 1); w.Code != http.StatusNotFound {
				t.Errorf("%s by %s: status = %d, want 404", tc.id, tc.user.Username, w.Code)
			}
		}
		if countBookings(t, "1 = 1") != 4 {
			t.Error("bookings changed by refused edits")
		}
		if w := bulkEdit(t, testUser(), "bad id", date, 1); w.Code != http.StatusBadRequest {
			t.Errorf("invalid id: status = %d, want 400", w.Code)
		}
	})
}
