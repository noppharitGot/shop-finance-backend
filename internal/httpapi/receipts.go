package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/user/shop-finance-manager/internal/auth"
	receiptservice "github.com/user/shop-finance-manager/internal/services/receipt"
	"github.com/user/shop-finance-manager/internal/store"
)

type ReceiptHandler struct {
	Store           *store.Store
	ReceiptService  receiptservice.Service
	UserFromContext func(context.Context) auth.Claims
}

func (h ReceiptHandler) HandleCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	limit := 24
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 100 {
			writeError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = parsed
	}

	receipts, err := h.Store.ListLineReceipts(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load line receipts")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"receipts": decorateLineReceipts(receipts),
	})
}

func (h ReceiptHandler) HandleByID(w http.ResponseWriter, r *http.Request) {
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/line-receipts/"), "/")
	if path == "" {
		writeError(w, http.StatusNotFound, "receipt not found")
		return
	}

	idPart := path
	action := ""
	if strings.Contains(path, "/") {
		parts := strings.SplitN(path, "/", 2)
		idPart = parts[0]
		action = parts[1]
	}

	id, err := strconv.ParseInt(idPart, 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid receipt id")
		return
	}

	switch {
	case r.Method == http.MethodGet && action == "":
		receipt, err := h.Store.GetLineReceiptByID(id)
		if err != nil {
			if errors.Is(err, store.ErrReceiptNotFound) {
				writeError(w, http.StatusNotFound, "receipt not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to load receipt")
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"receipt": decorateLineReceipt(receipt)})
		return
	case r.Method == http.MethodPatch && action == "":
		var req updateReceiptRequest
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		receiptDate, err := parseReceiptDate(req.ReceiptDate)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid receipt_date")
			return
		}

		receipt, err := h.ReceiptService.UpdateReceipt(id, receiptservice.UpdateInput{
			ReceiptTitle: req.ReceiptTitle,
			TotalAmount:  req.TotalAmount,
			ReceiptDate:  receiptDate,
			VendorName:   req.VendorName,
			CurrencyCode: req.CurrencyCode,
			OCRText:      req.OCRText,
		})
		if err != nil {
			if errors.Is(err, store.ErrReceiptNotFound) {
				writeError(w, http.StatusNotFound, "receipt not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to update receipt")
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"receipt": decorateLineReceipt(receipt)})
		return
	case r.Method == http.MethodPost && action == "create-transaction":
		var req createTransactionRequest
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		receiptDate, err := parseReceiptDate(req.ReceiptDate)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid receipt_date")
			return
		}

		user := h.userFromContext(r.Context())
		receipt, transaction, err := h.ReceiptService.CreateTransactionFromReceipt(id, receiptservice.CreateTransactionInput{
			UpdateInput: receiptservice.UpdateInput{
				ReceiptTitle: req.ReceiptTitle,
				TotalAmount:  req.TotalAmount,
				ReceiptDate:  receiptDate,
				VendorName:   req.VendorName,
				CurrencyCode: req.CurrencyCode,
				OCRText:      req.OCRText,
			},
			TransactionType:        req.TransactionType,
			TransactionCategory:    req.TransactionCategory,
			TransactionDescription: req.TransactionDescription,
			OccurredAt:             req.OccurredAt,
			UserID:                 user.UserID,
		})
		if err != nil {
			switch {
			case errors.Is(err, store.ErrReceiptNotFound):
				writeError(w, http.StatusNotFound, "receipt not found")
			case errors.Is(err, store.ErrReceiptAlreadyLinked):
				writeError(w, http.StatusConflict, "receipt already linked to a transaction")
			default:
				writeError(w, http.StatusBadRequest, err.Error())
			}
			return
		}

		writeJSON(w, http.StatusCreated, map[string]any{
			"receipt":     decorateLineReceipt(receipt),
			"transaction": transaction,
		})
		return
	case r.Method == http.MethodPost && action == "confirm":
		var req updateReceiptRequest
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		receiptDate, err := parseReceiptDate(req.ReceiptDate)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid receipt_date")
			return
		}

		user := h.userFromContext(r.Context())
		receipt, notificationSent, notificationError, err := h.ReceiptService.ConfirmReceipt(r.Context(), id, receiptservice.ConfirmInput{
			UpdateInput: receiptservice.UpdateInput{
				ReceiptTitle: req.ReceiptTitle,
				TotalAmount:  req.TotalAmount,
				ReceiptDate:  receiptDate,
				VendorName:   req.VendorName,
				CurrencyCode: req.CurrencyCode,
				OCRText:      req.OCRText,
			},
			UserID:       user.UserID,
			Username:     user.Username,
			SendLinePush: true,
		})
		if err != nil {
			if errors.Is(err, store.ErrReceiptNotFound) {
				writeError(w, http.StatusNotFound, "receipt not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to confirm receipt")
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"receipt":            decorateLineReceipt(receipt),
			"notification_sent":  notificationSent,
			"notification_error": notificationError,
		})
		return
	case r.Method == http.MethodGet && action == "image":
		pageNumber := 1
		if raw := strings.TrimSpace(r.URL.Query().Get("page")); raw != "" {
			parsed, parseErr := strconv.Atoi(raw)
			if parseErr != nil || parsed <= 0 {
				writeError(w, http.StatusBadRequest, "invalid page")
				return
			}
			pageNumber = parsed
		}

		content, mimeType, err := h.Store.ReadLineReceiptImagePage(id, pageNumber)
		if err != nil {
			if errors.Is(err, store.ErrReceiptNotFound) || errors.Is(err, os.ErrNotExist) {
				writeError(w, http.StatusNotFound, "receipt image not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to load receipt image")
			return
		}

		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(content)
		return
	default:
		writeMethodNotAllowed(w, http.MethodGet, http.MethodPatch, http.MethodPost)
	}
}

type updateReceiptRequest struct {
	ReceiptTitle string   `json:"receipt_title"`
	TotalAmount  *float64 `json:"total_amount"`
	ReceiptDate  string   `json:"receipt_date"`
	VendorName   string   `json:"vendor_name"`
	CurrencyCode string   `json:"currency_code"`
	OCRText      string   `json:"ocr_text"`
}

type createTransactionRequest struct {
	updateReceiptRequest
	TransactionType        string `json:"transaction_type"`
	TransactionCategory    string `json:"transaction_category"`
	TransactionDescription string `json:"transaction_description"`
	OccurredAt             string `json:"occurred_at"`
}

func (h ReceiptHandler) userFromContext(ctx context.Context) auth.Claims {
	return claimsFromContext(ctx, h.UserFromContext)
}

func parseReceiptDate(value string) (*time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}

	layouts := []string{
		time.RFC3339,
		"2006-01-02T15:04",
		"2006-01-02",
	}

	trimmed := strings.TrimSpace(value)
	for _, layout := range layouts {
		parsed, err := time.Parse(layout, trimmed)
		if err == nil {
			return &parsed, nil
		}
	}

	return nil, errors.New("unsupported time format")
}
