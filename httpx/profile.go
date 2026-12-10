// Package httpx provides an adapter-oriented HTTP client runtime with
// serializable cookie/token sessions, device fingerprint header profiles,
// sticky proxy rotation with block cooldowns, request signing hooks, and
// integrated retry/breaker/telemetry instrumentation.
package httpx

import "net/http"

// DeviceProfile describes client browser or mobile app headers injected into
// outbound platform adapter requests.
type DeviceProfile struct {
	Name           string            `json:"name,omitempty"`
	DeviceID       string            `json:"device_id,omitempty"`
	UserAgent      string            `json:"user_agent,omitempty"`
	AcceptLanguage string            `json:"accept_language,omitempty"`
	SecCHUA        string            `json:"sec_ch_ua,omitempty"`
	SecCHUAMobile  string            `json:"sec_ch_ua_mobile,omitempty"`
	SecCHPlatform  string            `json:"sec_ch_ua_platform,omitempty"`
	Origin         string            `json:"origin,omitempty"`
	Referer        string            `json:"referer,omitempty"`
	ExtraHeaders   map[string]string `json:"extra_headers,omitempty"`
}

// DefaultDesktopProfile returns a modern desktop browser DeviceProfile baseline.
func DefaultDesktopProfile() DeviceProfile {
	return DeviceProfile{
		Name:           "desktop-chrome",
		UserAgent:      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36",
		AcceptLanguage: "zh-CN,zh;q=0.9,en;q=0.8",
		SecCHUA:        `"Chromium";v="136", "Google Chrome";v="136", "Not.A/Brand";v="99"`,
		SecCHUAMobile:  "?0",
		SecCHPlatform:  `"Windows"`,
	}
}

// Apply sets non-empty profile headers onto req without overwriting headers
// explicitly populated by the caller.
func (p DeviceProfile) Apply(req *http.Request) {
	if req == nil {
		return
	}
	setDefault := func(k, v string) {
		if v != "" && req.Header.Get(k) == "" {
			req.Header.Set(k, v)
		}
	}
	setDefault("User-Agent", p.UserAgent)
	setDefault("Accept-Language", p.AcceptLanguage)
	setDefault("Sec-CH-UA", p.SecCHUA)
	setDefault("Sec-CH-UA-Mobile", p.SecCHUAMobile)
	setDefault("Sec-CH-UA-Platform", p.SecCHPlatform)
	setDefault("Origin", p.Origin)
	setDefault("Referer", p.Referer)
	for k, v := range p.ExtraHeaders {
		setDefault(k, v)
	}
}
