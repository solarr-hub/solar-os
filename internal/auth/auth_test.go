package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/solarr-hub/solar-os/internal/db"
)

func TestAuthFullLifecycleAndMiddleware(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open failed: %v", err)
	}
	defer d.Close()

	mgr := NewManager(d)

	has, err := mgr.HasUsers()
	if err != nil || has {
		t.Fatalf("expected empty user table, got has=%v err=%v", has, err)
	}

	// Weak password rejected
	if _, err := mgr.CreateInitialAdmin("admin", "short"); err != ErrWeakPassword {
		t.Fatalf("expected ErrWeakPassword, got %v", err)
	}

	// Create initial admin
	u, err := mgr.CreateInitialAdmin("nick", "super-secret-pass")
	if err != nil || u.Username != "nick" {
		t.Fatalf("CreateInitialAdmin failed: %v %+v", err, u)
	}

	// Second initial admin creation must fail
	if _, err := mgr.CreateInitialAdmin("attacker", "another-secret-pass"); err != ErrAlreadyInitialized {
		t.Fatalf("expected ErrAlreadyInitialized, got %v", err)
	}

	// Wrong password rejected
	if _, _, err := mgr.Authenticate("nick", "wrong-password"); err != ErrInvalidCredentials {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}

	// Correct password issues valid session
	authed, token, err := mgr.Authenticate("nick", "super-secret-pass")
	if err != nil || authed.ID != u.ID || token == "" {
		t.Fatalf("Authenticate failed: %v", err)
	}

	// Middleware blocks unauthenticated /api/v1/truenas/snapshot and allows authenticated
	protected := mgr.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/truenas/snapshot", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without cookie, got %d", rec.Code)
	}

	req := httptest.NewRequest("GET", "/api/v1/truenas/snapshot", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: token})
	rec2 := httptest.NewRecorder()
	protected.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid cookie, got %d", rec2.Code)
	}

	// Public /api/v1/auth/status passes without cookie
	rec3 := httptest.NewRecorder()
	protected.ServeHTTP(rec3, httptest.NewRequest("GET", "/api/v1/auth/status", nil))
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/v1/auth/status, got %d", rec3.Code)
	}

	// Password rotation works
	if err := mgr.ChangePassword(u.ID, "super-secret-pass", "brand-new-password"); err != nil {
		t.Fatalf("ChangePassword failed: %v", err)
	}
	if _, _, err := mgr.Authenticate("nick", "brand-new-password"); err != nil {
		t.Fatalf("login with rotated password failed: %v", err)
	}

	// Logout invalidates session token
	if err := mgr.Logout(token); err != nil {
		t.Fatalf("Logout failed: %v", err)
	}
	if _, ok := mgr.ValidateSession(token); ok {
		t.Fatalf("expected logged-out token to be rejected")
	}
}
