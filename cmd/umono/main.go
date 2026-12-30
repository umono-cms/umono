package main

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	umonocrypto "github.com/umono-cms/crypto"
	"github.com/umono-cms/trust"
	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/credentials"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/sqlite"
	"github.com/umono-cms/umono/internal/theme"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	errUmonoSecretNotSet = errors.New("UMONO_SECRET is not set. Run: umono secret init")

	errCredentialsNotSet = errors.New(
		"USERNAME and PASSWORD are not set. Set both in .env, then start Umono again")
	errCredentialsIncomplete = errors.New(
		"USERNAME and PASSWORD must be set together in .env, then start Umono again")
	errCredentialsEmpty = errors.New(
		"HASHED_USERNAME and HASHED_PASSWORD are hashes of an empty credential. " +
			"Set USERNAME and PASSWORD in .env, then start Umono again")
)

func main() {
	// The check mode runs before the .env file is read, so it needs no
	// credential and touches no admin secret.
	if len(os.Args) > 1 && os.Args[1] == "check" {
		os.Exit(runCheck(context.Background(), os.Stdout, os.Stderr))
	}

	// startEnv is the environment Umono was started with, before .env is
	// loaded and UMONO_SECRET is removed from it. An update restarts the
	// new binary with it.
	startEnv := os.Environ()

	// .env holds the port, so it is read first. It is not changed before
	// the port is taken. Without it the port is not known, so an update that
	// waits for this start is not rolled back either.
	if err := godotenv.Load(); err != nil {
		panic("Error loading .env file!")
	}

	// The port is taken before .update-pending, the database or any other
	// file is touched, and it is kept until the process ends. A free port
	// means that the old process has stopped. With a port in use Umono
	// changes nothing and does not roll back: the old process may still
	// write to the database, and the previous binary could not take the port
	// either. Requests that come during the start wait for its end.
	port := portFromEnv()
	ln, listenErr := takePort(port)
	var inUse *portInUseError
	if errors.As(listenErr, &inUse) {
		fmt.Fprintln(os.Stderr, inUse)
		os.Exit(1)
	}

	var db *gorm.DB
	startup, err := service.BeginUpdateStartup(".", umono.Version, func(binary string) error {
		return syscall.Exec(binary, os.Args, startEnv)
	})
	if err != nil {
		log.Fatalf("update: %v", err)
	}

	// failStartup rolls back the update that waits for this start, when a
	// step of the start fails. Without such an update it returns, and the
	// start fails as before.
	failStartup := func(err error) {
		if !startup.Attempting() {
			return
		}
		reason, detail := rollbackReason(err)
		log.Printf("update: the start failed (%s): %s; rolling back", reason, detail)
		if db != nil {
			if sqlDB, err := db.DB(); err == nil {
				sqlDB.Close()
			}
		}
		log.Fatalf("update: roll back: %v", startup.RollBack(reason, detail))
	}

	// Any other error of the port is a failed step of the start: the
	// previous binary may be able to take the port.
	if listenErr != nil {
		failStartup(listenErr)
		log.Fatal(listenErr)
	}

	keys, err := newUmonoKeysFromEnv()
	if err != nil {
		failStartup(err)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if err := ensureAdminCredentials(); err != nil {
		failStartup(err)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	devRoot, err := devRootFromEnv()
	if err != nil {
		failStartup(err)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	registryURL, err := registryURLFromEnv()
	if err != nil {
		failStartup(err)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	db, err = openDB("umono.db", os.Stdout)
	if err != nil {
		failStartup(err)
		log.Fatal("db err", err)
	}

	app, err := newAppWith(db, keys, devRoot, registryURL, startupOptions{
		backup: func(ctx context.Context) error {
			return takeUpdateBackup(ctx, startup)
		},
		strictThemes: startup.Attempting() && !startup.AllowThemeBreak(),
	})
	if err != nil {
		failStartup(err)
		log.Fatal(err)
	}

	if err := app.updateChecks.RecordRolledBack(); err != nil {
		log.Printf("update: %v", err)
	}

	srv := newServer(":"+port, app)

	// confirm confirms the update that waits for this start and records it
	// in the history of the updates.
	confirm := func() error {
		version := startup.Version()
		if err := startup.Confirm(); err != nil {
			return err
		}
		if version == "" {
			return nil
		}
		return app.updateStatus.RecordApplied(version)
	}

	err = serveUntilRestart(srv, ln, app, db, startEnv, confirm)
	failStartup(err)
	log.Fatal(err)
}

// slowQueryThreshold is the duration above which GORM logs a query as slow.
// Only tests change it.
var slowQueryThreshold = 200 * time.Millisecond

// latestReleaseURL is the address the update checks ask for the latest
// release. Only tests change it.
var latestReleaseURL = service.LatestReleaseURL

// releaseVerifier verifies the signature of a release that an update
// downloads. Only tests change it.
var releaseVerifier = trust.Release()

// openDB opens the SQLite database at path. GORM writes slow queries and
// database errors to w, but not the expected "record not found" results of
// First, Take and Last, which a new project returns at startup and while the
// job queue is empty.
func openDB(path string, w io.Writer) (*gorm.DB, error) {
	return gorm.Open(sqlite.Open(path), &gorm.Config{
		Logger: logger.New(log.New(w, "\r\n", log.LstdFlags), logger.Config{
			SlowThreshold:             slowQueryThreshold,
			LogLevel:                  logger.Warn,
			IgnoreRecordNotFoundError: true,
			Colorful:                  true,
		}),
	})
}

// devRootFromEnv returns the theme project of the dev mode from
// UMONO_THEME_DEV, "" when the variable is not set. A set value must be the
// absolute path of a directory, or Umono does not start.
func devRootFromEnv() (string, error) {
	v, ok := os.LookupEnv("UMONO_THEME_DEV")
	if !ok {
		return "", nil
	}
	return theme.ParseDevRoot(v)
}

// registryURLFromEnv returns the registry from UMONO_REGISTRY, the registry at
// theme.RegistryURL (umono.dev) when the variable is not set. A set value must
// be a valid root URL, or Umono does not start.
func registryURLFromEnv() (string, error) {
	v, ok := os.LookupEnv("UMONO_REGISTRY")
	if !ok {
		return theme.RegistryURL, nil
	}
	return theme.ParseRegistryURL(v)
}

// umonoKeys are the keys that Umono derives from UMONO_SECRET, one for each
// use.
type umonoKeys struct {
	// secrets encrypts the secrets in the database.
	secrets *umonocrypto.Secret
	// browsers signs the cookies that recognize the browsers that have
	// signed in.
	browsers []byte
}

// newUmonoKeys derives the keys from secret, the value of UMONO_SECRET.
func newUmonoKeys(secret string) (umonoKeys, error) {
	key, err := umonocrypto.ParseHexString(secret)
	if err != nil {
		return umonoKeys{}, err
	}

	secrets, err := umonocrypto.New(key, []byte("umono-secrets"))
	if err != nil {
		return umonoKeys{}, err
	}

	decoded, err := hex.DecodeString(secret)
	if err != nil {
		return umonoKeys{}, err
	}

	browsers, err := hkdf.Key(sha256.New, decoded, nil, "umono-known-browsers", sha256.Size)
	if err != nil {
		return umonoKeys{}, err
	}

	return umonoKeys{secrets: secrets, browsers: browsers}, nil
}

// newUmonoKeysFromEnv derives the keys from UMONO_SECRET and removes it from
// the environment.
func newUmonoKeysFromEnv() (umonoKeys, error) {
	secretValue := strings.TrimSpace(os.Getenv("UMONO_SECRET"))
	if secretValue == "" {
		return umonoKeys{}, errUmonoSecretNotSet
	}
	defer os.Unsetenv("UMONO_SECRET")

	return newUmonoKeys(secretValue)
}

// updateEnvFile clears the plaintext credentials in the .env file and writes
// their hashes. Every other line of the .env file is left as it is.
func updateEnvFile(envFile map[string]string, username, password string) error {
	hashedUsername, err := credentials.Hash(username)
	if err != nil {
		return err
	}

	hashedPassword, err := credentials.Hash(password)
	if err != nil {
		return err
	}

	content, err := os.ReadFile(".env")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	updated := setEnvLines(string(content), [][2]string{
		{credentials.UsernameEnvKey, ""},
		{credentials.PasswordEnvKey, ""},
		{credentials.HashedUsernameEnvKey, credentials.Encode(hashedUsername)},
		{credentials.HashedPasswordEnvKey, credentials.Encode(hashedPassword)},
	})

	file, err := os.OpenFile(".env", os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
	if err != nil {
		return err
	}
	defer file.Close()

	if _, err := file.WriteString(updated); err != nil {
		return err
	}

	if err := godotenv.Overload(); err != nil {
		return err
	}
	os.Unsetenv("UMONO_SECRET")

	return nil
}

// setEnvLines writes the given key values into the content of an env file.
// The line of a key that is written is replaced with the key and its value,
// every other line is kept as it is. Keys that the content does not have yet
// are appended at the end, each one on its own line.
func setEnvLines(content string, values [][2]string) string {
	written := make(map[string]string, len(values))
	for _, value := range values {
		written[value[0]] = value[1]
	}

	seen := make(map[string]bool, len(values))
	lines := strings.Split(content, "\n")

	for i, line := range lines {
		key := envLineKey(line)
		value, ok := written[key]
		if !ok {
			continue
		}

		lines[i] = key + "=" + value
		seen[key] = true
	}

	updated := strings.Join(lines, "\n")

	for _, value := range values {
		if seen[value[0]] {
			continue
		}

		if updated != "" && !strings.HasSuffix(updated, "\n") {
			updated += "\n"
		}

		updated += value[0] + "=" + value[1] + "\n"
		seen[value[0]] = true
	}

	return updated
}

// envLineKey returns the key of an env file line, "" for a line without a key,
// a comment line and a line without a value.
func envLineKey(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return ""
	}

	key, _, ok := strings.Cut(trimmed, "=")
	if !ok {
		return ""
	}

	key = strings.TrimSpace(key)
	key = strings.TrimPrefix(key, "export ")

	return strings.TrimSpace(key)
}

func ensureAdminCredentials() error {
	envFile, err := godotenv.Read(".env")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	username := plaintextCredential(envFile, credentials.UsernameEnvKey)
	password := plaintextCredential(envFile, credentials.PasswordEnvKey)

	switch {
	case !credentials.IsEmpty(username) && !credentials.IsEmpty(password):
		if err := updateEnvFile(envFile, username, password); err != nil {
			return fmt.Errorf("error updating .env file: %w", err)
		}
	case !credentials.IsEmpty(username) || !credentials.IsEmpty(password):
		return errCredentialsIncomplete
	}

	hashedUsername, hashedPassword, err := credentials.LoadHashes()
	if err != nil {
		return errCredentialsNotSet
	}

	if credentials.Matches(hashedUsername, "") || credentials.Matches(hashedPassword, "") {
		return errCredentialsEmpty
	}

	return nil
}

func plaintextCredential(envFile map[string]string, key string) string {
	if value, ok := envFile[key]; ok {
		return value
	}

	return os.Getenv(key)
}
