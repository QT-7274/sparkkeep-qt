// Package urlnorm canonicalizes URLs for duplicate capture detection while
// preserving content-identifying query parameters (e.g. WeChat MP article IDs).
package urlnorm

import (
	"net/url"
	"sort"
	"strings"
)

var trackingParams = map[string]bool{
	"fbclid":  true,
	"gclid":   true,
	"mc_cid":  true,
	"mc_eid":  true,
	"ref_src": true,
	"ref_url": true,
	"spm":     true,
	"igshid":  true,
}

// Normalize returns a canonical representation of rawURL for deduplication:
// lowercase scheme/host, default ports removed, fragment stripped, universal
// tracking parameters stripped, remaining query parameters sorted, and
// trailing slash trimmed on non-root paths.
func Normalize(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return rawURL
	}

	u.Scheme = strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		u.Host = host + ":" + port
	} else {
		u.Host = host
	}

	u.Fragment = ""

	if u.Path != "" && u.Path != "/" {
		u.Path = strings.TrimRight(u.Path, "/")
		if u.Path == "" {
			u.Path = "/"
		}
	}

	if u.RawQuery != "" {
		q := u.Query()
		clean := url.Values{}
		keys := make([]string, 0, len(q))
		for k := range q {
			lk := strings.ToLower(k)
			if strings.HasPrefix(lk, "utm_") || trackingParams[lk] {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			vals := append([]string(nil), q[k]...)
			sort.Strings(vals)
			clean[k] = vals
		}
		u.RawQuery = clean.Encode()
	}

	return u.String()
}

// MaxCoverImageURLLen is the maximum allowed length (in bytes) of a cover image URL.
const MaxCoverImageURLLen = 2048

// NormalizeCoverImageURL validates and resolves a cover image URL.
// It trims whitespace, resolves relative URLs against baseURL when provided,
// accepts only http:// or https:// URLs with a non-empty host, and rejects
// URLs longer than MaxCoverImageURLLen bytes. Invalid inputs return "".
func NormalizeCoverImageURL(rawURL, baseURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || len(rawURL) > MaxCoverImageURLLen {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	if u.Scheme == "" {
		baseStr := strings.TrimSpace(baseURL)
		if baseStr == "" {
			return ""
		}
		base, berr := url.Parse(baseStr)
		if berr != nil {
			return ""
		}
		baseScheme := strings.ToLower(base.Scheme)
		if (baseScheme != "http" && baseScheme != "https") || base.Hostname() == "" {
			return ""
		}
		u = base.ResolveReference(u)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Hostname() == "" {
		return ""
	}
	u.Scheme = scheme
	resolved := u.String()
	if len(resolved) > MaxCoverImageURLLen {
		return ""
	}
	return resolved
}
