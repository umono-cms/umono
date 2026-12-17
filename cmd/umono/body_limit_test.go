package main

import (
	"bufio"
	"bytes"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/umono-cms/umono/internal/models"
)

// undeliveredBodySize is the size of a body that a client announces but never
// sends.
const undeliveredBodySize = 99 << 20

// loginBodyLimit is the maximum size of the body of a login request that the
// server accepts.
const loginBodyLimit = 64 << 10

// listenTestApp serves app on a random port of the loopback interface and
// returns the address it listens on. It stops the app when the test ends.
func listenTestApp(t *testing.T, app *fiber.App) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	go func() {
		_ = app.Listener(ln)
	}()

	t.Cleanup(func() {
		if err := app.ShutdownWithTimeout(time.Second); err != nil {
			t.Logf("shutdown: %v", err)
		}
	})

	return ln.Addr().String()
}

// dialRaw connects to addr and writes data to the connection. It closes the
// connection when the test ends.
func dialRaw(t *testing.T, addr, data string) net.Conn {
	t.Helper()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}

	t.Cleanup(func() {
		conn.Close()
	})

	if _, err := conn.Write([]byte(data)); err != nil {
		t.Fatalf("write: %v", err)
	}

	return conn
}

// readRawResponse reads the response of conn. It waits five seconds for the
// response at most.
func readRawResponse(t *testing.T, conn net.Conn) *http.Response {
	t.Helper()

	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}

	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}

	if _, err := io.ReadAll(res.Body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	res.Body.Close()

	return res
}

// TestUndeliveredBodyDoesNotReserveMemory: a request whose body never
// arrives must not make the server reserve the memory of the announced body.
func TestUndeliveredBodyDoesNotReserveMemory(t *testing.T) {
	cases := []struct {
		path        string
		contentType string
	}{
		{path: "/login", contentType: "application/x-www-form-urlencoded"},
		{path: "/admin/media", contentType: "application/x-www-form-urlencoded"},
		{path: "/admin/media", contentType: "multipart/form-data; boundary=umono"},
	}

	for _, tc := range cases {
		t.Run(tc.path+" "+tc.contentType, func(t *testing.T) {
			app, _ := newTestApp(t)
			addr := listenTestApp(t, app)

			runtime.GC()
			var before runtime.MemStats
			runtime.ReadMemStats(&before)

			request := "POST " + tc.path + " HTTP/1.1\r\nHost: localhost\r\nHX-Request: true\r\nContent-Type: " +
				tc.contentType + "\r\nContent-Length: " + strconv.Itoa(undeliveredBodySize) + "\r\n\r\nusername="

			dialRaw(t, addr, request)
			dialRaw(t, addr, request)

			time.Sleep(500 * time.Millisecond)

			var after runtime.MemStats
			runtime.ReadMemStats(&after)

			if after.HeapAlloc > before.HeapAlloc+(32<<20) {
				t.Fatalf("the heap grew from %.1f MiB to %.1f MiB",
					float64(before.HeapAlloc)/(1<<20), float64(after.HeapAlloc)/(1<<20))
			}
		})
	}
}

// loginRequest returns a login request whose body has exactly contentLength
// bytes.
func loginRequest(contentLength int) string {
	form := "username=admin&password=wrong&pad="

	head := "POST /login HTTP/1.1\r\nHost: localhost\r\nHX-Request: true\r\n" +
		"Content-Type: application/x-www-form-urlencoded\r\nContent-Length: " +
		strconv.Itoa(contentLength) + "\r\n\r\n"

	return head + form + strings.Repeat("a", contentLength-len(form))
}

// TestLoginRejectsBodyOverLimit: a login request with a body that is larger
// than the limit must be rejected with 413.
func TestLoginRejectsBodyOverLimit(t *testing.T) {
	app, _ := newTestApp(t)
	addr := listenTestApp(t, app)

	conn := dialRaw(t, addr, loginRequest(loginBodyLimit+1))
	res := readRawResponse(t, conn)

	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want %d", res.StatusCode, http.StatusRequestEntityTooLarge)
	}
}

// TestLoginAcceptsBodyAtLimit: a login request with a body of exactly the
// limit must be answered.
func TestLoginAcceptsBodyAtLimit(t *testing.T) {
	app, _ := newTestApp(t)
	addr := listenTestApp(t, app)

	conn := dialRaw(t, addr, loginRequest(loginBodyLimit))
	res := readRawResponse(t, conn)

	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want %d", res.StatusCode, http.StatusOK)
	}
}

// TestLoginRejectsBodyOfUnknownSize: a login request with a chunked body
// announces no size, so the server must reject it with 413.
func TestLoginRejectsBodyOfUnknownSize(t *testing.T) {
	app, _ := newTestApp(t)
	addr := listenTestApp(t, app)

	request := "POST /login HTTP/1.1\r\nHost: localhost\r\nHX-Request: true\r\n" +
		"Content-Type: application/x-www-form-urlencoded\r\nTransfer-Encoding: chunked\r\n\r\n" +
		"9\r\nusername=\r\n0\r\n\r\n"

	conn := dialRaw(t, addr, request)
	res := readRawResponse(t, conn)

	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want %d", res.StatusCode, http.StatusRequestEntityTooLarge)
	}
}

// TestAnonymousUploadBodyIsNotRead: the server must answer an anonymous
// upload without reading the body it announced.
func TestAnonymousUploadBodyIsNotRead(t *testing.T) {
	app, _ := newTestApp(t)
	addr := listenTestApp(t, app)

	request := "POST /admin/media HTTP/1.1\r\nHost: localhost\r\nHX-Request: true\r\n" +
		"Content-Type: multipart/form-data; boundary=umono\r\nContent-Length: " +
		strconv.Itoa(undeliveredBodySize) + "\r\n\r\n" + strings.Repeat("a", 64<<10)

	conn := dialRaw(t, addr, request)
	res := readRawResponse(t, conn)

	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d, want %d", res.StatusCode, http.StatusUnauthorized)
	}

	if got := res.Header.Get("HX-Redirect"); got != "/admin/login" {
		t.Fatalf("HX-Redirect %q, want %q", got, "/admin/login")
	}
}

// TestUnreadBodyIsNotReadAsNextRequest: the body of a request the server
// rejects must not be answered as the next request of the same connection. The
// smuggled request follows the first 8 KiB of the body, which the server reads
// before the handler runs.
func TestUnreadBodyIsNotReadAsNextRequest(t *testing.T) {
	app, _ := newTestApp(t)
	addr := listenTestApp(t, app)

	smuggled := "GET /admin/login HTTP/1.1\r\nHost: localhost\r\n\r\n"
	padding := strings.Repeat("a", 8<<10)

	request := "POST /admin/media HTTP/1.1\r\nHost: localhost\r\nHX-Request: true\r\n" +
		"Content-Type: application/x-www-form-urlencoded\r\nContent-Length: " +
		strconv.Itoa(len(padding)+len(smuggled)) + "\r\n\r\n" + padding + smuggled

	conn := dialRaw(t, addr, request)

	reader := bufio.NewReader(conn)

	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}

	res, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}

	if _, err := io.ReadAll(res.Body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	res.Body.Close()

	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d, want %d", res.StatusCode, http.StatusUnauthorized)
	}

	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}

	next, err := http.ReadResponse(reader, nil)
	if err == nil {
		next.Body.Close()
		t.Fatalf("the body was answered as a request with status %d", next.StatusCode)
	}
}

// noisePNG returns a PNG of size x size pixels whose bytes are random, so
// that the encoded file is big and cannot be compressed.
func noisePNG(t *testing.T, size int) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := range img.Pix {
		img.Pix[i] = byte(rand.Uint32())
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	return buf.Bytes()
}

// uploadMedia uploads content as the file name to the media route and returns
// the status of the answer.
func uploadMedia(t *testing.T, app *fiber.App, cookie, name string, content []byte) int {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write form file: %v", err)
	}

	if err := writer.WriteField("alias", strings.TrimSuffix(name, filepath.Ext(name))); err != nil {
		t.Fatalf("write alias: %v", err)
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("close the writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/admin/media", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Cookie", cookie)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("X-Umono-Media-Upload", "true")

	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("upload %s: %v", name, err)
	}
	defer res.Body.Close()

	return res.StatusCode
}

// TestUploadsWorkAsBefore: the media route accepts a small file and a file
// that is larger than 8 KiB, and stores both of them.
func TestUploadsWorkAsBefore(t *testing.T) {
	app, db := newTestApp(t)
	cookie := loginCookie(t, app)

	if status := uploadMedia(t, app, cookie, "small.png", noisePNG(t, 1)); status != http.StatusOK {
		t.Fatalf("the upload of the small file got status %d, want %d", status, http.StatusOK)
	}

	if status := uploadMedia(t, app, cookie, "large.png", noisePNG(t, 400)); status != http.StatusOK {
		t.Fatalf("the upload of the large file got status %d, want %d", status, http.StatusOK)
	}

	var count int64
	if err := db.Model(&models.Media{}).Count(&count).Error; err != nil {
		t.Fatalf("count the media: %v", err)
	}

	if count != 2 {
		t.Fatalf("the database holds %d media, want 2", count)
	}
}

// TestUploadLimitIsApplied: the limit of the local storage applies to the
// uploads, so a file that is larger than the limit is rejected with 413.
func TestUploadLimitIsApplied(t *testing.T) {
	app, _ := newTestApp(t)
	cookie := loginCookie(t, app)

	form := url.Values{"limit_mb": {"1"}}

	req := httptest.NewRequest(http.MethodPost, "/admin/options/local-storage-image-upload-limit",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", cookie)
	req.Header.Set("HX-Request", "true")

	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("save the upload limit: %v", err)
	}
	res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("saving the upload limit got status %d, want %d", res.StatusCode, http.StatusOK)
	}

	content := bytes.Repeat([]byte("a"), 3<<19)

	if status := uploadMedia(t, app, cookie, "big.png", content); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("the upload over the limit got status %d, want %d", status, http.StatusRequestEntityTooLarge)
	}
}

// TestAdminBodyOverLimitIsRejected: a request to the admin whose body is
// larger than the limit of the server must be rejected with 413.
func TestAdminBodyOverLimitIsRejected(t *testing.T) {
	app, _ := newTestApp(t)
	cookie := loginCookie(t, app)
	addr := listenTestApp(t, app)

	request := "POST /admin/media HTTP/1.1\r\nHost: localhost\r\nHX-Request: true\r\nCookie: " + cookie +
		"\r\nContent-Type: multipart/form-data; boundary=umono\r\nContent-Length: " +
		strconv.Itoa(100<<20+1) + "\r\n\r\n" + strings.Repeat("a", 16<<10)

	conn := dialRaw(t, addr, request)
	res := readRawResponse(t, conn)

	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want %d", res.StatusCode, http.StatusRequestEntityTooLarge)
	}
}

// TestAdminReadsBodyOfUnknownSize: a request to the admin whose body has no
// announced size must still be read and handled.
func TestAdminReadsBodyOfUnknownSize(t *testing.T) {
	app, _ := newTestApp(t)
	cookie := loginCookie(t, app)
	addr := listenTestApp(t, app)

	request := "POST /admin/options/local-storage-image-upload-limit HTTP/1.1\r\nHost: localhost\r\nHX-Request: true\r\nCookie: " + cookie +
		"\r\nContent-Type: application/x-www-form-urlencoded\r\nTransfer-Encoding: chunked\r\n\r\n" +
		"a\r\nlimit_mb=1\r\n0\r\n\r\n"

	conn := dialRaw(t, addr, request)
	res := readRawResponse(t, conn)

	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want %d", res.StatusCode, http.StatusOK)
	}

	if got := res.Header.Get("HX-Trigger"); got != "localStorageImageUploadLimitSaved" {
		t.Fatalf("HX-Trigger %q, want %q", got, "localStorageImageUploadLimitSaved")
	}
}
