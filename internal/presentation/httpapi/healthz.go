package httpapi

import (
	"encoding/json"
	"net/http"

	"ddd-example/pkg/logger"
)

// healthz 健康检查端点
func healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	if err := json.NewEncoder(w).Encode(map[string]string{"status": "ok"}); err != nil {
		logger.Error(r.Context(), "send healthz response", "error", err)
	}
}
