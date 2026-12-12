package server

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kevindiu/kurokoAI/internal/config"
)

func newAuthTestServer(password string) *Server {
	key := sha256.Sum256([]byte("test-key:" + password))
	return &Server{
		cfg:        &config.Config{Password: password},
		sessionKey: key[:],
	}
}

func TestRequireAuth_CSRFAndSessionCookie(t *testing.T) {
	srv := newAuthTestServer("super-secret")
	okHandler := srv.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// 1. Mutating request without X-Kuroko-Client: shell is rejected with 403
	reqNoHeader := httptest.NewRequest(http.MethodPost, "/api/topics", nil)
	rec := httptest.NewRecorder()
	okHandler.ServeHTTP(rec, reqNoHeader)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing shell header, got %d", rec.Code)
	}

	// 2. Request with shell header but no session cookie gets 401
	reqNoCookie := httptest.NewRequest(http.MethodPost, "/api/topics", nil)
	reqNoCookie.Header.Set("X-Kuroko-Client", "shell")
	rec2 := httptest.NewRecorder()
	okHandler.ServeHTTP(rec2, reqNoCookie)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated request, got %d", rec2.Code)
	}

	// 3. Tampered session cookie gets 401
	reqTampered := httptest.NewRequest(http.MethodGet, "/api/topics", nil)
	reqTampered.AddCookie(&http.Cookie{Name: "kuroko_session", Value: "tampered-token"})
	rec3 := httptest.NewRecorder()
	okHandler.ServeHTTP(rec3, reqTampered)
	if rec3.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for tampered cookie, got %d", rec3.Code)
	}

	// 4. Valid signed session cookie + shell header passes with 200
	reqValid := httptest.NewRequest(http.MethodPost, "/api/topics", nil)
	reqValid.Header.Set("X-Kuroko-Client", "shell")
	reqValid.AddCookie(&http.Cookie{Name: "kuroko_session", Value: srv.signToken("authenticated")})
	rec4 := httptest.NewRecorder()
	okHandler.ServeHTTP(rec4, reqValid)
	if rec4.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid cookie + shell header, got %d", rec4.Code)
	}

	// 5. Open mode (no password) still enforces CSRF header on POST, allows GET
	openSrv := newAuthTestServer("")
	openHandler := openSrv.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	recOpenGet := httptest.NewRecorder()
	openHandler.ServeHTTP(recOpenGet, httptest.NewRequest(http.MethodGet, "/api/topics", nil))
	if recOpenGet.Code != http.StatusOK {
		t.Fatalf("expected 200 on open GET, got %d", recOpenGet.Code)
	}
	recOpenPost := httptest.NewRecorder()
	openHandler.ServeHTTP(recOpenPost, httptest.NewRequest(http.MethodPost, "/api/topics", nil))
	if recOpenPost.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on open POST without X-Kuroko-Client, got %d", recOpenPost.Code)
	}
}

func TestHandleAuthStatusLoginLogoutAndSecureCookie(t *testing.T) {
	srv := newAuthTestServer("hunter2")

	// Auth status before login
	recStatus := httptest.NewRecorder()
	srv.handleAuthStatus(recStatus, httptest.NewRequest(http.MethodGet, "/api/auth/status", nil))
	var st struct {
		PasswordEnabled bool `json:"password_enabled"`
		Authenticated   bool `json:"authenticated"`
	}
	_ = json.Unmarshal(recStatus.Body.Bytes(), &st)
	if !st.PasswordEnabled || st.Authenticated {
		t.Fatalf("unexpected pre-login status: %+v", st)
	}

	// Wrong password returns 401 and sets no cookie
	reqBad := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"wrong"}`))
	recBad := httptest.NewRecorder()
	srv.handleAuthLogin(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized || len(recBad.Result().Cookies()) != 0 {
		t.Fatalf("expected 401 with no cookies for wrong password, got %d cookies=%v", recBad.Code, recBad.Result().Cookies())
	}

	// Login with HTTPS forwarded header sets HttpOnly + Secure cookie
	reqHTTPS := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"hunter2"}`))
	reqHTTPS.Header.Set("X-Forwarded-Proto", "https")
	recLogin := httptest.NewRecorder()
	srv.handleAuthLogin(recLogin, reqHTTPS)
	if recLogin.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid login, got %d", recLogin.Code)
	}
	loginCookies := recLogin.Result().Cookies()
	if len(loginCookies) != 1 || loginCookies[0].Name != "kuroko_session" || !loginCookies[0].Secure || !loginCookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly+Secure kuroko_session cookie, got %+v", loginCookies)
	}

	// Login over plain HTTP does NOT set Secure flag (so localhost works)
	reqPlain := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"hunter2"}`))
	recPlain := httptest.NewRecorder()
	srv.handleAuthLogin(recPlain, reqPlain)
	plainCookies := recPlain.Result().Cookies()
	if len(plainCookies) != 1 || plainCookies[0].Secure {
		t.Fatalf("expected non-Secure cookie on plain HTTP, got %+v", plainCookies)
	}

	// Logout clears cookie and sets Secure under HTTPS
	reqLogout := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	reqLogout.Header.Set("X-Forwarded-Proto", "https")
	recLogout := httptest.NewRecorder()
	srv.handleAuthLogout(recLogout, reqLogout)
	cookies := recLogout.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "kuroko_session" || cookies[0].MaxAge != -1 || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatalf("unexpected logout cookie: %+v", cookies)
	}
}

func TestSlidingRateLimiter_DynamicSetLimit(t *testing.T) {
	rl := NewSlidingRateLimiter(1, time.Minute)
	if !rl.Allow("app-1") {
		t.Fatal("1st call should succeed")
	}
	if rl.Allow("app-1") {
		t.Fatal("2nd call should be blocked at limit=1")
	}
	// Raising limit dynamically immediately allows more requests
	rl.SetLimit(3)
	if !rl.Allow("app-1") || !rl.Allow("app-1") {
		t.Fatal("calls 2 and 3 should succeed after SetLimit(3)")
	}
	if rl.Allow("app-1") {
		t.Fatal("4th call should be blocked at limit=3")
	}
}
