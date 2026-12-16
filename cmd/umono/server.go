package main

import "net/http"

// maxHeaderBytes limits the request line and the headers to 4 KiB and 1
// byte. Fiber answered 431 to a request whose request line and headers did
// not fit into its read buffer of 4 KiB. net/http answers 431 only when they
// are 4 KiB longer than MaxHeaderBytes, and takes 0 as its default of 1 MiB,
// so 1 is the closest it comes to Fiber's limit.
const maxHeaderBytes = 1

// newServer returns the server of Umono on addr.
func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:           addr,
		Handler:        handler,
		MaxHeaderBytes: maxHeaderBytes,
	}
}
