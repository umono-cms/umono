//go:build migrationresult

package migrationresult

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// testUmonoSecret is the UMONO_SECRET of every run of the comparison. The
// encrypted rows of the fixtures are encrypted with it, so every binary of
// the comparison has to read the same secret from the .env file of its
// working directory.
const testUmonoSecret = "2b7e151628aed2a6abf7158809cf4f3c762e7160f38b4da56a784d9045190cfe"

// writeEnv writes the .env file of a run in the directory with the given path
// dir. The file holds the credentials of the run and the secret of the
// comparison, so only its owner may read it.
func writeEnv(dir string) error {
	content := "APP_ENV=\nUSERNAME=migrationresult\nPASSWORD=migrationresult-password\nUMONO_SECRET=" + testUmonoSecret + "\n"
	return os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0o600)
}

// copyDir copies the tree of the directory with the given path src to the
// directory with the given path dst. The directories are made with the mode
// 0o755 and the regular files keep their own mode. An entry that is neither
// a directory nor a regular file is an error.
func copyDir(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}

	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())

		info, err := entry.Info()
		if err != nil {
			return err
		}

		switch {
		case entry.IsDir():
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
		case entry.Type().IsRegular():
			if err := copyFile(srcPath, dstPath, info.Mode()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("cannot copy %s: it is not a directory or a regular file", srcPath)
		}
	}

	return nil
}

// copyFile copies the file with the given path src to the file with the given
// path dst, with the given mode.
func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}

	return out.Close()
}

// freePort returns the port of a listener on 127.0.0.1 that is closed right
// away. The port is free most of the time, and it is the port a run of
// Umono listens on.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()

	return l.Addr().(*net.TCPAddr).Port, nil
}

// logTail returns the last n lines of the file with the given path. The
// lines keep their order, oldest first.
func logTail(path string, n int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	return strings.Join(lines, "\n")
}

// runUmono runs the binary with the given path binary once in the directory
// with the given path dir, the way a site starts and stops, and appends the
// output of the process to the file with the given path logPath. The run
// fails when the process does not listen within 30 seconds, or when it does
// not stop within 30 seconds after the interrupt.
func runUmono(binary, dir, logPath string) error {
	port, err := freePort()
	if err != nil {
		return err
	}

	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()

	cmd := exec.Command(binary)
	cmd.Dir = dir
	// The binaries load the .env file of their working directory without
	// overriding the environment, so a variable of the machine, USERNAME
	// for example, would change the run of the comparison. The environment
	// of the process holds the PATH of the machine, the HOME of the run
	// and the port and the time zone of the run, and nothing else.
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dir,
		"TZ=UTC",
		"PORT=" + strconv.Itoa(port),
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s did not start: %w\nlog:\n%s", binary, err, logTail(logPath, 20))
	}

	// The process is waited for once, in a goroutine, and the result is
	// sent on the channel. Both waits below read that channel.
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)

	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			break
		}

		select {
		case waitErr := <-done:
			if waitErr != nil {
				return fmt.Errorf("%s exited before it listened: %w\nlog:\n%s", binary, waitErr, logTail(logPath, 20))
			}
			return fmt.Errorf("%s exited before it listened\nlog:\n%s", binary, logTail(logPath, 20))
		default:
		}

		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			<-done
			return fmt.Errorf("%s did not listen within 30 seconds\nlog:\n%s", binary, logTail(logPath, 20))
		}

		time.Sleep(100 * time.Millisecond)
	}

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		_ = cmd.Process.Kill()
		<-done
		return fmt.Errorf("%s did not stop: %w\nlog:\n%s", binary, err, logTail(logPath, 20))
	}

	select {
	case <-done:
		// The status of the process after the interrupt is not checked: the
		// run only has to stop.
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		return fmt.Errorf("%s did not stop within 30 seconds\nlog:\n%s", binary, logTail(logPath, 20))
	}

	return nil
}
