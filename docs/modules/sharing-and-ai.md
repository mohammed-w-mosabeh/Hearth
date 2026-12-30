# Shared folders, Tailscale and AI clients

[العربية](sharing-and-ai.ar.md)

## Shared folders

The page **Shared folders** shares a folder of yours with other devices at home,
through Samba.

![Shared folders](../design/plus/shares.dark.ltr.jpg)

1. The page leads through what is missing, one step at a time: install Samba, join
   the group `sambashare`, log in again, set a password for Samba.
2. Choose a folder, a name, and whether others may change files.
3. You get the address for Windows, macOS, Linux and Android, a QR code, and a test
   that really connects with the password and checks that nobody gets in without.

Guests never get in. Your whole home, hidden folders, folders of the system and
folders with keys in them are refused, and the page names the file that is the
reason. Hearth checks this when you share, not afterwards: do not put keys into a
shared folder later. Opening the firewall is a question of its own and only for
the local network.

Shares in `smb.conf` are shown and never changed.

## Tailscale

The page **Tailscale** only looks: your devices, direct or through a relay, the exit
node, when the sign-in ends (with an alert 7 days before), and what this computer
publishes. Something that is open to the whole internet (funnel) is red here, in
**Security** and on Home. For every change the page gives you the command to copy.

Names of other people's devices are hidden until you ask.

## AI clients

An AI program on this computer can read what Hearth knows, for questions such as
"Why is my machine slow?" or "What changed since yesterday?". It can change nothing:
there is no tool for it.

![AI clients](../design/plus/ai.dark.ltr.jpg)

1. Open **AI clients** and switch it on. It is off at first.
2. Add a client: a name, which groups of things it may read, and for how long.
3. Copy the text for your program to the place the page names. Hearth writes in no
   other program's files. Press **Test connection**.

There is a text for Claude Code, Claude Desktop, Codex, Gemini CLI, Cursor, VS Code,
LM Studio, Open WebUI and Ollama (through ollmcp), and a plain one for any other
program. The page says which were tried with the real program.

**What leaves this computer.** An AI program of a company sends what it reads to
that company, and Hearth cannot control what happens then. The page says so for
each client. Passwords and keys are always hidden. Your name, computer names,
Wi-Fi names, mail and public addresses are replaced by placeholders, unless the
program runs its model on this computer and you allow the real ones. Logs are off
at first, as they can hold anything.

**What you can see.** Every call is listed with its time, tool and size. For an
hour you can open exactly what was sent. **Pause all** stops everything at once.

**Keep the program's own questions on.** A log can hold text written to trick an
AI. Hearth marks such text as data and has no tool that could do harm, but your AI
program may have other tools.

**ChatGPT on the web** reaches only servers on the internet, so it cannot reach
Hearth. **Open WebUI** in a container needs the host's network; the page shows how.

## In a terminal

```sh
hearth shares
hearth tailscale
hearth ai
```

These only read.
