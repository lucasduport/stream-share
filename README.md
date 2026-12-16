<p align="center"><img src="assets/logo.svg" alt="" width="96" height="96"></p>

# StreamShare - Advanced IPTV Access Management Platform

## Overview

StreamShare is a comprehensive IPTV management solution that allows secure sharing of a single IPTV provider account with multiple users. Built upon the foundations of [jtdevops/iptv-proxy](https://github.com/jtdevops/iptv-proxy) and [pierre-emmanuelJ/iptv-proxy](https://github.com/pierre-emmanuelJ/iptv-proxy), this project has evolved far beyond a simple proxy to become a full-featured platform with authentication, stream multiplexing, and media management capabilities.

### Key Features

- **Stream Multiplexing** - Share a single IPTV subscription with multiple users simultaneously
- **Authentication Options**
  - LDAP integration for enterprise user management
  - Basic authentication for simpler setups
- **Content Management**
  - M3U/M3U8 playlist proxying with credential protection
  - Xtream Codes API compatibility (live, VOD, series, EPG)
  - Robust handling of Unicode characters and malformed responses
- **VOD Caching and Local Playback**
  - Cache movies or episodes locally (1–14 days) with progress tracking
  - Automatically stream from cached content for downloads and VOD/series endpoints when available
- **Local Catchup Buffering**
  - Every active live stream is written to disk as it plays, enabling pause and rewind on any channel — even those without provider-side catchup support
  - TiviMate (and other Xtream-compatible players) automatically show the rewind UI on all channels
  - Channels that already have native catchup continue to use the provider's own timeshift endpoint unchanged
  - Configurable buffer duration (default 4 hours) and pause grace period for seamless pause/resume
- **On-Screen Error Slates**
  - When the provider fails, viewers see the reason rendered on screen instead of a frozen picture or a silently dropped connection
  - Shows the error code, its official meaning, and a message you control per code
  - Keeps retrying the provider behind the slate and resumes live video if it comes back
- **User Experience**
  - Enhanced VOD search, including series episodes (queries like "the office s02e04")
  - Discord bot with prettier embed-based responses, dropdown selection, and pagination
  - Temporary streaming links for content sharing
  - Session management with configurable timeouts
- **Administration**
  - Status API for monitoring active streams and users
  - Stream timeout enforcement and user management
  - PostgreSQL persistence for settings and state
- **Deployment**
  - Docker-ready with comprehensive environment variables
  - Reverse proxy compatibility with HTTPS support
    - With `REVERSE_PROXY_ENABLED=true`, `X-Forwarded-*` headers are trusted only from loopback/private addresses (a proxy on the same host or Docker network); when off they are ignored and the client IP is the TCP peer.

### Upcoming Features
- **Improve priorization between live streaming and download requests**
  - Implement smarter queuing mechanisms for better resource allocation
  - Prioritize live streaming requests over downloads for improved user experience
  - Allow urgent download requests to bypass queues
- **Enhanced /link command**
  - Improved link command being able to link a user that is not me.
- **User Statistics**
  - Detailed user activity reports
  - Streaming quality metrics and analytics
- **Frontend for download link generation**
  - User-friendly interface for creating and managing download links

## How It Works

### Stream Multiplexing Technology

StreamShare's cool feature is its ability to efficiently multiplex streams. When multiple users request the same content:

1. The first user request establishes a single connection to the IPTV provider
2. StreamShare buffers the incoming stream data
3. All subsequent user requests for the same content receive data from this buffer
4. The provider sees only one connection, while multiple users can watch simultaneously
5. When all users disconnect, the upstream connection is gracefully closed

This technology significantly reduces load on the IPTV provider, prevents account limiting/banning for multiple connections, and improves stream start times for subsequent viewers.

### M3U/M3U8 Proxy

StreamShare transforms original IPTV playlist URLs into secure endpoints on your server:

**Original M3U Example:**
```m3u
#EXTM3U
#EXTINF:-1 tvg-ID="examplechanel1.com" tvg-name="chanel1" tvg-logo="http://ch.xyz/logo1.png" group-title="USA HD",CHANEL1-HD
http://iptvexample.net:1234/12/test/1
```

**Proxied Output:**
```m3u
#EXTM3U
#EXTINF:-1 tvg-ID="examplechanel1.com" tvg-name="chanel1" tvg-logo="http://ch.xyz/logo1.png" group-title="USA HD",CHANEL1-HD
http://yourstreamshare.com:8080/12/test/1?username=your_username&password=your_password
```

**Quick Start Example:**
```bash
streamshare --m3u-url http://provider.com/get.php?username=user&password=pass&type=m3u_plus&output=m3u8 \
       --port 8080 \
       --hostname streamshare.example.com \
       --auth-user your_username \
       --auth-password your_password
```
Access your playlist at:  
`http://streamshare.example.com:8080/iptv.m3u?username=your_username&password=your_password`

**Authentication is fail-closed:** `--auth-user`/`--auth-password` (or `AUTH_USER`/`AUTH_PASSWORD`) have **no defaults**. When LDAP is disabled, startup refuses to run with missing or empty credentials, and rejects the old `usertest`/`passwordtest` pair — set unique values, or enable LDAP (`LDAP_ENABLED=true`).

### M3U Deduplication

Provider playlists routinely contain redundant entries: the same channel or movie
listed twice under different categories, or one entry per language / per quality
for the same VOD title. When enabled (it is **off by default**), StreamShare
collapses those into a single entry, keeping the best source, before the playlist
is written to disk.

Two detection layers are applied:

1. **Exact identity** — same Xtream stream type + stream ID (`/movie/<user>/<pass>/12345.mp4`
   listed twice), or the exact same URL in a plain M3U playlist.
2. **Title fingerprint** — for Xtream `movie` and `live` entries only, the same
   normalized title. Normalization ignores case, accents, punctuation, a leading
   `The`/`Le`/`La`/`Les`, quality tags (`4K`, `1080p`, `HD`, ...), language tags
   at either end of the title or in brackets (`FR:`, `[VF]`, `VOSTFR`, `ITA`, ...)
   and `SxxEyy` formatting. The year is kept in the key, bracketed or not, so
   remakes (`Dune (1984)` vs `Dune 2021`) stay separate.

Safety rules:

- Entries whose title carries an episode marker (`S01E02`) are **never** merged by
  title, so two episodes of the same series are both kept.
- `series`, `timeshift` and plain M3U entries are **never** merged by title, only
  by exact identity.
- Bracketed text that is not a tag (`(US)`, `(Director's Cut)`) and subtitles
  (`Mission Impossible - Fallout`) stay part of the title, so they never cause a merge.
- Among duplicates, the survivor is chosen by score: video quality first
  (`8K` > `4K`/`UHD` > `1080p` > `720p` > ...), then the preferred language, then
  richer metadata (logo, EPG id, group-title), then the provider's original order.

In Xtream `get.php` mode the playlist is streamed to a temp file while a ~24-byte
record is kept per track, then only the surviving tracks are copied into the final
file in one sequential pass, so a 400+ MB / 1.45M-track catalog is deduplicated
without loading it into RAM (at the cost of one extra temporary copy on disk).

Configuration:

| Env var | Default | Description |
|---|---|---|
| `M3U_DEDUP_ENABLED` | `false` | Set to `true` to enable deduplication |
| `M3U_DEDUP_PREFERRED_LANGS` | `fra` | Comma-separated ordered list of preferred audio languages (e.g. `fra,eng`); among equal-quality duplicates the most preferred language wins |

### Series Episode Deduplication

Some providers list the same episode of a series several times under different stream ids: in a player, the episode shows up twice (or more), and picking each copy downloads the same file again. With `SERIES_EPISODE_DEDUP_ENABLED=true`, the server merges those copies in the `get_series_info` answer players browse (and in the Discord `/watch` series search). It is **off by default**: with it off, answers are passed through unchanged.

Two entries are merged only when everything comparable says they are the same file:

- same season and episode number, and the same title (case and spacing aside);
- the same technical info from the provider: duration within 2 seconds, video codec, profile, pixel format and height, audio codec, and container.

An entry whose info lacks a duration or a video codec can't be compared and is never merged. The copy with the lowest stream id is kept, so a file already cached or a history row for that id keeps matching; a dropped copy still plays if a player asks for its id directly. The season's `episode_count` is lowered accordingly.

Copies of one episode with different technical info (say an H.264 and an HEVC 10-bit encode) are genuine alternatives and are all kept. Set `SERIES_EPISODE_DEDUP_TAG_VARIANTS=true` to append what tells them apart to their titles, e.g. `S01E02 [HEVC 10-bit]` and `S01E02 [H.264]`, so you can pick the one your device plays.

| Env var | Default | Description |
|---|---|---|
| `SERIES_EPISODE_DEDUP_ENABLED` | `false` | Merge identical duplicate copies of an episode |
| `SERIES_EPISODE_DEDUP_TAG_VARIANTS` | `false` | Tag the titles of an episode's different encodes |

### Catalogue Filtering

Providers often ship catalogues of tens of thousands of channels and hundreds of thousands of movies and episodes, most of them in languages nobody on your server watches. Every player then downloads and indexes all of it. The catalogue filter keeps only what you want, on the server, so players only ever receive the entries you kept. It is **off by default**: with nothing configured, every answer is passed through unchanged.

Each rule is a [regular expression](https://github.com/google/re2/wiki/Syntax) matched against an entry's **group** (its category: `category_name` in the Xtream API, `group-title` in a playlist) or its **name**. The semantics follow [iptv-proxy](https://github.com/pierre-emmanuelJ/iptv-proxy)'s channel filters:

- `*_GROUP_REGEX`, `*_NAME_REGEX`: keep only what matches.
- `*_GROUP_EXCLUDE_REGEX`, `*_NAME_EXCLUDE_REGEX`: drop what matches, even if it was kept by the first two.
- `*_ANY_REGEX`: keep only what matches in the group **or** the name. Use it when a provider marks something (a language, say) in the title for some entries and in the category for others.
- An entry is kept when it passes all of them. Expressions are case sensitive; start one with `(?i)` to ignore case. An invalid expression stops the server at startup, naming the option.
- **An entry without a group is judged on its name alone**: group patterns never drop it. Many providers leave movies and series uncategorized and carry their language or origin in the name only, so filter those with name patterns.

The five variables exist with four prefixes; a kind-specific set applies on top of the set for every kind:

| Prefix | Applies to |
|---|---|
| `FILTER_` | every kind of entry |
| `FILTER_LIVE_` | live channels |
| `FILTER_MOVIE_` | movies |
| `FILTER_SERIES_` | series |

Plus `FILTER_EXCLUDE_ADULT=true`, which drops entries the provider flags as adult (Xtream `is_adult`).

Example (an illustration; adapt the expressions to how your provider names things). A provider prefixes live categories with a language (`FR| SPORTS`) and movie and series titles too (`FR - Amélie`), except some uncategorized-by-title movies whose language is only in their category (`|FR| COMEDY`). Keep French and English, drop adult content:

```yaml
environment:
  FILTER_LIVE_GROUP_REGEX: '^\|?(FR|EN|US|UK)(\||\s)'
  FILTER_MOVIE_ANY_REGEX: '^\|?(FR|EN|US|UK)(\||\s)'
  FILTER_SERIES_ANY_REGEX: '^\|?(FR|EN|US|UK)(\||\s)'
  FILTER_GROUP_EXCLUDE_REGEX: '(?i)adult|xxx'
  FILTER_EXCLUDE_ADULT: "true"
```

Note that `*_GROUP_REGEX` and `*_NAME_REGEX` together require **both** to match; use `*_ANY_REGEX` for "either".

> **Check your rules against your real catalogue before deploying them.** Naming varies a lot between providers (`FR|`, `FR -`, `|FR|`, `FR `...), and a pattern that misses the actual format silently drops everything of that kind. Count what a playlist keeps per kind (e.g. fetch `get.php` before and after) on a first deployment.

The filter applies to everything players get:

- the Xtream API lists (`get_live_streams`, `get_vod_streams`, `get_series`) and their categories. A category that no longer holds any kept entry is dropped too, once that list has been fetched;
- the `get.php` playlist, track by track (a dropped track loses all its lines: `#EXTINF`, `#EXTGRP`, `#EXTVLCOPT`...). With deduplication on, filtering happens first;
- the guide (`xmltv.php`), when live rules are set: only the kept channels and their programmes. Until the live list has been fetched once, the full guide is served;
- live streams: a channel the filter drops answers 404, even asked by its id. Ids the cached live list does not know are let through.

The Discord `/watch` search uses the same rules: it only finds movies and series players are offered.

What it does not apply to: movie and series streams by id (their lists can be too large, or empty on some providers, to check every request against), `get.php` tracks that are neither a movie nor a series (bare stream addresses, radio links) are treated as live channels.

### Xtream Codes API Compatibility

StreamShare fully supports the Xtream Codes API with enhanced error handling and response sanitization:

```bash
streamshare --m3u-url http://provider.com:1234/get.php?username=user&password=pass&type=m3u_plus&output=m3u8 \
       --port 8080 \
       --hostname streamshare.example.com \
       --xtream-user provider_username \
       --xtream-password provider_password \
       --xtream-base-url http://provider.com:1234 \
       --auth-user your_username \
       --auth-password your_password
```

**Access with Your Credentials:**
```
user: your_username
password: your_password
base-url: http://streamshare.example.com:8080
```

---

## Discord Bot Integration

StreamShare includes a powerful Discord bot for content discovery and streaming. When enabled with the `DISCORD_BOT_TOKEN` environment variable, users can:

### Commands

| Command | Description |
|---------|-------------|
| `/link <ldap_username>` | Link your Discord account with your LDAP username |
| `/watch <query> [days]` | Search movies and series; pick from a dropdown to get a download link. The item is cached automatically for 1–14 days (default 7). Supports queries like `show s02e04` |
| `/share <channel> <until> [start] [guest]` | Share a live channel for a time window: pick the channel and get a link for VLC or an IPTV app (see [Live Share Links](#live-share-links)) |
| `/shares` | List your share links (admins: every link) and revoke them |
| `/library` | List cached items and expiration times |
| `/help` | Show all available commands and usage |
| `/status` | Show server status — active streams, viewers, and your provider subscription's state (admin only) |
| `/history [username] [period]` | Watch history timeline for live and VOD (admin only). Omit `username` for a feed across all clients; `period` selects the window (24h, 7d, 30d, 90d, all time) |
| `/disconnect <ldap_username>` | Disconnect a user from the stream |
| `/timeout <ldap_username> <minutes>` | Temporarily block a user for N minutes |

Admin features (the admin-only commands, and every user's links in `/shares`) require the role set in `DISCORD_ADMIN_ROLE_ID`. When it is unset, only members with the **Manage Server** or **Administrator** permission count as admins.

Tips:
- Link your account first with `/link <ldap_user>`.
- Use `/watch` to search, download, and cache in one step — you get a link immediately while caching runs in the background.
- Use specific queries to find episodes, e.g. `game of thrones s02e04` or `S1E1`.
- Check `/library` to see what's cached and when items expire.

---

## API Documentation (Internal)

StreamShare exposes an internal API (used by the Discord bot and admin tools) under `/api/internal`.

### Endpoints

| Endpoint | Method | Description | Authentication |
|----------|--------|-------------|----------------|
| `/api/internal/status` | GET | Get server status summary | X-API-Key |
| `/api/internal/streams` | GET | List all active streams | X-API-Key |
| `/api/internal/streams/:streamid` | GET | Get details for one active stream | X-API-Key |
| `/api/internal/users` | GET | List all connected users | X-API-Key |
| `/api/internal/users/:username` | GET | Get details for a user | X-API-Key |
| `/api/internal/users/disconnect/:username` | POST | Forcibly disconnect a user | X-API-Key |
| `/api/internal/users/timeout/:username` | POST | Apply a timeout for a user | X-API-Key |
| `/api/internal/discord/link` | POST | Link a Discord account to an LDAP user | X-API-Key |
| `/api/internal/discord/:discordid/ldap` | GET | Resolve LDAP username for a Discord ID | X-API-Key |
| `/api/internal/vod/search` | POST | Enhanced VOD search (movies + series episodes) | X-API-Key |
| `/api/internal/vod/download` | POST | Create a temporary download link for a VOD item | X-API-Key |
| `/api/internal/vod/status/:requestid` | GET | Check VOD request status | X-API-Key |
| `/api/internal/cache/start` | POST | Start caching a movie/episode for N days (1–14) | X-API-Key |
| `/api/internal/cache/by-stream/:streamid` | GET | Get cache entry by stream ID | X-API-Key |
| `/api/internal/cache/progress/:streamid` | GET | Get cache download progress | X-API-Key |
| `/api/internal/cache/list` | GET | List active cache entries | X-API-Key |
| `/api/internal/history?hours=N&limit=N&offset=N` | GET | Chronological watch-history feed across all users, paginated | X-API-Key |
| `/api/internal/history/:username?hours=N&limit=N&offset=N` | GET | Watch history for one user, paginated | X-API-Key |
| `/api/internal/shares` | POST | Create a live share link: `{username, guest?, stream_id, starts_at?, ends_at}` (RFC 3339; `starts_at` defaults to now) | X-API-Key |
| `/api/internal/shares?username=` | GET | List share links (all when `username` is empty) with their state and URLs | X-API-Key |
| `/api/internal/shares/:token?username=` | DELETE | Revoke a share link and disconnect its viewers; with `username`, only its creator may | X-API-Key |
| `/api/internal/shares/channels?q=` | GET | Live channels offered to players whose name contains every word of `q` (for the Discord picker) | X-API-Key |
| `/api/internal/instance` | GET | Identify this deployment (name, uptime, enabled features) — for labeling data in a multi-instance dashboard | X-API-Key |
| `/api/internal/stats?hours=N` | GET | Aggregate dashboard stats: live activity plus historical totals and top titles/users over the window (default 24h, `hours=0` for all-time) | X-API-Key |
| `/api/internal/provider` | GET | Your IPTV provider's own view of the subscription behind this instance: status, expiry, trial flag, connection limit and usage — see [Provider subscription info](#provider-subscription-info) | X-API-Key |
| `/api/internal/health` | GET | Force a fresh provider health probe (rate-limited) and return the verdict — see [Provider Health Check](#provider-health-check) | X-API-Key |
| `/api/internal/ip-aliases` | GET | List all configured IP -> alias mappings | X-API-Key |
| `/api/internal/ip-aliases` | POST | Create or replace the alias for an IP address — body `{"ip_address": "...", "alias": "..."}` | X-API-Key |
| `/api/internal/ip-aliases/delete/:ip` | POST | Remove the alias for an IP address | X-API-Key |
| `/api/internal/ip-aliases/resolve/:alias` | GET | Resolve an alias back to its IP address (case-insensitive) | X-API-Key |

There is also an unauthenticated **`GET /healthz`** at the server root (not under `/api/internal`) that reports container **readiness** — `200` once the service has finished starting and is listening, `503`/refused before then. It drives the Docker `HEALTHCHECK`; see [Container Health & Startup Ordering](#container-health--startup-ordering). (This is separate from provider/VPN health, which is on `/api/internal/health` above.)

### Building a dashboard

Everything above is machine-readable JSON (`{success, data, error}`) and is enough to build an external dashboard, including one that combines several stream-share instances:

- **Active streams**: `/api/internal/streams` or `/api/internal/status` for live sessions and viewers. Each stream item includes a display-resolved `stream_title` (never blank — falls back through the channel/VOD name index to the raw stream ID) and, for live channels, an optional `tech` object with audio/video technical info (see below).
- **Watch history**: `/api/internal/history` (global) or `/api/internal/history/:username`, both paginated with `limit`/`offset` and filterable with `hours`.
- **VOD search**: `/api/internal/vod/search` — the same live provider search used by the `/vod` Discord command.
- **Overview stats**: `/api/internal/stats` for counts and leaderboards to show on a summary page.
- **Subscription**: `/api/internal/provider` for how long the upstream subscription still has to run and how much of its connection allowance is in use.
- **Multi-instance**: this API has no built-in concept of "instance" or "tenant" — each deployment is independent, with its own database and API key. Call `/api/internal/instance` on each one to fetch a stable display name (set via `INSTANCE_NAME`, see below) and combine results client-side by polling each instance's base URL with its own API key.

**Cross-origin access (CORS)**: a browser dashboard hosted on another origin can only call this API if you explicitly allowlist that exact origin via `CORS_ALLOWED_ORIGINS` (comma-separated, e.g. `https://dashboard.example.com` — scheme + host + port, no path). The default is empty: **no cross-origin browser access at all**. Non-browser IPTV players and server-to-server calls send no `Origin` header and are unaffected either way.

#### Viewer identity and IP aliases

Every place a viewer shows up — `streams`/`status`'s `viewers` list, `users`, and `history`'s `username` field — is keyed by whatever `resolveRequestUsername` resolved for that request. With LDAP enabled that's the LDAP username; with LDAP disabled, the native Xtream streaming routes carry no per-request credentials, so **the client's raw IP address becomes the de-facto viewer identity** instead.

Rather than showing bare IPs in a dashboard, assign each one a friendly name:

```bash
curl -X POST -H "X-API-Key: $KEY" -H "Content-Type: application/json" \
  -d '{"ip_address": "192.168.1.42", "alias": "Living Room TV"}' \
  https://streamshare.example.com/api/internal/ip-aliases
```

Every endpoint that surfaces a viewer identity then includes a resolved `display_name` alongside the raw one — e.g. `streams`/`status` return `viewers: [{"id": "192.168.1.42", "display_name": "Living Room TV"}]` instead of a bare string list, `users` adds a top-level `display_name`, and `history`'s per-entry `username` is joined by a `display_name`. The raw `id`/`username` (IP or LDAP username) is always still there too — that's the real identity used for lookups (e.g. `GET /users/:username`, `GET /history/:username`); the alias is display-only. One alias per IP: posting again for the same `ip_address` replaces the existing alias rather than adding a second one. Aliases are also unique (case-insensitively) across IPs, so they double as a reverse lookup — `GET /ip-aliases/resolve/:alias` — used by Discord's `/history alias:` option to look a viewer up by their friendly name instead of typing out the IP.

This also flows into Discord:
- `/status`'s viewer list shows `Alias (raw IP)` when an alias is set (or just the raw identifier when it isn't), so you always see both at a glance.
- `/history` accepts either `username` (raw IP or LDAP username) or `alias` — not both — to drill into one viewer's timeline; the embed title shows the resolved alias either way.

#### Provider subscription info

Xtream providers report the state of your own account in their `player_api.php` login response — the facts that live outside stream-share's database: when the subscription runs out, whether it's a trial, how many simultaneous connections it allows, and how many of them are in use right now. `GET /api/internal/provider` reads that and hands it back normalized:

```json
{
  "configured": true,
  "authenticated": true,
  "status": "Active",
  "active": true,
  "expired": false,
  "is_trial": false,
  "expires_at": "2026-11-01T00:00:00Z",
  "expires_in_seconds": 7344000,
  "days_remaining": 85,
  "created_at": "2023-07-22T06:26:40Z",
  "active_connections": 2,
  "max_connections": 4,
  "connections_available": 2,
  "local_upstream_connections": 1,
  "allowed_output_formats": ["m3u8", "ts"],
  "server_timezone": "Europe/Amsterdam",
  "server_time": "2026-08-07 12:00:00",
  "checked_at": "2026-08-07T10:00:00Z",
  "age_seconds": 42,
  "stale": false
}
```

Reading it:

- **`active`** is the one boolean a status light needs: the provider accepted our credentials, reports the account as `Active`, and the expiry date (if any) hasn't passed. `status` is the provider's own wording, passed through unchanged — panels differ, and you recognize yours.
- **`authenticated: false`** means the provider is rejecting your credentials outright, which is worth alerting on separately from an expiry: nothing will play, but the account may well still be valid.
- **`active_connections` vs `local_upstream_connections`**: the first is the provider's count across *every* device on the account, the second is how many connections this instance is holding open — one per active shared stream, no matter how many viewers each is serving. Seeing them side by side is what makes the multiplexing visible, and tells you whether a connection limit is being spent somewhere other than here.
- **Unlimited or unreported values are omitted rather than zeroed**: an account with no expiry has `"expires_at": null` and `"unlimited": true` and no `days_remaining`; a provider that reports no connection limit has neither `max_connections` nor `connections_available`. A dashboard can therefore tell "unlimited"/"unknown" apart from a real value.
- **`stale` / `error`**: when a refresh fails after an earlier success, the last known values keep being served with `stale: true` and an `error` describing the failure, rather than passing old numbers off as current. If *nothing* has ever been read successfully, the endpoint returns `502` with the failure in `error`.
- **Non-Xtream deployments** (plain M3U, no `XTREAM_BASE_URL`) get `200` with `{"configured": false}` — the concept doesn't apply, so a dashboard can hide the panel instead of showing an error.

The snapshot is refreshed in the background every `PROVIDER_INFO_REFRESH_MINUTES` (default 15) and requests are served from that cache, so polling this endpoint costs nothing upstream. `?refresh=true` asks for a fresh read; refreshes — forced or not — are spaced at least 30 seconds apart and never run concurrently, so no amount of dashboard polling can turn into a login flood against your provider. A throttled response carries the header `X-Provider-Info-Throttled: true` and is otherwise the normal cached body.

A compact version of the same snapshot (cache-only, never a provider request) also rides along on `/api/internal/status` as a `provider` object, and as a `Subscription: Active — 85 day(s) left — 2/4 connection(s) in use` line at the end of its `text` summary — which is what Discord's `/status` command displays.

#### Technical stream info (`tech`)

When `STREAM_TECH_PROBE_ENABLED=true`, active stream items (from `/api/internal/streams`, `/streams/:streamid`, `/status`, and the Discord `/status` command's text output) include a `tech` object with best-effort audio/video/subtitle characteristics detected by `ffprobe`:

```json
"tech": {
  "container_format": "mpegts",
  "video_codec": "h264", "width": 1920, "height": 1080, "frame_rate": 25, "video_bitrate_kbps": 4500,
  "audio_tracks": [
    {"index": 1, "codec": "aac", "channels": 2, "sample_rate_hz": 48000, "language": "eng", "bitrate_kbps": 128},
    {"index": 2, "codec": "aac", "channels": 2, "sample_rate_hz": 48000, "language": "spa", "bitrate_kbps": 128}
  ],
  "subtitle_tracks": [
    {"index": 3, "codec": "dvb_subtitle", "language": "eng"}
  ],
  "probed_at": "2026-01-01T12:00:00Z"
}
```

Notes:
- **No extra provider connection either way**:
  - **Live channels** are probed from a small sample of bytes already flowing through that channel's existing shared upstream connection (the same one serving its viewers) — never an additional connection to your provider, so it's safe even on strict concurrent-connection limits. A channel is only probed once it has at least one real viewer (there's nothing to sample otherwise).
  - **Cached VOD/series** (once fully downloaded — see [VOD Caching](#vod-caching)) are probed directly off the local file, no network involved at all. Because the whole file is available (unlike a short live sample), this reliably lists every audio and subtitle track the file contains, not just whichever one happened to be in the sample; `duration_sec` is also included. VOD/series that aren't cached (or aren't fully downloaded yet) have no `tech`.
- Requires `ffprobe` in the runtime image (bundled in the official Docker image; if you build your own, install `ffmpeg`).
- Off by default. Results are cached for a few minutes per stream and refreshed lazily on the next request after the cache goes stale — list endpoints never block waiting on a probe, but `/streams/:streamid` (a single-item lookup) will wait briefly for a fresh result if nothing is cached yet.

### Authentication

API requests require an API key provided in the `X-API-Key` header:

```bash
curl -H "X-API-Key: your_api_key" https://streamshare.example.com/api/internal/status
```

The API key is automatically generated on first run and stored in the database.

To override, set `INTERNAL_API_KEY` in the environment so the bot and integrations can authenticate reliably.

Set `INSTANCE_NAME` to give this deployment a stable display name (defaults to the machine hostname), returned by `/api/internal/instance` — useful when a dashboard combines data from multiple stream-share instances.

Set `STREAM_TECH_PROBE_ENABLED=true` to enable the `tech` (audio/video technical info) field on active live streams — see [Technical stream info](#technical-stream-info-tech) above.

Set `PROVIDER_INFO_REFRESH_MINUTES` (default `15`) to control how often your provider's subscription state is re-read for `/api/internal/provider` — see [Provider subscription info](#provider-subscription-info) above. Subscription facts change on the order of days, so the default is already generous; raise it to make provider traffic rarer.

---

## Session Management

StreamShare includes sophisticated session management with configurable timeouts:

- **User Sessions** - Track user logins and activity
- **Stream Sessions** - Monitor and manage active streams
- **Temporary Links** - Create expiring download URLs

Configure with environment variables:
```
SESSION_TIMEOUT_MINUTES=120  # User session timeout (default: 60)
STREAM_TIMEOUT_MINUTES=240   # Stream session timeout (default: 120)
TEMP_LINK_HOURS=24           # Temporary link validity (default: 24)
```

### LDAP Authentication Caching

Media players re-send credentials on every request — including every HTTP Range request while a movie plays — so a single playback can mean hundreds of LDAP bind and search round trips. Successful authentications are cached briefly to avoid that:

```
LDAP_AUTH_CACHE_MINUTES=5    # Trust a successful login for this long (default: 5; 0 = re-check every request)
```

Behavior:
- **Only successes are cached.** A failed login always re-checks the directory, so a corrected password works immediately and an LDAP outage is never remembered as a denial.
- Credentials are never stored. The cache key is a keyed hash, salted per process.
- **The trade-off is revocation latency**: a disabled account or changed password keeps working until its entry expires. Set `LDAP_AUTH_CACHE_MINUTES=0` if revocation must take effect at once.

### Direct Stream URLs

StreamShare supports direct stream URLs with proxy authentication in the path:

```
https://streamshare.example.com/username/password/12345
https://streamshare.example.com/live/username/password/12345
https://streamshare.example.com/movie/username/password/12345
https://streamshare.example.com/series/username/password/12345
```

These URLs are useful for direct integration with media players and other systems.

When the target movie or series episode is cached and ready, these endpoints serve the local file (with HTTP range support) instead of proxying upstream.

### Temporary Links

Generate temporary download links that expire after a configurable period:

```
https://streamshare.example.com/download/a1b2c3d4e5f6
```

Behavior:
- If the requested VOD is cached and ready, the file is served directly from local storage.
- Otherwise, the request is proxied from the provider.

Temporary links are perfect for sharing VOD content with users who don't have StreamShare accounts. Control lifetime with `TEMP_LINK_HOURS`.

### Live Share Links

Share one live channel with someone for a scheduled window, without giving them an account: `/share channel:<name> until:<end> [start:<start>]` in Discord picks the channel and returns a link.

```
https://streamshare.example.com/share/<token>.m3u      # one-channel playlist (VLC, IPTV apps)
https://streamshare.example.com/share/<token>/live.ts  # the stream itself
```

- **Window:** the link plays from `start` (default now) until `until`, at most 24 hours. Times are read in the server's time zone (`TZ`): `21:00`, `tomorrow 21:00` / `demain 21:00`, `2026-11-02 21:00`; `until` also takes a duration (`2h`, `90m`, `1h30`). The playlist can be fetched before the window opens, so a guest can set it up in advance; the stream answers 403 until then, and 410 once the link ends or is revoked. Viewers still connected when it ends are cut within a few seconds.
- **On behalf of its creator:** the link has no login of its own. Its viewers show up under the creator who invited them: `<creator> (share: <guest>)` in `/status` and the history when `/share` was given a `guest` name, else `<creator> (share)`. Internally they get their own identity (`share:<token prefix>`), so a guest is never mistaken for one of the creator's devices.
- **Up to 3 devices** per link at once; a 4th connection gets 429.
- **The household comes first:** on an account with fewer provider connections than viewers (see `PROVIDER_MAX_CONNECTIONS`), household viewing takes the connection back from a share stream, and a share never takes it from the household — the guest gets 503 "busy" instead. A guest watching the same channel as the household shares its provider connection and costs nothing.
- **Catalogue filter:** only channels offered to players can be shared or played through a link.
- `/shares` lists your links (admins: all of them) with revoke buttons. Links are stored in the database and survive restarts; without a database they live in memory only.

### VOD Caching

Cache movies or episodes to disk for faster start times and to reduce upstream usage:

- Start a cache from Discord with `/watch <query> [days]` (1–14 days, default 7). Picking a result gives you a download link and starts caching in the background.
- Track progress and list items with `/library`.
- Cached items automatically serve for both downloads and VOD/series streaming endpoints when available.

Configuration:
- `CACHE_FOLDER` — Absolute path to the root cache directory. stream-share creates purpose-specific subfolders underneath it: `<CACHE_FOLDER>/vod` for cached VOD media, `<CACHE_FOLDER>/catchup` for live catchup buffers and `<CACHE_FOLDER>/epg` for the cached XMLTV guide (`xmltv.php` is downloaded once from the provider at startup, served from disk to every player, refreshed in the background after `M3U_CACHE_EXPIRATION_HOURS`, and the last good guide keeps being served if the provider fails). Defaults to `$TMPDIR/stream-share` when unset.
- `INTERNAL_API_KEY` — API key used by the internal API (Discord bot and tools).

#### Provider connection limit

IPTV accounts allow a limited number of connections at once, often a single one, and the provider cuts the oldest when a new one opens. A cache download keeps running after the viewer leaves (so the item ends up cached), which used to make it fight with whatever the viewer watched next: each one's connection was cut in turn, and playback stalled.

stream-share now arbitrates every media connection it opens to the provider (live streams and VOD cache downloads) within the account's limit:

- Something **watched** (a live stream with viewers, a download a player is reading from) is in the foreground. A download **nobody watches** (the item a viewer left, an explicit `/watch` cache) is in the background.
- When the limit is reached, a foreground stream **pauses a background download**: its connection is closed, it keeps what it downloaded and **resumes automatically** where it stopped once a connection is free. Pausing does not count against its retries.
- Background downloads never pause anything; they take free connections in arrival order.
- If everything in use is being watched, the most recent request takes over the connection (the provider could not serve both anyway).

| Env var | Default | Description |
|---|---|---|
| `PROVIDER_MAX_CONNECTIONS` | `0` | `0` uses the limit your provider reports (`max_connections` in its account info, see [Provider subscription info](#provider-subscription-info)) and applies no limit while it is unknown; a positive number forces a limit; `-1` turns arbitration off |

`/api/internal/status` lists who holds the provider connections and which downloads are paused (`provider_slots`) when a limit applies.

Not arbitrated: movies proxied directly when VOD caching is off, HLS segment requests, and the optional provider health probe; they behave as before.

---

## Local Catchup Buffering

StreamShare can buffer every active live stream to disk as it plays, giving all channels a rewind/catchup capability regardless of whether your IPTV provider supports it.

### How It Works

1. When a viewer starts watching a live channel, a `.ts` file is opened in the configured buffer directory and the stream is written to it in real time.
2. A time-to-offset index is maintained in memory so any point in the stream can be found quickly.
3. `get_live_streams` responses are patched to set `tv_archive=1` on all channels, so TiviMate (and other Xtream-compatible players) show the rewind UI everywhere.
4. When a timeshift request arrives, stream-share checks whether the channel has **native** provider catchup:
   - **Yes** → the request is proxied to the provider's own timeshift endpoint (zero change from before).
   - **No** → the request is served from the local disk buffer at the requested timestamp offset.
5. When all viewers leave, the buffer keeps recording for a configurable grace period (`CATCHUP_PAUSE_GRACE_MINUTES`) so that a TiviMate "pause" (which looks like a disconnect at the protocol level) can resume seamlessly via timeshift. A genuine channel switch is detected separately and stops recording immediately.
6. Query-style catchup templates (`/streaming/timeshift.php?username=..&password=..&stream=..&start=..&duration=..`) are served like the path-style `/timeshift/...` URLs, also under `CUSTOM_ENDPOINT`.

### Disk Usage

At 10 Mbps a 4-hour buffer is approximately **18 GB per active channel**. Only channels that are currently being watched are buffered — idle channels use no space. Files are deleted when a stream stops and cleaned up on startup.

### Configuration

| Env var | Default | Description |
|---|---|---|
| `CATCHUP_ENABLED` | `false` | Set to `true` to enable |
| `CATCHUP_DURATION_HOURS` | `4` | Hours of catchup to buffer and advertise to clients |
| `CATCHUP_PAUSE_GRACE_MINUTES` | `5` | Minutes to keep recording after the last viewer leaves (for pause/resume); channel switches bypass this |
| `TZ` | — | No longer used for catchup: timeshift start times are read as UTC (leave your player's time adjustment at +0) and converted per `CATCHUP_PROVIDER_TIMEZONE` when proxied. Set `TZ` only for other software that needs it |

When catchup is proxied to the provider, the start time is converted to the zone the provider expects: `CATCHUP_PROVIDER_TIMEZONE` (an IANA name such as `Europe/Amsterdam`) if set, else the zone the provider reports at login, else the offset of the provider's clock, else UTC. The chosen zone and its source are logged. Set it when your provider reports a wrong zone and catchup lands at the wrong hour.

---

## On-Screen Error Slates

When a provider refuses or fails to answer, players give the viewer nothing useful — the picture freezes, or the connection closes with no explanation. Instead of dropping the stream, StreamShare can play a short generated clip that says what went wrong, and keep retrying the provider behind it.

The slate shows three things: the error code, its official meaning, and a message you control.

```
              Error 456 - Connection Limit
          All provider connections are in use.
                      NL Sport 1
```

### How It Works

1. A viewer opens a live channel and the provider fails — a 403, a 404, a connection limit, a timeout, or an unreachable host.
2. The failure is classified and turned into a slate rendered with ffmpeg, then cached on disk so the same error is never rendered twice.
3. Every viewer of that channel sees the slate while the provider is retried in the background, with backoff.
4. If the provider comes back, live video resumes. If it does not come back within the retry budget, the stream stops as it did before.

Behavior:
- Applies to **live and timeshift** streams only. Movies and series are served over HTTP byte ranges, where injecting a clip would corrupt the response, so they are untouched.
- Requires `ffmpeg` and the DejaVu font, both present in the Docker image. If either is missing the feature quietly disables itself and streams drop exactly as before — so upgrading is safe and downgrading loses nothing.
- Resuming live video after a slate is a stream discontinuity. Most players re-sync on it, but behavior varies by player.

### Configuration

| Env var | Default | Description |
|---|---|---|
| `ERROR_SLATE_ENABLED` | `true` | Set to `false` to drop failed streams instead of showing a slate |
| `ERROR_SLATE_RETRY_MAX_MINUTES` | `10` | How long to keep showing the slate and retrying the provider before giving up |
| `ERROR_SLATE_MESSAGES_FILE` | — | Optional path to a JSON file customising the message shown per error code |

### Customising the messages

The built-in messages are deliberately generic. To write your own — pointing users at your support channel, say — create a JSON file and point `ERROR_SLATE_MESSAGES_FILE` at it:

```yaml
# docker-compose.yml
environment:
  ERROR_SLATE_MESSAGES_FILE: "/home/appuser/error-messages.json"
volumes:
  - ss_config:/home/appuser  # error-messages.json lives here
```

The file is a single object mapping an error key to the text for that error:

```json
{
  "403": { "message": "Your subscription does not include this channel." },
  "404": { "message": "This channel was removed by the provider." },
  "456": { "meaning": "Connection limit", "message": "All slots are in use. Ask in #support." },
  "UNREACHABLE": { "message": "The provider is down. We are on it." }
}
```

**The key** is either an HTTP status code as a string (`"403"`), or one of these for failures that never produced a response:

| Key | When it is used |
|---|---|
| `UNREACHABLE` | The provider could not be contacted at all |
| `TIMEOUT` | The provider accepted the connection but did not respond in time |
| `DNS` | The provider's hostname could not be resolved |
| `TLS` | The provider's certificate could not be verified |

**The fields** are both optional, and each falls back independently — so overriding one does not blank the other:

| Field | Purpose |
|---|---|
| `message` | Your custom text, shown under the headline. Falls back to the built-in message for that code, then to a generic one. |
| `meaning` | The official meaning shown next to the code. Usually omit it: standard HTTP codes already resolve to their proper text (`403` → `Forbidden`). Worth setting only for non-standard provider codes like `456` or `461`, which have no official meaning. |

Notes:
- Any key not in the file keeps its built-in wording, so the file only needs the codes you actually want to change.
- Unknown keys are accepted, so you can add a provider-specific code (`"499"`) without a code change.
- The file is read once at startup — restart the container after editing it.
- A missing or malformed file logs a warning and falls back to the built-in messages. Bad JSON never stops streams from being served.
- Text is sanitised before rendering, so characters that are meaningful to ffmpeg (`:`, quotes, `\`, `%`) are dropped from the picture. Keep messages plain.
- Long messages wrap to two lines and are then truncated — aim for something short enough to read at a glance from the sofa.

---

## Upgrading: non-root image & volume migration

Recent images run as a non-root user (`appuser`, UID/GID 1000) instead of root. The `ss_config` volume target moved from `/root` to `/home/appuser` (the non-root home where `.stream-share.*` config and `error-messages.json` are read from). The `ss_cache` volume target (`/cache`) is unchanged.

**Fresh installs** need no action: the image creates `/home/appuser` and `/cache` owned by `appuser`, and Docker initialises empty named volumes from the image's ownership automatically.

**Existing installations** with root-owned volumes need a one-time ownership fix. Stop the stack, then run a temporary root container to chown the volume content to UID/GID 1000:

```sh
docker compose down
# One-time: fix ownership on the existing config volume (adjust volume name if customised)
docker run --rm -v <project>_ss_config:/vol alpine:3.25 chown -R 1000:1000 /vol
# Same for the cache volume if it was previously written by the root-based image
docker run --rm -v <project>_ss_cache:/vol alpine:3.25 chown -R 1000:1000 /vol
docker compose up -d
```

Replace `<project>` with your Compose project name (default: the directory name). Only chown the volumes you actually use — do not run the app as root or blindly chown production volumes you have not identified.

---

## Container Health & Startup Ordering

The image defines a Docker `HEALTHCHECK` that reports **readiness**: the container becomes `healthy` once stream-share has finished starting up and is listening, and stays `starting`/`unhealthy` until then. This lets other services in a Compose stack wait for stream-share to be ready before they start:

```yaml
services:
  stream-share:
    image: ghcr.io/lucasduport/stream-share:latest
    # ... (the image already includes the HEALTHCHECK) ...

  some-dependent-service:
    depends_on:
      stream-share:
        condition: service_healthy   # waits until /healthz returns 200
```

Under the hood the check polls **`GET /healthz`**, which returns `200 {"status":"ready"}` after startup completes (the point where the server logs `Server is ready and listening` and begins accepting connections) and `503 {"status":"starting"}` before that. The endpoint is unauthenticated, trivial, and never contacts the IPTV provider, so it is cheap to poll and safe to gate ordering on.

This readiness check applies to **every** deployment and is independent of the VPN/provider feature below — that has its own separate endpoint (`/api/internal/health`) and never affects the container's health status. You can tune the check's cadence by overriding the `HEALTHCHECK` in your own Compose file (e.g. a shorter `interval` for faster ordering, or a longer `start_period` if first-time playlist fetching is slow).

---

## Provider Health Check

> **This feature is only relevant if you run stream-share behind a VPN.** Without a VPN there is no egress IP to rotate, so there is nothing for it to do — leave `HEALTHCHECK_ENABLED` off. It is separate from the container readiness check above and never affects the container's `healthy`/`unhealthy` status.

VPN egress IPs get blocked. If you run stream-share behind a VPN, the provider will periodically ban whatever server you're on and refuse live streams until you reconnect onto a fresh IP — sometimes after a few tries. This feature lets stream-share *detect* that state so an external service can reconnect the VPN automatically.

**stream-share only reports health. It never touches the VPN.** Reconnecting is deliberately left to a separate service, so this app has no dependency on any particular VPN — gluetun, WireGuard, OpenVPN, or anything else you choose. That separation is the whole design:

- **stream-share** probes one configured live channel and classifies the result — `healthy` (provider served video), `blocked` (the provider refused with a code that means "your IP is banned"), or `error` (outage, bad probe channel, transport failure). It's the right place to do this: it already holds the provider credentials and, when it shares the VPN's network namespace, its probe egresses through the exact IP a real viewer would use.
- **`GET /api/internal/health`** (authenticated) exposes that verdict as machine-readable JSON, forcing a fresh probe on each call.
- **Your watchdog** (a separate container, for whatever VPN you run) reads that endpoint and, only on `blocked`, reconnects the VPN onto a new server and re-checks in a loop. A complete example — using gluetun's control API but adaptable to any VPN — is in [`examples/vpn-watchdog/`](examples/vpn-watchdog/).

Which upstream code counts as "blocked" is configurable via `HEALTHCHECK_BLOCKED_CODES`. Many Xtream providers use **HTTP 456**, which is the default, but that code is outside the HTTP standard and providers may use others — so it is not hardcoded.

### How it works

1. On a schedule (`HEALTHCHECK_TIMES`, e.g. `04:00,16:00` in the container's `TZ`) and once at startup, stream-share dials the probe channel with the same headers a real player uses and records the verdict. It reuses the provider-error classification from the error-slate feature, so a block code is surfaced as `blocked` even though a live viewer would normally see a slate instead.
2. `GET /api/internal/health` (authenticated) **forces** a fresh probe and returns the verdict. A watchdog calls this right after reconnecting the VPN, to test whether the new IP is accepted. It's rate-limited by `HEALTHCHECK_MIN_INTERVAL_SECONDS` so it can't be used to hammer the provider. The HTTP status mirrors the verdict — `200` when healthy, `503` when blocked, errored, or stale — but a consumer should read the `status` field from the body rather than rely on the status code (a `503` here is the verdict, not a transport failure).

Probing is intentionally sparing — twice a day plus a handful of checks during an actual reconnect — because aggressive probing is exactly what gets an IP blocked faster.

The `/api/internal/health` JSON body looks like:

```json
{ "status": "blocked", "code": "456", "detail": "provider returned 456: egress IP is blocked",
  "checked_at": "2026-08-03T04:00:07Z", "age_seconds": 12, "stale": false }
```

`status` is one of `healthy`, `blocked`, `error`, `unknown` (no probe yet), or `disabled`.

### Configuration

| Env var | Default | Description |
|---|---|---|
| `HEALTHCHECK_ENABLED` | `false` | Turn the provider health probe on (only useful behind a VPN) |
| `HEALTHCHECK_STREAM_ID` | — | Live channel id to probe, as it appears in a stream URL (e.g. `12345` or `12345.ts`). Pick a stable, always-on channel |
| `HEALTHCHECK_BLOCKED_CODES` | `456` | Comma-separated upstream status code(s) that mean "IP blocked" (reported as `blocked` vs generic `error`). `456` is common but non-standard, so it's configurable |
| `HEALTHCHECK_TIMES` | — | Comma-separated local `HH:MM` times to self-probe, e.g. `04:00,16:00`. Empty = probe only at startup and on demand, leaving all scheduling to the watchdog |
| `HEALTHCHECK_TIMEOUT_SECONDS` | `15` | Per-probe timeout |
| `HEALTHCHECK_MIN_INTERVAL_SECONDS` | `60` | Minimum spacing between real probes; caps how often the force-probe endpoint hits the provider |
| `HEALTHCHECK_STALE_MINUTES` | `0` | If > 0, `/api/internal/health` reports `stale` (HTTP `503`) when the last probe is older than this (catches a stalled probe loop) |

Note: this provider feature is **separate** from the container's Docker `HEALTHCHECK`, which reports readiness via `/healthz` (see [Container Health & Startup Ordering](#container-health--startup-ordering)). Enabling or disabling `HEALTHCHECK_ENABLED` never changes whether the container is reported `healthy`.

### Closing the loop (external watchdog)

See [`examples/vpn-watchdog/`](examples/vpn-watchdog/) for a ready-to-adapt script and compose snippet. It targets gluetun as a concrete example, but the pattern works for any VPN with a controllable reconnect — swap out the reconnect call. The recommended topology runs stream-share with `network_mode: "service:<vpn>"` so its provider traffic egresses through the VPN, and runs the watchdog in the same namespace so it can reach the VPN's control server on `http://localhost:8000`. The watchdog reads `/api/internal/health`, and on `blocked` reconnects the VPN onto a new server — for gluetun: stop, confirm stopped, start, confirm running (supporting both API-key and Basic-Auth control servers) — then re-runs the health check, repeating until the provider accepts the new IP or an attempt budget is exhausted. stream-share and the VPN never reference each other — the watchdog is the only piece that knows about both.

---

## Database Support

PostgreSQL is required for state persistence. Configure with:
- `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD`

`DB_PASSWORD` has **no default**: set it in the environment or in a `.env` file next to `docker-compose.yml` — the compose file fails fast with a clear error while it is unset, and feeds the same value to PostgreSQL's `POSTGRES_PASSWORD`. If you previously relied on the old hardcoded default, pick a strong password now; on an *existing* database volume, changing `POSTGRES_PASSWORD` does not re-key the already-initialized role, so either keep using the old value as `DB_PASSWORD` or run `ALTER USER iptvproxy WITH PASSWORD '...';` once inside the database.

---

## Edge Hardening (Cloudflare & HTTPS)

- **Restrict the origin to the edge's IPs.** Only Cloudflare should be able to reach your server: firewall the origin port to [Cloudflare's IP ranges](https://www.cloudflare.com/ips/) (or your proxy's addresses) so clients cannot bypass the edge and hit the origin directly.
- **Rate-limit at the edge, carefully.** Rate-limit login/API paths, but exclude — or generously threshold — the stream paths (`/live/`, `/movie/`, `/series/`, player API): IPTV players hold long-lived connections and re-request segments constantly, so aggressive limits (and bot-fight modes, which flag non-browser clients) break legitimate playback. Verify against your player base before enabling.
- **Enable HSTS gradually.** Once HTTPS works end-to-end, enable HSTS at the edge (Cloudflare: *SSL/TLS → Edge Certificates → HSTS*) starting with a short `max-age` (e.g. 300). Raise it over days or weeks (86400, then 31536000), add `includeSubDomains` only when every subdomain is HTTPS-ready, and treat preload submission as the last step: HSTS is effectively irreversible for the whole `max-age`, and a mistake locks users out.

---

## Powered By

- [go-ldap/ldap](https://github.com/go-ldap/ldap) - LDAP authentication
- [spf13/cobra](https://github.com/spf13/cobra) - Command-line interface
- [bwmarrin/discordgo](https://github.com/bwmarrin/discordgo) - Discord bot integration
- [tellytv/go.xtream-codes](https://github.com/tellytv/go.xtream-codes) - Xtream Codes client
- [gin-gonic/gin](https://github.com/gin-gonic/gin) - Web framework

---

## Support

If you find StreamShare useful, consider supporting its development:

[![paypal](https://www.paypalobjects.com/en_US/i/btn/btn_donateCC_LG.gif)](https://www.paypal.me/lucasdup135)

