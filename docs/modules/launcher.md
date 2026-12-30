# Launcher: everything you host, one click away

[العربية](launcher.ar.md)

The Launcher holds the addresses of your self-hosted apps, says whether each
one answers, and tells you why when it does not. Here a *service* is such an
address, not a systemd unit; those are on the page **Services**.

![Launcher](../design/plus/launcher.dark.ltr.jpg)

Open it from the sidebar or from Ctrl+K. Your favourites are also a row on Home.

## Add the first one

1. Open **Settings**, **Launcher**, or press **Add service** on the page.
2. Type an address, such as `192.168.1.20:3000` or `nas.local`.
3. Hearth asks that one address once and fills in http or https, a name, an
   icon and a type. Change what you like and press **Save**.

Other ways in:

- **Found on this machine**: containers with published ports, apps made in
  Hearth and other local pages. Only what you tick is added. Labels of
  Homepage, Homarr and Glance on a container are read as suggestions, and
  `hearth.*` with the same fields.
- **What runs on this address?** tries about 60 usual ports on one host that
  you typed. Only on private and Tailscale addresses, and only when you ask.
- **Import** from Homepage, Dashy, Homer, Heimdall or a browser's bookmarks
  file. The preview names what has no equal here. Keys go to a file of your own
  and are shown hidden.

A **host** is a machine with its addresses. When an address changes, change it
once there and every service on it follows. A service can have several
addresses (home, Tailscale, public). The tile opens the first that answered.

## Open

- A tile is a plain link: click, middle-click and the keyboard work as always.
- The cursor stands in the filter box when the page opens. Small typos are
  forgiven, and Arabic letter forms count as equal. Enter opens the first match.
- Esc leaves the box. Then the digits 1 to 9 open what you pinned to them.
- `http://127.0.0.1:7380/go/NAME` in the address bar and `hearth open NAME` in a
  terminal do the same. Use your own port if you changed it.

## Is it up, and if not, why?

Every state has a shape and a word: up, slow, asks for login, certificate
problem, down, host offline, container stopped, paused, not checked. Services are
checked only while a page shows them. Turn on an alert for a service to have it
checked every 5 minutes with every page closed.

**Why?** goes through the reasons in order: network, name, host, container,
port, firewall, certificate, the app's own answer. It stops at the first that
holds, shows what it saw and offers one thing to do. It also says how many other
services on the same machine answer, and copies all of it as text.

A certificate that the app made itself is accepted for checks only by
remembering its fingerprint. If it changes later, that is an alert.

## Numbers on a tile

More than 30 apps can show up to four numbers. Each says how to make a key that
can only read. [`CARDS.md`](../plus/CARDS.md) tells which were tried with the
real app. **Custom card** does the same for any other app: give an address and
click the numbers in its real answer.

A key goes only to the address it was saved for. When you change the address,
Hearth asks before it sends the key there. Keys leave in no export.

## Arrange

**Arrange** turns on dragging. The arrow keys do the same, and Cancel puts
everything back. There are groups, groups within groups, pages as tabs, three
sizes, colours, a background picture and a **demo view** that hides names for a
screenshot.

**Take it with you** makes a file for Hearth, one for a browser's bookmarks, or
a page for your phone with names, links and icons and no keys. Hearth itself
can be opened only on the machine it runs on.

## What it leaves out, on purpose

Apps inside a frame, users and single sign-on, Kubernetes and other machines'
Docker, news and video cards, other people's scripts, and storing passwords to
sign you in.
