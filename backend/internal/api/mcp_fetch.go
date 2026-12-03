package api

// set_photo (mcp_tools.go): server-side download of an image URL with SSRF protection – http(s) only, no proxy,
// every connection (also after redirects and DNS re-resolution) only to public unicast addresses, max 8 MB,
// image content only.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const mcpMaxImage = 8 << 20

// mcpAllowPrivateFetch: tests only (images from an httptest server on 127.0.0.1).
var mcpAllowPrivateFetch = false

var errBlockedAddress = errors.New("the image URL points to a private or local network address")

// blockedPrefixes: special-purpose ranges beyond what netip's predicates cover.
var blockedPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2001:db8::/32", "100::/64"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// publicAddr: a globally routable unicast address.
func publicAddr(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsUnspecified() || a.IsLinkLocalUnicast() ||
		a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() || a.IsMulticast() || !a.IsGlobalUnicast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// safeDialControl runs after DNS resolution for every connection attempt (also redirects) → no DNS rebinding.
func safeDialControl(_, address string, _ syscall.RawConn) error {
	if mcpAllowPrivateFetch {
		return nil
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !publicAddr(ap.Addr()) {
		return errBlockedAddress
	}
	return nil
}

var imageClient = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{
		Proxy:                 nil, // a proxy would connect on our behalf and bypass the address check
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, Control: safeDialControl}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errors.New("redirect to a non-http URL")
		}
		return nil
	},
}

// checkImageURL: syntactic checks before any network access (literal IPs are checked here too).
func checkImageURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, errors.New("the image URL must be a plain http(s) URL")
	}
	if a, err := netip.ParseAddr(strings.Trim(u.Hostname(), "[]")); err == nil && !publicAddr(a) && !mcpAllowPrivateFetch {
		return nil, errBlockedAddress
	}
	h := strings.ToLower(u.Hostname())
	if (h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal")) &&
		!mcpAllowPrivateFetch {
		return nil, errBlockedAddress
	}
	return u, nil
}

// fetchImage downloads an image (max 8 MB, image/* only).
func fetchImage(ctx context.Context, raw string) ([]byte, error) {
	u, err := checkImageURL(raw)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "image/*")
	req.Header.Set("User-Agent", "TeamGuess-MCP/1.0 (+photo import)")
	resp, err := imageClient.Do(req)
	if err != nil {
		if errors.Is(err, errBlockedAddress) {
			return nil, errBlockedAddress
		}
		return nil, fmt.Errorf("could not download the image: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("could not download the image: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > mcpMaxImage {
		return nil, errors.New("the image is larger than 8 MB")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, mcpMaxImage+1))
	if err != nil {
		return nil, fmt.Errorf("could not download the image: %v", err)
	}
	if len(data) > mcpMaxImage {
		return nil, errors.New("the image is larger than 8 MB")
	}
	if !strings.HasPrefix(http.DetectContentType(data), "image/") {
		return nil, errors.New("the URL does not point to an image")
	}
	return data, nil
}

// decodeImageBase64: base64 (std or URL alphabet, optional data: URL prefix), max 8 MB, image content only.
func decodeImageBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "data:") {
		if i := strings.Index(s, ","); i >= 0 {
			s = s[i+1:]
		}
	}
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	if base64.StdEncoding.DecodedLen(len(s)) > mcpMaxImage+3 {
		return nil, errors.New("the image is larger than 8 MB")
	}
	var data []byte
	var err error
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if data, err = enc.DecodeString(s); err == nil {
			break
		}
	}
	if err != nil {
		return nil, errors.New("imageBase64 is not valid base64")
	}
	if len(data) > mcpMaxImage {
		return nil, errors.New("the image is larger than 8 MB")
	}
	if !strings.HasPrefix(http.DetectContentType(data), "image/") {
		return nil, errors.New("imageBase64 is not an image")
	}
	return data, nil
}
