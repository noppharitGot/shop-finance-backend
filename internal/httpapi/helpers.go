package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/user/shop-finance-manager/internal/auth"
	receiptservice "github.com/user/shop-finance-manager/internal/services/receipt"
	"github.com/user/shop-finance-manager/internal/store"
)

func decodeJSON(r *http.Request, dest any) error {
	defer r.Body.Close()

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dest); err != nil {
		return errors.New("invalid JSON body")
	}
	if decoder.More() {
		return errors.New("invalid JSON body")
	}

	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": message})
}

func writeMethodNotAllowed(w http.ResponseWriter, methods ...string) {
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
}

func DecodeJSON(r *http.Request, dest any) error {
	return decodeJSON(r, dest)
}

func WriteJSON(w http.ResponseWriter, status int, payload any) {
	writeJSON(w, status, payload)
}

func WriteError(w http.ResponseWriter, status int, message string) {
	writeError(w, status, message)
}

func WriteMethodNotAllowed(w http.ResponseWriter, methods ...string) {
	writeMethodNotAllowed(w, methods...)
}

func DecorateLineReceipts(receipts []store.LineReceipt) []map[string]any {
	return decorateLineReceipts(receipts)
}

func claimsFromContext(ctx context.Context, fallback func(context.Context) auth.Claims) auth.Claims {
	if fallback != nil {
		return fallback(ctx)
	}
	return auth.Claims{}
}

func decorateLineReceipts(receipts []store.LineReceipt) []map[string]any {
	decorated := make([]map[string]any, 0, len(receipts))
	for _, receipt := range receipts {
		decorated = append(decorated, decorateLineReceipt(receipt))
	}
	return decorated
}

func decorateLineReceipt(receipt store.LineReceipt) map[string]any {
	payload := map[string]any{
		"id":                    receipt.ID,
		"line_message_id":       receipt.LineMessageID,
		"receipt_set_id":        receipt.ReceiptSetID,
		"line_user_id":          receipt.LineUserID,
		"line_group_id":         receipt.LineGroupID,
		"line_room_id":          receipt.LineRoomID,
		"reply_token":           receipt.ReplyToken,
		"event_type":            receipt.EventType,
		"message_type":          receipt.MessageType,
		"source_type":           receipt.SourceType,
		"image_path":            receipt.ImagePath,
		"image_mime_type":       receipt.ImageMimeType,
		"ocr_text":              receipt.OCRText,
		"receipt_title":         receipt.ReceiptTitle,
		"total_amount":          receipt.TotalAmount,
		"receipt_date":          receipt.ReceiptDate,
		"vendor_name":           receipt.VendorName,
		"currency_code":         receipt.CurrencyCode,
		"processing_status":     receipt.ProcessingStatus,
		"processing_error":      receipt.ProcessingError,
		"confirmed_at":          receipt.ConfirmedAt,
		"confirmed_by_user_id":  receipt.ConfirmedByUserID,
		"confirmed_by_username": receipt.ConfirmedByUsername,
		"linked_transaction_id": receipt.LinkedTransactionID,
		"page_count":            receipt.PageCount,
		"created_at":            receipt.CreatedAt,
		"updated_at":            receipt.UpdatedAt,
		"suggested_transaction": receiptservice.SuggestTransactionFromReceipt(receipt),
	}
	if len(receipt.Pages) > 0 {
		payload["pages"] = receipt.Pages
	}
	return payload
}
