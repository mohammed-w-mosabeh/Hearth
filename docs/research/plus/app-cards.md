# Live cards: which API

Checked 2026-12-23 in each project's own repository. "Confirmed" means path, sign-in and field names were seen there. The rest is checked when the card is written (R4); a card whose endpoint cannot be confirmed is not built, and the page then says "status only".

| App | GET | Sign-in | Fields | State |
|---|---|---|---|---|
| Immich | `/api/server/statistics` | `x-api-key`, permission `server.statistics` | photos, videos, usage | Confirmed (OpenAPI file) |
| Jellyfin | `/Items/Counts`, `/Sessions` | API key | | Path confirmed (source) |
| Plex | | | | Open |
| Nextcloud | `/ocs/v2.php/apps/serverinfo/api/v1/info?format=json` | token | nextcloud.storage.num_files, activeUsers.last5minutes | Path and fields confirmed (README) |
| Pi-hole 6 | `/api/stats/summary` | session from a POST | | Path confirmed (API description) |
| AdGuard Home | `/control/stats` | Basic | num_dns_queries, num_blocked_filtering, avg_processing_time | Confirmed (OpenAPI file) |
| Portainer | | `X-API-KEY` | | Header confirmed |
| Uptime Kuma | `/metrics` | Basic with the key as password | Prometheus text, not JSON | Status only |
| Netdata | `/api/v1/info` | none by default | | Path confirmed (OpenAPI file) |
| Grafana | | | | Open |
| Prometheus | `/api/v1/query?query=…` | none by default | data.result | Confirmed (docs) |
| FreshRSS | `/api/greader.php/reader/api/0/unread-count?output=json` | `GoogleLogin auth=` | | Confirmed (docs) |
| Karakeep | `/api/v1/users/me/stats` | Bearer | numBookmarks, numFavorites, numTags | Confirmed (OpenAPI file) |
| Linkwarden | | | | Open |
| Postiz | `/public/v1/integrations` | `Authorization: KEY` | size of the list | Confirmed (docs); has an hourly limit |
| Paperless-ngx | | `Authorization: Token …` | | Header confirmed (docs) |
| Gitea, Forgejo | `/api/v1/notifications/new`, `/api/v1/repos/search` | `Authorization: token …` | | Paths confirmed for Gitea |
| Home Assistant | `/api/states` | Bearer | size of the list | Confirmed (docs) |
| Syncthing | `/rest/db/completion` | API key | completion | Confirmed (docs) |
| qBittorrent | `/api/v2/transfer/info` | POST to sign in | dl_info_speed, up_info_speed, connection_status | Confirmed (source) |
| Transmission | none: every request is a POST | Basic | active_torrent_count, download_speed | Confirmed (docs); needs the built-in exception |
| Sonarr, Radarr | `/api/v3/queue/status`, `/api/v3/wanted/missing`, `/api/v3/health` | `X-Api-Key` | totalCount, totalRecords, size | Confirmed (OpenAPI files) |
| Prowlarr | `/api/v1/indexer`, `/api/v1/health` | `X-Api-Key` | size | Confirmed (OpenAPI file) |
| Seerr | `/api/v1/request/count` | `X-Api-Key` | pending, approved, processing, available | Confirmed (OpenAPI file) |
| ntfy | | | | Open |
| Gotify | `/message`, `/application`, `/health` | `X-Gotify-Key` | paging.size, size | Confirmed (OpenAPI file) |
| Traefik | `/api/overview` | none by default | | Path confirmed (docs) |
| Caddy, Proxmox, TrueNAS, Navidrome | | | | Open |
| Nginx Proxy Manager | `/api/nginx/proxy-hosts` | POST to sign in | size | Path confirmed (OpenAPI file) |
| Audiobookshelf | `/api/libraries` | Bearer | size | Path confirmed (OpenAPI file) |
| Weather | `https://api.open-meteo.com/v1/forecast` | none, for non-commercial use; data under CC BY 4.0, so the card names the source | | Confirmed (README) |

## The icon collection

[Dashboard Icons](https://github.com/homarr-labs/dashboard-icons): Apache 2.0, more than 3,400 icons as SVG, PNG and WEBP. selfh.st/icons is CC BY 4.0 and would need attribution at every icon; Simple Icons has only single-colour marks, with licences that differ per icon. In all three the logos stay the trademarks of their owners.

Decision: Hearth ships none of these files. Its built-in set are its own simple drawings. When the user searches for an icon, hearthd fetches that one file from Dashboard Icons and keeps it, and the page says that logos belong to their owners.
