# Changelog — grounded

## Unreleased

- Update `README.md`, `docs/protocol.md`, and `docs/xbox-gate.md` with the verified v1.13 Grounded online architecture (`switch-nex` `0x46D0AE00`, `playfab` `DB8C6` + PlayFab Party 1.8.5 relay, and `xbl` `000000004027A245` / `2105342780` / `RETAIL`).

## v0.1.0 — 2026-11-04

- `groundedd`: skeleton for Grounded (`01006F301AE9C000`, UE4 project Maine).
  Env-driven config, `GET /healthz`, and stub `/v1/xbox/*` + `/v1/party/relay`
  endpoints answering 501 until the XAL/XSTS emulation pieces land. No NEX
  gameplay server applies (linked core only); relay/voice defers to the playfab
  Party relay once this title's TitleId is known.
