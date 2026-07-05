package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/user/shop-finance-manager/internal/store"
)

func TestLiveSetupRegisterLoginDashboardAndTransactionFlow(t *testing.T) {
	server := newIntegrationTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/setup/status", server.authHandler.HandleSetupStatus)
	mux.HandleFunc("/auth/register", server.authHandler.HandleRegister)
	mux.HandleFunc("/auth/login", server.authHandler.HandleLogin)
	mux.HandleFunc("/dashboard", server.withAuth(server.financeHandler.HandleDashboard))
	mux.HandleFunc("/transactions", server.withAuth(server.financeHandler.HandleTransactions))
	handler := withCORS(mux)

	setupBeforeReq := httptest.NewRequest(http.MethodGet, "/setup/status", nil)
	setupBeforeRec := httptest.NewRecorder()
	handler.ServeHTTP(setupBeforeRec, setupBeforeReq)

	if setupBeforeRec.Code != http.StatusOK {
		t.Fatalf("setup status before register expected 200, got %d", setupBeforeRec.Code)
	}

	var setupBefore map[string]any
	if err := json.Unmarshal(setupBeforeRec.Body.Bytes(), &setupBefore); err != nil {
		t.Fatalf("setup status before register unmarshal: %v", err)
	}

	if initialized, _ := setupBefore["initialized"].(bool); initialized {
		t.Fatal("expected initialized=false before first registration")
	}

	registerReq := httptest.NewRequest(
		http.MethodPost,
		"/auth/register",
		bytes.NewBufferString(`{"username":"owner","password":"s3cret123"}`),
	)
	registerReq.Header.Set("Content-Type", "application/json")
	registerRec := httptest.NewRecorder()
	handler.ServeHTTP(registerRec, registerReq)

	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register expected 201, got %d", registerRec.Code)
	}

	var registerResp map[string]any
	if err := json.Unmarshal(registerRec.Body.Bytes(), &registerResp); err != nil {
		t.Fatalf("register unmarshal: %v", err)
	}

	registerToken, _ := registerResp["token"].(string)
	if registerToken == "" {
		t.Fatal("expected register token")
	}

	setupAfterReq := httptest.NewRequest(http.MethodGet, "/setup/status", nil)
	setupAfterRec := httptest.NewRecorder()
	handler.ServeHTTP(setupAfterRec, setupAfterReq)

	if setupAfterRec.Code != http.StatusOK {
		t.Fatalf("setup status after register expected 200, got %d", setupAfterRec.Code)
	}

	var setupAfter map[string]any
	if err := json.Unmarshal(setupAfterRec.Body.Bytes(), &setupAfter); err != nil {
		t.Fatalf("setup status after register unmarshal: %v", err)
	}

	if initialized, _ := setupAfter["initialized"].(bool); !initialized {
		t.Fatal("expected initialized=true after first registration")
	}

	loginReq := httptest.NewRequest(
		http.MethodPost,
		"/auth/login",
		bytes.NewBufferString(`{"username":"owner","password":"s3cret123"}`),
	)
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("login expected 200, got %d", loginRec.Code)
	}

	var loginResp map[string]any
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("login unmarshal: %v", err)
	}

	loginToken, _ := loginResp["token"].(string)
	if loginToken == "" {
		t.Fatal("expected login token")
	}

	dashboardBeforeReq := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	dashboardBeforeReq.Header.Set("Authorization", "Bearer "+loginToken)
	dashboardBeforeRec := httptest.NewRecorder()
	handler.ServeHTTP(dashboardBeforeRec, dashboardBeforeReq)

	if dashboardBeforeRec.Code != http.StatusOK {
		t.Fatalf("dashboard before transaction expected 200, got %d", dashboardBeforeRec.Code)
	}

	var dashboardBefore map[string]any
	if err := json.Unmarshal(dashboardBeforeRec.Body.Bytes(), &dashboardBefore); err != nil {
		t.Fatalf("dashboard before transaction unmarshal: %v", err)
	}

	summaryBefore, ok := dashboardBefore["summary"].(map[string]any)
	if !ok {
		t.Fatalf("expected dashboard summary object, got %T", dashboardBefore["summary"])
	}

	if count, _ := summaryBefore["transaction_count"].(float64); count != 0 {
		t.Fatalf("expected dashboard transaction_count=0 before first transaction, got %v", count)
	}

	categoryTotalsBefore, ok := summaryBefore["category_totals"].([]any)
	if !ok {
		t.Fatalf("expected category_totals array before first transaction, got %T", summaryBefore["category_totals"])
	}

	if len(categoryTotalsBefore) != 0 {
		t.Fatalf("expected empty category_totals before first transaction, got %d", len(categoryTotalsBefore))
	}

	monthlyTrendBefore, ok := summaryBefore["monthly_trend"].([]any)
	if !ok {
		t.Fatalf("expected monthly_trend array before first transaction, got %T", summaryBefore["monthly_trend"])
	}

	if len(monthlyTrendBefore) != 0 {
		t.Fatalf("expected empty monthly_trend before first transaction, got %d", len(monthlyTrendBefore))
	}

	recentTransactionsBefore, ok := dashboardBefore["recent_transactions"].([]any)
	if !ok {
		t.Fatalf("expected recent_transactions array before first transaction, got %T", dashboardBefore["recent_transactions"])
	}

	if len(recentTransactionsBefore) != 0 {
		t.Fatalf("expected 0 recent transactions before first transaction, got %d", len(recentTransactionsBefore))
	}

	transactionReq := httptest.NewRequest(
		http.MethodPost,
		"/transactions",
		bytes.NewBufferString(`{"type":"income","amount":1200.50,"category":"sales","description":"Morning sales"}`),
	)
	transactionReq.Header.Set("Authorization", "Bearer "+loginToken)
	transactionReq.Header.Set("Content-Type", "application/json")
	transactionRec := httptest.NewRecorder()
	handler.ServeHTTP(transactionRec, transactionReq)

	if transactionRec.Code != http.StatusCreated {
		t.Fatalf("transaction expected 201, got %d", transactionRec.Code)
	}

	var transactionResp map[string]any
	if err := json.Unmarshal(transactionRec.Body.Bytes(), &transactionResp); err != nil {
		t.Fatalf("transaction unmarshal: %v", err)
	}

	transaction, ok := transactionResp["transaction"].(map[string]any)
	if !ok {
		t.Fatalf("expected transaction object, got %T", transactionResp["transaction"])
	}

	if category, _ := transaction["category"].(string); category != "sales" {
		t.Fatalf("expected transaction category=sales, got %q", category)
	}

	dashboardAfterReq := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	dashboardAfterReq.Header.Set("Authorization", "Bearer "+loginToken)
	dashboardAfterRec := httptest.NewRecorder()
	handler.ServeHTTP(dashboardAfterRec, dashboardAfterReq)

	if dashboardAfterRec.Code != http.StatusOK {
		t.Fatalf("dashboard after transaction expected 200, got %d", dashboardAfterRec.Code)
	}

	var dashboardAfter map[string]any
	if err := json.Unmarshal(dashboardAfterRec.Body.Bytes(), &dashboardAfter); err != nil {
		t.Fatalf("dashboard after transaction unmarshal: %v", err)
	}

	summaryAfter, ok := dashboardAfter["summary"].(map[string]any)
	if !ok {
		t.Fatalf("expected dashboard summary object after transaction, got %T", dashboardAfter["summary"])
	}

	if count, _ := summaryAfter["transaction_count"].(float64); count != 1 {
		t.Fatalf("expected dashboard transaction_count=1 after transaction, got %v", count)
	}

	recentTransactions, ok := dashboardAfter["recent_transactions"].([]any)
	if !ok {
		t.Fatalf("expected recent_transactions array, got %T", dashboardAfter["recent_transactions"])
	}

	if len(recentTransactions) != 1 {
		t.Fatalf("expected 1 recent transaction, got %d", len(recentTransactions))
	}
}

func TestDashboardAndReceiptImageFlowWithProcessedReceipt(t *testing.T) {
	server := newIntegrationTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/register", server.authHandler.HandleRegister)
	mux.HandleFunc("/dashboard", server.withAuth(server.financeHandler.HandleDashboard))
	mux.HandleFunc("/line-receipts/", server.withAuth(server.receiptHandler.HandleByID))
	handler := withCORS(mux)

	registerReq := httptest.NewRequest(
		http.MethodPost,
		"/auth/register",
		bytes.NewBufferString(`{"username":"owner","password":"s3cret123"}`),
	)
	registerReq.Header.Set("Content-Type", "application/json")
	registerRec := httptest.NewRecorder()
	handler.ServeHTTP(registerRec, registerReq)

	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register expected 201, got %d", registerRec.Code)
	}

	var registerResp map[string]any
	if err := json.Unmarshal(registerRec.Body.Bytes(), &registerResp); err != nil {
		t.Fatalf("register unmarshal: %v", err)
	}

	token, _ := registerResp["token"].(string)
	if token == "" {
		t.Fatal("expected register token")
	}

	tempDir := t.TempDir()
	imagePath := tempDir + "/receipt.jpg"
	imageContent := []byte("fake-jpeg-bytes")
	if err := os.WriteFile(imagePath, imageContent, 0o644); err != nil {
		t.Fatalf("write temp receipt image: %v", err)
	}

	receipt, err := server.store.UpsertLineReceipt(store.LineReceiptInput{
		LineMessageID: "msg-image-1",
		LineUserID:    "U123",
	})
	if err != nil {
		t.Fatalf("upsert line receipt: %v", err)
	}

	if err := server.store.CompleteLineReceipt("msg-image-1", store.LineReceiptResultInput{
		ImagePath:       imagePath,
		ImageMimeType:   "image/jpeg",
		OCRText:         "Makro receipt",
		ReceiptTitle:    "Makro",
		VendorName:      "Makro",
		CurrencyCode:    "THB",
		ProcessingState: "processed",
	}); err != nil {
		t.Fatalf("complete line receipt: %v", err)
	}

	dashboardReq := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	dashboardReq.Header.Set("Authorization", "Bearer "+token)
	dashboardRec := httptest.NewRecorder()
	handler.ServeHTTP(dashboardRec, dashboardReq)

	if dashboardRec.Code != http.StatusOK {
		t.Fatalf("dashboard with receipt expected 200, got %d body=%s", dashboardRec.Code, dashboardRec.Body.String())
	}

	var dashboardResp map[string]any
	if err := json.Unmarshal(dashboardRec.Body.Bytes(), &dashboardResp); err != nil {
		t.Fatalf("dashboard unmarshal: %v", err)
	}

	lineReceipts, ok := dashboardResp["line_receipts"].([]any)
	if !ok {
		t.Fatalf("expected line_receipts array, got %T", dashboardResp["line_receipts"])
	}
	if len(lineReceipts) != 1 {
		t.Fatalf("expected 1 line receipt, got %d", len(lineReceipts))
	}

	imageReq := httptest.NewRequest(http.MethodGet, "/line-receipts/"+int64ToString(receipt.ID)+"/image", nil)
	imageReq.Header.Set("Authorization", "Bearer "+token)
	imageRec := httptest.NewRecorder()
	handler.ServeHTTP(imageRec, imageReq)

	if imageRec.Code != http.StatusOK {
		t.Fatalf("receipt image expected 200, got %d body=%s", imageRec.Code, imageRec.Body.String())
	}
	if got := imageRec.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatalf("expected image/jpeg content type, got %q", got)
	}
	if !bytes.Equal(imageRec.Body.Bytes(), imageContent) {
		t.Fatal("expected receipt image bytes to match")
	}
}
