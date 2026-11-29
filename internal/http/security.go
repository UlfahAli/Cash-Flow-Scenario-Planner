package http

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	stdhttp "net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"cashflow/internal/importer"
)

type opsConfig struct {
	metricsUser, metricsPassword string
	proxies                      []netip.Prefix
	demoPerHour, demoPerDay      int
}

func opsFromEnv() (opsConfig, error) {
	c := opsConfig{metricsUser: os.Getenv("METRICS_USER"), metricsPassword: os.Getenv("METRICS_PASSWORD"), demoPerHour: 5, demoPerDay: 100}
	if (c.metricsUser == "") != (c.metricsPassword == "") {
		return c, errors.New("set both METRICS_USER and METRICS_PASSWORD")
	}
	for _, part := range strings.FieldsFunc(os.Getenv("TRUSTED_PROXY_CIDRS"), func(r rune) bool { return r == ',' || r == ' ' }) {
		prefix, err := netip.ParsePrefix(part)
		if err != nil || prefix.Bits() == 0 {
			return c, errors.New("TRUSTED_PROXY_CIDRS must contain specific CIDR networks")
		}
		c.proxies = append(c.proxies, prefix)
	}
	for _, item := range []struct {
		name  string
		value *int
	}{{"DEMO_IP_HOURLY_LIMIT", &c.demoPerHour}, {"DEMO_DAILY_LIMIT", &c.demoPerDay}} {
		if raw := os.Getenv(item.name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 1_000_000 {
				return c, errors.New(item.name + " must be between 1 and 1000000")
			}
			*item.value = n
		}
	}
	return c, nil
}

func (c opsConfig) clientIP(r *stdhttp.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	peer = peer.Unmap()
	trusted := func(addr netip.Addr) bool {
		for _, prefix := range c.proxies {
			if prefix.Contains(addr) {
				return true
			}
		}
		return false
	}
	if !trusted(peer) {
		return peer.String()
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	if len(hops) > 32 {
		return peer.String()
	}
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil || hop.Zone() != "" {
			return peer.String()
		}
		address := hop.Unmap()
		if !trusted(address) || i == 0 {
			return address.String()
		}
	}
	return peer.String()
}

type csrfKey struct{}
type multipartKey struct{}

func csrfValue(r *stdhttp.Request) string {
	token, _ := r.Context().Value(csrfKey{}).(string)
	return token
}

func (a *app) cookieName(name string) string {
	if a.development {
		return name
	}
	return "__Host-" + name
}

func (a *app) csrfProof(r *stdhttp.Request, nonce string) []byte {
	session := ""
	if cookie, err := r.Cookie(a.cookieName(sessionName)); err == nil {
		session = cookie.Value
	}
	return a.sign("csrf:" + nonce + ":" + session)
}

func (a *app) validCSRF(r *stdhttp.Request, value string) bool {
	nonce, signature, ok := strings.Cut(value, ".")
	if !ok || len(nonce) != 36 || len(signature) != 64 {
		return false
	}
	proof, err := hex.DecodeString(signature)
	return err == nil && hmac.Equal(proof, a.csrfProof(r, nonce))
}

func (a *app) csrf(w stdhttp.ResponseWriter, r *stdhttp.Request, pattern string) (*stdhttp.Request, bool) {
	switch pattern {
	case "", "GET /static/", "GET /healthz", "GET /metrics":
		return r, true
	}
	name := a.cookieName("cashflow_csrf")
	cookie, err := r.Cookie(name)
	var token string
	if err == nil && a.validCSRF(r, cookie.Value) {
		token = cookie.Value
	}
	if r.Method == stdhttp.MethodGet || r.Method == stdhttp.MethodHead {
		w.Header().Set("Cache-Control", "no-store")
		if token == "" {
			nonce, err := newID()
			if err != nil {
				a.failure(w, r, err)
				return r, false
			}
			token = nonce.String() + "." + hex.EncodeToString(a.csrfProof(r, nonce.String()))
			stdhttp.SetCookie(w, &stdhttp.Cookie{Name: name, Value: token, Path: "/", HttpOnly: true,
				Secure: !a.development || r.TLS != nil, SameSite: stdhttp.SameSiteLaxMode})
		}
		return r.WithContext(context.WithValue(r.Context(), csrfKey{}, token)), true
	}
	if token == "" {
		stdhttp.Error(w, "Request verification failed. Reload the page and try again.", stdhttp.StatusForbidden)
		return r, false
	}
	submitted := r.Header.Get("X-CSRF-Token")
	if submitted != "" && !hmac.Equal([]byte(submitted), []byte(token)) {
		stdhttp.Error(w, "Request verification failed. Reload the page and try again.", stdhttp.StatusForbidden)
		return r, false
	}
	limit := int64(8192)
	message := "Request is too large"
	if pattern == "POST /receipts" {
		limit = importer.MaxBytes
		message = "Upload exceeds 256 KB"
	}
	if r.ContentLength > limit {
		stdhttp.Error(w, message, stdhttp.StatusRequestEntityTooLarge)
		return r, false
	}
	r.Body = stdhttp.MaxBytesReader(w, r.Body, limit)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var size *stdhttp.MaxBytesError
		if errors.As(err, &size) {
			stdhttp.Error(w, message, stdhttp.StatusRequestEntityTooLarge)
		} else {
			stdhttp.Error(w, "Could not read request", stdhttp.StatusBadRequest)
		}
		return r, false
	}
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(data))
	if pattern == "POST /receipts" {
		reader, err := r.MultipartReader()
		if err != nil {
			stdhttp.Error(w, "Choose a CSV file to upload", stdhttp.StatusUnprocessableEntity)
			return r, false
		}
		if submitted == "" {
			part, err := reader.NextPart()
			if err != nil || part.FormName() != "csrf_token" || part.FileName() != "" {
				stdhttp.Error(w, "Request verification failed. Reload the page and try again.", stdhttp.StatusForbidden)
				return r, false
			}
			raw, err := io.ReadAll(io.LimitReader(part, 256))
			if err == nil {
				submitted = string(raw)
			}
		}
		r = r.WithContext(context.WithValue(r.Context(), multipartKey{}, reader))
	} else {
		if submitted == "" {
			media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if media == "application/x-www-form-urlencoded" && r.ParseForm() == nil {
				submitted = r.PostForm.Get("csrf_token")
			}
		}
	}
	if !hmac.Equal([]byte(submitted), []byte(token)) {
		stdhttp.Error(w, "Request verification failed. Reload the page and try again.", stdhttp.StatusForbidden)
		return r, false
	}
	return r.WithContext(context.WithValue(r.Context(), csrfKey{}, token)), true
}

func uploadReader(r *stdhttp.Request) *multipart.Reader {
	reader, _ := r.Context().Value(multipartKey{}).(*multipart.Reader)
	return reader
}

func (a *app) securityHeaders(w stdhttp.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	if !a.development {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
}
