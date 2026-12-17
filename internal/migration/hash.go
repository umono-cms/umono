package migration

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// Hashes returns the migrations whose files are in the directory dir: the
// name of each migration mapped to the SHA-256 of the bytes of its file, as 64
// lowercase hex characters. The name comes from the name of the file, as in
// v0.12.0/0-favicon for v0.12.0_0-favicon.go. The files of the tests are not
// migration files. The map is empty, not nil, when dir has no migration file.
// It returns the error of reading dir or a file.
func Hashes(dir string) (map[string]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read the directory %s: %w", dir, err)
	}

	hashes := make(map[string]string)
	for _, entry := range entries {
		base := entry.Name()
		if entry.IsDir() || !isMigrationFile(base) {
			continue
		}

		data, err := os.ReadFile(filepath.Join(dir, base))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", base, err)
		}

		sum := sha256.Sum256(data)
		hashes[nameOfFile(base)] = hex.EncodeToString(sum[:])
	}

	return hashes, nil
}
