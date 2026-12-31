package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/solarr-hub/solar-os/internal/db"
	"golang.org/x/crypto/argon2"
)

const (
	CookieName      = "solar_session"
	SessionLifetime = 7 * 24 * time.Hour

	argonTime    uint32 = 1
	argonMemory  uint32 = 64 * 1024
	argonThreads uint8  = 4
	argonKeyLen  uint32 = 32
)

var (
	ErrAlreadyInitialized = errors.New("admin account already configured")
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrWeakPassword       = errors.New("password must be at least 8 characters")
	ErrInvalidUsername    = errors.New("username must be 2-32 alphanumeric, dash, or underscore characters")
)

type User struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

type contextKey string

const userContextKey contextKey = "solar_auth_user"

// Manager handles Argon2id user credentials and SQLite-backed HttpOnly sessions.
type Manager struct {
	db *db.DB
}

func NewManager(d *db.DB) *Manager {
	return &Manager{db: d}
}

func (m *Manager) HasUsers() (bool, error) {
	var count int
	if err := m.db.SQL.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (m *Manager) CreateInitialAdmin(username, password string) (User, error) {
	u := strings.TrimSpace(strings.ToLower(username))
	if !isValidUsername(u) {
		return User{}, ErrInvalidUsername
	}
	if len(password) < 8 {
		return User{}, ErrWeakPassword
	}
	has, err := m.HasUsers()
	if err != nil {
		return User{}, err
	}
	if has {
		return User{}, ErrAlreadyInitialized
	}

	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	idBytes := make([]byte, 8)
	if _, err := rand.Read(idBytes); err != nil {
		return User{}, err
	}
	now := time.Now().UTC()
	user := User{
		ID:        "usr-" + hex.EncodeToString(idBytes),
		Username:  u,
		Role:      "admin",
		CreatedAt: now,
	}
	_, err = m.db.SQL.Exec(
		`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (?, ?, ?, ?, ?)`,
		user.ID, user.Username, hash, user.Role, now,
	)
	if err != nil {
		return User{}, err
	}
	_ = m.db.RecordAudit(user.Username, "admin_setup", user.ID, "{}")
	return user, nil
}

func (m *Manager) Authenticate(username, password string) (User, string, error) {
	u := strings.TrimSpace(strings.ToLower(username))
	var user User
	var storedHash string
	err := m.db.SQL.QueryRow(
		`SELECT id, username, password_hash, role, created_at FROM users WHERE username = ?`, u,
	).Scan(&user.ID, &user.Username, &storedHash, &user.Role, &user.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", ErrInvalidCredentials
	}
	if err != nil {
		return User{}, "", err
	}
	if !VerifyPassword(password, storedHash) {
		return User{}, "", ErrInvalidCredentials
	}

	token, err := m.CreateSession(user.ID)
	if err != nil {
		return User{}, "", err
	}
	return user, token, nil
}

func (m *Manager) CreateSession(userID string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now().UTC()
	exp := now.Add(SessionLifetime)
	_, err := m.db.SQL.Exec(
		`INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		hashToken(token), userID, now, exp,
	)
	if err != nil {
		return "", err
	}
	// Best-effort cleanup of expired sessions
	_, _ = m.db.SQL.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now)
	return token, nil
}

func (m *Manager) ValidateSession(rawToken string) (User, bool) {
	tok := strings.TrimSpace(rawToken)
	if tok == "" {
		return User{}, false
	}
	var user User
	var exp time.Time
	err := m.db.SQL.QueryRow(
		`SELECT u.id, u.username, u.role, u.created_at, s.expires_at
		 FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ?`,
		hashToken(tok),
	).Scan(&user.ID, &user.Username, &user.Role, &user.CreatedAt, &exp)
	if err != nil {
		return User{}, false
	}
	if time.Now().UTC().After(exp) {
		_, _ = m.db.SQL.Exec(`DELETE FROM sessions WHERE token_hash = ?`, hashToken(tok))
		return User{}, false
	}
	return user, true
}

func (m *Manager) Logout(rawToken string) error {
	if strings.TrimSpace(rawToken) == "" {
		return nil
	}
	_, err := m.db.SQL.Exec(`DELETE FROM sessions WHERE token_hash = ?`, hashToken(rawToken))
	return err
}

func (m *Manager) ChangePassword(userID, oldPassword, newPassword string) error {
	if len(newPassword) < 8 {
		return ErrWeakPassword
	}
	var storedHash string
	if err := m.db.SQL.QueryRow(`SELECT password_hash FROM users WHERE id = ?`, userID).Scan(&storedHash); err != nil {
		return err
	}
	if !VerifyPassword(oldPassword, storedHash) {
		return ErrInvalidCredentials
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	_, err = m.db.SQL.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, newHash, userID)
	return err
}

func SetSessionCookie(w http.ResponseWriter, token string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   int(SessionLifetime.Seconds()),
	})
}

func ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func ExtractToken(r *http.Request) string {
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		return c.Value
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	return ""
}

func UserFromContext(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userContextKey).(User)
	return u, ok
}

// Middleware enforces session authentication on all protected /api/v1/* endpoints once an admin user exists.
func (m *Manager) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, "/api/v1/") ||
			strings.HasPrefix(p, "/api/v1/auth/") ||
			p == "/api/v1/cluster/join" ||
			p == "/api/v1/cluster/heartbeat" {
			next.ServeHTTP(w, r)
			return
		}

		user, ok := m.ValidateSession(ExtractToken(r))
		if ok {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userContextKey, user)))
			return
		}

		hasUsers, err := m.HasUsers()
		if err != nil {
			http.Error(w, `{"error":"auth store error"}`, http.StatusInternalServerError)
			return
		}
		if !hasUsers {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"initial setup required","setup_required":true}`))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"authentication required"}`))
	})
}

func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var mem, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &t, &p); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, t, mem, p, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func isValidUsername(u string) bool {
	if len(u) < 2 || len(u) > 32 {
		return false
	}
	for _, r := range u {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}
