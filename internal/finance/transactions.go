package finance

import (
	"errors"
	"strings"
	"time"

	"github.com/user/shop-finance-manager/internal/clock"
)

type TransactionInput struct {
	Type         string  `json:"type"`
	Amount       float64 `json:"amount"`
	Category     string  `json:"category"`
	Description  string  `json:"description"`
	BillImageURL string  `json:"bill_image_url"`
	OccurredAt   string  `json:"occurred_at"`
}

type Transaction struct {
	ID           int64   `json:"id"`
	UserID       int64   `json:"user_id"`
	Type         string  `json:"type"`
	Amount       float64 `json:"amount"`
	Category     string  `json:"category"`
	Description  string  `json:"description"`
	BillImageURL string  `json:"bill_image_url,omitempty"`
	OccurredAt   string  `json:"occurred_at"`
	CreatedAt    string  `json:"created_at"`
}

var categoryAliases = map[string]string{
	"ของใช้":              "supplies",
	"supplies":            "supplies",
	"ซื้อของใช้":          "supplies",
	"sales":               "sales",
	"ยอดขาย":              "sales",
	"income":              "sales",
	"rent":                "rent",
	"ค่าเช่า":             "rent",
	"utilities":           "utilities",
	"ค่าสาธารณูปโภค":      "utilities",
	"utility":             "utilities",
	"wages":               "wages",
	"ค่าจ้าง":             "wages",
	"salary":              "wages",
	"transport":           "transport",
	"เดินทาง":             "transport",
	"logistics":           "transport",
	"marketing":           "marketing",
	"การตลาด":            "marketing",
	"maintenance":         "maintenance",
	"ซ่อมบำรุง":           "maintenance",
	"fees":                "fees",
	"ค่าธรรมเนียม":        "fees",
	"other":               "other",
	"อื่นๆ":               "other",
}

func NormalizeCategory(category string) string {
	normalized := strings.TrimSpace(category)
	if normalized == "" {
		return ""
	}

	if canonical, ok := categoryAliases[strings.ToLower(normalized)]; ok {
		return canonical
	}

	if canonical, ok := categoryAliases[normalized]; ok {
		return canonical
	}

	return strings.ToLower(normalized)
}

func (in *TransactionInput) Normalize() error {
	in.Type = strings.TrimSpace(strings.ToLower(in.Type))
	in.Category = NormalizeCategory(in.Category)
	in.Description = strings.TrimSpace(in.Description)
	in.BillImageURL = strings.TrimSpace(in.BillImageURL)
	in.OccurredAt = strings.TrimSpace(in.OccurredAt)

	if in.Type != "income" && in.Type != "expense" {
		return errors.New("type must be income or expense")
	}

	if in.Amount <= 0 {
		return errors.New("amount must be greater than zero")
	}

	if in.Category == "" {
		return errors.New("category is required")
	}

	if in.OccurredAt == "" {
		in.OccurredAt = clock.Now().Format(time.RFC3339)
		return nil
	}

	if _, err := time.Parse(time.RFC3339, in.OccurredAt); err != nil {
		return errors.New("occurred_at must be RFC3339")
	}

	return nil
}
