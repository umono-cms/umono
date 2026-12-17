// Command gen writes the migrations of Umono to the migrations key of
// umono.json: the name of each migration mapped to the SHA-256 of its file.
// Its arguments are the directory of the migration files and the path of
// umono.json. It keeps every other key.
package main

import (
	"encoding/json"
	"log"
	"os"

	"github.com/umono-cms/umono/internal/migration"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: gen <migration-directory> <path-to-umono.json>")
	}
	dir, path := os.Args[1], os.Args[2]

	hashes, err := migration.Hashes(dir)
	if err != nil {
		log.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	out, err := update(data, hashes)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		log.Fatal(err)
	}
}

// update sets migrations in the JSON object data to hashes and keeps every
// other key. The keys are written in sorted order, so the output depends only
// on the values. A nil hashes is written as an empty object.
func update(data []byte, hashes map[string]string) ([]byte, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	if hashes == nil {
		hashes = map[string]string{}
	}
	migrations, err := json.Marshal(hashes)
	if err != nil {
		return nil, err
	}
	object["migrations"] = migrations
	out, err := json.MarshalIndent(object, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}
