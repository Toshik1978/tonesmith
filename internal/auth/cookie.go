package auth

import (
	"net/http"
	"time"
)

const (
	// sessionCookieName is the session cookie's name without the __Host- prefix, which DEV mode drops.
	sessionCookieName = "tonesmith_session"
	// startedSignInCookieName is the same of the cookie of a sign-in that waits for a code.
	startedSignInCookieName = "tonesmith_sign_in"
	// hostPrefix makes browsers accept the cookie only when it is Secure, has Path=/ and no Domain, so it is sent
	// only over HTTPS to this exact host.
	hostPrefix = "__Host-"
)

// SessionCookie writes, clears and reads the cookie that carries the session token, or, under a name of its own, the
// token of a sign-in that waits for a code ([NewStartedSignInCookie]). The browser keeps it from page scripts
// (HttpOnly) and sends it to this site only: SameSite=Lax, Path=/ and, in production, the __Host- prefix with Secure.
// In DEV mode the prefix and Secure are dropped so the cookie works over plain http://localhost.
type SessionCookie struct {
	name string
	dev  bool
}

// NewSessionCookie returns the session cookie for production, or for DEV mode when dev is set.
func NewSessionCookie(dev bool) SessionCookie {
	return SessionCookie{name: sessionCookieName, dev: dev}
}

// NewStartedSignInCookie returns the cookie that binds a sign-in that waits for a code to the browser, for production,
// or for DEV mode when dev is set. It is never read as a session.
func NewStartedSignInCookie(dev bool) SessionCookie {
	return SessionCookie{name: startedSignInCookieName, dev: dev}
}

// Name returns the cookie name, for example __Host-tonesmith_session, or tonesmith_session in DEV mode.
func (c SessionCookie) Name() string {
	if c.dev {
		return c.name
	}

	return hostPrefix + c.name
}

// Set makes the response store token in the cookie until expiresAt, for a session its absolute expiry; the server still
// ends the session earlier when it goes unused.
func (c SessionCookie) Set(w http.ResponseWriter, token string, expiresAt time.Time) {
	c.write(w, token, expiresAt, 0)
}

// Clear makes the response remove the cookie, for example on sign-out.
func (c SessionCookie) Clear(w http.ResponseWriter) {
	c.write(w, "", time.Time{}, -1)
}

// Token returns the token the request carries in the cookie, and whether there is one.
func (c SessionCookie) Token(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(c.Name())
	if err != nil || cookie.Value == "" {
		return "", false
	}

	return cookie.Value, true
}

// write adds the cookie with value, expiry and maxAge (as in [http.Cookie]) to the response, with the
// attributes every write of it carries.
func (c SessionCookie) write(w http.ResponseWriter, value string, expires time.Time, maxAge int) {
	//nolint:gosec // G124: Secure is off only in DEV mode, which serves plain http://localhost.
	http.SetCookie(w, &http.Cookie{
		Name:     c.Name(),
		Value:    value,
		Path:     "/",
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   !c.dev,
		SameSite: http.SameSiteLaxMode,
	})
}
