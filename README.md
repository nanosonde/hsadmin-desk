# hsadmin-desk

A desktop admin tool for [headscale](https://github.com/juanfont/headscale),
made for homelab and family tailnets. It is one file per platform: start it
and it opens in your browser. There is nothing to install on the server and
no Node.js or Docker needed to run it.

**Status: early development (phase 1).** Today it shows your machines live.
Editing machines, users, pre-auth keys and the ACL policy follows; see
[docs/PLAN.md](docs/PLAN.md).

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

### Options

| Flag | Default | Meaning |
|---|---|---|
| `-listen` | `127.0.0.1:47800` | Where the local UI listens. Loopback addresses only. |
| `-config-dir` | your user config directory | Where `config.json` and `instance.json` live. |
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

The frontend (htmx, Bootstrap) is vendored in `web/static/vendor/` and pinned
by `SHA256SUMS`; `scripts/vendor.sh` re-downloads it from the npm registry and
checks the registry's integrity hashes. No Node.js is used.

## License

MIT, see [LICENSE](LICENSE). Release builds include
`THIRD_PARTY_LICENSES.txt` for the bundled libraries.
