package main

import (
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

func pmaCookie(name string) bool {
	name = strings.TrimPrefix(name, "__Secure-")
	return strings.HasPrefix(name, "pma") || name == "phpMyAdmin" || name == "phpMyAdmin_https" || name == "LiteCPSignon"
}

// phpMyAdmin is reachable only through an authenticated panel session.
func (a *App) phpMyAdmin(w http.ResponseWriter, r *http.Request) {
	if a.system.demo {
		writeError(w, http.StatusServiceUnavailable, "phpMyAdmin requires the installed server.")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}
	if account := hostingAccountFromRequest(r); account != nil {
		a.hostingPHPMyAdmin(w, r, account)
		return
	}
	a.proxyPHPMyAdmin(w, r, nil, nil)
}

func (a *App) proxyPHPMyAdmin(w http.ResponseWriter, r *http.Request, hosting *hostingPMASession, onSignon func()) {
	proxy := newPHPMyAdminProxy(r, hosting, onSignon)
	w.Header().Del("Content-Security-Policy")
	proxy.ServeHTTP(w, r)
}

func newPHPMyAdminProxy(r *http.Request, hosting *hostingPMASession, onSignon func()) *httputil.ReverseProxy {
	target := &url.URL{Scheme: "http", Host: "127.0.0.1:9091"}
	cookieURL := &url.URL{Scheme: "https", Host: r.Host, Path: r.URL.Path}
	proxy := httputil.NewSingleHostReverseProxy(target)
	original := proxy.Director
	proxy.Director = func(request *http.Request) {
		original(request)
		request.URL.Path = "/" + strings.TrimPrefix(r.URL.Path, pmaPath)
		request.URL.RawPath = ""
		request.Header.Set("X-Forwarded-Host", r.Host)
		scheme := "http"
		if requestIsHTTPS(r) {
			scheme = "https"
		}
		request.Header.Set("X-Forwarded-Proto", scheme)
		// Never pass the panel session credential into PHP. Hosting requests
		// also discard browser-supplied PHP cookies, including stale admin ones.
		request.Header.Del("Cookie")
		if hosting != nil {
			request.Header.Del("Authorization")
			for _, cookie := range hosting.cookies.Cookies(cookieURL) {
				request.AddCookie(cookie)
			}
			return
		}
		for _, cookie := range r.Cookies() {
			if pmaCookie(cookie.Name) {
				request.AddCookie(cookie)
			}
		}
	}
	proxy.ModifyResponse = func(response *http.Response) error {
		if hosting != nil {
			for _, cookie := range response.Cookies() {
				if pmaCookie(cookie.Name) {
					hosting.cookies.SetCookies(cookieURL, []*http.Cookie{cookie})
				}
			}
			response.Header.Del("Set-Cookie")
			if onSignon != nil && response.StatusCode == http.StatusSeeOther {
				signedIn := false
				for _, cookie := range hosting.cookies.Cookies(cookieURL) {
					if cookie.Name == "LiteCPSignon" && cookie.Value != "" {
						signedIn = true
						break
					}
				}
				if !signedIn {
					return errors.New("phpMyAdmin did not establish a sign-on session")
				}
				onSignon()
			}
		}
		// phpMyAdmin supplies the CSP required by its bundled scripts.
		if response.Header.Get("Content-Security-Policy") == "" {
			response.Header.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; form-action 'self'")
		}
		response.Header.Set("X-Frame-Options", "DENY")
		response.Header.Set("Cache-Control", "no-store")
		return nil
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		writeError(w, http.StatusServiceUnavailable, "phpMyAdmin is unavailable. An administrator can verify the phpMyAdmin installation.")
	}
	return proxy
}
