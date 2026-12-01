package api

import (
	"net/http"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
)

var BookingWindowDays = 30

func ConfigHandler(w http.ResponseWriter, r *http.Request) {
	JsonResponse(w, database.GetConfig(BookingWindowDays))
}
