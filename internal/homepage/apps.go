package homepage

import "strings"

// app is a self-hosted program the Launcher knows by its page's title.
type app struct {
	key   string
	name  string
	icon  string   // of the built-in set
	match []string // lower case parts of a title; the name itself always counts
}

var apps = []app{
	{"adguard", "AdGuard Home", "shield", nil},
	{"audiobookshelf", "Audiobookshelf", "book", nil},
	{"caddy", "Caddy", "server", nil},
	{"calibre", "Calibre-Web", "book", nil},
	{"cockpit", "Cockpit", "server", nil},
	{"forgejo", "Forgejo", "code", nil},
	{"freshrss", "FreshRSS", "book", nil},
	{"gitea", "Gitea", "code", nil},
	{"gitlab", "GitLab", "code", nil},
	{"gotify", "Gotify", "chat", nil},
	{"grafana", "Grafana", "chart", nil},
	{"homeassistant", "Home Assistant", "home", nil},
	{"immich", "Immich", "photo", nil},
	{"jellyfin", "Jellyfin", "film", nil},
	{"karakeep", "Karakeep", "link", []string{"hoarder"}},
	{"linkwarden", "Linkwarden", "link", nil},
	{"navidrome", "Navidrome", "music", nil},
	{"netdata", "Netdata", "chart", nil},
	{"nextcloud", "Nextcloud", "cloud", nil},
	{"npm", "Nginx Proxy Manager", "server", nil},
	{"ntfy", "ntfy", "chat", nil},
	{"paperless", "Paperless-ngx", "book", []string{"paperless"}},
	{"pihole", "Pi-hole", "shield", nil},
	{"plex", "Plex", "film", nil},
	{"portainer", "Portainer", "box", nil},
	{"postiz", "Postiz", "chat", nil},
	{"prometheus", "Prometheus", "chart", nil},
	{"prowlarr", "Prowlarr", "download", nil},
	{"proxmox", "Proxmox VE", "server", []string{"proxmox"}},
	{"qbittorrent", "qBittorrent", "download", nil},
	{"radarr", "Radarr", "film", nil},
	{"seerr", "Seerr", "film", []string{"overseerr", "jellyseerr"}},
	{"sonarr", "Sonarr", "film", nil},
	{"syncthing", "Syncthing", "cloud", nil},
	{"traefik", "Traefik", "server", nil},
	{"transmission", "Transmission", "download", nil},
	{"truenas", "TrueNAS", "server", nil},
	{"uptimekuma", "Uptime Kuma", "chart", nil},
	{"vaultwarden", "Vaultwarden", "shield", nil},
}

// appOf finds the program a title names as a word of its own, or nil. The
// longest match wins, so "Nginx Proxy Manager" is not taken for less.
func appOf(title string) *app {
	low := " " + strings.Map(func(r rune) rune {
		if strings.ContainsRune("|–—·:,()[]", r) {
			return ' '
		}
		return r
	}, strings.ToLower(title)) + " "
	var best *app
	size := 0
	for i := range apps {
		for _, m := range append([]string{strings.ToLower(apps[i].name)}, apps[i].match...) {
			if len(m) > size && strings.Contains(low, " "+m+" ") {
				best, size = &apps[i], len(m)
			}
		}
	}
	return best
}
