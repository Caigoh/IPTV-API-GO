// Package live implements the tiered line proxy used by the "lines" output
// mode. Playlist entries point at /live/<channel>/<tier>.m3u8; the proxy keeps
// one active upstream per tier, rewrites HLS playlists/segments through this
// server and fails over only to candidates in the same tier.
package live

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const ManifestVersion = 1

// Candidate is one upstream source stored in the manifest. Candidates inside
// the same tier form the same-quality failover pool.
type Candidate struct {
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers,omitempty"`
	Speed       float64           `json:"speed,omitempty"`
	Resolution  string            `json:"resolution,omitempty"`
	BitrateKbps int               `json:"bitrate_kbps,omitempty"`
}

// Channel describes one output channel and its tier pools.
type Channel struct {
	Name  string                 `json:"name"`
	Group string                 `json:"group"`
	Tiers map[string][]Candidate `json:"tiers"`
}

// Manifest is persisted next to the generated playlist so the proxy can serve
// the exact same upstream pools until the next update replaces them.
type Manifest struct {
	Version    int                 `json:"version"`
	PublicBase string              `json:"public_base,omitempty"`
	Secret     string              `json:"secret,omitempty"`
	Channels   map[string]*Channel `json:"channels"`
}

func NewManifest(publicBase string) *Manifest {
	return &Manifest{
		Version:    ManifestVersion,
		PublicBase: strings.TrimRight(strings.TrimSpace(publicBase), "/"),
		Secret:     randomSecret(),
		Channels:   map[string]*Channel{},
	}
}

func randomSecret() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "iptv-go-live-fallback"
	}
	return hex.EncodeToString(b[:])
}

func (m *Manifest) Save(path string) error {
	if m.Channels == nil {
		m.Channels = map[string]*Channel{}
	}
	if m.Secret == "" {
		m.Secret = randomSecret()
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func LoadManifest(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m.Channels == nil {
		m.Channels = map[string]*Channel{}
	}
	m.PublicBase = strings.TrimRight(m.PublicBase, "/")
	return &m, nil
}

// LineURL builds the public proxy URL for one channel tier.
func LineURL(publicBase, slug, tier string) string {
	return strings.TrimRight(publicBase, "/") + "/live/" + slug + "/" + tier + ".m3u8"
}

// Slugify turns a channel name into a stable ASCII path segment. Non-ASCII
// names fall back to chNNN so old TV clients never receive percent-encoded
// Chinese paths.
func Slugify(name string, idx int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+':
			b.WriteString("plus")
		case r == '-' || r == '_' || r == ' ' || r == '.':
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "ch" + pad3(idx+1)
	}
	return s
}

// UniqueSlug avoids collisions such as CCTV-5 and CCTV-5+ sharing a slug.
func UniqueSlug(name string, idx int, used map[string]int) string {
	base := Slugify(name, idx)
	if n := used[base]; n == 0 {
		used[base] = 1
		return base
	}
	sum := sha1.Sum([]byte(name + "|" + pad3(idx+1)))
	return base + "-" + hex.EncodeToString(sum[:3])
}

func pad3(n int) string {
	s := "000" + itoa(n)
	return s[len(s)-3:]
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
