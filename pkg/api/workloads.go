package api

import (
	"log/slog"
	"net/http"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/kube"
)

// listPreemptedWorkloadsFn is overridden in tests.
var listPreemptedWorkloadsFn = kube.ListPreemptedWorkloads

func PreemptedWorkloadsHandler(w http.ResponseWriter, r *http.Request) {
	workloads, err := listPreemptedWorkloadsFn()
	if err != nil {
		slog.Error("failed to list preempted workloads", "error", err)
		JsonResponse(w, map[string]any{"workloads": []any{}})
		return
	}
	if workloads == nil {
		workloads = []kube.PreemptedWorkload{}
	}
	red := newRedactor(r.Context(), GetUser(r))
	for i := range workloads {
		workloads[i] = red.workload(workloads[i])
	}
	JsonResponse(w, map[string]any{"workloads": workloads})
}
