# beszelscope <!-- omit from toc -->

beszelscope is a read-only MCP server for [Beszel](https://beszel.dev), a lightweight platform for monitoring your systems. It lets AI assistants check system health, live metrics and trends.

Beszel 0.22.0 also has its own MCP server, built into the hub. [beszelscope and Beszel's MCP server](#beszelscope-and-beszels-mcp-server) compares the two.

[![AI Assisted](https://www.aihonestybadge.com/badges/ai-assisted-small.svg)](https://www.aihonestybadge.com)
[![License](https://img.shields.io/badge/license-MIT-informational)](LICENSE)
[![Latest release](https://img.shields.io/github/v/release/agrmohit/beszelscope)](https://github.com/agrmohit/beszelscope/releases/latest)
[![SLSA Build Level 2](https://slsa.dev/images/gh-badge-level2.svg)](#install)

## Requirements <!-- omit from toc -->

- **A Beszel hub** that you can administer
- **An AI app that runs local MCP servers**, or one that connects to an MCP server over HTTP with a bearer token (see [Run it over HTTP](#run-it-over-http)). Most local AI harnesses can use it. Hosted web apps that need a public HTTPS address with sign-in cannot (claude.ai, chatgpt on web, mobile apps)

## Table of Contents <!-- omit from toc -->

- [What you can ask](#what-you-can-ask)
- [beszelscope and Beszel's MCP server](#beszelscope-and-beszels-mcp-server)
- [How it works](#how-it-works)
- [Install](#install)
- [Connect it to your hub](#connect-it-to-your-hub)
- [Add it to your AI app](#add-it-to-your-ai-app)
- [Run it over HTTP](#run-it-over-http)
- [Configuration](#configuration)
- [Tools](#tools)
- [Limits](#limits)
- [Beszel version](#beszel-version)
- [Development](#development)

## What you can ask

Ask in plain words; the assistant picks the right tool. For example:

> **You:** How are my systems doing?
>
> **Assistant:** Two of your three systems are up. The laptop has been down for 2 days and 11 hours, and the backup storage pool on web-1 is degraded.

Behind that answer, the assistant called `fleet_status` and got back this (shortened):

```json
{
  "as_of": "2026-10-30T22:42:22Z",
  "counts": { "total": 3, "up": 2, "down": 1, "with_problems": 2 },
  "systems": [
    {
      "name": "laptop",
      "status": "down",
      "last_seen_ago_s": 212538,
      "problems": [{ "code": "status_down", "detail": "down for 2d 11h", "section": "summary" }]
    },
    {
      "name": "web-1",
      "status": "up",
      "cpu_pct": 7,
      "mem_pct": 66.8,
      "disk_pct": 40.1,
      "problems": [{ "code": "pool_degraded", "detail": "backup DEGRADED", "section": "disk" }]
    }
  ]
}
```

More questions it can answer:

- "Which containers use the most memory on web-1?"
- "Did CPU on web-1 spike in the last 24 hours?"
- "Is the SSD on my laptop healthy?"
- "When does the certificate on my monitored site expire?"
- "Which system went down, and since when?"

## beszelscope and Beszel's MCP server

Since version 0.22.0, Beszel includes its own read-only MCP server inside the hub. An MCP server lets AI apps such as Claude Desktop or Cursor read data from Beszel. Both servers are read-only, so they help spot and diagnose problems without changing anything on your servers, and they can run side by side.

The core difference is how their tools are organised. Beszel's MCP server is organised around Beszel's data, with 10 tools (one per kind of record). beszelscope is organised around the questions people ask when checking on servers, with 3 tools: is anything wrong across the fleet, what is happening on one system, and what changed over time.

### Choosing between them <!-- omit from toc -->

- **Pick Beszel's MCP server** if you want nothing extra to install, need alert rules and alert history, want to sort or filter containers, services, network monitors or disk health across all systems in one call, want custom history windows from 1 to 720 hours with every stored sample, or want new Beszel data in the same release as the hub.
- **Pick beszelscope** if you want one-call problem checks across all systems, need to compare up to five systems and six metrics in one history call, want to keep the Beszel credential out of your AI app's config (macOS Keychain, or `beszelscope http`), prefer running a local program with no web address, or need Proxmox guests, package update names and versions, compose stacks, certificate days left, or OpenTelemetry debugging logs and traces.
- **Run both** if you want Beszel's alerts and cross-system lists alongside beszelscope's fleet triage and combined history.

### What each server covers <!-- omit from toc -->

**Beszel's MCP server, with 10 tools:**

- **Data-shaped tools.** Covers system list, one system, containers, services, disk health, network monitors, alerts, alert history, system history and container history.
- **Alerts and alert history.** Shows alert rules and alert history (what fired and whether it resolved) up to 30 days back. Beszel trims each user's alert history to the newest 200 events once it passes 250.
- **Cross-system lists.** Lists containers, services and network monitors across all systems in one call with sorting, and disk health with a problems-only filter. This answers questions such as "which container uses the most memory anywhere".
- **Custom history windows.** Supports any window from 1 to 720 hours, a choice of resolution, and every stored sample by default.
- **Extra container and drive details.** Shows container ports, image update flags, and drive serial numbers and firmware.
- **Hub release cadence.** Ships inside the Beszel hub (0.22.0 and later), updates with it, and can cover new Beszel data in the same release with nothing extra to install.

**beszelscope, with 3 tools:**

- **Question-shaped tools.** Provides `fleet_status` (the whole fleet now), `system_detail` (one system in depth) and `metric_history` (trends over time). It shows the token's user's systems, with no alerts.
- **Fleet triage.** One call flags problems Beszel records across every system, including down systems, failed services, crashed containers, failing drives, degraded pools, monitor packet loss and expiring certificates. Each problem names the section that explains it.
- **Combined history.** Compares up to five systems and six metrics in one call, with series for one filesystem, network interface, temperature sensor, GPU or network monitor, plus how much of the window has data. Windows are 1h, 12h, 24h, 7d or 30d, ending now or in the past.
- **Extra host and service details.** Shows Proxmox guests with their history, package update names and versions, compose stacks, and certificate days left for network monitors.
- **Debugging telemetry.** Offers optional OpenTelemetry traces and logs of each tool call for debugging.
- **Separate release cadence.** Covers Beszel up to 0.22.0; newer Beszel data waits for a beszelscope release.

### What beszelscope does not do <!-- omit from toc -->

**In Beszel's MCP server, not in beszelscope:**

- **Alerts.** No alert rules and no alert history.
- **One list across all systems.** beszelscope flags problems across every system in `fleet_status`, but lists containers, services, network monitors and drives one system at a time in `system_detail`.
- **Any history window.** beszelscope uses fixed windows (1h, 12h, 24h, 7d or 30d) and returns a summary, with at most 60 points per series on request.
- **Some fields.** No container ports or image update flags, and no drive serial numbers or firmware. Swap, inodes, battery and Wi-Fi appear per system in `system_detail`, not in the fleet list.
- **New Beszel data on release day.** It arrives with a later beszelscope release.

**Left out on purpose** (details in [Limits](#limits)):

- **Changing anything.** It only reads: no pausing systems, adding systems or editing settings.
- **Alerts.** Beszel alerts belong to the user who created them, so the read-only user cannot see yours.
- **Public hosting.** No OAuth sign-in, user accounts or TLS; `beszelscope http` is for your own machine or private network.
- **Password login and superuser tokens.** It signs in only with a regular user's token.
- **systemd timer schedules.** Timers appear as ordinary units with their state, without next or last run times.

### Setup, credentials and access <!-- omit from toc -->

| | Beszel's MCP server | beszelscope |
| --- | --- | --- |
| Where it runs | Built into the Beszel hub (0.22.0 and later), served at `/mcp` on the hub's own address | A separate program on your computer or private network |
| Turning it on | Off by default; set `BESZEL_HUB_MCP=true` on the hub | Install it and add it to your AI app |
| How an AI app connects | Over HTTP (a web address), sending a Beszel API key | Started by the AI app as a local program (no HTTP endpoint), or over HTTP to `beszelscope http` with a caller token you choose |
| Where the hub credential lives | Held by the AI app | Read by beszelscope: from the macOS Keychain, or from an environment variable, which for a local program on Linux or Windows sits in the AI app's config |
| Whose data it shows | The API key's user: their systems and their alerts | The token's user: their systems (no alerts) |

**Use a dedicated read-only user.** Both servers use a long-lived Beszel user token that also works with the hub's REST API. Create a dedicated read-only Beszel user for each server you run.

**Check your AI app's connection options.** Neither server supports OAuth (browser-based sign-in). Both need an AI app that runs local servers or sends a bearer token (a secret key in each request). Hosted web apps that require OAuth, such as claude.ai in a browser, work with neither.

## How it works

```mermaid
flowchart LR
    App["AI app<br/>(Claude Desktop, Cursor, ...)"] -->|"starts it on<br/>your computer"| BS[beszelscope]
    BS -->|"read-only requests<br/>with a token"| Hub[(Beszel hub)]
    Hub --- A1[agent on system 1]
    Hub --- A2[agent on system 2]
```

Your AI app starts beszelscope in the background and talks to it directly. beszelscope reads from your Beszel hub with a token for a dedicated read-only user. It never writes to the hub.

An app that cannot start programs can reach `beszelscope http` over the network instead, with the same tools.

## Install

**Download.** Each [release](https://github.com/agrmohit/beszelscope/releases) has one binary per platform, built by GitHub Actions from the tagged commit, with a build provenance attestation and a `checksums.txt`. The platforms are `darwin_arm64` (Apple silicon), `linux_arm64`, `linux_amd64`, `windows_arm64` and `windows_amd64`.

1. Download yours and check where it came from, here with the [GitHub CLI](https://cli.github.com). `gh attestation verify` proves the file was built by this repo's release workflow:

   ```sh
   gh release download -R agrmohit/beszelscope -p '*_<platform>*'
   gh attestation verify <file> -R agrmohit/beszelscope --signer-workflow agrmohit/beszelscope/.github/workflows/release.yml
   ```

   Or download it from the release page and compare its SHA-256 with its line in `checksums.txt`.

2. Rename it to `beszelscope` (keep the `.exe` on Windows) and move it to a folder on your `PATH`. On macOS and Linux, make it executable with `chmod +x beszelscope`.
3. The binaries are not code signed, so a copy downloaded with a browser is flagged on first run. Clear the flag with `xattr -d com.apple.quarantine <file>` on macOS, or `Unblock-File <file>` in PowerShell on Windows. Copies fetched with `gh` or `curl` are not flagged.

**With Go** (1.27.5 or later; an older Go downloads 1.27.5 itself). This installs into `$(go env GOPATH)/bin`:

```sh
go install github.com/agrmohit/beszelscope/cmd/beszelscope@latest
```

**From source**, on macOS and Linux. This installs into `~/.local/bin`:

```sh
git clone https://github.com/agrmohit/beszelscope
cd beszelscope
make install
```

Check that it runs:

```sh
beszelscope version
```

## Connect it to your hub

beszelscope signs in as its own Beszel user with the `readonly` role, using a long-lived token. Password login can stay switched off on your hub.

1. **Create the user.** As a superuser, open your hub's admin panel at `/_/`, go to the `users` collection and add a user (for example `beszelscope@example.com`) with the role `readonly`.
2. **Share your systems.** Beszel shows a user only the systems they are listed on. In `/_/`, open the `systems` collection and add the new user to each system's `users`. Do the same for every system you add later.
3. **Create a token.** In `/_/`, open the new user, choose **Impersonate** from its menu, set the duration in seconds (`315360000` is 10 years) and copy the token. These tokens cannot be refreshed; beszelscope warns when fewer than 30 days are left. On Beszel 0.22.0, a key from **Settings > API keys**, made while signed in as that user, works too. beszelscope refuses a login session token copied from the browser, because one can create and revoke API keys.
4. **Store the token.**

   - On **macOS**, save it in your Keychain. Piping it in avoids typing errors:

     ```sh
     pbpaste | BESZELSCOPE_URL=https://beszel.example.com beszelscope token set
     ```

     `token set` checks the token, asks the hub whether it works, and stores it. A failed hub check only warns.

   - On **Linux** and **Windows**, put it in the `BESZELSCOPE_TOKEN` environment variable instead (see [Add it to your AI app](#add-it-to-your-ai-app)).

5. **Check it.** This shows where the token comes from, when it expires, and whether the hub accepts it:

   ```sh
   BESZELSCOPE_URL=https://beszel.example.com beszelscope check
   ```

**Renewing.** Create a new token (step 3) and store it again.

**Revoking.** Change the user's password in `/_/`. That resets the user's token key, so every token for the user stops working.

## Add it to your AI app

Most apps take a JSON entry like this one. Use the full path to the binary, because apps often start MCP servers without your shell's `PATH`:

```json
{
  "mcpServers": {
    "beszelscope": {
      "command": "/Users/you/.local/bin/beszelscope",
      "env": {
        "BESZELSCOPE_URL": "https://beszel.example.com"
      }
    }
  }
}
```

- **VS Code** names the top-level key `servers` instead of `mcpServers`.
- **On Windows**, write the path with doubled backslashes, such as `C:\\Users\\you\\bin\\beszelscope.exe`.
- **On Linux and Windows**, add `"BESZELSCOPE_TOKEN": "<token>"` under `env`. The token then sits in that file in plain text, so keep the file private.
- **Restart the app**, then try one of the [sample questions](#what-you-can-ask).

## Run it over HTTP

`beszelscope http` serves the same tools over MCP's Streamable HTTP transport, at the path `/mcp`. Use it for an AI app that connects to MCP servers by URL instead of starting them. Every caller must send a bearer token that you choose.

1. **Make a caller token** of at least 32 printable ASCII characters with no spaces, for example with `openssl rand -hex 32`. This is separate from the hub token.
2. **Start it** with the hub settings plus the HTTP ones:

   ```sh
   BESZELSCOPE_URL=https://beszel.example.com \
   BESZELSCOPE_TOKEN=<hub token> \
   BESZELSCOPE_HTTP_TOKEN=<caller token> \
   BESZELSCOPE_HTTP_ADDR=127.0.0.1:8080 \
   beszelscope http
   ```

3. **Point the app at it**: URL `http://127.0.0.1:8080/mcp`, header `Authorization: Bearer <caller token>`.

It listens on `127.0.0.1:8080` unless you set `BESZELSCOPE_HTTP_ADDR`. It speaks plain HTTP and has one shared token with no rate limits, so keep it on one machine or a private network. Never expose it to the internet, even behind a TLS proxy. Anyone with the caller token can read everything the hub token can.

### In a container <!-- omit from toc -->

Each release from v0.3.0 publishes `ghcr.io/agrmohit/beszelscope` for linux/arm64 and linux/amd64, tagged `vX.Y.Z`, `X.Y`, `X` and `latest`. It holds the same attested binary as the release download, runs `beszelscope http` as a non-root user, and listens on port 8080 inside the container. Pass the hub and caller tokens as environment variables:

```yaml
# compose.yaml
services:
  beszelscope:
    image: ghcr.io/agrmohit/beszelscope:v0.4.0
    restart: unless-stopped
    environment:
      BESZELSCOPE_URL: https://beszel.example.com
      BESZELSCOPE_TOKEN: ${BESZELSCOPE_TOKEN}
      BESZELSCOPE_HTTP_TOKEN: ${BESZELSCOPE_HTTP_TOKEN}
```

The example publishes no port: reach it from containers on the same docker network. Publishing the port (`ports:`) on a server makes it reachable from the internet, and Docker's published ports bypass host firewalls such as ufw.

Check that the image was built by this repo's release workflow:

```sh
gh attestation verify oci://ghcr.io/agrmohit/beszelscope:v0.4.0 -R agrmohit/beszelscope \
  --signer-workflow agrmohit/beszelscope/.github/workflows/release.yml
```

## Configuration

All settings are environment variables.

| Variable | Meaning |
| --- | --- |
| `BESZELSCOPE_URL` | Your hub's address. Required. A sub-path such as `https://example.com/beszel` works. |
| `BESZELSCOPE_TOKEN` | The token, when it is not in the macOS Keychain. Setting both is an error. |
| `BESZELSCOPE_ALLOW_INSECURE_HTTP` | `1` or `true` allows plain `http://` to a hub on another machine. `http://localhost` always works. |
| `BESZELSCOPE_LOG_LEVEL` | `debug`, `info` (the default), `warn` or `error`. Logs go to stderr as JSON. |
| `BESZELSCOPE_HTTP_ADDR` | `beszelscope http` only: the `host:port` to listen on. `127.0.0.1:8080` by default. |
| `BESZELSCOPE_HTTP_TOKEN` | `beszelscope http` only, and required there: the bearer token callers must send: at least 32 printable ASCII characters, no spaces. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Turns on export of OpenTelemetry traces and logs over OTLP/HTTP. The other standard `OTEL_*` variables tune it but do not turn it on. |

`beszelscope check` works on every system. The `token` commands manage the Keychain and exist only on macOS. None of them ever prints a token.

| Command | What it does |
| --- | --- |
| `beszelscope http` | Serves the tools over HTTP; see [Run it over HTTP](#run-it-over-http). |
| `beszelscope check` | Shows the hub, where the token comes from and when it expires, then checks both with the hub. |
| `beszelscope token set` | macOS: stores the token for `BESZELSCOPE_URL`'s host, from a pipe or a prompt. One token per host name. |
| `beszelscope token list` | macOS: lists the hubs that have a stored token. |
| `beszelscope token delete` | macOS: removes the token for `BESZELSCOPE_URL`. |

## Tools

beszelscope gives the assistant three tools. Every answer carries one `as_of` time; all other times are ages in seconds, and sizes are plain byte counts.

| Tool | What it answers |
| --- | --- |
| `fleet_status` | One line per system: status, tags, CPU, memory, fullest disk, temperature, load and uptime. Systems can be picked by name or tag. It flags problems such as a system down, failed services, unhealthy, crashed or vanished containers, failing drives, degraded storage pools, network interface errors, packet loss, expiring certificates and pending security updates. |
| `system_detail` | Everything about one system, in the same sections as Beszel's own pages: summary, core (CPU, memory, sensors), network, disk, GPU, containers, services, updates and Proxmox guests. Long container, service and guest lists can be filtered, sorted and capped. |
| `metric_history` | Trends for up to five systems, by name or tag, over the last hour, 12 hours, day, week or 30 days, or such a period ending in the past: average, low, high and when it happened, latest value and how much of the period has data. It can also rank a system's containers or Proxmox guests to find which one caused a spike. |

## Limits

### Never supported, by design <!-- omit from toc -->

- **Changing anything.** No pausing systems, adding systems or editing settings. beszelscope only reads, so an AI app cannot break your monitoring.
- **Alerts.** Beszel alerts belong to the user who created them, so the read-only user cannot see yours. Problems come from what Beszel records anyway, such as a failed service or a failing drive.
- **Public hosting.** `beszelscope http` has one shared caller token, no user accounts, no OAuth sign-in and no TLS. It suits your own machine or private network, not the internet, so it will not work from claude.ai in a browser or other hosted web apps.
- **Password login.** It signs in only with a user token, never with a username and password. Superuser tokens are refused.
- **systemd timer schedules.** Beszel fetches a timer's next and last run with a live call to the agent, one per timer, on every request. beszelscope reads only stored data, so timers appear as ordinary units with their state.

### Worth knowing <!-- omit from toc -->

- **Token storage on macOS.** It uses Apple's `security` tool, so any program running as you can read the token without a prompt. That avoids password dialogs and code signing. The token cannot change systems or settings, though Beszel lets every user, readonly too, manage their own alert rules. It can read everything the beszelscope user can see.
- **Package updates.** They are reported only for systems whose Beszel agent runs directly on Linux, not in a container. beszelscope says when that is why a system has none.
- **Containers.** Stopped containers appear only when the agent sets `DOCKER_STOPPED_CONTAINERS=true`, each marked stopped or crashed. Otherwise Beszel forgets a stopped container within about an hour, and beszelscope lists those that stopped in the last hour.
- **Short spikes.** They can hide in long periods. Beszel keeps true peaks for CPU, memory, total network traffic, disk activity and monitor latency. Other readings, such as temperature or a single network interface, are averaged over each time slot.

## Beszel version

beszelscope was built and tested against **Beszel 0.22.0**. A newer hub usually works, but anything Beszel added after it will not appear until beszelscope supports it. With an older hub, what 0.22.0 added (tags, stopped containers, Proxmox guests and the newer stats) is simply absent.

## Development

```sh
make          # list every target
make check    # tidy, lint, race tests, vulnerability, secret and workflow scans
make build    # build bin/beszelscope with the version stamped in
```

- **Tests** use recordings from a real hub, with names and addresses replaced (`make fixtures`). They never touch the network.
- **Releases** are `vX.Y.Z` tags on a commit that has `docs/releases/vX.Y.Z.md`. `make release-check TAG=vX.Y.Z` checks both. Pushing the tag runs CI, then the release workflow builds the binaries (`make dist`), attests them and publishes the release.

## License <!-- omit from toc -->

[MIT](LICENSE)
