package handler

import (
	"net/http"
	"strconv"
)

// SendStatus answers with code and its status text as a plain text body, as
// Fiber's SendStatus did. A 304 has no body.
func SendStatus(w http.ResponseWriter, code int) {
	if code == http.StatusNotModified {
		w.WriteHeader(code)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	send(w, code, []byte(http.StatusText(code)))
}

// send answers with code and body. The length of body is the Content-Length,
// which Fiber always sent.
func send(w http.ResponseWriter, code int, body []byte) {
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(code)
	w.Write(body)
}
