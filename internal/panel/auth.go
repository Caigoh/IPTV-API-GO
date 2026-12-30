package panel

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/config"
)

const (
	sessionCookie = "iptv_go_session"
	sessionTTL    = 30 * 24 * 3600
)

func (s *Server) loadSecret() error {
	path := s.app.Config().ConfigFile(".session_secret")
	if data, err := os.ReadFile(path); err == nil {
		if b, err := hex.DecodeString(strings.TrimSpace(string(data))); err == nil && len(b) >= 32 {
			s.secret = b
			return nil
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	s.secret = buf
	if err := os.MkdirAll(s.app.Config().ConfigDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(hex.EncodeToString(buf)+"\n"), 0o600)
}

func (s *Server) sign(exp string) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(exp))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) makeToken() string {
	exp := strconv.FormatInt(time.Now().Unix()+sessionTTL, 10)
	return exp + "." + s.sign(exp)
}

func (s *Server) validToken(tok string) bool {
	exp, sig, ok := strings.Cut(tok, ".")
	if !ok {
		return false
	}
	n, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || n <= time.Now().Unix() {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(s.sign(exp)))
}

func (s *Server) authenticated(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	return s.validToken(c.Value)
}

func (s *Server) setSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: s.makeToken(), Path: "/", MaxAge: sessionTTL,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func hashPassword(salt, pw string) string {
	h := sha256.Sum256([]byte(salt + ":" + pw))
	return hex.EncodeToString(h[:])
}

func (s *Server) verifyPassword(pw string) bool {
	path := s.app.Config().ConfigFile(".panel_password")
	if data, err := os.ReadFile(path); err == nil {
		parts := strings.SplitN(strings.TrimSpace(string(data)), "$", 2)
		if len(parts) == 2 {
			calc := hashPassword(parts[0], pw)
			return subtle.ConstantTimeCompare([]byte(calc), []byte(parts[1])) == 1
		}
	}
	env := config.EnvOr("PANEL_PASSWORD", "iptv-go")
	return subtle.ConstantTimeCompare([]byte(pw), []byte(env)) == 1
}

func (s *Server) storePassword(pw string) error {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	salt := hex.EncodeToString(buf)
	line := fmt.Sprintf("%s$%s\n", salt, hashPassword(salt, pw))
	return os.WriteFile(s.app.Config().ConfigFile(".panel_password"), []byte(line), 0o600)
}
