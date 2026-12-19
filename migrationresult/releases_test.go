//go:build migrationresult

package migrationresult

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/umono-cms/umono/internal/release/releasetag"
)

// release is a published release that the comparison starts from: its tag,
// the version of the tag, the name of its linux amd64 archive and the SHA-256
// of the archive.
type release struct {
	Tag     string
	Version releasetag.Version
	Archive string
	SHA256  string
}

// versionLess reports whether the version a comes before the version b: a
// comes first when its major is lower, or when the majors are the same and
// its minor is lower, or when the majors and the minors are the same and its
// patch is lower.
func versionLess(a, b releasetag.Version) bool {
	if a.Major != b.Major {
		return a.Major < b.Major
	}
	if a.Minor != b.Minor {
		return a.Minor < b.Minor
	}
	return a.Patch < b.Patch
}

// archiveRegexp matches the name of the linux amd64 archive of a release: the
// name holds the tag of the release.
var archiveRegexp = regexp.MustCompile(`^umono_(v[^_]+)_Linux_x86_64\.tar\.gz$`)

// releaseLineRegexp matches a line of a file of the format of sha256sum: 64
// lowercase hexadecimal characters, two spaces and the name of the archive.
var releaseLineRegexp = regexp.MustCompile(`^([0-9a-f]{64})  (.+)$`)

// readReleases reads the releases in the file with the given path. The file has
// the format of sha256sum: every non-empty line holds the SHA-256 of an
// archive, two spaces and the name of the archive. The name of the archive is
// the name of the linux amd64 archive of a release, and the tag of the
// release has to be a release tag. A line in another form, or a second line
// for the same tag, is an error that names the line. The releases are sorted
// by version, oldest first.
func readReleases(path string) ([]release, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	releases := []release{}
	tags := map[string]bool{}

	for i, line := range strings.Split(string(data), "\n") {
		number := i + 1
		if strings.TrimSpace(line) == "" {
			continue
		}

		match := releaseLineRegexp.FindStringSubmatch(line)
		if match == nil {
			return nil, fmt.Errorf("line %d of %s is not of the format of sha256sum: 64 hexadecimal characters, two spaces and the name of the archive", number, path)
		}

		sum := match[1]
		archive := match[2]

		name := archiveRegexp.FindStringSubmatch(archive)
		if name == nil {
			return nil, fmt.Errorf("line %d of %s has the archive %q, which is not the linux amd64 archive of a release", number, path, archive)
		}

		tag := name[1]
		version, err := releasetag.Parse(tag)
		if err != nil {
			return nil, fmt.Errorf("line %d of %s: %w", number, path, err)
		}

		if tags[tag] {
			return nil, fmt.Errorf("line %d of %s has a second line for the tag %s", number, path, tag)
		}
		tags[tag] = true

		releases = append(releases, release{
			Tag:     tag,
			Version: version,
			Archive: archive,
			SHA256:  sum,
		})
	}

	sort.Slice(releases, func(i, j int) bool {
		return versionLess(releases[i].Version, releases[j].Version)
	})
	return releases, nil
}

// publishedTags lists the releases of the GitHub API at apiURL page by page
// and returns the tags of the releases that are neither draft nor
// prerelease, in the order of the API. The token, when it is not empty, is
// sent as a bearer token.
func publishedTags(ctx context.Context, client *http.Client, apiURL, token string) ([]string, error) {
	tags := []string{}

	for page := 1; ; page++ {
		url := fmt.Sprintf("%s?per_page=100&page=%d", apiURL, page)

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}

		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("%s answered %d", url, resp.StatusCode)
		}

		var releases []struct {
			TagName    string `json:"tag_name"`
			Draft      bool   `json:"draft"`
			Prerelease bool   `json:"prerelease"`
		}
		err = json.NewDecoder(resp.Body).Decode(&releases)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}

		if len(releases) == 0 {
			return tags, nil
		}

		for _, r := range releases {
			if r.Draft || r.Prerelease {
				continue
			}
			tags = append(tags, r.TagName)
		}
	}
}

// missingReleases returns the tags of the published releases that the
// comparison of the releases has to start from: the tags that are a release
// tag, that are not before the first version and that have no release yet.
// The tags are in the order of the published releases. A tag that is not a
// release tag is skipped.
func missingReleases(published []string, releases []release, first releasetag.Version) []string {
	known := map[string]bool{}
	for _, r := range releases {
		known[r.Tag] = true
	}

	missing := []string{}
	for _, tag := range published {
		version, err := releasetag.Parse(tag)
		if err != nil {
			continue
		}
		if versionLess(version, first) {
			continue
		}
		if known[tag] {
			continue
		}
		missing = append(missing, tag)
	}
	return missing
}

// downloadAttempts is the number of attempts that downloadRelease makes to
// download an archive.
const downloadAttempts = 3

// downloadRelease downloads the archive of the release r from baseURL and
// writes the binary of the release in the directory with the given path. The
// archive is downloaded into memory and its SHA-256 has to be the SHA-256 of
// the release. A download that fails is tried again, up to downloadAttempts
// times; the error of the last attempt is the error of the download.
func downloadRelease(ctx context.Context, client *http.Client, baseURL string, r release, dir string) (string, error) {
	url := baseURL + "/" + r.Tag + "/" + r.Archive

	var archive []byte
	var err error
	for attempt := 1; attempt <= downloadAttempts; attempt++ {
		archive, err = fetchArchive(ctx, client, url, r)
		if err == nil {
			break
		}
	}
	if err != nil {
		return "", err
	}

	binary, err := umonoBinary(archive)
	if err != nil {
		return "", fmt.Errorf("%s: %w", r.Archive, err)
	}

	path := filepath.Join(dir, r.Tag, "umono")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, binary, 0o755); err != nil {
		return "", err
	}
	return path, nil
}

// fetchArchive downloads the archive at the given URL and returns its bytes.
// The SHA-256 of the bytes has to be the SHA-256 of the release r.
func fetchArchive(ctx context.Context, client *http.Client, url string, r release) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", url, resp.StatusCode)
	}

	archive, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	sum := sha256.Sum256(archive)
	got := hex.EncodeToString(sum[:])
	if got != r.SHA256 {
		return nil, fmt.Errorf("sha256 of %s is %s, want %s", r.Archive, got, r.SHA256)
	}
	return archive, nil
}

// umonoBinary returns the bytes of the binary of Umono in the gzipped tar
// archive. The archive has to hold the binary as a regular file named
// "umono".
func umonoBinary(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("the archive has no file named umono")
		}
		if err != nil {
			return nil, err
		}
		if header.Name != "umono" {
			continue
		}
		if header.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("the file umono of the archive is not a regular file")
		}
		return io.ReadAll(tr)
	}
}
