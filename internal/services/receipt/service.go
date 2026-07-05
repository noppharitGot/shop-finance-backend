package receipt

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/user/shop-finance-manager/internal/clock"
	"github.com/user/shop-finance-manager/internal/finance"
	"github.com/user/shop-finance-manager/internal/store"
)

type Store interface {
	UpdateLineReceipt(id int64, input store.LineReceiptUpdateInput) (store.LineReceipt, error)
	GetLineReceiptByID(id int64) (store.LineReceipt, error)
	ConfirmLineReceipt(id, userID int64, username string) error
	CreateTransaction(userID int64, input finance.TransactionInput) (finance.Transaction, error)
	LinkLineReceiptToTransaction(id, transactionID int64) error
}

type LineNotifier interface {
	PushText(ctx context.Context, target, text string) error
}

type Service struct {
	Store    Store
	Notifier LineNotifier
}

type Suggestion struct {
	Type        string `json:"type"`
	Category    string `json:"category"`
	Description string `json:"description"`
	OccurredAt  string `json:"occurred_at"`
	Confidence  string `json:"confidence"`
}

type UpdateInput struct {
	ReceiptTitle string
	TotalAmount  *float64
	ReceiptDate  *time.Time
	VendorName   string
	CurrencyCode string
	OCRText      string
}

type CreateTransactionInput struct {
	UpdateInput
	TransactionType        string
	TransactionCategory    string
	TransactionDescription string
	OccurredAt             string
	UserID                 int64
}

type ConfirmInput struct {
	UpdateInput
	UserID       int64
	Username     string
	SendLinePush bool
}

func (s Service) UpdateReceipt(id int64, input UpdateInput) (store.LineReceipt, error) {
	return s.Store.UpdateLineReceipt(id, store.LineReceiptUpdateInput{
		ReceiptTitle: input.ReceiptTitle,
		TotalAmount:  input.TotalAmount,
		ReceiptDate:  input.ReceiptDate,
		VendorName:   input.VendorName,
		CurrencyCode: input.CurrencyCode,
		OCRText:      input.OCRText,
	})
}

func (s Service) ConfirmReceipt(ctx context.Context, id int64, input ConfirmInput) (store.LineReceipt, bool, string, error) {
	updatedReceipt, err := s.UpdateReceipt(id, input.UpdateInput)
	if err != nil {
		return store.LineReceipt{}, false, "", err
	}

	if err := s.Store.ConfirmLineReceipt(updatedReceipt.ID, input.UserID, input.Username); err != nil {
		return store.LineReceipt{}, false, "", err
	}

	confirmedReceipt, err := s.Store.GetLineReceiptByID(updatedReceipt.ID)
	if err != nil {
		return store.LineReceipt{}, false, "", err
	}

	if !input.SendLinePush || s.Notifier == nil {
		return confirmedReceipt, false, "", nil
	}

	target := ResolveLinePushTarget(confirmedReceipt)
	if target == "" {
		return confirmedReceipt, false, "receipt has no LINE target for confirmation", nil
	}

	if err := s.Notifier.PushText(ctx, target, FormatLineReceiptConfirmation(confirmedReceipt)); err != nil {
		return confirmedReceipt, false, err.Error(), nil
	}

	return confirmedReceipt, true, "", nil
}

func (s Service) CreateTransactionFromReceipt(id int64, input CreateTransactionInput) (store.LineReceipt, finance.Transaction, error) {
	receipt, err := s.Store.GetLineReceiptByID(id)
	if err != nil {
		return store.LineReceipt{}, finance.Transaction{}, err
	}
	if receipt.LinkedTransactionID != nil {
		return store.LineReceipt{}, finance.Transaction{}, store.ErrReceiptAlreadyLinked
	}

	updatedReceipt, err := s.UpdateReceipt(id, input.UpdateInput)
	if err != nil {
		return store.LineReceipt{}, finance.Transaction{}, err
	}

	suggestion := SuggestTransactionFromReceipt(updatedReceipt)
	amount := updatedReceipt.TotalAmount
	if input.TotalAmount != nil {
		amount = input.TotalAmount
	}
	if amount == nil || *amount <= 0 {
		return store.LineReceipt{}, finance.Transaction{}, fmt.Errorf("receipt total amount is required before creating a transaction")
	}

	transaction, err := s.Store.CreateTransaction(input.UserID, finance.TransactionInput{
		Type:         firstNonEmpty(input.TransactionType, suggestion.Type),
		Amount:       *amount,
		Category:     firstNonEmpty(input.TransactionCategory, suggestion.Category),
		Description:  firstNonEmpty(input.TransactionDescription, suggestion.Description),
		BillImageURL: fmt.Sprintf("/api/line-receipts/%d/image", updatedReceipt.ID),
		OccurredAt:   firstNonEmpty(input.OccurredAt, suggestion.OccurredAt),
	})
	if err != nil {
		return store.LineReceipt{}, finance.Transaction{}, err
	}

	if err := s.Store.LinkLineReceiptToTransaction(updatedReceipt.ID, transaction.ID); err != nil {
		return store.LineReceipt{}, finance.Transaction{}, err
	}

	linkedReceipt, err := s.Store.GetLineReceiptByID(updatedReceipt.ID)
	if err != nil {
		return store.LineReceipt{}, finance.Transaction{}, err
	}

	return linkedReceipt, transaction, nil
}

func SuggestTransactionFromReceipt(receipt store.LineReceipt) Suggestion {
	combined := strings.ToLower(strings.Join([]string{
		receipt.ReceiptTitle,
		receipt.VendorName,
		receipt.OCRText,
	}, " "))

	suggestion := Suggestion{
		Type:        "expense",
		Category:    "supplies",
		Description: defaultReceiptDescription(receipt),
		OccurredAt:  firstNonEmpty(receipt.ReceiptDate, receipt.CreatedAt, clock.Now().Format(time.RFC3339)),
		Confidence:  "low",
	}

	rules := []struct {
		keywords    []string
		category    string
		description string
		confidence  string
	}{
		{keywords: []string{"rent", "lease", "เช่า", "ค่าเช่า"}, category: "rent", description: "Shop rent", confidence: "high"},
		{keywords: []string{"electric", "water", "internet", "โทรศัพท์", "ไฟฟ้า", "ประปา", "ค่าไฟ", "ค่าน้ำ", "เน็ต", "wifi", "utility"}, category: "utilities", description: "Utility payment", confidence: "high"},
		{keywords: []string{"fuel", "diesel", "gasoline", "น้ำมัน", "แก๊ส", "gas station"}, category: "fuel", description: "Fuel expense", confidence: "high"},
		{keywords: []string{"repair", "maintenance", "service center", "ซ่อม", "บำรุง"}, category: "maintenance", description: "Maintenance expense", confidence: "medium"},
		{keywords: []string{"makro", "lotus", "big c", "7-eleven", "tops", "cj", "supplies", "wholesale", "mart", "market", "store"}, category: "supplies", description: "Shop supplies", confidence: "medium"},
	}

	for _, rule := range rules {
		if containsAny(combined, rule.keywords) {
			suggestion.Category = rule.category
			if strings.TrimSpace(receipt.VendorName) == "" {
				suggestion.Description = rule.description
			}
			suggestion.Confidence = rule.confidence
			break
		}
	}

	if strings.TrimSpace(receipt.VendorName) != "" {
		suggestion.Description = receipt.VendorName
	}

	return suggestion
}

func ResolveLinePushTarget(receipt store.LineReceipt) string {
	switch strings.TrimSpace(receipt.SourceType) {
	case "group":
		return strings.TrimSpace(receipt.LineGroupID)
	case "room":
		return strings.TrimSpace(receipt.LineRoomID)
	default:
		if strings.TrimSpace(receipt.LineUserID) != "" {
			return strings.TrimSpace(receipt.LineUserID)
		}
		if strings.TrimSpace(receipt.LineGroupID) != "" {
			return strings.TrimSpace(receipt.LineGroupID)
		}
		return strings.TrimSpace(receipt.LineRoomID)
	}
}

func FormatLineReceiptConfirmation(receipt store.LineReceipt) string {
	lines := []string{"ยืนยันข้อมูลใบเสร็จในเว็บแล้วครับ"}

	if title := strings.TrimSpace(receipt.ReceiptTitle); title != "" {
		lines = append(lines, "หัวบิล: "+title)
	}
	if vendor := strings.TrimSpace(receipt.VendorName); vendor != "" {
		lines = append(lines, "ร้านค้า: "+vendor)
	}
	if receipt.TotalAmount != nil {
		lines = append(lines, fmt.Sprintf("ยอดรวม: %.2f %s", *receipt.TotalAmount, firstNonEmpty(strings.TrimSpace(receipt.CurrencyCode), "THB")))
	}
	if date := strings.TrimSpace(receipt.ReceiptDate); date != "" {
		lines = append(lines, formatReceiptDateLines("วันที่ในบิล", date)...)
	}
	if by := strings.TrimSpace(receipt.ConfirmedByUsername); by != "" {
		lines = append(lines, "ผู้ยืนยัน: "+by)
	}
	if receipt.LinkedTransactionID != nil {
		lines = append(lines, fmt.Sprintf("ผูกกับรายการบัญชีแล้ว: #%d", *receipt.LinkedTransactionID))
	}

	return strings.Join(lines, "\n")
}

func defaultReceiptDescription(receipt store.LineReceipt) string {
	switch {
	case strings.TrimSpace(receipt.VendorName) != "":
		return receipt.VendorName
	case strings.TrimSpace(receipt.ReceiptTitle) != "":
		return receipt.ReceiptTitle
	default:
		return "Receipt expense"
	}
}

func containsAny(haystack string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(haystack, strings.ToLower(needle)) {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func formatReceiptDateLines(label, value string) []string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}

	layouts := []string{
		time.RFC3339,
		"2006-01-02 15:04:05-07",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02",
	}

	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return []string{
				label + ": " + parsed.Format("02/01/2006"),
				"**" + parsed.Format("15:04:05") + "**",
			}
		}
	}

	if len(trimmed) >= 10 {
		return []string{label + ": " + trimmed[:10]}
	}

	return []string{label + ": " + trimmed}
}
