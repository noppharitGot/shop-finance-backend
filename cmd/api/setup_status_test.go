package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSetupStatusBeforeAndAfterFirstUser(t *testing.T) {
	server := newIntegrationTestServer(t)
	handler := http.HandlerFunc(server.authHandler.HandleSetupStatus)

	beforeReq := httptest.NewRequest(http.MethodGet, "/setup/status", nil)
	beforeRec := httptest.NewRecorder()
	handler.ServeHTTP(beforeRec, beforeReq)

	if beforeRec.Code != http.StatusOK {
		t.Fatalf("setup status before register expected 200, got %d", beforeRec.Code)
	}

	var before map[string]any
	if err := json.Unmarshal(beforeRec.Body.Bytes(), &before); err != nil {
		t.Fatalf("setup status before register unmarshal: %v", err)
	}

	if initialized, _ := before["initialized"].(bool); initialized {
		t.Fatal("expected initialized=false before first user")
	}
	if registerAllowed, _ := before["register_allowed"].(bool); !registerAllowed {
		t.Fatal("expected register_allowed=true before first user")
	}

	if userCount, _ := before["user_count"].(float64); userCount != 0 {
		t.Fatalf("expected user_count=0 before first user, got %v", userCount)
	}

	if _, err := server.store.CreateUser("owner", "$2a$10$JHbGYnXn7QDi5urN6byN2eB6qiAoLTW1E58uB9S9D4L5Aj5y6K8dK"); err != nil {
		t.Fatalf("create user: %v", err)
	}

	afterReq := httptest.NewRequest(http.MethodGet, "/setup/status", nil)
	afterRec := httptest.NewRecorder()
	handler.ServeHTTP(afterRec, afterReq)

	if afterRec.Code != http.StatusOK {
		t.Fatalf("setup status after register expected 200, got %d", afterRec.Code)
	}

	var after map[string]any
	if err := json.Unmarshal(afterRec.Body.Bytes(), &after); err != nil {
		t.Fatalf("setup status after register unmarshal: %v", err)
	}

	if initialized, _ := after["initialized"].(bool); !initialized {
		t.Fatal("expected initialized=true after first user")
	}
	if registerAllowed, _ := after["register_allowed"].(bool); registerAllowed {
		t.Fatal("expected register_allowed=false after first user")
	}

	if userCount, _ := after["user_count"].(float64); userCount != 1 {
		t.Fatalf("expected user_count=1 after first user, got %v", userCount)
	}
}
