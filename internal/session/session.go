// Package session keeps the sessions of the admin interface. It does not
// depend on an HTTP framework: a session is found by the value of its cookie,
// and the cookies it gives are net/http's.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"
)

// CookieName is the name of the session cookie.
const CookieName = "session_id"

// Lifetime is how long a session lasts after the login. Using the session
// does not extend it.
const Lifetime = 72 * time.Hour

// record is what a storage keeps for a session: its data and when it
// expires.
type record struct {
	data    []byte
	expires time.Time
}

// storage keeps the records of the sessions by their IDs.
type storage interface {
	// get returns the record of id, and false when there is none.
	get(id string) (record, bool, error)
	set(id string, r record) error
	delete(id string) error
	// deleteExpired deletes the records that expired at or before now.
	deleteExpired(now time.Time) error
	close() error
}

// data is the content of a session.
type data struct {
	Username string `json:"username"`
}

// Store keeps the sessions of the admin interface.
type Store struct {
	storage storage
	secure  bool
	now     func() time.Time
}

func newStore(storage storage, secure bool) *Store {
	return &Store{storage: storage, secure: secure, now: time.Now}
}

// Login starts a session of username and returns its cookie. The session
// gets a new ID, and the session of previous, the ID the request came with,
// ends. Expired sessions are deleted.
func (s *Store) Login(previous, username string) (*http.Cookie, error) {
	now := s.now()
	if previous != "" {
		if err := s.storage.delete(previous); err != nil {
			return nil, err
		}
	}
	if err := s.storage.deleteExpired(now); err != nil {
		return nil, err
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(data{Username: username})
	if err != nil {
		return nil, err
	}
	if err := s.storage.set(id, record{data: b, expires: now.Add(Lifetime)}); err != nil {
		return nil, err
	}
	return s.cookie(id, int(Lifetime.Seconds())), nil
}

// Username returns the username of the session id, and false when there is
// no such session: none was started, it ended or expired, or its record
// cannot be read. An expired record is deleted.
func (s *Store) Username(id string) (string, bool, error) {
	if id == "" {
		return "", false, nil
	}
	r, ok, err := s.storage.get(id)
	if err != nil || !ok {
		return "", false, err
	}
	if !s.now().Before(r.expires) {
		return "", false, s.storage.delete(id)
	}
	var d data
	if err := json.Unmarshal(r.data, &d); err != nil || d.Username == "" {
		return "", false, nil
	}
	return d.Username, true, nil
}

// Logout ends the session id and returns the cookie that removes it.
func (s *Store) Logout(id string) (*http.Cookie, error) {
	if id != "" {
		if err := s.storage.delete(id); err != nil {
			return nil, err
		}
	}
	return s.cookie("", -1), nil
}

// Close closes the storage of the sessions.
func (s *Store) Close() error {
	return s.storage.close()
}

// cookie returns the session cookie with value. maxAge is in seconds; a
// negative one removes the cookie.
func (s *Store) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    value,
		Path:     "/admin",
		MaxAge:   maxAge,
		Secure:   s.secure,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
}

// newID returns a new session ID: 256 bits from crypto/rand, in hex.
func newID() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
