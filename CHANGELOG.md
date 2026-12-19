# Changelog — grounded

## Unreleased

- Emit OpenPak Rewards events (`github.com/openpak/rewards-emit`, gated by `REWARDS_EVENTS_URL` and `REWARDS_EVENTS_KEY[_FILE]`) for Shared Worlds creation/sharing and Community Playgrounds publishing, downloads, ratings, and upvotes received (`cmd/groundedd/rewards.go`).
- Implement full `groundedd` server for Grounded's Shared Worlds (`SharedSaveAPI`, `as-maine-sharedsave-prod.azurewebsites.net`) and Community Playgrounds (`UserMapSaveAPI`, `as-maine-playground-prod.azurewebsites.net`) with PostgreSQL metadata, atomic local blob storage, `openpak/xbl` XSTS verification (`440` silent-renewal support), Node.js `Buffer` JSON integer-array serialization, multipart `part.FormName()` handling, exclusive host locking with heartbeat TTL, account erasure (`DELETE /internal/accounts/{id}/data`), and GHCR `:latest` release workflow.
- Update `README.md`, `docs/protocol.md`, and `docs/xbox-gate.md` with the verified v1.13 Grounded online architecture (`switch-nex` `0x46D0AE00`, `playfab` `DB8C6` + PlayFab Party 1.8.5 relay, `xbl` `000000004027A245` / `2105342780` / `RETAIL`, and `groundedd`).

## v0.1.0 — 2026-11-04

- `groundedd`: skeleton for Grounded (`01006F301AE9C000`, UE4 project Maine).
  Env-driven config, `GET /healthz`, and stub `/v1/xbox/*` + `/v1/party/relay`
  endpoints answering 501 until the XAL/XSTS emulation pieces land. No NEX
  gameplay server applies (linked core only); relay/voice defers to the playfab
  Party relay once this title's TitleId is known.
