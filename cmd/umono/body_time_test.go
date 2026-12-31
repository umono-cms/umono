package main

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

// startLimitedServer starts the server of Umono with app and a ReadTimeout of
// limit, and returns its address. The server is closed when the test ends.
func startLimitedServer(t *testing.T, app http.Handler, limit time.Duration) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	server := newServer(listener.Addr().String(), app)
	server.ReadTimeout = limit

	go func() {
		_ = server.Serve(listener)
	}()
	t.Cleanup(func() {
		_ = server.Close()
	})

	return listener.Addr().String()
}

// TestASlowBodyWithoutASessionIsCut checks that the server closes a
// connection of a client that sends the body of a request slower than the
// time limit of the server, also for a path that does not use the body.
func TestASlowBodyWithoutASessionIsCut(t *testing.T) {
	const limit = time.Second

	app, _ := newTestApp(t)
	addr := startLimitedServer(t, app, limit)

	var wg sync.WaitGroup

	for _, request := range []string{
		"POST /login",
		"GET /",
		"POST /admin/media",
		"GET /_api/admin/v1/updates",
		"OPTIONS *",
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()

			start := time.Now()
			conn, err := net.Dial("tcp", addr)
			if err != nil {
				t.Errorf("%s: dial: %v", request, err)
				return
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Errorf("%s: set the deadline: %v", request, err)
				return
			}

			if _, err := fmt.Fprintf(conn, "%s HTTP/1.1\r\nHost: localhost\r\nContent-Length: 1000\r\n\r\n", request); err != nil {
				t.Errorf("%s: send the request line: %v", request, err)
				return
			}

			go func() {
				for {
					if _, err := conn.Write([]byte("x")); err != nil {
						return
					}
					time.Sleep(100 * time.Millisecond)
				}
			}()

			_, err = io.ReadAll(conn)
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				t.Errorf("%s: the connection stayed open", request)
				return
			}
			if elapsed := time.Since(start); elapsed < limit {
				t.Errorf("%s: the connection was closed after %v, want at least %v", request, elapsed, limit)
			}
		}()
	}
	wg.Wait()
}

// slowReader waits before it ends a request body: it returns no bytes and
// io.EOF after delay.
type slowReader struct {
	delay time.Duration
	done  bool
}

// Read waits for the delay of the first call and ends the body after it.
func (r *slowReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	time.Sleep(r.delay)
	return 0, io.EOF
}

// TestASlowBodyWithASessionIsRead checks that the server reads the body of a
// request of an admin that sends it slower than the time limit of the
// server: the limit is removed for a request with a session.
func TestASlowBodyWithASessionIsRead(t *testing.T) {
	const limit = time.Second

	app, _ := newTestApp(t)
	cookie := loginCookie(t, app)
	addr := startLimitedServer(t, app, limit)

	content := noisePNG(t)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("favicon", "icon.png")
	if err != nil {
		t.Fatalf("create the file part: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write the file part: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close the multipart body: %v", err)
	}
	half := body.Len() / 2

	req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/admin/settings/favicon", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Cookie", cookie)
	req.Header.Set("HX-Request", "true")
	req.ContentLength = int64(body.Len())
	req.Body = io.NopCloser(io.MultiReader(
		bytes.NewReader(body.Bytes()[:half]),
		&slowReader{delay: 2 * time.Second},
		bytes.NewReader(body.Bytes()[half:]),
	))

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("send the upload: %v", err)
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)

	if res.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", res.StatusCode, http.StatusOK)
	}

	if _, _, got := getFavicon(t, app); !bytes.Equal(got, content) {
		t.Error("the favicon is not the uploaded file")
	}
}
