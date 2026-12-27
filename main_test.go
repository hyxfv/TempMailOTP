package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExtractOTPRequiresVerificationContext(t *testing.T) {
	cases := []struct{ input, want string }{
		{"Your verification code is 482913. It expires in 10 minutes.", "482913"},
		{"Use 731204 as your login code.", "731204"},
		{"Your order number is 123456 and total is 42.00", ""},
		{"Welcome to the service. Your account number is 123456.", ""},
	}
	for _, tc := range cases {
		if got := extractOTP(tc.input); got != tc.want {
			t.Errorf("extractOTP(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestHandlersStatusAndDelete(t *testing.T) {
	current.mu.Lock()
	current.Email = "test@example.com"
	current.LatestOTP = "918273"
	current.Status = "1 message(s) received"
	current.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()
	handleStatus(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var got Session
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if got.Email != "test@example.com" || got.LatestOTP != "918273" {
		t.Fatalf("unexpected session: %+v", got)
	}

	delReq := httptest.NewRequest(http.MethodPost, "/api/delete", nil)
	delRec := httptest.NewRecorder()
	handleDelete(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on delete, got %d", delRec.Code)
	}
	if current.Email != "" || current.LatestOTP != "" {
		t.Fatalf("expected cleared session after delete")
	}
}

func TestServeUIRemovedBrandingAndAlias(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	serveUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	html := rec.Body.String()
	if strings.Contains(html, "TEMP<span") || strings.Contains(html, "Gmail Bypass") {
		t.Fatalf("expected top brand logo and alias mode to be removed from UI")
	}
}
