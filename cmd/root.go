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

package cmd

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"

	"github.com/lucasduport/stream-share/pkg/banner"
	"github.com/lucasduport/stream-share/pkg/config"
	"github.com/lucasduport/stream-share/pkg/filter"
	"github.com/lucasduport/stream-share/pkg/server"
	"github.com/lucasduport/stream-share/pkg/utils"
	homedir "github.com/mitchellh/go-homedir"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var cfgFile string

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:   "stream-share",
	Short: "Proxy for IPTV streams with LDAP authentication",
	Long: `IPTV Proxy is a service that proxies IPTV streams and M3U playlists
with LDAP authentication support for secure access control.

It supports:
- M3U and M3U8 playlist proxying
- Xtream Codes API proxying
- LDAP-based authentication
- Caching for performance optimization`,

	Run: func(cmd *cobra.Command, args []string) {
		banner.Print()
		log.Printf("[stream-share] Server is starting...")

		// Parse M3U URL if provided
		m3uURL := viper.GetString("m3u-url")
		remoteHostURL, err := url.Parse(m3uURL)
		if err != nil {
			log.Fatal(err)
		}

		// Get Xtream configuration
		xtreamUser := viper.GetString("xtream-user")
		xtreamPassword := viper.GetString("xtream-password")
		xtreamBaseURL := viper.GetString("xtream-base-url")

		// Try to extract Xtream credentials from M3U URL if not explicitly provided
		var username, password string
		if strings.Contains(m3uURL, "/get.php") {
			username = remoteHostURL.Query().Get("username")
			password = remoteHostURL.Query().Get("password")
		}

		// Auto-detect Xtream service if credentials are present in the M3U URL
		if xtreamBaseURL == "" && xtreamPassword == "" && xtreamUser == "" {
			if username != "" && password != "" {
				log.Printf("[stream-share] INFO: It appears you are using an Xtream provider")
				xtreamUser = username
				xtreamPassword = password
				xtreamBaseURL = fmt.Sprintf("%s://%s", remoteHostURL.Scheme, remoteHostURL.Host)
				log.Printf("[stream-share] INFO: Xtream service enabled with base URL: %q, username: %q",
					xtreamBaseURL, xtreamUser)
			}
		}

		// Initialize cache folder
		config.CacheFolder = viper.GetString("cache-folder")
		if config.CacheFolder != "" && !strings.HasSuffix(config.CacheFolder, "/") {
			config.CacheFolder += "/"
		}

		// Hostname is composed into public URLs as "<scheme>://<host>[:<port>]...".
		// Operators sometimes include a scheme and/or a port (e.g.
		// "https://tv.example.com:8443"), which previously produced malformed links
		// like "http://https://tv.example.com:8443:8080/download/...". Split the
		// value here: strip any scheme (defaulting HTTPS on when it was https) and
		// lift an embedded port into ADVERTISED_PORT when one wasn't set explicitly,
		// so the port is honored instead of duplicated.
		hostname, hostnamePort, hostnameHTTPS := utils.NormalizeHostname(viper.GetString("hostname"))
		httpsEnabled := viper.GetBool("https-enabled") || hostnameHTTPS
		advertisedPort := viper.GetInt("advertised-port")
		if advertisedPort == 0 {
			advertisedPort = hostnamePort
		}

		// Create proxy configuration
		conf := &config.ProxyConfig{
			HostConfig: &config.HostConfiguration{
				Hostname: hostname,
				Port:     viper.GetInt("port"),
			},
			RemoteURL:                     remoteHostURL,
			XtreamUser:                    config.CredentialString(xtreamUser),
			XtreamPassword:                config.CredentialString(xtreamPassword),
			XtreamBaseURL:                 xtreamBaseURL,
			M3UCacheExpiration:            viper.GetInt("m3u-cache-expiration-hours"),
			M3UDedupEnabled:               viper.GetBool("m3u-dedup-enabled"),
			M3UDedupPreferredLangs:        viper.GetString("m3u-dedup-preferred-langs"),
			SeriesEpisodeDedupEnabled:     viper.GetBool("series-episode-dedup-enabled"),
			SeriesEpisodeDedupTagVariants: viper.GetBool("series-episode-dedup-tag-variants"),
			CatalogFilter: filter.Config{
				All:          filterPatterns("filter"),
				Live:         filterPatterns("filter-live"),
				Movie:        filterPatterns("filter-movie"),
				Series:       filterPatterns("filter-series"),
				ExcludeAdult: viper.GetBool("filter-exclude-adult"),
			},
			User:                 config.CredentialString(viper.GetString("auth-user")),
			Password:             config.CredentialString(viper.GetString("auth-password")),
			AdvertisedPort:       advertisedPort,
			HTTPS:                httpsEnabled,
			M3UFileName:          viper.GetString("m3u-file-name"),
			CustomEndpoint:       viper.GetString("custom-endpoint"),
			CustomId:             viper.GetString("custom-id"),
			XtreamGenerateApiGet: viper.GetBool("xtream-api-get-enabled"),
			// LDAP configuration
			LDAPEnabled:          viper.GetBool("ldap-enabled"),
			LDAPServer:           viper.GetString("ldap-server"),
			LDAPBaseDN:           viper.GetString("ldap-base-dn"),
			LDAPBindDN:           viper.GetString("ldap-bind-dn"),
			LDAPBindPassword:     viper.GetString("ldap-bind-password"),
			LDAPUserAttribute:    viper.GetString("ldap-user-attribute"),
			LDAPGroupAttribute:   viper.GetString("ldap-group-attribute"),
			LDAPRequiredGroup:    viper.GetString("ldap-required-group"),
			LDAPAuthCacheMinutes: viper.GetInt("ldap-auth-cache-minutes"),

			// Reverse proxy / public URL
			ReverseProxyEnabled: viper.GetBool("reverse-proxy-enabled"),
			PublicBaseURL:       viper.GetString("public-base-url"),
			CorsAllowedOrigins:  viper.GetString("cors-allowed-origins"),

			// VOD caching
			VODCacheEnabled:    viper.GetBool("vod-cache-enabled"),
			VODCacheStaleHours: viper.GetInt("vod-cache-stale-hours"),
			VODExtOrder:        viper.GetString("vod-ext-order"),
			VODExtProbeEnabled: viper.GetBool("vod-ext-probe-enabled"),

			// Catchup
			CatchupEnabled:           viper.GetBool("catchup-enabled"),
			CatchupDurationHours:     viper.GetInt("catchup-duration-hours"),
			CatchupPauseGraceMinutes: viper.GetInt("catchup-pause-grace-minutes"),
			CatchupProviderTimezone:  viper.GetString("catchup-provider-timezone"),

			// Error slate
			ErrorSlateEnabled:         viper.GetBool("error-slate-enabled"),
			ErrorSlateRetryMaxMinutes: viper.GetInt("error-slate-retry-max-minutes"),
			ErrorSlateMessagesFile:    viper.GetString("error-slate-messages-file"),
			SlateCacheStaleHours:      viper.GetInt("slate-cache-stale-hours"),

			// Session / stream timeouts
			SessionTimeoutMinutes:        viper.GetInt("session-timeout-minutes"),
			StreamTimeoutMinutes:         viper.GetInt("stream-timeout-minutes"),
			TempLinkHours:                viper.GetInt("temp-link-hours"),
			MultiplexStallTimeoutSeconds: viper.GetInt("multiplex-stall-timeout-seconds"),

			// Internal API / Discord
			InternalAPIKey:     viper.GetString("internal-api-key"),
			DiscordBotToken:    viper.GetString("discord-bot-token"),
			DiscordAdminRoleID: viper.GetString("discord-admin-role-id"),
			DiscordAPIURL:      viper.GetString("discord-api-url"),

			// Dashboard
			InstanceName:               viper.GetString("instance-name"),
			StreamTechProbeEnabled:     viper.GetBool("stream-tech-probe-enabled"),
			ProviderInfoRefreshMinutes: viper.GetInt("provider-info-refresh-minutes"),
			ProviderMaxConnections:     viper.GetInt("provider-max-connections"),

			// Provider health check (reporting only; VPN reconnect is external)
			HealthCheckEnabled:            viper.GetBool("healthcheck-enabled"),
			HealthCheckStreamID:           viper.GetString("healthcheck-stream-id"),
			HealthCheckBlockedCodes:       viper.GetString("healthcheck-blocked-codes"),
			HealthCheckTimes:              viper.GetString("healthcheck-times"),
			HealthCheckTimeoutSeconds:     viper.GetInt("healthcheck-timeout-seconds"),
			HealthCheckMinIntervalSeconds: viper.GetInt("healthcheck-min-interval-seconds"),
			HealthCheckStaleMinutes:       viper.GetInt("healthcheck-stale-minutes"),
		}

		// AdvertisedPort stays 0 when neither ADVERTISED_PORT nor a port in HOSTNAME
		// was given, so the URL builder can tell "not specified" from an explicit
		// port and pick the right public port itself (see AdvertisedHTTPPort).

		// Initialize and start the server. Authentication configuration is
		// validated fail-closed at the top of server.NewServer, so an invalid
		// config aborts startup here via the error return below.
		server, err := server.NewServer(conf)
		if err != nil {
			log.Fatal(err)
		}

		if err := server.Serve(); err != nil {
			log.Fatal(err)
		}
	},
}

// filterPatterns reads the four regular expressions of one catalogue filter
// prefix (see the filter-* flags).
func filterPatterns(prefix string) filter.Patterns {
	return filter.Patterns{
		Group:        viper.GetString(prefix + "-group-regex"),
		Name:         viper.GetString(prefix + "-name-regex"),
		GroupExclude: viper.GetString(prefix + "-group-exclude-regex"),
		NameExclude:  viper.GetString(prefix + "-name-exclude-regex"),
		Any:          viper.GetString(prefix + "-any-regex"),
	}
}

// Execute adds all child commands to the root command and sets flags appropriately
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func init() {
	cobra.OnInitialize(initConfig)

	// Config file flag
	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "Config file (default is $HOME/.stream-share.yaml)")

	// Basic configuration flags
	rootCmd.Flags().StringP("m3u-url", "u", "", "M3U file URL or local path")
	rootCmd.Flags().StringP("m3u-file-name", "", "iptv.m3u", "Name of the generated M3U file")
	rootCmd.Flags().StringP("custom-endpoint", "", "", "Custom endpoint path")
	rootCmd.Flags().StringP("custom-id", "", "", "Custom anti-collision ID")
	rootCmd.Flags().Int("port", 8080, "Listening port")
	rootCmd.Flags().Int("advertised-port", 0, "Port to use in generated URLs (for reverse proxy)")
	rootCmd.Flags().String("hostname", "", "Hostname to use in generated URLs")
	rootCmd.Flags().BoolP("https-enabled", "", false, "Use HTTPS for generated URLs")
	rootCmd.Flags().Int("m3u-cache-expiration-hours", 1, "M3U cache expiration in hours")
	rootCmd.Flags().Bool("m3u-dedup-enabled", false, "Remove redundant tracks (duplicate stream IDs, same-title movie/live language/quality copies) from the generated M3U")
	rootCmd.Flags().String("m3u-dedup-preferred-langs", "fra", "Comma-separated ordered list of preferred audio languages for M3U dedup (e.g. \"fra,eng\")")
	rootCmd.Flags().Bool("series-episode-dedup-enabled", false, "Merge identical duplicate copies of a series episode (same season, number, title and technical info) in get_series_info")
	rootCmd.Flags().Bool("series-episode-dedup-tag-variants", false, "With series episode dedup, tag the titles of an episode's different encodes (e.g. \"[HEVC 10-bit]\")")

	// Catalogue filter (all empty = no filtering). Each prefix takes four RE2
	// expressions: <prefix>-group-regex / -name-regex keep what they match,
	// -group-exclude-regex / -name-exclude-regex drop what they match.
	for prefix, what := range map[string]string{
		"filter":        "entries (any kind)",
		"filter-live":   "live channels",
		"filter-movie":  "movies",
		"filter-series": "series",
	} {
		rootCmd.Flags().String(prefix+"-group-regex", "", "Catalogue filter: keep only "+what+" whose group (category) matches this regular expression")
		rootCmd.Flags().String(prefix+"-name-regex", "", "Catalogue filter: keep only "+what+" whose name matches this regular expression")
		rootCmd.Flags().String(prefix+"-group-exclude-regex", "", "Catalogue filter: drop "+what+" whose group (category) matches this regular expression")
		rootCmd.Flags().String(prefix+"-name-exclude-regex", "", "Catalogue filter: drop "+what+" whose name matches this regular expression")
		rootCmd.Flags().String(prefix+"-any-regex", "", "Catalogue filter: keep only "+what+" whose group or name matches this regular expression")
	}
	rootCmd.Flags().Bool("filter-exclude-adult", false, "Catalogue filter: drop entries the provider flags as adult (Xtream is_adult)")

	// Authentication configuration. No defaults: when LDAP is disabled both
	// must be set explicitly (startup refuses empty values and the old
	// usertest/passwordtest pair — see config.ValidateAuth), so an unset or
	// empty environment variable can never silently fall back to known
	// credentials.
	rootCmd.Flags().String("auth-user", "", "Username for basic authentication when LDAP is not enabled (required unless LDAP is enabled)")
	rootCmd.Flags().String("auth-password", "", "Password for basic authentication when LDAP is not enabled (required unless LDAP is enabled)")

	// Xtream API configuration
	rootCmd.Flags().String("xtream-user", "", "Username for accessing the upstream Xtream API")
	rootCmd.Flags().String("xtream-password", "", "Password for accessing the upstream Xtream API")
	rootCmd.Flags().String("xtream-base-url", "", "Base URL of the upstream Xtream API service")
	rootCmd.Flags().BoolP("xtream-api-get-enabled", "", false, "Generate get.php endpoint from API data")

	// LDAP authentication configuration
	rootCmd.Flags().Bool("ldap-enabled", false, "Enable LDAP authentication instead of basic auth")
	rootCmd.Flags().String("ldap-server", "", "LDAP server URL (e.g., ldap://ldap.example.com:389)")
	rootCmd.Flags().String("ldap-base-dn", "", "Base DN for LDAP user search")
	rootCmd.Flags().String("ldap-bind-dn", "", "DN for binding to LDAP server (service account)")
	rootCmd.Flags().String("ldap-bind-password", "", "Password for LDAP bind DN")
	rootCmd.Flags().String("ldap-user-attribute", "uid", "LDAP username attribute")
	rootCmd.Flags().String("ldap-group-attribute", "memberOf", "LDAP group attribute")
	rootCmd.Flags().String("ldap-required-group", "iptv", "Required LDAP group")
	rootCmd.Flags().Int("ldap-auth-cache-minutes", 5, "Cache successful LDAP authentications for this many minutes (0 = re-check the directory on every request)")

	// Reverse proxy / public URL configuration
	rootCmd.Flags().Bool("reverse-proxy-enabled", false, "Behind a reverse proxy: drop the port in generated public URLs")
	rootCmd.Flags().String("public-base-url", "", "Public base URL used for generated download links (e.g. https://example.com)")
	rootCmd.Flags().String("cors-allowed-origins", "", "Comma-separated exact browser origins allowed cross-origin (CORS) access, e.g. \"https://dashboard.example.com\"; empty denies all cross-origin browser requests (IPTV players are unaffected)")

	// VOD caching configuration
	rootCmd.Flags().Bool("vod-cache-enabled", false, "Enable local caching of VOD/series streams")
	rootCmd.Flags().Int("vod-cache-stale-hours", 24, "Hours after which a cached VOD entry is considered stale")
	rootCmd.Flags().String("vod-ext-order", "", "Comma-separated VOD extension probe order (e.g. .mp4,.ts,.mkv)")
	rootCmd.Flags().Bool("vod-ext-probe-enabled", false, "Allow network probing to resolve VOD file extensions")

	// Catchup configuration
	rootCmd.Flags().Bool("catchup-enabled", false, "Enable local catchup buffering for live streams")
	rootCmd.Flags().Int("catchup-duration-hours", 4, "Number of hours of catchup buffer to retain")
	rootCmd.Flags().String("catchup-provider-timezone", "", "IANA time zone the provider expects catchup times in (e.g. Europe/Amsterdam); empty = use the provider's reported zone")
	rootCmd.Flags().Int("catchup-pause-grace-minutes", 5, "Minutes a catchup live stream keeps recording after the last viewer disconnects")

	// Error slate configuration
	rootCmd.Flags().Bool("error-slate-enabled", true, "Show upstream errors as an on-screen slate instead of dropping the stream (requires ffmpeg)")
	rootCmd.Flags().Int("error-slate-retry-max-minutes", 10, "How long to keep showing the slate and retrying upstream before giving up")
	rootCmd.Flags().String("error-slate-messages-file", "", "Optional JSON file overriding the per-error-code slate messages")

	// Session / stream timeout configuration
	rootCmd.Flags().Int("session-timeout-minutes", 0, "Session inactivity timeout in minutes (0 = manager default)")
	rootCmd.Flags().Int("stream-timeout-minutes", 0, "Stream inactivity timeout in minutes (0 = manager default)")
	rootCmd.Flags().Int("temp-link-hours", 0, "Temporary download link lifetime in hours (0 = manager default)")
	rootCmd.Flags().Int("multiplex-stall-timeout-seconds", 0, "Multiplex client stall timeout in seconds (0 = manager default)")

	// Internal API / Discord configuration
	rootCmd.Flags().String("internal-api-key", "", "Internal API key (generated at startup if unset)")
	rootCmd.Flags().String("discord-bot-token", "", "Discord bot token (enables the Discord bot when set)")
	rootCmd.Flags().String("discord-admin-role-id", "", "Discord role ID for admin commands (unset: members with Manage Server or Administrator)")
	rootCmd.Flags().String("discord-api-url", "", "Base URL the Discord bot uses to reach this API")

	// Dashboard configuration
	rootCmd.Flags().String("instance-name", "", "Friendly name for this instance, used to identify it in a multi-instance dashboard (defaults to hostname)")
	rootCmd.Flags().Bool("stream-tech-probe-enabled", false, "Expose audio/video technical info (codec, resolution, bitrate) for active live streams via the dashboard API; requires ffprobe in the runtime image")
	rootCmd.Flags().Int("provider-max-connections", 0, "Most media connections opened to the provider at once; watched streams preempt background VOD downloads (0 = the limit the provider reports, none while unknown; -1 = no arbitration)")
	rootCmd.Flags().Int("provider-info-refresh-minutes", 15, "How often to refresh the upstream provider's subscription info (expiry, connection limit) exposed at /api/internal/provider")

	// Bind all flags to viper
	if err := viper.BindPFlags(rootCmd.Flags()); err != nil {
		log.Fatal("Error binding PFlags to viper")
	}
}

// initConfig reads in config file and ENV variables if set
func initConfig() {
	if cfgFile != "" {
		// Use config file from the flag
		viper.SetConfigFile(cfgFile)
	} else {
		// Find home directory
		home, err := homedir.Dir()
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}

		// Search config in home directory and current directory
		viper.AddConfigPath(home)
		viper.AddConfigPath(".")
		viper.SetConfigName(".stream-share")
	}

	// Replace hyphens with underscores in environment variables
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))

	// Read environment variables
	viper.AutomaticEnv()

	// Read in config file if found
	if err := viper.ReadInConfig(); err == nil {
		fmt.Println("Using config file:", viper.ConfigFileUsed())
	}
}
