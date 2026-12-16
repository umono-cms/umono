package handler

import (
	"net/http"
	"strconv"
)

// SendStatus answers with code and its status text as a plain text body: the
// answer of Umono's handlers to a missing file or a failure. A 204 and a 304
// have no body.
func SendStatus(w http.ResponseWriter, code int) {
	if code == http.StatusNotModified || code == http.StatusNoContent {
		w.WriteHeader(code)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	send(w, code, []byte(http.StatusText(code)))
}

// send answers with code and body, with the length of body as the
// Content-Length.
func send(w http.ResponseWriter, code int, body []byte) {
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(code)
	w.Write(body)
}
