// Package api serves the REST JSON interface and mounts the Prometheus endpoint.
package api

import (
	"encoding/json"
	"net/http"

	"github.com/LoneExile/ecoflow-monitor/internal/state"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Handler builds the HTTP mux: /healthz, /state, /state/{sn}, /metrics.
func Handler(store *state.Store, reg *prometheus.Registry) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	mux.HandleFunc("GET /state", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, store.All())
	})

	mux.HandleFunc("GET /state/{sn}", func(w http.ResponseWriter, r *http.Request) {
		s, ok := store.Get(r.PathValue("sn"))
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "device not found or no data yet"})
			return
		}
		writeJSON(w, http.StatusOK, s)
	})

	mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))

	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
