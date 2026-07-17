package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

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
		filter, page, pageSize, err := parseTransactionFilter(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		transactions, totalCount, err := h.Store.ListTransactions(user.UserID, filter)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to load transactions")
			return
		}

		totalPages := 0
		if pageSize > 0 {
			totalPages = (totalCount + pageSize - 1) / pageSize
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"transactions": transactions,
			"total_count":   totalCount,
			"page":          page,
			"page_size":     pageSize,
			"total_pages":   totalPages,
		})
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

func (h FinanceHandler) HandleTransactionByID(w http.ResponseWriter, r *http.Request) {
	user := claimsFromContext(r.Context(), h.UserFromContext)
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/transactions/"), "/")
	if path == "" {
		writeError(w, http.StatusNotFound, "transaction not found")
		return
	}

	transactionID, err := strconv.ParseInt(path, 10, 64)
	if err != nil || transactionID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid transaction id")
		return
	}

	switch r.Method {
	case http.MethodGet:
		transaction, err := h.Store.GetTransactionByID(user.UserID, transactionID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusNotFound, "transaction not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to load transaction")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"transaction": transaction})
	case http.MethodPatch:
		var req finance.TransactionInput
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		transaction, err := h.Store.UpdateTransaction(user.UserID, transactionID, req)
		if err != nil {
			switch {
			case errors.Is(err, store.ErrNotFound):
				writeError(w, http.StatusNotFound, "transaction not found")
			default:
				writeError(w, http.StatusBadRequest, err.Error())
			}
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"transaction": transaction})
	case http.MethodDelete:
		if err := h.Store.DeleteTransaction(user.UserID, transactionID); err != nil {
			switch {
			case errors.Is(err, store.ErrNotFound):
				writeError(w, http.StatusNotFound, "transaction not found")
			default:
				writeError(w, http.StatusInternalServerError, "failed to delete transaction")
			}
			return
		}

		w.WriteHeader(http.StatusNoContent)
	default:
		writeMethodNotAllowed(w, http.MethodGet, http.MethodPatch, http.MethodDelete)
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

	transactions, _, err := h.Store.ListTransactions(user.UserID, store.TransactionFilter{Limit: 8})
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

func parseTransactionFilter(r *http.Request) (store.TransactionFilter, int, int, error) {
	page := 1
	if raw := strings.TrimSpace(r.URL.Query().Get("page")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			return store.TransactionFilter{}, 0, 0, errors.New("invalid page")
		}
		page = parsed
	}

	pageSize := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			return store.TransactionFilter{}, 0, 0, errors.New("invalid limit")
		}
		if parsed > 100 {
			parsed = 100
		}
		pageSize = parsed
	}

	offset := (page - 1) * pageSize

	from, err := parseDateBoundary(r.URL.Query().Get("from"), false)
	if err != nil {
		return store.TransactionFilter{}, 0, 0, errors.New("invalid from date")
	}
	to, err := parseDateBoundary(r.URL.Query().Get("to"), true)
	if err != nil {
		return store.TransactionFilter{}, 0, 0, errors.New("invalid to date")
	}

	return store.TransactionFilter{
		Limit:    pageSize,
		Offset:   offset,
		Type:     r.URL.Query().Get("type"),
		Category: r.URL.Query().Get("category"),
		Search:   r.URL.Query().Get("q"),
		From:     from,
		To:       to,
	}, page, pageSize, nil
}

func parseDateBoundary(raw string, exclusiveEnd bool) (*time.Time, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, nil
	}

	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return nil, err
	}
	if exclusiveEnd {
		nextDay := parsed.Add(24 * time.Hour)
		return &nextDay, nil
	}

	startOfDay := parsed.UTC()
	return &startOfDay, nil
}
