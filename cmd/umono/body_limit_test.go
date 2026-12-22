package main

import (
	"bufio"
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/models"
)

// loginWithoutBody sends the headers of a POST /login to app, with header
// among them, and never sends the body. It returns the response, which
// arrives only if the server does not wait for the body.
func loginWithoutBody(t *testing.T, app http.Handler, header string) *http.Response {
	t.Helper()

	server := httptest.NewServer(app)
	defer server.Close()

	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set the deadline: %v", err)
	}

	if _, err := fmt.Fprintf(conn, "POST /login HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/x-www-form-urlencoded\r\n%s\r\n\r\n", header); err != nil {
		t.Fatalf("send the headers: %v", err)
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read the response: %v", err)
	}
	res.Body.Close()
	return res
}

func TestLoginRefusesABodyWithoutReadingIt(t *testing.T) {
	app, _ := newTestApp(t)

	for name, header := range map[string]string{
		"one byte over 64 KiB": "Content-Length: 65537",
		"99 MiB":               "Content-Length: 103809024",
		"undeclared length":    "Transfer-Encoding: chunked",
	} {
		t.Run(name, func(t *testing.T) {
			res := loginWithoutBody(t, app, header)
			if res.StatusCode != http.StatusRequestEntityTooLarge {
				t.Errorf("status = %d, want %d", res.StatusCode, http.StatusRequestEntityTooLarge)
			}
		})
	}
}

func TestLoginReadsABodyOf64KiB(t *testing.T) {
	app, _ := newTestApp(t)

	form := loginForm()
	form.Set("pad", "")
	form.Set("pad", strings.Repeat("a", 64<<10-len(form.Encode())))

	res, _ := sendForm(t, app, http.MethodPost, "/login", "", form)
	if res.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", res.StatusCode, http.StatusOK)
	}
	if got := res.Header.Get("HX-Redirect"); got != "/admin" {
		t.Errorf("HX-Redirect = %q, want /admin", got)
	}
}

// noisePNG returns a PNG of random pixels, which is longer than the body
// limit of POST /login.
func noisePNG(t *testing.T) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	for i := range img.Pix {
		img.Pix[i] = byte(rand.Uint32())
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode the PNG: %v", err)
	}
	if buf.Len() <= 64<<10 {
		t.Fatalf("the PNG has %d bytes, want more than 64 KiB", buf.Len())
	}
	return buf.Bytes()
}

func TestUploadsOver64KiBAreRead(t *testing.T) {
	app, db := newTestApp(t)
	cookie := loginCookie(t, app)
	content := noisePNG(t)

	t.Run("favicon", func(t *testing.T) {
		if status, _ := sendFavicon(t, app, cookie, http.MethodPost, "icon.png", content); status != http.StatusOK {
			t.Fatalf("status = %d, want %d", status, http.StatusOK)
		}
		if _, _, got := getFavicon(t, app); !bytes.Equal(got, content) {
			t.Error("the favicon is not the uploaded file")
		}
	})

	t.Run("media", func(t *testing.T) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		part, err := mw.CreateFormFile("file", "noise.png")
		if err != nil {
			t.Fatalf("create the file part: %v", err)
		}
		if _, err := part.Write(content); err != nil {
			t.Fatalf("write the file part: %v", err)
		}
		if err := mw.Close(); err != nil {
			t.Fatalf("close the multipart body: %v", err)
		}

		req := httptest.NewRequest(http.MethodPost, "/admin/media", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Cookie", cookie)
		req.Header.Set("HX-Request", "true")
		if res := serve(t, app, req); res.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want %d", res.StatusCode, http.StatusOK)
		}

		var count int64
		if err := db.Model(&models.Media{}).Where("original_name = ?", "noise.png").Count(&count).Error; err != nil {
			t.Fatalf("count the media: %v", err)
		}
		if count != 1 {
			t.Errorf("stored media = %d, want 1", count)
		}
	})
}
