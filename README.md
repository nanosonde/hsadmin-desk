# hsadmin-desk

A desktop admin tool for [headscale](https://github.com/juanfont/headscale),
made for homelab and family tailnets. It is one file per platform: start it
and it opens in your browser. There is nothing to install on the server and
no Node.js or Docker needed to run it.

**Status: early development (phase 4).** It shows your machines live and
manages machines (rename, tags, routes and exit nodes, key expiry, delete,
registering new devices), users, pre-auth keys and the ACL policy (tabs for
rules, groups, tag owners, hosts, SSH and auto-approvers, plus the raw
HuJSON text, with check, diff, conflict detection and a history), in German
or English, light or dark. See [docs/PLAN.md](docs/PLAN.md) for what comes
next.

Supported headscale version: **0.29.x**.

## Use it

1. Create an API key on the headscale server:

   ```sh
   headscale apikeys create --expiration 90d
   ```

2. Start `hsadmin-desk` (on Windows, `hsadmin-desk_…_windows_amd64.exe`).
   Your browser opens on a local page.
3. Enter the server address (for example `hs.example.net`) and the key.
   hsadmin-desk checks both, then stores the key in Windows Credential
   Manager, the macOS Keychain or the Linux Secret Service.

Starting the program again while it runs just opens another browser window.

### Settings

**Settings** holds the connection (server address and API key) and the
display choices:

- **Language:** German or English. By default it follows the browser's
  language (English if the browser prefers neither). Messages that come
  from headscale itself stay in English.
- **Appearance:** light or dark. By default it follows the system.
- **API key in use:** when it expires. hsadmin-desk warns in the header
  14 days before; a key that never expires, or lives longer than 90 days,
  gets the commands to replace it.

The **Expiring** filter on **Machines** lists the machines whose key has
expired or expires within 14 days. Such a device must log in again; its
page can extend the expiry or turn it off.

### Adding devices

- **With a pre-auth key:** on **Pre-auth keys**, create a key and run the
  `tailscale up --login-server=… --auth-key=…` command it shows on the
  device. The key is shown only once.
- **By approving the login:** run `tailscale up --login-server=…` on the
  device. It shows a link ending in `/register/hskey-authreq-…`. Paste it
  under **Machines → Add device** within a few minutes and choose the user.
  headscale 0.29 cannot list devices waiting for registration, so
  hsadmin-desk only learns about them from that link.

### Editing the policy

**Policy** shows headscale's ACL policy in tabs: **Rules** (who may connect
to what), **Groups**, **Tag owners**, **Hosts**, **SSH** and
**Auto-approvers**. Each entry can be added, changed or deleted; list fields
take one entry per line and offer your users, groups, tags and hosts as
buttons. headscale checks every change, but nothing is saved yet: the
changes are collected until you click **Review and save**, which shows them
as one diff. Comments and the layout of the policy file are kept, and
renaming a group, tag or host also renames every use of it.

The **Text** tab shows the whole policy as HuJSON. **Check** asks
headscale whether it would accept the text; **Review changes** also shows
what changes against the server's version, and **Save policy** applies it
to all machines at once. If someone changed the policy after you opened it,
saving stops and shows the changes against their version first.

Every save is kept on this computer (newest 200, in `policy-history/` in
the config directory), together with the version it replaced when that one
came from elsewhere. **History** lists them; open one to compare it with
the server's policy and load it into the editor to restore it.

headscale must store its policy in its database (`policy.mode: database`).
With `policy.mode: file` the API cannot change it; import the file once
with `headscale policy set -f <file>` after switching.

### Options

| Flag | Default | Meaning |
|---|---|---|
| `-listen` | `127.0.0.1:47800` | Where the local UI listens. Loopback addresses only. |
| `-config-dir` | your user config directory | Where `config.json` (server, language, theme), `instance.json` and `policy-history/` live. |
| `-no-browser` | off | Print the sign-in link instead of opening a browser. |
| `-poll` | `5s` | How often headscale is asked for changes. |
| `-version` | | Print the version. |

`HSADMIN_DESK_API_KEY` supplies the API key without the keyring (for
machines without one, and for tests). It is never written anywhere.

## Security

The API key gives full control over the tailnet, so hsadmin-desk:

- listens on loopback only and signs the browser in with a one-time link;
- refuses requests with a foreign `Host`, `Origin` or `Sec-Fetch-Site`
  (DNS rebinding, CSRF, other local web pages);
- keeps the key in the OS keyring; the browser never sees it;
- verifies headscale's TLS certificate against the system trust store
  (plain `http://` only for `localhost`, e.g. an SSH tunnel);
- serves a strict Content-Security-Policy (no inline scripts or styles).

Use API keys that expire after 90 days or less; hsadmin-desk warns 14 days
before the key expires.

## Releases

Download a release from the
[Releases page](https://github.com/nanosonde/hsadmin-desk/releases) and check
it against `SHA256SUMS`:

```sh
sha256sum -c --ignore-missing SHA256SUMS
```

The binaries are not code-signed. Windows SmartScreen may ask for
confirmation (**More info → Run anyway**). On macOS, run
`xattr -d com.apple.quarantine hsadmin-desk_*_darwin_arm64` and
`chmod +x` on it once.

Releases are made by the manually triggered GitHub Actions workflow
**Release** ([.github/workflows/release.yml](.github/workflows/release.yml)):

| Input | Default | Meaning |
|---|---|---|
| `headscale_version` | `0.29.8` | headscale release the integration and browser tests run against. It must be in the supported series. |
| `browser_check` | `true` | Drives the built program with headless Chrome before publishing (see [scripts/browser-check.sh](scripts/browser-check.sh)). |
| `publish_release` | `true` | Creates a GitHub Release `hsadmin-desk-<date>-<commit>` with all binaries, `SHA256SUMS`, `THIRD_PARTY_LICENSES.txt` and `build-info.env`. Its notes list the commits since the previous release, plus changes of the supported headscale series and the Go version. |

With `publish_release` off, the files are only kept as a workflow artifact.

## Build

Go doesn't need to be installed; everything runs in a pinned Go container.

```sh
scripts/build.sh                 # tests + binaries for all platforms in dist/
scripts/go.sh test ./...         # unit tests
scripts/fetch-headscale.sh       # official headscale binary, checksum verified
scripts/integration.sh           # integration tests (offline container)
scripts/browser-check.sh         # headless Chrome through the real UI (offline)
scripts/vendor.sh --check        # verify the vendored frontend files
```

The frontend (htmx, Bootstrap, CodeMirror 5) is vendored in `web/static/vendor/` and pinned
by `SHA256SUMS`; `scripts/vendor.sh` re-downloads it from the npm registry and
checks the registry's integrity hashes. No Node.js is used.

## License

MIT, see [LICENSE](LICENSE). Release builds include
`THIRD_PARTY_LICENSES.txt` for the bundled libraries.
