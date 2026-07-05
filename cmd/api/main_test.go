package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/user/shop-finance-manager/internal/auth"
	"github.com/user/shop-finance-manager/internal/httpapi"
	"github.com/user/shop-finance-manager/internal/services/linebot"
	receiptservice "github.com/user/shop-finance-manager/internal/services/receipt"
	"github.com/user/shop-finance-manager/internal/store"
)

const testDatabaseURL = "postgres://shop_finance_app:shop_finance_dev@127.0.0.1:5432/shop_finance_manager_test?sslmode=disable"
const testDatabaseLockPath = "/tmp/shop-finance-manager-test-db.lock"

func lockTestDatabase(t *testing.T) func() {
	t.Helper()

	lockFile, err := os.OpenFile(filepath.Clean(testDatabaseLockPath), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open test database lock: %v", err)
	}
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		_ = lockFile.Close()
		t.Fatalf("lock test database: %v", err)
	}

	return func() {
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		_ = lockFile.Close()
	}
}

func newServerWithStore(dataStore *store.Store) *apiServer {
	server := &apiServer{
		store:      dataStore,
		jwtSecret:  "test-secret",
		httpClient: &http.Client{},
	}
	server.systemHandler = httpapi.SystemHandler{Store: dataStore}
	server.authHandler = httpapi.AuthHandler{Store: dataStore, JWTSecret: server.jwtSecret, UserFromContext: userFromContext}
	server.financeHandler = httpapi.FinanceHandler{Store: dataStore, UserFromContext: userFromContext}
	server.lineBotService = linebot.Service{HTTPClient: server.httpClient}
	server.receiptService = receiptservice.Service{
		Store:    dataStore,
		Notifier: server.lineBotService,
	}
	server.receiptHandler = httpapi.ReceiptHandler{
		Store:           dataStore,
		ReceiptService:  server.receiptService,
		UserFromContext: userFromContext,
	}
	return server
}

func newIntegrationTestServer(t *testing.T) *apiServer {
	t.Helper()
	unlock := lockTestDatabase(t)
	t.Cleanup(unlock)

	databaseURL := os.Getenv("SHOP_FINANCE_TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = testDatabaseURL
	}

	dataStore, err := store.New(databaseURL)
	if err != nil {
		t.Skipf("postgres test database unavailable: %v", err)
	}

	if _, err := dataStore.Exec(`TRUNCATE TABLE line_receipts, transactions, users RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate test tables: %v", err)
	}

	t.Cleanup(func() {
		_, _ = dataStore.Exec(`TRUNCATE TABLE line_receipts, transactions, users RESTART IDENTITY CASCADE`)
		_ = dataStore.Close()
	})

	return newServerWithStore(dataStore)
}

func TestRootHandler(t *testing.T) {
	server := newServerWithStore(nil)
	handler := withCORS(http.HandlerFunc(server.systemHandler.HandleRoot))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if rec.Body.String() != "Shop Finance Manager API is running!" {
		t.Fatalf("unexpected body: %q", rec.Body.String())
	}

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("expected CORS wildcard, got %q", got)
	}
}

func TestOptionsReturnsNoContent(t *testing.T) {
	server := newServerWithStore(nil)
	handler := withCORS(http.HandlerFunc(server.systemHandler.HandleRoot))

	req := httptest.NewRequest(http.MethodOptions, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rec.Code)
	}
}

func TestRegisterLoginTransactionAndSummaryFlow(t *testing.T) {
	server := newIntegrationTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/register", server.authHandler.HandleRegister)
	mux.HandleFunc("/auth/login", server.authHandler.HandleLogin)
	mux.HandleFunc("/auth/session", server.withAuth(server.authHandler.HandleSession))
	mux.HandleFunc("/transactions", server.withAuth(server.financeHandler.HandleTransactions))
	mux.HandleFunc("/reports/summary", server.withAuth(server.financeHandler.HandleReportSummary))
	handler := withCORS(mux)

	registerBody := bytes.NewBufferString(`{"username":"owner","password":"s3cret123"}`)
	registerReq := httptest.NewRequest(http.MethodPost, "/auth/register", registerBody)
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

	transactionBody := bytes.NewBufferString(`{"type":"income","amount":1200.50,"category":"sales","description":"Morning sales"}`)
	transactionReq := httptest.NewRequest(http.MethodPost, "/transactions", transactionBody)
	transactionReq.Header.Set("Authorization", "Bearer "+token)
	transactionReq.Header.Set("Content-Type", "application/json")
	transactionRec := httptest.NewRecorder()
	handler.ServeHTTP(transactionRec, transactionReq)

	if transactionRec.Code != http.StatusCreated {
		t.Fatalf("transaction expected 201, got %d", transactionRec.Code)
	}

	summaryReq := httptest.NewRequest(http.MethodGet, "/reports/summary", nil)
	summaryReq.Header.Set("Authorization", "Bearer "+token)
	summaryRec := httptest.NewRecorder()
	handler.ServeHTTP(summaryRec, summaryReq)

	if summaryRec.Code != http.StatusOK {
		t.Fatalf("summary expected 200, got %d", summaryRec.Code)
	}

	var summary map[string]any
	if err := json.Unmarshal(summaryRec.Body.Bytes(), &summary); err != nil {
		t.Fatalf("summary unmarshal: %v", err)
	}

	if summary["transaction_count"].(float64) != 1 {
		t.Fatalf("expected 1 transaction, got %v", summary["transaction_count"])
	}

	sessionReq := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	sessionReq.Header.Set("Authorization", "Bearer "+token)
	sessionRec := httptest.NewRecorder()
	handler.ServeHTTP(sessionRec, sessionReq)

	if sessionRec.Code != http.StatusOK {
		t.Fatalf("session expected 200, got %d", sessionRec.Code)
	}
}

func TestRegisterRejectedAfterSetupComplete(t *testing.T) {
	server := newIntegrationTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/register", server.authHandler.HandleRegister)
	handler := withCORS(mux)

	firstReq := httptest.NewRequest(http.MethodPost, "/auth/register", bytes.NewBufferString(`{"username":"owner","password":"s3cret123"}`))
	firstReq.Header.Set("Content-Type", "application/json")
	firstRec := httptest.NewRecorder()
	handler.ServeHTTP(firstRec, firstReq)
	if firstRec.Code != http.StatusCreated {
		t.Fatalf("first register expected 201, got %d", firstRec.Code)
	}

	secondReq := httptest.NewRequest(http.MethodPost, "/auth/register", bytes.NewBufferString(`{"username":"staff","password":"s3cret123"}`))
	secondReq.Header.Set("Content-Type", "application/json")
	secondRec := httptest.NewRecorder()
	handler.ServeHTTP(secondRec, secondReq)
	if secondRec.Code != http.StatusConflict {
		t.Fatalf("second register expected 409, got %d", secondRec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(secondRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("second register unmarshal: %v", err)
	}
	if resp["error"] != "setup already completed; please sign in" {
		t.Fatalf("unexpected register error: %v", resp["error"])
	}
}

func TestLoginBeforeSetupReturnsConflict(t *testing.T) {
	server := newIntegrationTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/login", server.authHandler.HandleLogin)
	handler := withCORS(mux)

	req := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBufferString(`{"username":"owner","password":"s3cret123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("login before setup expected 409, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("login before setup unmarshal: %v", err)
	}
	if resp["error"] != "setup not completed; register the first account" {
		t.Fatalf("unexpected login error: %v", resp["error"])
	}
}

func TestCreateLineChallengeReturnsPairingInstructions(t *testing.T) {
	server := newIntegrationTestServer(t)
	hashedPassword, err := auth.HashPassword("s3cret123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user, err := server.store.CreateInitialUser("linechallenge-owner", hashedPassword)
	if err != nil {
		t.Fatalf("create initial user: %v", err)
	}
	token, err := auth.CreateToken(server.jwtSecret, user.ID, user.Username)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/auth/line/challenge", server.withAuth(server.authHandler.HandleLineChallengeCreate))
	handler := withCORS(mux)

	req := httptest.NewRequest(http.MethodPost, "/auth/line/challenge", bytes.NewBufferString(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("challenge create expected 200, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("challenge create unmarshal: %v", err)
	}

	code, _ := resp["challenge_code"].(string)
	if code == "" || !strings.HasPrefix(code, "LNK-") {
		t.Fatalf("expected formatted challenge code, got %q", code)
	}

	lineMessage, _ := resp["line_message"].(string)
	if !strings.Contains(lineMessage, code) {
		t.Fatalf("expected line message to include code, got %q", lineMessage)
	}
}

func TestRegisterRejectsUnknownJSONFields(t *testing.T) {
	server := newIntegrationTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/register", server.authHandler.HandleRegister)
	handler := withCORS(mux)

	req := httptest.NewRequest(http.MethodPost, "/auth/register", bytes.NewBufferString(`{"username":"owner","password":"s3cret123","role":"admin"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("register with unknown field expected 400, got %d", rec.Code)
	}
}

func TestLineLoginExchangeAutoLinksSingleUser(t *testing.T) {
	server := newIntegrationTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/register", server.authHandler.HandleRegister)
	mux.HandleFunc("/auth/line/exchange", server.authHandler.HandleLineExchange)
	handler := withCORS(mux)

	registerReq := httptest.NewRequest(http.MethodPost, "/auth/register", bytes.NewBufferString(`{"username":"owner","password":"s3cret123"}`))
	registerReq.Header.Set("Content-Type", "application/json")
	registerRec := httptest.NewRecorder()
	handler.ServeHTTP(registerRec, registerReq)
	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register expected 201, got %d", registerRec.Code)
	}

	ticket, err := server.store.CreateLineLoginTicket("U-line-single", "line_sso", time.Now().Add(15*time.Minute))
	if err != nil {
		t.Fatalf("create line login ticket: %v", err)
	}

	exchangeReq := httptest.NewRequest(http.MethodPost, "/auth/line/exchange", bytes.NewBufferString(`{"ticket":"`+ticket+`","next":"/receipts"}`))
	exchangeReq.Header.Set("Content-Type", "application/json")
	exchangeRec := httptest.NewRecorder()
	handler.ServeHTTP(exchangeRec, exchangeReq)

	if exchangeRec.Code != http.StatusOK {
		t.Fatalf("exchange expected 200, got %d body=%s", exchangeRec.Code, exchangeRec.Body.String())
	}

	var exchangeResp struct {
		Token      string `json:"token"`
		LineUserID string `json:"line_user_id"`
		Next       string `json:"next"`
		Linked     bool   `json:"linked"`
		AutoLinked bool   `json:"auto_linked"`
		User       struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		} `json:"user"`
	}
	if err := json.Unmarshal(exchangeRec.Body.Bytes(), &exchangeResp); err != nil {
		t.Fatalf("exchange unmarshal: %v", err)
	}

	if exchangeResp.Token == "" {
		t.Fatal("expected token in exchange response")
	}
	if exchangeResp.Next != "/receipts" {
		t.Fatalf("expected next path /receipts, got %q", exchangeResp.Next)
	}
	if !exchangeResp.Linked || !exchangeResp.AutoLinked {
		t.Fatalf("expected linked auto-linked response, got linked=%v auto_linked=%v", exchangeResp.Linked, exchangeResp.AutoLinked)
	}
	if exchangeResp.User.Username != "owner" {
		t.Fatalf("expected owner username, got %q", exchangeResp.User.Username)
	}

	claims, err := auth.ParseToken(server.jwtSecret, exchangeResp.Token)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	if claims.Username != "owner" {
		t.Fatalf("expected token for owner, got %q", claims.Username)
	}

	identity, err := server.store.GetLineIdentityByLineUserID("U-line-single")
	if err != nil {
		t.Fatalf("expected stored line identity: %v", err)
	}
	if identity.UserID != exchangeResp.User.ID {
		t.Fatalf("expected line identity user id %d, got %d", exchangeResp.User.ID, identity.UserID)
	}
}

func TestLineLoginExchangeRequiresLinkWhenMultipleUsers(t *testing.T) {
	server := newIntegrationTestServer(t)

	registerReq := httptest.NewRequest(http.MethodPost, "/auth/register", bytes.NewBufferString(`{"username":"owner","password":"s3cret123"}`))
	registerReq.Header.Set("Content-Type", "application/json")
	registerRec := httptest.NewRecorder()
	http.HandlerFunc(server.authHandler.HandleRegister).ServeHTTP(registerRec, registerReq)
	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register expected 201, got %d", registerRec.Code)
	}

	passwordHash, err := auth.HashPassword("staff123")
	if err != nil {
		t.Fatalf("hash staff password: %v", err)
	}
	if _, err := server.store.CreateUser("staff", passwordHash); err != nil {
		t.Fatalf("create staff user: %v", err)
	}

	ticket, err := server.store.CreateLineLoginTicket("U-line-multi", "line_sso", time.Now().Add(15*time.Minute))
	if err != nil {
		t.Fatalf("create line login ticket: %v", err)
	}

	exchangeReq := httptest.NewRequest(http.MethodPost, "/auth/line/exchange", bytes.NewBufferString(`{"ticket":"`+ticket+`","next":"/receipts"}`))
	exchangeReq.Header.Set("Content-Type", "application/json")
	exchangeRec := httptest.NewRecorder()
	http.HandlerFunc(server.authHandler.HandleLineExchange).ServeHTTP(exchangeRec, exchangeReq)

	if exchangeRec.Code != http.StatusConflict {
		t.Fatalf("exchange expected 409, got %d body=%s", exchangeRec.Code, exchangeRec.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(exchangeRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("exchange unmarshal: %v", err)
	}
	if needsLink, _ := resp["needs_link"].(bool); !needsLink {
		t.Fatalf("expected needs_link response, got %#v", resp)
	}

	if _, err := server.store.GetLineIdentityByLineUserID("U-line-multi"); !errors.Is(err, store.ErrLineIdentityNotFound) {
		t.Fatalf("expected no line identity to be created, got err=%v", err)
	}
}

func TestLineIdentityStatusLinkAndUnlink(t *testing.T) {
	server := newIntegrationTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/register", server.authHandler.HandleRegister)
	mux.HandleFunc("/auth/login", server.authHandler.HandleLogin)
	mux.HandleFunc("/auth/session", server.withAuth(server.authHandler.HandleSession))
	mux.HandleFunc("/auth/line/status", server.withAuth(server.authHandler.HandleLineStatus))
	mux.HandleFunc("/auth/line/link", server.withAuth(server.authHandler.HandleLineLink))
	mux.HandleFunc("/auth/line/unlink", server.withAuth(server.authHandler.HandleLineUnlink))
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
		t.Fatalf("register unmarshal: %v", err)
	}
	token, _ := registerResp["token"].(string)
	if token == "" {
		t.Fatal("expected register token")
	}

	statusReq := httptest.NewRequest(http.MethodGet, "/auth/line/status", nil)
	statusReq.Header.Set("Authorization", "Bearer "+token)
	statusRec := httptest.NewRecorder()
	handler.ServeHTTP(statusRec, statusReq)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("status expected 200, got %d", statusRec.Code)
	}

	var statusResp map[string]any
	if err := json.Unmarshal(statusRec.Body.Bytes(), &statusResp); err != nil {
		t.Fatalf("status unmarshal: %v", err)
	}
	if linked, _ := statusResp["linked"].(bool); linked {
		t.Fatal("expected unlinked status before linking")
	}

	linkReq := httptest.NewRequest(http.MethodPost, "/auth/line/link", bytes.NewBufferString(`{"line_user_id":"U-linked-1","display_name":"Benjamin","picture_url":"https://example.com/avatar.png","link_source":"manual"}`))
	linkReq.Header.Set("Authorization", "Bearer "+token)
	linkReq.Header.Set("Content-Type", "application/json")
	linkRec := httptest.NewRecorder()
	handler.ServeHTTP(linkRec, linkReq)
	if linkRec.Code != http.StatusOK {
		t.Fatalf("link expected 200, got %d body=%s", linkRec.Code, linkRec.Body.String())
	}

	statusReq2 := httptest.NewRequest(http.MethodGet, "/auth/line/status", nil)
	statusReq2.Header.Set("Authorization", "Bearer "+token)
	statusRec2 := httptest.NewRecorder()
	handler.ServeHTTP(statusRec2, statusReq2)
	if statusRec2.Code != http.StatusOK {
		t.Fatalf("status after link expected 200, got %d", statusRec2.Code)
	}

	var linkedStatus map[string]any
	if err := json.Unmarshal(statusRec2.Body.Bytes(), &linkedStatus); err != nil {
		t.Fatalf("linked status unmarshal: %v", err)
	}
	if linked, _ := linkedStatus["linked"].(bool); !linked {
		t.Fatal("expected linked status after linking")
	}

	unlinkReq := httptest.NewRequest(http.MethodPost, "/auth/line/unlink", bytes.NewBufferString(`{"line_user_id":"U-linked-1"}`))
	unlinkReq.Header.Set("Authorization", "Bearer "+token)
	unlinkReq.Header.Set("Content-Type", "application/json")
	unlinkRec := httptest.NewRecorder()
	handler.ServeHTTP(unlinkRec, unlinkReq)
	if unlinkRec.Code != http.StatusOK {
		t.Fatalf("unlink expected 200, got %d body=%s", unlinkRec.Code, unlinkRec.Body.String())
	}

	statusReq3 := httptest.NewRequest(http.MethodGet, "/auth/line/status", nil)
	statusReq3.Header.Set("Authorization", "Bearer "+token)
	statusRec3 := httptest.NewRecorder()
	handler.ServeHTTP(statusRec3, statusReq3)
	if statusRec3.Code != http.StatusOK {
		t.Fatalf("status after unlink expected 200, got %d", statusRec3.Code)
	}

	var unlinkedStatus map[string]any
	if err := json.Unmarshal(statusRec3.Body.Bytes(), &unlinkedStatus); err != nil {
		t.Fatalf("unlinked status unmarshal: %v", err)
	}
	if linked, _ := unlinkedStatus["linked"].(bool); linked {
		t.Fatal("expected unlinked status after unlink")
	}
}
