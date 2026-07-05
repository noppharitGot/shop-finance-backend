package httpapi

import (
	"log"
	"net/http"
	"time"

	"github.com/user/shop-finance-manager/internal/clock"
	"github.com/user/shop-finance-manager/internal/store"
)

type SystemHandler struct {
	Store *store.Store
}

func (h SystemHandler) HandleRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("Shop Finance Manager API is running!"))
}

func (h SystemHandler) HandleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"service":   "shop-finance-manager-api",
		"timestamp": clock.Now().Format(time.RFC3339),
	})
}

func (h SystemHandler) HandleReady(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	if h.Store == nil {
		log.Printf("system handler misconfigured: nil store")
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "degraded",
			"error":  "database unavailable",
		})
		return
	}

	if err := h.Store.Ping(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "degraded",
			"error":  "database unavailable",
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ready",
	})
}

func (h SystemHandler) HandleOCRStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "enabled",
		"message": "LINE receipt OCR intake is available for review in the dashboard.",
	})
}
