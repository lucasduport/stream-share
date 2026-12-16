/*
 * stream-share is a project to efficiently share the use of an IPTV service.
 * Copyright (C) 2025  Lucas Duport
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * This program is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package config

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/lucasduport/stream-share/pkg/filter"
)

// Set a Cache Folder to save responses into
var CacheFolder string

// CredentialString represents an stream-share credential.
type CredentialString string

// PathEscape escapes the credential for an url path.
func (c CredentialString) PathEscape() string {
	return url.PathEscape(string(c))
}

// String returns the credential string.
func (c CredentialString) String() string {
	return string(c)
}

// HostConfiguration containt host infos
type HostConfiguration struct {
	Hostname string
	Port     int
}

// ProxyConfig Contain original m3u playlist and HostConfiguration
type ProxyConfig struct {
	HostConfig           *HostConfiguration
	XtreamUser           CredentialString
	XtreamPassword       CredentialString
	XtreamBaseURL        string
	XtreamGenerateApiGet bool
	M3UCacheExpiration   int
	M3UFileName          string
	// M3UDedupEnabled removes redundant tracks (same Xtream stream ID listed
	// twice, or same-title copies differing only by language/quality) from
	// the generated M3U, keeping the best source per duplicate group.
	M3UDedupEnabled bool
	// M3UDedupPreferredLangs is a comma-separated, ordered list of preferred
	// audio language codes (e.g. "fra,eng"); among equal-quality duplicates
	// the entry in the most preferred language wins.
	M3UDedupPreferredLangs string
	// SeriesEpisodeDedupEnabled merges the duplicate copies of an episode that
	// some providers list several times in get_series_info (same season,
	// number, title and technical fingerprint), keeping one.
	SeriesEpisodeDedupEnabled bool
	// SeriesEpisodeDedupTagVariants appends a technical tag (e.g. "HEVC
	// 10-bit") to the titles of an episode's kept alternative encodes.
	SeriesEpisodeDedupTagVariants bool
	CustomEndpoint                string
	CustomId                      string
	RemoteURL                     *url.URL
	AdvertisedPort                int
	HTTPS                         bool
	User, Password                CredentialString

	// CatalogFilter keeps only the catalogue entries (live channels, movies,
	// series) that pass its regular expressions, in every list served to
	// players: player_api, get.php and xmltv.php. Empty filters nothing.
	CatalogFilter filter.Config

	// LDAP authentication fields
	LDAPEnabled        bool
	LDAPServer         string
	LDAPBaseDN         string
	LDAPBindDN         string
	LDAPBindPassword   string
	LDAPUserAttribute  string
	LDAPGroupAttribute string
	LDAPRequiredGroup  string
	// LDAPAuthCacheMinutes caches successful LDAP authentications for this long.
	// 0 disables the cache, so every request re-checks the directory.
	LDAPAuthCacheMinutes int

	// Reverse proxy / public URL configuration
	ReverseProxyEnabled bool
	PublicBaseURL       string

	// CorsAllowedOrigins is the explicit allowlist of exact browser origins
	// permitted to make cross-origin (CORS) requests, from
	// CORS_ALLOWED_ORIGINS (comma-separated, e.g.
	// "https://dashboard.example.com"). Empty — the default — denies every
	// cross-origin browser request. Requests without an Origin header (IPTV
	// players, server-to-server calls) are unaffected either way.
	CorsAllowedOrigins []string

	// VOD caching configuration
	VODCacheEnabled    bool
	VODCacheStaleHours int
	VODExtOrder        string
	VODExtProbeEnabled bool

	// Catchup configuration
	CatchupEnabled           bool
	CatchupDurationHours     int
	CatchupPauseGraceMinutes int
	// CatchupProviderTimezone is the IANA zone the provider expects catchup
	// start times in; empty derives it from the provider's login response.
	CatchupProviderTimezone string

	// Error slate configuration: on upstream failure, show the reason on screen
	// instead of dropping the stream. Requires ffmpeg in the image.
	ErrorSlateEnabled         bool
	ErrorSlateRetryMaxMinutes int
	ErrorSlateMessagesFile    string
	// SlateCacheStaleHours prunes rendered slate clips not modified within this
	// many hours (they are regenerated on demand). 0 uses the built-in default;
	// a negative value disables pruning.
	SlateCacheStaleHours int

	// Session / stream timeout configuration
	SessionTimeoutMinutes        int
	StreamTimeoutMinutes         int
	TempLinkHours                int
	MultiplexStallTimeoutSeconds int

	// Internal API / Discord configuration
	InternalAPIKey     string
	DiscordBotToken    string
	DiscordAdminRoleID string
	DiscordAPIURL      string

	// Dashboard configuration
	// InstanceName identifies this deployment when its API data is combined with
	// other stream-share instances in an external dashboard. Defaults to the
	// machine hostname when unset.
	InstanceName string

	// ProviderInfoRefreshMinutes is how often the upstream provider's own
	// subscription state (expiry, connection limit, active connections) is
	// re-read from its player_api.php login response for the dashboard API.
	// Those facts change on the order of days, so the default (15 minutes) is
	// already generous; raise it to make provider traffic even rarer.
	ProviderInfoRefreshMinutes int

	// ProviderMaxConnections caps the media connections stream-share opens to
	// the provider at once (live streams, VOD cache downloads, direct VOD
	// proxying). When full, what someone is watching preempts downloads nobody
	// watches any more, which pause and resume later. 0 (default) uses the
	// limit the provider reports (max_connections) and no limit while it is
	// unknown; a positive value forces a limit; -1 disables arbitration.
	ProviderMaxConnections int

	// StreamTechProbeEnabled turns on best-effort audio/video technical info
	// (codec, resolution, bitrate, ...) for active live streams, exposed via the
	// dashboard API. It samples bytes already flowing through the existing
	// shared upstream connection (no extra connection to the provider) and
	// analyzes them with ffprobe, which must be present in the runtime image.
	StreamTechProbeEnabled bool

	// Provider health check. When enabled, stream-share periodically probes one
	// configured live channel and reports whether the IPTV provider is serving us
	// or blocking our current egress IP (HTTP 456 — typical when the VPN server's
	// IP has been banned). It surfaces this via /healthz (driving the Docker
	// HEALTHCHECK) and an authenticated force-probe at /api/internal/health.
	//
	// stream-share only *reports* health. Reconnecting the VPN on a bad result is
	// intentionally left to an external service so this app carries no dependency
	// on gluetun or any particular VPN. See docker-compose.yml for a worked
	// example of such a watchdog.
	HealthCheckEnabled bool
	// HealthCheckStreamID is the live channel id to probe (as it appears in a
	// stream URL, e.g. "12345" or "12345.ts").
	HealthCheckStreamID string
	// HealthCheckBlockedCodes is a comma-separated list of upstream HTTP status
	// codes that mean "our egress IP is blocked" (reported as "blocked" rather
	// than a generic "error"). Defaults to "456", which many Xtream providers
	// use — but that code is outside the HTTP standard, so providers may use
	// others; hence it is configurable rather than hardcoded.
	HealthCheckBlockedCodes string
	// HealthCheckTimes is an optional comma-separated list of local wall-clock
	// times (HH:MM, in the container's TZ) at which to self-probe, e.g.
	// "04:00,16:00". When empty, probes only happen at startup and on demand via
	// the force-probe endpoint, leaving all scheduling to the external watchdog.
	HealthCheckTimes string
	// HealthCheckTimeoutSeconds bounds a single probe. Defaults to 15 when unset.
	HealthCheckTimeoutSeconds int
	// HealthCheckMinIntervalSeconds is the minimum spacing between real provider
	// probes, so the force-probe endpoint cannot be used to hammer the provider
	// (which is exactly what gets an IP blocked). Defaults to 60 when unset.
	HealthCheckMinIntervalSeconds int
	// HealthCheckStaleMinutes, when > 0, makes /healthz report unhealthy if the
	// last probe is older than this — catching a probing loop that has silently
	// stalled. Disabled (0) by default.
	HealthCheckStaleMinutes int
}

// Scheme returns the URL scheme ("https" or "http") used for generated public
// URLs, according to the HTTPS setting.
func (c *ProxyConfig) Scheme() string {
	if c.HTTPS {
		return "https"
	}
	return "http"
}

// AdvertisedHTTPPort returns the port to advertise in generated public URLs.
// The server itself only ever serves plain HTTP on the listening port, so an
// HTTPS URL (or ReverseProxyEnabled) necessarily means a reverse proxy
// terminates TLS in front and owns the public port; the internal listening port
// is then not the public one and must not leak out. Precedence:
//
//	explicit ADVERTISED_PORT > 443 (HTTPS) > 80 (reverse proxy) > listening port
func (c *ProxyConfig) AdvertisedHTTPPort() int {
	if c.AdvertisedPort != 0 {
		return c.AdvertisedPort
	}
	if c.HTTPS {
		return 443
	}
	if c.ReverseProxyEnabled {
		return 80
	}
	if c.HostConfig != nil {
		return c.HostConfig.Port
	}
	return 0
}

// HostPort returns the authority ("host" or "host:port") for generated public
// URLs. A port that is the default for the scheme (443 for https, 80 for http)
// is omitted, so links read as "https://host/..." rather than
// "https://host:443/..."; combined with AdvertisedHTTPPort this means the
// internal listening port never appears in an HTTPS or reverse-proxied URL.
func (c *ProxyConfig) HostPort() string {
	var host string
	if c.HostConfig != nil {
		host = c.HostConfig.Hostname
	}
	port := c.AdvertisedHTTPPort()
	if port == 0 || (c.HTTPS && port == 443) || (!c.HTTPS && port == 80) {
		return host
	}
	return fmt.Sprintf("%s:%d", host, port)
}

// PublicURL composes a public-facing URL for the given path (which should begin
// with "/"). It prefers PUBLIC_BASE_URL when set; otherwise it derives
// "scheme://host[:port]" from the host configuration. The result never contains
// a duplicated scheme or a redundant default port, which is what previously
// produced malformed links such as "http://https://host:8080/download/...".
func (c *ProxyConfig) PublicURL(path string) string {
	if base := c.publicBase(); base != "" {
		return base + path
	}
	return c.Scheme() + "://" + c.HostPort() + path
}

// publicBase returns the trimmed PUBLIC_BASE_URL without a trailing slash, or ""
// when unset. A value missing a scheme is prefixed with the configured scheme so
// it still yields an absolute URL.
func (c *ProxyConfig) publicBase() string {
	base := strings.TrimSpace(c.PublicBaseURL)
	if base == "" {
		return ""
	}
	if !strings.Contains(base, "://") {
		base = c.Scheme() + "://" + strings.TrimLeft(base, "/")
	}
	return strings.TrimRight(base, "/")
}
