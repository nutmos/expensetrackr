package api

import "github.com/gin-gonic/gin"

// ContentSecurityPolicy is the CSP sent with every response. The web app
// (pkg/web/static) loads only same-origin scripts and styles, has no inline
// <script>/<style> or style="" attributes and renders user data with
// textContent, so 'self' is enough. Swagger UI (/swagger/) replaces it with
// apidoc.UIContentSecurityPolicy.
const ContentSecurityPolicy = "default-src 'self'; base-uri 'none'; object-src 'none'; form-action 'self'; frame-ancestors 'none'"

// strictTransportSecurity is the HSTS value: browsers use only HTTPS for this
// host for a year. Subdomains are left out, as they may not be this service's.
const strictTransportSecurity = "max-age=31536000"

// securityHeaders sets the browser hardening headers on every response
// (issue #82): no MIME sniffing, no framing (clickjacking), a same-origin
// Referer only and a strict CSP as a second layer against XSS. Over HTTPS it adds
// Strict-Transport-Security, which browsers ignore on plain HTTP.
func (s *Server) securityHeaders(c *gin.Context) {
	h := c.Writer.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Content-Security-Policy", ContentSecurityPolicy)
	if s.isHTTPS(c) {
		h.Set("Strict-Transport-Security", strictTransportSecurity)
	}
	c.Next()
}
