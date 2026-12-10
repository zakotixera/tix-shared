package httpx

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/zakotixera/tix-shared/secret"
)

// StoredCookie is a serializable cookie record preserved across worker nodes and restarts.
type StoredCookie struct {
	Domain   string    `json:"domain"`
	Path     string    `json:"path"`
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Secure   bool      `json:"secure,omitempty"`
	HttpOnly bool      `json:"http_only,omitempty"`
	Expires  time.Time `json:"expires,omitempty"`
}

// SessionSnapshot captures a portable platform account session (cookies + tokens/headers)
// that can be sealed with secret.KeyRing and dispatched to any worker node or MyGo client.
type SessionSnapshot struct {
	Cookies   []StoredCookie    `json:"cookies,omitempty"`
	Tokens    map[string]string `json:"tokens,omitempty"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// Seal encrypts the SessionSnapshot into an authenticated secret.Envelope.
func (s SessionSnapshot) Seal(kr *secret.KeyRing, aad []byte) (secret.Envelope, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return secret.Envelope{}, err
	}
	return kr.Seal(raw, aad)
}

// OpenSession decrypts and unmarshals a SessionSnapshot from an authenticated secret.Envelope.
func OpenSession(kr *secret.KeyRing, env secret.Envelope, aad []byte) (SessionSnapshot, error) {
	raw, err := kr.Open(env, aad)
	if err != nil {
		return SessionSnapshot{}, err
	}
	var snap SessionSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return SessionSnapshot{}, err
	}
	return snap, nil
}

// SessionJar implements http.CookieJar with full export/import snapshot capability
// and auxiliary key-value token storage (e.g. CSRF tokens, refresh tokens, WBI keys).
type SessionJar struct {
	mu      sync.RWMutex
	cookies map[string]StoredCookie // key: domain + "|" + path + "|" + name
	tokens  map[string]string
}

// NewSessionJar creates an empty thread-safe SessionJar.
func NewSessionJar() *SessionJar {
	return &SessionJar{
		cookies: make(map[string]StoredCookie),
		tokens:  make(map[string]string),
	}
}

// NewSessionJarFrom restores a SessionJar from snap.
func NewSessionJarFrom(snap SessionSnapshot) *SessionJar {
	j := NewSessionJar()
	j.Import(snap)
	return j
}

// SetCookies implements http.CookieJar.
func (j *SessionJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if u == nil || len(cookies) == 0 {
		return
	}
	host := strings.ToLower(u.Hostname())
	now := time.Now()

	j.mu.Lock()
	defer j.mu.Unlock()

	for _, c := range cookies {
		if c == nil || c.Name == "" {
			continue
		}
		domain := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
		if domain == "" {
			domain = host
		}
		if !domainMatches(host, domain) {
			continue
		}
		path := c.Path
		if path == "" {
			path = "/"
		}
		key := domain + "|" + path + "|" + c.Name
		if c.MaxAge < 0 || (!c.Expires.IsZero() && c.Expires.Before(now)) {
			delete(j.cookies, key)
			continue
		}
		exp := c.Expires
		if c.MaxAge > 0 {
			exp = now.Add(time.Duration(c.MaxAge) * time.Second)
		}
		j.cookies[key] = StoredCookie{
			Domain:   domain,
			Path:     path,
			Name:     c.Name,
			Value:    c.Value,
			Secure:   c.Secure,
			HttpOnly: c.HttpOnly,
			Expires:  exp,
		}
	}
}

// Cookies implements http.CookieJar.
func (j *SessionJar) Cookies(u *url.URL) []*http.Cookie {
	if u == nil {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	reqPath := u.Path
	if reqPath == "" {
		reqPath = "/"
	}
	isHTTPS := strings.EqualFold(u.Scheme, "https")
	now := time.Now()

	j.mu.RLock()
	defer j.mu.RUnlock()

	out := make([]*http.Cookie, 0, len(j.cookies))
	for _, sc := range j.cookies {
		if !sc.Expires.IsZero() && sc.Expires.Before(now) {
			continue
		}
		if sc.Secure && !isHTTPS {
			continue
		}
		if !domainMatches(host, sc.Domain) {
			continue
		}
		if !strings.HasPrefix(reqPath, sc.Path) {
			continue
		}
		//nolint:gosec // G124: outbound http.CookieJar lookup pair, not a server Set-Cookie header
		out = append(out, &http.Cookie{
			Name:     sc.Name,
			Value:    sc.Value,
			Secure:   sc.Secure,
			HttpOnly: sc.HttpOnly,
		})
	}
	return out
}

// CookieValue looks up the first non-expired cookie matching name (and optional domain suffix).
func (j *SessionJar) CookieValue(domainSuffix, name string) (string, bool) {
	wantDomain := strings.ToLower(strings.TrimPrefix(domainSuffix, "."))
	now := time.Now()

	j.mu.RLock()
	defer j.mu.RUnlock()

	for _, sc := range j.cookies {
		if sc.Name != name {
			continue
		}
		if !sc.Expires.IsZero() && sc.Expires.Before(now) {
			continue
		}
		if wantDomain == "" || domainMatches(sc.Domain, wantDomain) || domainMatches(wantDomain, sc.Domain) {
			return sc.Value, true
		}
	}
	return "", false
}

// SetToken stores an auxiliary session token (e.g. "access_token", "refresh_token", "wbi_Mixin").
func (j *SessionJar) SetToken(key, value string) {
	j.mu.Lock()
	j.tokens[key] = value
	j.mu.Unlock()
}

// Token retrieves an auxiliary session token.
func (j *SessionJar) Token(key string) (string, bool) {
	j.mu.RLock()
	v, ok := j.tokens[key]
	j.mu.RUnlock()
	return v, ok
}

// Export captures a clean SessionSnapshot of all active cookies and tokens.
func (j *SessionJar) Export() SessionSnapshot {
	now := time.Now().UTC()
	j.mu.RLock()
	defer j.mu.RUnlock()

	cookies := make([]StoredCookie, 0, len(j.cookies))
	for _, sc := range j.cookies {
		if !sc.Expires.IsZero() && sc.Expires.Before(now) {
			continue
		}
		cookies = append(cookies, sc)
	}
	return SessionSnapshot{
		Cookies:   cookies,
		Tokens:    maps.Clone(j.tokens),
		UpdatedAt: now,
	}
}

// Import merges snap into the SessionJar.
func (j *SessionJar) Import(snap SessionSnapshot) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, sc := range snap.Cookies {
		domain := strings.ToLower(strings.TrimPrefix(sc.Domain, "."))
		path := sc.Path
		if path == "" {
			path = "/"
		}
		sc.Domain = domain
		sc.Path = path
		j.cookies[domain+"|"+path+"|"+sc.Name] = sc
	}
	for k, v := range snap.Tokens {
		j.tokens[k] = v
	}
}

func domainMatches(host, cookieDomain string) bool {
	if host == cookieDomain {
		return true
	}
	return strings.HasSuffix(host, "."+cookieDomain)
}
