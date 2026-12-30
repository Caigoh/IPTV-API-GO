package engine

import (
	"net/url"
	"strings"

	"github.com/Caigoh/IPTV-API-GO/internal/cctv"
	"github.com/Caigoh/IPTV-API-GO/internal/config"
)

// cctvSlugFromURL recognizes unified (/ysp/<slug>.m3u8) and legacy
// (:8768/<slug>.m3u8) CCTV gateway URLs.
func cctvSlugFromURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	path := strings.Trim(u.Path, "/")
	if !strings.HasSuffix(path, ".m3u8") {
		return ""
	}
	unified := strings.HasPrefix(path, "ysp/")
	legacyPort := u.Port() == "8768"
	if !unified && !legacyPort {
		return ""
	}
	path = strings.TrimPrefix(path, "ysp/")
	if strings.Contains(path, "/") {
		return ""
	}
	slug := strings.ToLower(strings.TrimSuffix(path, ".m3u8"))
	if cctv.FindChannel(slug) == nil {
		return ""
	}
	return slug
}

func cctvCandidateURL(cfg *config.Config, original, slug string) string {
	if base := cfg.CCTVBase(); base != "" {
		return base + "/" + slug + ".m3u8"
	}
	return strings.TrimSpace(original)
}
