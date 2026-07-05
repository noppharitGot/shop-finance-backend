package receipt

import (
	"strings"
	"testing"

	"github.com/user/shop-finance-manager/internal/store"
)

func TestFormatLineReceiptConfirmationFormatsDateAndTime(t *testing.T) {
	amount := 5610.50
	text := FormatLineReceiptConfirmation(store.LineReceipt{
		ReceiptTitle:        "ใบเสร็จรับเงิน/ใบกำกับภาษี",
		VendorName:          "makro",
		TotalAmount:         &amount,
		ReceiptDate:         "2026-07-03T00:00:00Z",
		CurrencyCode:        "THB",
		ConfirmedByUsername: "owner",
	})

	if !strings.Contains(text, "วันที่ในบิล: 03/07/2026") {
		t.Fatalf("expected formatted date, got %q", text)
	}
	if !strings.Contains(text, "**00:00:00**") {
		t.Fatalf("expected formatted time, got %q", text)
	}
}
