package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/user/shop-finance-manager/internal/httpapi"
	"github.com/user/shop-finance-manager/internal/services/linebot"
	receiptservice "github.com/user/shop-finance-manager/internal/services/receipt"
	"github.com/user/shop-finance-manager/internal/store"
)

func TestSuggestTransactionFromReceipt(t *testing.T) {
	receipt := store.LineReceipt{
		ReceiptTitle: "ใบเสร็จค่าน้ำค่าไฟ",
		VendorName:   "PEA",
		OCRText:      "ค่าไฟฟ้า Electric bill",
		CreatedAt:    "2026-07-02T10:00:00Z",
	}

	suggestion := receiptservice.SuggestTransactionFromReceipt(receipt)
	if suggestion.Type != "expense" {
		t.Fatalf("expected expense, got %s", suggestion.Type)
	}
	if suggestion.Category != "utilities" {
		t.Fatalf("expected utilities category, got %s", suggestion.Category)
	}
	if suggestion.Description != "PEA" {
		t.Fatalf("expected vendor description, got %s", suggestion.Description)
	}
	if suggestion.Confidence != "high" {
		t.Fatalf("expected high confidence, got %s", suggestion.Confidence)
	}
}

func TestCreateTransactionFromReceiptFlow(t *testing.T) {
	server := newIntegrationTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/register", server.authHandler.HandleRegister)
	mux.HandleFunc("/line-receipts/", server.withAuth(server.receiptHandler.HandleByID))
	mux.HandleFunc("/transactions", server.withAuth(server.financeHandler.HandleTransactions))
	handler := withCORS(mux)

	registerReq := httptest.NewRequest(http.MethodPost, "/auth/register", bytes.NewBufferString(`{"username":"owner","password":"s3cret123"}`))
	registerReq.Header.Set("Content-Type", "application/json")
	registerRec := httptest.NewRecorder()
	handler.ServeHTTP(registerRec, registerReq)
	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register expected 201, got %d", registerRec.Code)
	}

	var registerResp map[string]any
	if err := json.Unmarshal(registerRec.Body.Bytes(), &registerResp); err != nil {
		t.Fatalf("register response unmarshal: %v", err)
	}
	token, _ := registerResp["token"].(string)
	if token == "" {
		t.Fatal("expected register token")
	}

	receipt, err := server.store.UpsertLineReceipt(store.LineReceiptInput{
		LineMessageID: "msg-1",
	})
	if err != nil {
		t.Fatalf("upsert line receipt: %v", err)
	}

	receiptDate := time.Date(2026, 7, 2, 9, 30, 0, 0, time.UTC)
	amount := 1890.50
	if err := server.store.CompleteLineReceipt("msg-1", store.LineReceiptResultInput{
		OCRText:         "Makro wholesale receipt",
		ReceiptTitle:    "Makro Receipt",
		TotalAmount:     &amount,
		ReceiptDate:     &receiptDate,
		VendorName:      "Makro",
		CurrencyCode:    "THB",
		ProcessingState: "processed",
	}); err != nil {
		t.Fatalf("complete line receipt: %v", err)
	}

	createReq := httptest.NewRequest(http.MethodPost, "/line-receipts/"+int64ToString(receipt.ID)+"/create-transaction", bytes.NewBufferString(`{
		"receipt_title":"Makro Receipt",
		"total_amount":1890.5,
		"receipt_date":"2026-07-02T09:30:00Z",
		"vendor_name":"Makro",
		"currency_code":"THB",
		"ocr_text":"Makro wholesale receipt",
		"transaction_type":"expense",
		"transaction_category":"supplies",
		"transaction_description":"Makro",
		"occurred_at":"2026-07-02T09:30:00Z"
	}`))
	createReq.Header.Set("Authorization", "Bearer "+token)
	createReq.Header.Set("Content-Type", "application/json")
	createRec := httptest.NewRecorder()
	handler.ServeHTTP(createRec, createReq)

	if createRec.Code != http.StatusCreated {
		t.Fatalf("create transaction from receipt expected 201, got %d body=%s", createRec.Code, createRec.Body.String())
	}

	reloadedReceipt, err := server.store.GetLineReceiptByID(receipt.ID)
	if err != nil {
		t.Fatalf("reload line receipt: %v", err)
	}
	if reloadedReceipt.LinkedTransactionID == nil {
		t.Fatal("expected line receipt to be linked to a transaction")
	}

	transactions, err := server.store.ListTransactions(1, 10)
	if err != nil {
		t.Fatalf("list transactions: %v", err)
	}
	if len(transactions) != 1 {
		t.Fatalf("expected 1 transaction, got %d", len(transactions))
	}
	if transactions[0].Category != "supplies" {
		t.Fatalf("expected supplies category, got %s", transactions[0].Category)
	}
}

func TestConfirmReceiptFlowSendsLineSummary(t *testing.T) {
	server := newIntegrationTestServer(t)

	linePushes := make(chan string, 1)
	lineServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/message/push" {
			t.Fatalf("unexpected LINE path: %s", r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read line push body: %v", err)
		}
		linePushes <- string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer lineServer.Close()

	server.lineBotService = linebot.Service{
		AccessToken: "line-token",
		APIBaseURL:  lineServer.URL,
		HTTPClient:  server.httpClient,
	}
	server.receiptService = receiptservice.Service{
		Store:    server.store,
		Notifier: server.lineBotService,
	}
	server.receiptHandler = httpapi.ReceiptHandler{
		Store:           server.store,
		ReceiptService:  server.receiptService,
		UserFromContext: userFromContext,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/auth/register", server.authHandler.HandleRegister)
	mux.HandleFunc("/line-receipts/", server.withAuth(server.receiptHandler.HandleByID))
	handler := withCORS(mux)

	registerReq := httptest.NewRequest(http.MethodPost, "/auth/register", bytes.NewBufferString(`{"username":"owner","password":"s3cret123"}`))
	registerReq.Header.Set("Content-Type", "application/json")
	registerRec := httptest.NewRecorder()
	handler.ServeHTTP(registerRec, registerReq)
	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register expected 201, got %d", registerRec.Code)
	}

	var registerResp map[string]any
	if err := json.Unmarshal(registerRec.Body.Bytes(), &registerResp); err != nil {
		t.Fatalf("register response unmarshal: %v", err)
	}
	token, _ := registerResp["token"].(string)
	if token == "" {
		t.Fatal("expected register token")
	}

	receipt, err := server.store.UpsertLineReceipt(store.LineReceiptInput{
		LineMessageID: "msg-confirm-1",
		LineUserID:    "U-confirm",
		SourceType:    "user",
	})
	if err != nil {
		t.Fatalf("upsert line receipt: %v", err)
	}

	amount := 245.75
	receiptDate := time.Date(2026, 7, 3, 10, 30, 0, 0, time.UTC)
	if err := server.store.CompleteLineReceipt("msg-confirm-1", store.LineReceiptResultInput{
		OCRText:         "Makro receipt",
		ReceiptTitle:    "Makro",
		TotalAmount:     &amount,
		ReceiptDate:     &receiptDate,
		VendorName:      "Makro",
		CurrencyCode:    "THB",
		ProcessingState: "processed",
	}); err != nil {
		t.Fatalf("complete line receipt: %v", err)
	}

	confirmReq := httptest.NewRequest(http.MethodPost, "/line-receipts/"+int64ToString(receipt.ID)+"/confirm", bytes.NewBufferString(`{
		"receipt_title":"Makro Confirmed",
		"total_amount":245.75,
		"receipt_date":"2026-07-03T10:30:00Z",
		"vendor_name":"Makro",
		"currency_code":"THB",
		"ocr_text":"Makro receipt"
	}`))
	confirmReq.Header.Set("Authorization", "Bearer "+token)
	confirmReq.Header.Set("Content-Type", "application/json")
	confirmRec := httptest.NewRecorder()
	handler.ServeHTTP(confirmRec, confirmReq)

	if confirmRec.Code != http.StatusOK {
		t.Fatalf("confirm receipt expected 200, got %d body=%s", confirmRec.Code, confirmRec.Body.String())
	}

	reloadedReceipt, err := server.store.GetLineReceiptByID(receipt.ID)
	if err != nil {
		t.Fatalf("reload confirmed receipt: %v", err)
	}
	if reloadedReceipt.ConfirmedAt == "" {
		t.Fatal("expected confirmed_at to be set")
	}
	if reloadedReceipt.ConfirmedByUsername != "owner" {
		t.Fatalf("expected confirmed_by_username=owner, got %q", reloadedReceipt.ConfirmedByUsername)
	}

	select {
	case payload := <-linePushes:
		if !bytes.Contains([]byte(payload), []byte("Makro Confirmed")) {
			t.Fatalf("expected line push payload to include confirmed title, got %s", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for line push")
	}
}

func int64ToString(value int64) string {
	return strconv.FormatInt(value, 10)
}
