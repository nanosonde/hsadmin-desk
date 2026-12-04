# Changelog

All notable changes to this project are documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- Single-binary launcher: serves the UI on loopback only (`-listen`, default
  `127.0.0.1:47800`), signs the browser in with a one-time link and opens it.
  Starting the program again opens a new window on the running instance.
- First-run setup: server address and API key are checked against headscale
  (reachability, version 0.29.x, key validity) before the key is stored in
  the OS keyring. `HSADMIN_DESK_API_KEY` can supply a key instead.
- Machine list with search, online/offline filter, addresses, tags, routes,
  last seen and key expiry, updated live over server-sent events.
- Header status with the headscale version, connection errors and a warning
  when the API key expires within 14 days.
- Security: strict Content-Security-Policy, Host and Origin checks, refusal
  of cross-site requests, HttpOnly SameSite=Strict session cookie.
- Docker-based build for Windows, macOS and Linux (amd64 and arm64) with
  `SHA256SUMS` and `THIRD_PARTY_LICENSES.txt`; CI with integration tests
  against the official headscale 0.29.8 binary.
