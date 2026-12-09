package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cookieName  = "flame_session"
	maxFailures = 5
	failWindow  = 15 * time.Minute
)

type auth struct {
	pw      [sha256.Size]byte
	enabled bool
	secret  []byte
	delay   time.Duration  // pause after every failed login to slow guessing
	proxies []netip.Prefix // reverse proxies whose X-Forwarded-For is believed

	mu    sync.Mutex
	fails map[string][]time.Time // client IP -> recent failure times
}

func newAuth(password string, secret []byte, delay time.Duration, proxies []netip.Prefix) *auth {
	return &auth{pw: sha256.Sum256([]byte(password)), enabled: password != "", secret: secret,
		delay: delay, proxies: proxies, fails: map[string][]time.Time{}}
}

func (a *auth) sign(exp int64) string {
	e := strconv.FormatInt(exp, 10)
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte(e))
	return e + "." + hex.EncodeToString(m.Sum(nil))
}

func (a *auth) valid(tok string) bool {
	e, _, ok := strings.Cut(tok, ".")
	exp, err := strconv.ParseInt(e, 10, 64)
	if !a.enabled || !ok || err != nil || time.Now().Unix() >= exp {
		return false
	}
	return hmac.Equal([]byte(tok), []byte(a.sign(exp)))
}

func (a *auth) authenticated(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && a.valid(c.Value)
}

func (a *auth) checkPassword(in string) bool {
	h := sha256.Sum256([]byte(in))
	return subtle.ConstantTimeCompare(h[:], a.pw[:]) == 1
}

func (a *auth) trusted(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, p := range a.proxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// clientIP uses RemoteAddr. X-Forwarded-For is client-controlled, so it is only read when
// RemoteAddr is a trusted proxy, and then from the right: the first untrusted hop is the client.
func (a *auth) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" || !a.trusted(host) {
		return host
	}
	hops := strings.Split(xff, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		if h := strings.TrimSpace(hops[i]); i == 0 || !a.trusted(h) {
			return h
		}
	}
	return host
}

// reserve counts an attempt up front, so parallel requests cannot all pass the check before any fails.
func (a *auth) reserve(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.fails[ip]
	cut := time.Now().Add(-failWindow)
	for len(f) > 0 && f[0].Before(cut) {
		f = f[1:]
	}
	if len(f) >= maxFailures {
		a.fails[ip] = f
		return false
	}
	a.fails[ip] = append(f, time.Now())
	return true
}

// release gives back a reservation after a correct password.
func (a *auth) release(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.fails[ip]; len(f) > 1 {
		a.fails[ip] = f[:len(f)-1]
	} else {
		delete(a.fails, ip)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) (any, error) {
	a := s.auth
	if !a.enabled {
		return nil, &apiErr{http.StatusForbidden, "PASSWORD is not set"}
	}
	var in struct {
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := decode(w, r, &in, 1<<20); err != nil {
		return nil, err
	}
	ip := a.clientIP(r)
	if !a.reserve(ip) {
		return nil, &apiErr{http.StatusTooManyRequests, "too many failed attempts, try again later"}
	}
	if !a.checkPassword(in.Password) {
		time.Sleep(a.delay)
		return nil, &apiErr{http.StatusUnauthorized, "invalid password"}
	}
	a.release(ip)
	life := 24 * time.Hour
	if in.Remember {
		life = 30 * 24 * time.Hour
	}
	exp := time.Now().Add(life)
	c := &http.Cookie{Name: cookieName, Value: a.sign(exp.Unix()), Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"}
	if in.Remember {
		c.Expires = exp
	}
	http.SetCookie(w, c)
	return map[string]bool{"authenticated": true}, nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) (any, error) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	return map[string]bool{"authenticated": false}, nil
}
