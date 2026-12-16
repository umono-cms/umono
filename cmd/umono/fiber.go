package main

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/umono-cms/umono/internal/handler"
	"github.com/valyala/fasthttp"
)

// fiberHandler passes requests to app, the Fiber app of the admin interface,
// and writes its responses as Fiber's server wrote them. It stays until the
// admin interface moves to net/http.
//
// fasthttp writes the response and net/http reads it back, so its status,
// headers and body are the ones Fiber's server sent. Fiber's adaptor would
// differ: it adds a Content-Type to an empty body and keeps only the last
// value of a repeated request header.
func fiberHandler(app *fiber.App) http.Handler {
	handle := app.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				handler.SendStatus(w, http.StatusRequestEntityTooLarge)
				return
			}
			handler.SendStatus(w, http.StatusBadRequest)
			return
		}

		var req fasthttp.Request
		req.Header.SetMethod(r.Method)
		req.SetRequestURI(r.RequestURI)
		req.Header.SetHost(r.Host)
		for key, values := range r.Header {
			for _, value := range values {
				req.Header.Add(key, value)
			}
		}
		req.SetBody(body)

		var remoteAddr net.Addr
		if addr, err := net.ResolveTCPAddr("tcp", r.RemoteAddr); err == nil {
			remoteAddr = addr
		}
		var ctx fasthttp.RequestCtx
		ctx.Init(&req, remoteAddr, nil)
		handle(&ctx)

		// As fasthttp's server, a HEAD response has no body and keeps the
		// Content-Length of the body it would have.
		if ctx.IsHead() {
			ctx.Response.SkipBody = true
		}

		reader, writer := io.Pipe()
		defer reader.Close()
		go func() {
			_, err := ctx.Response.WriteTo(writer)
			writer.CloseWithError(err)
		}()
		res, err := http.ReadResponse(bufio.NewReader(reader), r)
		if err != nil {
			handler.SendStatus(w, http.StatusInternalServerError)
			return
		}
		defer res.Body.Close()

		header := w.Header()
		clear(header)
		for key, values := range res.Header {
			if key != "Connection" {
				header[key] = values
			}
		}
		w.WriteHeader(res.StatusCode)
		io.Copy(w, res.Body)
	})
}
