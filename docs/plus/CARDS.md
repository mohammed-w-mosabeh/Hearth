# Live cards

35 apps have a card. 22 were read from the real app on 2026-12-23, with
`test/cards/run.sh`: it starts the app in a container by exact version and
digest, sets it up as its user would, reads the card with Hearth's own engine,
and checks that a wrong key is refused. The others follow the app's own
documentation or source ([`app-cards.md`](../research/plus/app-cards.md)) and
are tested against a recorded answer; the page says so in the card's settings.

| App | State | Why not the real app |
|---|---|---|
| AdGuard Home | tested against the real app: `adguard/adguardhome:v0.107.80` |  |
| Audiobookshelf | tested against the real app: `advplyr/audiobookshelf:3.0.1` |  |
| Caddy | tested against the real app: `caddy:2.11.9-alpine` |  |
| Forgejo | from documentation and a recorded answer only | Its image is on codeberg.org, which the build machine may not reach. Same API as Gitea, which was tested. |
| FreshRSS | tested against the real app: `freshrss/freshrss:1.31.0-alpine` |  |
| Gitea | tested against the real app: `gitea/gitea:28.5.0` |  |
| Gotify | tested against the real app: `gotify/server:3.2.0` |  |
| Grafana | tested against the real app: `grafana/grafana:13.4.1` |  |
| Home Assistant | from documentation and a recorded answer only | Large image, and a key can only be made in its page. The disk of the build machine had no room for it. |
| Immich | from documentation and a recorded answer only | Needs four containers and several GB. |
| Jellyfin | tested against the real app: `jellyfin/jellyfin:10.11.11` |  |
| Karakeep | from documentation and a recorded answer only | Needs three containers. |
| Linkwarden | from documentation and a recorded answer only | Needs a database and a built site of over 1 GB. |
| Navidrome | tested against the real app: `deluan/navidrome:0.66.0` |  |
| Netdata | from documentation and a recorded answer only | Reads the machine it runs on; not started on the build machine. |
| Nextcloud | from documentation and a recorded answer only | Its counters need an installed instance of over 1 GB. |
| Nginx Proxy Manager | from documentation and a recorded answer only | Large image; the disk of the build machine had no room for it. |
| ntfy | tested against the real app: `binwiederhier/ntfy:v2.39.0` |  |
| Paperless-ngx | from documentation and a recorded answer only | Needs three containers and over 1 GB. |
| Pi-hole | tested against the real app: `pihole/pihole:2026.12.0` |  |
| Plex | from documentation and a recorded answer only | Needs a Plex account to claim the server. |
| Portainer | tested against the real app: `portainer/portainer-ce:2.45.6-alpine` |  |
| Postiz | from documentation and a recorded answer only | Needs four containers and accounts with outside services. |
| Prometheus | tested against the real app: `prom/prometheus:v3.17.0` |  |
| Prowlarr | tested against the real app: `linuxserver/prowlarr:3.2.1` |  |
| Proxmox VE | from documentation and a recorded answer only | Is an operating system, not a container. |
| qBittorrent | tested against the real app: `qbittorrentofficial/qbittorrent-nox:5.3.1-1` |  |
| Radarr | tested against the real app: `linuxserver/radarr:7.0.3` |  |
| Seerr | tested against the real app: `seerr/seerr:v3.5.2` |  |
| Sonarr | tested against the real app: `linuxserver/sonarr:4.0.20` |  |
| Syncthing | tested against the real app: `syncthing/syncthing:2.2.0` |  |
| Traefik | tested against the real app: `traefik:v3.8.3` |  |
| Transmission | tested against the real app: `linuxserver/transmission:4.1.5-r0-ls377` |  |
| TrueNAS | from documentation and a recorded answer only | Is an operating system, not a container. |
| Uptime Kuma | tested against the real app: `louislam/uptime-kuma:2.5.13-slim` |  |

Notes on the real runs:

- Most apps were empty, so many numbers were 0. What the runs prove is the
  sign-in, the paths and that every field exists.
- Seerr's key acts as its first user, who comes from a media server. The run
  writes that user into Seerr's database by hand.
- Uptime Kuma has no JSON for its keys, so the card reads a published status
  page.
- Transmission answers only POST. Its card sends one fixed request that reads
  statistics.
- qBittorrent refuses a request whose port differs from its own, for example
  behind a changed published port. The card then says that the key was refused.
- Apps without a usable API get the state only, and the page says so.
