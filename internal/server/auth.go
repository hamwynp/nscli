package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hamwynp/nscli/internal/config"
)

const (
	rounds     = 600_000
	cookieName = "nscli"
	sessionFor = 30 * 24 * time.Hour
	tries      = 6 // wrong passwords an address gets
	triesIn    = 15 * time.Minute
)

// HashPassword makes what config.json keeps.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, rounds, 32)
	if err != nil {
		return "", err
	}
	b := base64.RawStdEncoding.EncodeToString
	return "pbkdf2$" + strconv.Itoa(rounds) + "$" + b(salt) + "$" + b(key), nil
}

func checkPassword(stored, password string) bool {
	p := strings.Split(stored, "$")
	if len(p) != 4 || p[0] != "pbkdf2" {
		return false
	}
	n, err := strconv.Atoi(p[1])
	salt, err1 := base64.RawStdEncoding.DecodeString(p[2])
	want, err2 := base64.RawStdEncoding.DecodeString(p[3])
	if errors.Join(err, err1, err2) != nil || n < 1 || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, n, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// guard slows down guessing: a few wrong passwords per address, and a limit for everyone together.
type guard struct {
	mu    sync.Mutex
	wrong map[string][]time.Time
}

func (g *guard) allow(who string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	all := 0
	for k, l := range g.wrong {
		for len(l) > 0 && now.Sub(l[0]) > triesIn {
			l = l[1:]
		}
		if len(l) == 0 {
			delete(g.wrong, k)
			continue
		}
		g.wrong[k] = l
		all += len(l)
	}
	if len(g.wrong[who]) >= tries || all >= 200 {
		return false
	}
	// counted before the password is looked at, so many at once don't slip through
	g.wrong[who] = append(g.wrong[who], now)
	return true
}

func (g *guard) forgive(who string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.wrong, who)
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// Guarded puts a password in front of the API. The page itself is public; it holds nothing.
func (s *Server) Guarded() http.Handler {
	inner := s.Handler()
	g := &guard{wrong: map[string][]time.Time{}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secure(w)
		w.Header().Set("Nscli-Sign-In", "yes") // so the page knows to offer signing out
		who, _, _ := net.SplitHostPort(r.RemoteAddr)
		token := ""
		if c, err := r.Cookie(cookieName); err == nil {
			token = c.Value
		}
		switch {
		case !strings.HasPrefix(r.URL.Path, "/api/"):
			inner.ServeHTTP(w, r)
		case r.URL.Path == "/api/login" && r.Method == http.MethodPost:
			var q struct {
				Password string `json:"password"`
			}
			if r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&q) != nil {
				s.json(w, nil, failure{http.StatusBadRequest, "send JSON"})
				return
			}
			if !g.allow(who, time.Now()) {
				s.json(w, nil, failure{http.StatusTooManyRequests, "Too many tries. Wait 15 minutes."})
				return
			}
			if !checkPassword(s.cfg.Password, q.Password) {
				s.json(w, nil, failure{http.StatusUnauthorized, "That isn't the password."})
				return
			}
			g.forgive(who)
			raw := make([]byte, 32)
			if _, err := rand.Read(raw); err != nil {
				s.json(w, nil, err)
				return
			}
			token = hex.EncodeToString(raw)
			if err := s.db.AddSession(sha(token), time.Now().Add(sessionFor).Unix(), time.Now().Unix()); err != nil {
				s.json(w, nil, err)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", MaxAge: int(sessionFor.Seconds()),
				HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
			s.json(w, map[string]bool{"ok": true}, nil)
		case token == "" || !s.db.HasSession(sha(token), time.Now().Unix()):
			s.json(w, nil, failure{http.StatusUnauthorized, "sign in first"})
		case r.URL.Path == "/api/logout" && r.Method == http.MethodPost:
			err := s.db.DropSession(sha(token))
			http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true})
			s.json(w, map[string]bool{"ok": true}, err)
		default:
			inner.ServeHTTP(w, r)
		}
	})
}

func secure(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

// Certificate loads the panel's own certificate, or makes one that lasts ten years. Browsers ask
// about it once, because no authority vouches for it.
func Certificate() (tls.Certificate, error) {
	path, err := config.Path("panel.pem")
	if err != nil {
		return tls.Certificate{}, err
	}
	if c, err := tls.LoadX509KeyPair(path, path); err == nil {
		return c, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return tls.Certificate{}, err
	}
	t := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "nscli panel"}, DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	out := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder})...)
	if err := config.WriteFile(path, out); err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(out, out)
}
