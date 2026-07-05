package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"github.com/user/shop-finance-manager/internal/auth"
	"github.com/user/shop-finance-manager/internal/finance"
	"github.com/user/shop-finance-manager/internal/store"
)

type FinanceHandler struct {
	Store           *store.Store
	UserFromContext func(context.Context) auth.Claims
}

func (h FinanceHandler) HandleTransactions(w http.ResponseWriter, r *http.Request) {
	user := claimsFromContext(r.Context(), h.UserFromContext)

	switch r.Method {
	case http.MethodGet:
		limit := 12
		if raw := r.URL.Query().Get("limit"); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 100 {
				limit = parsed
			}
		}

		transactions, err := h.Store.ListTransactions(user.UserID, limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to load transactions")
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"transactions": transactions})
	case http.MethodPost:
		var req finance.TransactionInput
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		transaction, err := h.Store.CreateTransaction(user.UserID, req)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		writeJSON(w, http.StatusCreated, map[string]any{"transaction": transaction})
	default:
		writeMethodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (h FinanceHandler) HandleReportSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	user := claimsFromContext(r.Context(), h.UserFromContext)
	summary, err := h.Store.BuildSummary(user.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to build summary")
		return
	}

	writeJSON(w, http.StatusOK, summary)
}

func (h FinanceHandler) HandleDashboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	user := claimsFromContext(r.Context(), h.UserFromContext)
	summary, err := h.Store.BuildSummary(user.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to build summary")
		return
	}

	transactions, err := h.Store.ListTransactions(user.UserID, 8)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load dashboard transactions")
		return
	}

	lineReceipts, err := h.Store.ListLineReceipts(12)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load line receipts")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"user": map[string]any{
			"id":       user.UserID,
			"username": user.Username,
		},
		"summary":             summary,
		"recent_transactions": transactions,
		"line_receipts":       decorateLineReceipts(lineReceipts),
		"ocr_status": map[string]any{
			"enabled": true,
			"message": "LINE receipt inbox is connected. Review extracted fields before using them in accounting flows.",
		},
	})
}
