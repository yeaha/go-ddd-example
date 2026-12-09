package httpapi

import "net/http"

// healthzResponse 是健康检查的固定响应体，构造一次后复用，避免每次请求重新编码
var healthzResponse = []byte(`{"status":"ok"}`)

// healthz 健康检查端点
func healthz() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(healthzResponse)
	}
}
