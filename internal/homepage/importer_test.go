package homepage

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const homepageServices = `
- Media:
    - Jellyfin:
        href: http://nas.lan:8096/
        icon: jellyfin.png
        description: Films
        container: jellyfin
        siteMonitor: http://nas.lan:8096/health
        widgets:
          - type: jellyfin
            url: http://nas.lan:8096
            key: jf-SECRETVALUE-1
            enableBlocks: true
          - type: tautulli
            url: http://nas.lan:8181
            key: jf-SECRETVALUE-2
    - Downloads:
        - Sonarr:
            href: https://sonarr.lan
            icon: mdi-television
            widget:
              type: sonarr
              url: http://10.0.0.5:8989
              key: "{{HOMEPAGE_VAR_SONARR_KEY}}"
        - Deep:
            - Hidden one:
                href: http://10.0.0.6/
- Tools:
    - Argus:
        href: http://argus.lan/
        server: far
        container: argus
        widget:
          type: customapi
          url: http://argus.lan/api/v1/summary?token=jf-SECRETVALUE-3&full=1
          headers:
            X-Api-Key: jf-SECRETVALUE-4
          mappings:
            - field: {status: deployed}
              label: Version
              format: text
            - field: data.items.0.count
              label: Items
              format: number
            - field:
                disk: used
              label: Disk
              format: bytes
    - From a variable:
        href: "{{HOMEPAGE_VAR_X}}"
    - No address:
        description: nothing
    - Script:
        href: javascript:alert(1)
    - Unknown widget:
        href: http://10.0.0.7/
        widget: {type: strelaysrv, url: "http://10.0.0.7:22070"}
        proxmoxNode: pve
`

const homepageSettings = `
title: Home
target: _self
background: https://images.example/x.jpg
layout:
  Tools: {tab: Work, initiallyCollapsed: true}
  Media: {tab: Fun, style: row, columns: 4}
`

func find(t *testing.T, p *importPlan, name string) *importItem {
	t.Helper()
	for _, it := range p.Items {
		if it.Name == name {
			return it
		}
	}
	t.Fatalf("%s is not in the plan", name)
	return nil
}

func hasNote(p *importPlan, where, what, name string) bool {
	return slices.Contains(p.Notes, importNote{where, what, name})
}

func TestImportHomepage(t *testing.T) {
	p, err := readFiles([]importFile{
		{"services.yaml", homepageServices}, {"settings.yaml", homepageSettings},
		{"bookmarks.yaml", "- Dev:\n    - GitHub:\n        - abbr: GH\n          href: https://github.com/\n"},
		{"widgets.yaml", "- datetime: {text_size: xl}\n- search: {provider: duckduckgo}\n- openmeteo: {label: Amman, latitude: 31.95, longitude: 35.93, units: metric}\n- resources: {cpu: true}\n"},
		{"docker.yaml", "far: {host: 10.0.0.9, port: 2375}\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.Source != "homepage" || len(p.Items) != 6 {
		b, _ := json.MarshalIndent(p, "", " ")
		t.Fatalf("%s", b)
	}
	jf := find(t, p, "Jellyfin")
	if jf.Card == nil || jf.Card.App != "jellyfin" || jf.keys["key"] != "jf-SECRETVALUE-1" || !slices.Equal(jf.KeyNames, []string{"key"}) ||
		jf.IconName != "jellyfin" || jf.Container != "jellyfin" || jf.CheckPath != "/health" || jf.Group != "Media" || !jf.SameTab || jf.Card.URL != "" {
		t.Errorf("%+v %+v", jf, jf.Card)
	}
	so := find(t, p, "Sonarr")
	if so.Card == nil || so.Card.URL != "http://10.0.0.5:8989" || len(so.keys) != 0 || so.Group != "Downloads" {
		t.Errorf("%+v %+v", so, so.Card)
	}
	if h := find(t, p, "Hidden one"); h.Group != "Downloads" {
		t.Errorf("%+v", h)
	}
	ar := find(t, p, "Argus")
	if ar.Card == nil || ar.Card.App != cardCustom || ar.Card.Path != "/api/v1/summary?full=1" || ar.keys["X-Api-Key"] != "jf-SECRETVALUE-4" || ar.Container != "" ||
		len(ar.Card.Fields) != 2 || ar.Card.Fields[0].Path != "data.items[0].count" || ar.Card.Fields[1].Path != "disk.used" {
		t.Errorf("%+v %+v", ar, ar.Card)
	}
	if p.Look.Search != "https://duckduckgo.com/?q=%s" || !p.Look.Clock || p.Look.Weather == nil || p.Look.Weather.Name != "Amman" {
		t.Errorf("look: %+v", p.Look)
	}
	groups := map[string]string{}
	for _, g := range p.Layout.Groups {
		groups[g.Name] = g.Page + "/" + g.Parent + fmt.Sprint(g.Collapsed)
	}
	if groups["Media"] != "Fun/false" || groups["Downloads"] != "Fun/Mediafalse" || groups["Tools"] != "Work/true" || groups["Dev"] != "Main/false" {
		t.Errorf("groups: %v, pages %v", groups, p.Layout.Pages)
	}
	for _, n := range []importNote{
		{"Jellyfin", noteExtra, "tautulli"}, {"Sonarr", noteKeyEnv, "HOMEPAGE_VAR_SONARR_KEY"}, {"Sonarr", noteIcon, "mdi-television"},
		{"Deep", noteDeep, "Downloads"}, {"Argus", noteRemote, "far"}, {"Argus", noteField, "Version"}, {"Argus", noteLinkKey, ""},
		{"From a variable", noteEnvURL, "HOMEPAGE_VAR_X"}, {"No address", noteNoURL, ""}, {"Script", noteBadURL, ""},
		{"Unknown widget", noteWidget, "strelaysrv"}, {"Unknown widget", noteOption, "proxmoxNode"},
		{"settings.yaml", noteOption, "background"}, {"widgets.yaml", noteWidget, "resources"},
	} {
		if !hasNote(p, n.Where, n.What, n.Name) {
			t.Errorf("not named: %v", n)
		}
	}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "SECRETVALUE") {
		t.Errorf("a key is in the preview: %s", b)
	}
	if t.Failed() {
		t.Logf("%+v", p.Notes)
	}
}

func TestImportDashy(t *testing.T) {
	p, err := readFiles([]importFile{{"conf.yml", `
pageInfo: {title: Home, navLinks: [{title: Docs, path: https://dashy.to/docs}]}
appConfig:
  statusCheck: true
  defaultOpeningMethod: sametab
  webSearch: {searchEngine: google, searchBangs: {x: y}}
  auth: {users: [{user: a, hash: DASHYSECRET}]}
pages: [{name: Second, path: second.yml}]
sections:
  - name: Lab
    displayData: {collapsed: true}
    widgets: [{type: pi-hole-stats, options: {hostname: 'http://10.0.0.2', apiKey: DASHYSECRET}}]
    items:
      - {title: Router, url: 'http://192.168.1.1/', icon: hl-openwrt, tags: [net, box], hotkey: 3, statusCheckUrl: 'http://192.168.1.1/up'}
      - {title: Shop, url: 'https://shop.example/?api_key=DASHYSECRET', target: modal, statusCheck: false, statusCheckHeaders: {A: DASHYSECRET}}
      - title: More
        subItems:
          - {title: Inside, url: 'http://10.0.0.3/'}
`}})
	if err != nil {
		t.Fatal(err)
	}
	r := find(t, p, "Router")
	if p.Source != "dashy" || r.IconName != "openwrt" || r.Pin != 3 || r.CheckPath != "/up" || !slices.Equal(r.Tags, []string{"net", "box"}) || !r.SameTab || r.NoCheck {
		t.Errorf("%+v", r)
	}
	if s := find(t, p, "Shop"); !s.NoCheck || s.URL != "https://shop.example/" {
		t.Errorf("%+v", s)
	}
	if in := find(t, p, "Inside"); in.Group != "More" {
		t.Errorf("%+v", in)
	}
	find(t, p, "Docs")
	for _, n := range []importNote{{"Lab", noteWidget, "pi-hole-stats"}, {"Second", noteFile, "second.yml"}, {"appConfig", noteOption, "auth"},
		{"Shop", noteOption, "target: modal"}, {"Shop", noteOption, "statusCheckHeaders"}, {"Shop", noteLinkKey, ""}, {"webSearch", noteOption, "searchBangs"}} {
		if !hasNote(p, n.Where, n.What, n.Name) {
			t.Errorf("not named: %v in %v", n, p.Notes)
		}
	}
	if b, _ := json.Marshal(p); strings.Contains(string(b), "DASHYSECRET") {
		t.Errorf("a key is in the preview: %s", b)
	}
}

func TestImportHomer(t *testing.T) {
	p, err := readFiles([]importFile{{"config.yml", `
title: Demo
links: [{name: Wiki, url: 'https://www.wikipedia.org/'}, {name: Two, url: '#page2'}]
services:
  - name: Apps
    items:
      - {name: Pi-hole, logo: assets/tools/pi-hole.png, url: 'http://10.0.0.2/admin', type: PiHole, apikey: HOMERSECRET, tag: dns}
      - {name: Fancy, url: 'http://10.0.0.4/', type: SpeedtestTracker, headers: {A: HOMERSECRET}}
`}})
	if err != nil {
		t.Fatal(err)
	}
	h := find(t, p, "Pi-hole")
	if p.Source != "homer" || h.Card == nil || h.Card.App != "pihole" || h.keys["password"] != "HOMERSECRET" || h.IconName != "pi-hole" {
		t.Errorf("%+v %+v", h, h.Card)
	}
	if !hasNote(p, "Fancy", noteWidget, "SpeedtestTracker") || !hasNote(p, "Two", noteFile, "#page2") || !hasNote(p, "Fancy", noteOption, "headers") {
		t.Errorf("%v", p.Notes)
	}
	if b, _ := json.Marshal(p); strings.Contains(string(b), "HOMERSECRET") {
		t.Errorf("a key is in the preview: %s", b)
	}
}

func TestImportHeimdall(t *testing.T) {
	p, err := readFiles([]importFile{{"HeimdallExport.json", `[
		{"title":"Plex","url":"http://10.0.0.5:32400","description":"{\"enabled\":true,\"apikey\":\"HEIMSECRET\"}","appdescription":"Films","tags":["Media","tv"]},
		{"title":"Plain","url":"http://10.0.0.6","description":"Hello","tags":[]}]`}})
	if err != nil {
		t.Fatal(err)
	}
	x := find(t, p, "Plex")
	if p.Source != "heimdall" || x.Group != "Media" || x.Description != "Films" || !slices.Equal(x.Tags, []string{"tv"}) || !hasNote(p, "Plex", noteWidget, "enhanced") {
		t.Errorf("%+v %v", x, p.Notes)
	}
	if b, _ := json.Marshal(p); strings.Contains(string(b), "HEIMSECRET") {
		t.Errorf("a key is in the preview: %s", b)
	}
}

func TestImportBookmarks(t *testing.T) {
	p, err := readFiles([]importFile{{"bookmarks.html", `<!DOCTYPE NETSCAPE-Bookmark-file-1>
<TITLE>Bookmarks</TITLE><H1>Bookmarks</H1>
<DL><p>
  <DT><H3 PERSONAL_TOOLBAR_FOLDER="true">Bookmarks bar</H3>
  <DL><p>
    <DT><A HREF="https://a.example/?q=1&amp;token=BMSECRET" ICON="data:image/png;base64,AAAA">A &amp; <b>B</b></A>
    <DT><H3>Work</H3>
    <DL><p>
      <DT><A HREF="https://w.example/">W</A>
      <DT><H3>Old</H3>
      <DL><p>
        <DT><H3>Older</H3>
        <DL><p><DT><A HREF="https://o.example/">O</A></DL><p>
      </DL><p>
    </DL><p>
    <DT><A HREF="javascript:alert(1)">Bookmarklet</A>
  </DL><p>
</DL><p>`}})
	if err != nil {
		t.Fatal(err)
	}
	a := find(t, p, "A & B")
	if p.Source != "bookmarks" || a.URL != "https://a.example/?q=1" || a.Group != "" || !a.Bookmark {
		t.Errorf("%+v", a)
	}
	if o := find(t, p, "O"); o.Group != "Old" {
		t.Errorf("%+v", o)
	}
	if !hasNote(p, "Bookmarklet", noteBadURL, "") || !hasNote(p, "Work / Old / Older", noteDeep, "Old") {
		t.Errorf("%v", p.Notes)
	}
}

func TestYAMLLimits(t *testing.T) {
	bomb := "a0: &a0 [x, x, x, x, x, x, x, x, x]\n"
	for i := 1; i < 12; i++ {
		bomb += fmt.Sprintf("a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 9), ", "))
	}
	for name, s := range map[string]string{
		"bomb":     bomb,
		"nested":   strings.Repeat("[", 100000),
		"deep":     strings.Repeat("- ", 60) + "x",
		"itself":   "a: &a [*a]",
		"too many": "[" + strings.Repeat("1,", 60000) + "1]",
		"merges":   "a: &a {b: 1}\nc: {" + strings.Repeat("<<: *a, ", 300) + "}",
	} {
		if _, err := readFiles([]importFile{{"services.yaml", s}}); err == nil {
			t.Errorf("%s was read", name)
		}
	}
	_, err := readFiles([]importFile{{"services.yaml", "- a:\n   - key: PLAINSECRET\n  bad: [PLAINSECRET"}})
	if err == nil || strings.Contains(err.Error(), "PLAINSECRET") {
		t.Errorf("%v", err)
	}
	if _, err := readFiles([]importFile{{"x.yaml", "a: 1"}}); err == nil {
		t.Error("a file nobody knows was read")
	}
}

func FuzzImport(f *testing.F) {
	f.Add("services.yaml", homepageServices)
	f.Add("settings.yaml", homepageSettings)
	f.Add("conf.yml", "sections: [{name: a, items: [{title: b, url: 'http://c/'}]}]")
	f.Add("config.yml", "services: [{name: a, items: [{name: b, url: 'http://c/', type: PiHole, apikey: x}]}]")
	f.Add("x.json", `[{"title":"a","url":"http://b","tags":["c"]}]`)
	f.Add("b.html", `<!DOCTYPE NETSCAPE-Bookmark-file-1><DL><DT><H3>a</H3><DL><DT><A HREF="http://b/">c</A></DL></DL>`)
	f.Fuzz(func(t *testing.T, name, text string) {
		p, err := readFiles([]importFile{{name, text}})
		if err != nil {
			return
		}
		groups := map[string]bool{"": true}
		for _, g := range p.Layout.Groups {
			if g.Name == "" || groups[g.Name] {
				t.Fatalf("group %q twice or empty", g.Name)
			}
			groups[g.Name] = true
		}
		for _, it := range p.Items {
			if ValidLink(it.URL) != nil || it.Name == "" || !groups[it.Group] || CleanLink(it.URL) != it.URL {
				t.Fatalf("%+v", it)
			}
			if it.Card != nil {
				b, _ := json.Marshal(it.Card)
				if _, err := ParseCard(b); err != nil {
					t.Fatalf("card %s: %v", b, err)
				}
			}
		}
	})
}
