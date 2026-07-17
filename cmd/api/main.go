package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/user/shop-finance-manager/internal/auth"
	"github.com/user/shop-finance-manager/internal/httpapi"
	"github.com/user/shop-finance-manager/internal/services/linebot"
	receiptservice "github.com/user/shop-finance-manager/internal/services/receipt"
	"github.com/user/shop-finance-manager/internal/store"
)

type apiServer struct {
	store          *store.Store
	jwtSecret      string
	httpClient     *http.Client
	systemHandler  httpapi.SystemHandler
	authHandler    httpapi.AuthHandler
	financeHandler httpapi.FinanceHandler
	lineBotService linebot.Service
	receiptService receiptservice.Service
	receiptHandler httpapi.ReceiptHandler
}

type contextKey string

const (
	userContextKey contextKey = "user"
	defaultPort               = "8080"
)

func main() {
	databaseURL := requireEnv("SHOP_FINANCE_DATABASE_URL", "DATABASE_URL")
	jwtSecret := requireEnv("SHOP_FINANCE_JWT_SECRET")
	listenAddr := normalizeListenAddr(getenv("SHOP_FINANCE_PORT", getenv("PORT", defaultPort)))

	dataStore, err := store.New(databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer dataStore.Close()

	server := &apiServer{
		store:      dataStore,
		jwtSecret:  jwtSecret,
		httpClient: &http.Client{Timeout: 20 * time.Second},
	}
	server.systemHandler = httpapi.SystemHandler{Store: dataStore}
	server.authHandler = httpapi.AuthHandler{Store: dataStore, JWTSecret: jwtSecret, UserFromContext: userFromContext}
	server.financeHandler = httpapi.FinanceHandler{Store: dataStore, UserFromContext: userFromContext}
	server.lineBotService = linebot.Service{
		AccessToken: getenv("LINE_CHANNEL_ACCESS_TOKEN", ""),
		APIBaseURL:  getenv("LINE_REPLY_API_BASE_URL", ""),
		HTTPClient:  server.httpClient,
	}
	server.receiptService = receiptservice.Service{
		Store:    dataStore,
		Notifier: server.lineBotService,
	}
	server.receiptHandler = httpapi.ReceiptHandler{
		Store:           dataStore,
		ReceiptService:  server.receiptService,
		UserFromContext: userFromContext,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", server.systemHandler.HandleRoot)
	mux.HandleFunc("/health", server.systemHandler.HandleHealth)
	mux.HandleFunc("/ready", server.systemHandler.HandleReady)
	mux.HandleFunc("/setup/status", server.authHandler.HandleSetupStatus)
	mux.HandleFunc("/auth/register", server.authHandler.HandleRegister)
	mux.HandleFunc("/auth/login", server.authHandler.HandleLogin)
	mux.HandleFunc("/auth/session", server.withAuth(server.authHandler.HandleSession))
	mux.HandleFunc("/auth/line/start", server.authHandler.HandleLineStart)
	mux.HandleFunc("/auth/line/challenge", server.withAuth(server.authHandler.HandleLineChallengeCreate))
	mux.HandleFunc("/auth/line/status", server.withAuth(server.authHandler.HandleLineStatus))
	mux.HandleFunc("/auth/line/exchange", server.authHandler.HandleLineExchange)
	mux.HandleFunc("/auth/line/link", server.withAuth(server.authHandler.HandleLineLink))
	mux.HandleFunc("/auth/line/unlink", server.withAuth(server.authHandler.HandleLineUnlink))
	mux.HandleFunc("/transactions", server.withAuth(server.financeHandler.HandleTransactions))
	mux.HandleFunc("/transactions/", server.withAuth(server.financeHandler.HandleTransactionByID))
	mux.HandleFunc("/reports/summary", server.withAuth(server.financeHandler.HandleReportSummary))
	mux.HandleFunc("/dashboard", server.withAuth(server.financeHandler.HandleDashboard))
	mux.HandleFunc("/ocr/status", server.withAuth(server.systemHandler.HandleOCRStatus))
	mux.HandleFunc("/line-receipts", server.withAuth(server.receiptHandler.HandleCollection))
	mux.HandleFunc("/line-receipts/", server.withAuth(server.receiptHandler.HandleByID))

	httpServer := &http.Server{
		Addr:              listenAddr,
		Handler:           withCORS(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Println("Starting Shop Finance Manager API on", listenAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal("ListenAndServe: ", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown failed: %v", err)
	}
}

func (s *apiServer) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		authHeader := r.Header.Get("Authorization")
		if !strings.HasPrefix(authHeader, "Bearer ") {
			log.Printf("auth request rejected path=%s method=%s ip=%s ua=%q reason=missing-bearer", r.URL.Path, r.Method, requestClientIP(r), strings.TrimSpace(r.UserAgent()))
			httpapi.WriteError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}

		token := strings.TrimPrefix(authHeader, "Bearer ")
		claims, err := auth.ParseToken(s.jwtSecret, token)
		if err != nil {
			log.Printf("auth request rejected path=%s method=%s ip=%s ua=%q reason=invalid-token token=%s", r.URL.Path, r.Method, requestClientIP(r), strings.TrimSpace(r.UserAgent()), shortTokenFingerprint(token))
			httpapi.WriteError(w, http.StatusUnauthorized, "invalid token")
			return
		}

		log.Printf("auth request ok path=%s method=%s username=%q user_id=%d ip=%s ua=%q", r.URL.Path, r.Method, claims.Username, claims.UserID, requestClientIP(r), strings.TrimSpace(r.UserAgent()))

		ctx := context.WithValue(r.Context(), userContextKey, auth.Claims{
			UserID:   claims.UserID,
			Username: claims.Username,
		})

		next(w, r.WithContext(ctx))
	}
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func userFromContext(ctx context.Context) auth.Claims {
	if claims, ok := ctx.Value(userContextKey).(auth.Claims); ok {
		return claims
	}

	return auth.Claims{}
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}

	return fallback
}

func normalizeListenAddr(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ":" + defaultPort
	}
	if strings.HasPrefix(value, ":") {
		return value
	}
	return ":" + value
}

func requestClientIP(r *http.Request) string {
	for _, header := range []string{"CF-Connecting-IP", "X-Forwarded-For", "X-Real-IP"} {
		value := strings.TrimSpace(r.Header.Get(header))
		if value == "" {
			continue
		}
		if header == "X-Forwarded-For" {
			parts := strings.Split(value, ",")
			if len(parts) > 0 {
				return strings.TrimSpace(parts[0])
			}
		}
		return value
	}

	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}

	return strings.TrimSpace(r.RemoteAddr)
}

func shortTokenFingerprint(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])[:12]
}

func requireEnv(keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}

	log.Fatalf("missing required environment variable: %s", strings.Join(keys, " or "))
	return ""
}
