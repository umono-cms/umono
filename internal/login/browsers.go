package login

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// CookieName is the name of the cookie that recognizes a browser.
	CookieName = "known_browser"

	// Lifetime is how long a browser is recognized after its last login.
	Lifetime = 365 * 24 * time.Hour
)

// Browsers recognizes the browsers that have signed in before by a signed
// cookie. The cookie is not a session: a login with it still needs the
// password. Nothing is stored on the server. The hash of the password is part
// of the signature, so a new password makes Umono forget every browser.
type Browsers struct {
	key    []byte
	secure bool
}

// NewBrowsers returns the Browsers that signs the cookies with key. secure
// sets their Secure attribute.
func NewBrowsers(key []byte, secure bool) *Browsers {
	return &Browsers{key: key, secure: secure}
}

// ID returns the ID of the browser that sent the cookie value. It returns
// false when Umono did not sign value with this key and passwordHash, or when
// it has expired.
func (b *Browsers) ID(value string, passwordHash []byte) (string, bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return "", false
	}

	id, expires, signature := parts[0], parts[1], parts[2]

	if !hmac.Equal([]byte(signature), []byte(b.sign(id, expires, passwordHash))) {
		return "", false
	}

	expiresAt, err := strconv.ParseInt(expires, 10, 64)
	if err != nil {
		return "", false
	}

	if time.Now().Unix() >= expiresAt {
		return "", false
	}

	return id, true
}

// Cookie returns the cookie that recognizes the browser id for Lifetime from
// now on. A browser without an ID, "", gets a new random one. The path is
// that of the login, the only request that reads the cookie.
func (b *Browsers) Cookie(id string, passwordHash []byte) *http.Cookie {
	if id == "" {
		id = rand.Text()
	}

	expires := strconv.FormatInt(time.Now().Add(Lifetime).Unix(), 10)
	value := strings.Join([]string{id, expires, b.sign(id, expires, passwordHash)}, ".")

	return &http.Cookie{
		Name:     CookieName,
		Value:    value,
		Path:     "/login",
		MaxAge:   int(Lifetime.Seconds()),
		Secure:   b.secure,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
}

// sign returns the signature of a cookie, in hex. Neither id nor expires
// contains a ".", so the signed text is unambiguous.
func (b *Browsers) sign(id, expires string, passwordHash []byte) string {
	mac := hmac.New(sha256.New, b.key)
	mac.Write([]byte(id))
	mac.Write([]byte("."))
	mac.Write([]byte(expires))
	mac.Write([]byte("."))
	mac.Write(passwordHash)

	return hex.EncodeToString(mac.Sum(nil))
}
