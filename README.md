# Grounded

Server and protocol documentation for **Grounded** (Nintendo Switch, `01006F301AE9C000`).

| | |
| --- | --- |
| Game | Grounded |
| Network | Nintendo Switch (+ Cross-Platform Play via Xbox Live) |
| Title ID | `01006F301AE9C000` |
| Engine | Unreal Engine 4 (`Maine`) |
| Licence | AGPL-3.0-only |

## Where Grounded's online services run

Grounded's live online stack runs across four OpenPak services (see [Protocol](docs/protocol.md)):

| Host / Protocol | What | Served by |
| --- | --- | --- |
| `g46d0ae00-lp1.s.n.srv.nintendo.net` | Nintendo NEX (`0x46D0AE00`, `MatchmakeExtension` sessions for Switch-only mode) | [`switch-nex`](https://github.com/openpak/switch-nex) (`grounded`, port base `23240`) |
| `db8c6.playfabapi.com` + PlayFab Party 1.8.5 DTLS/XRNM/Cofa relay | PlayFab auth (`DB8C6`), profiles, friends, Xbox account linking, CloudScript Revision 80 rooms (`CreateGameRoom` / `UpdateGameRoom` / `GetUserGameRooms` / `DestroyGameRoom`), QoS beacon & gameplay/VOIP relay | [`playfab`](https://github.com/openpak/playfab) (forwarded by [`nx-baas`](https://github.com/openpak/nx-baas)) |
| `*.xboxlive.com` (`sisu`, `xsts`, `sessiondirectory`, `rta`, `social`, `userpresence`, `profile`) | Cross-Platform Play XAL/XSAPI auth (`ClientId=000000004027A245`, `TitleId=2105342780`, `SCID=00000000-0000-0000-0000-00007D7CFB3C`, `Sandbox=RETAIL`), MPSD `GameSession01` + `search` handles, RTA, friends & presence | [`xbl`](https://github.com/openpak/xbl) |
| `as-maine-sharedsave-prod.azurewebsites.net`, `as-maine-playground-prod.azurewebsites.net` | Shared Worlds (`SharedSaveAPI`) & Community Playgrounds (`UserMapSaveAPI`) cloud storage, host locking, sharing, search, ratings, and downloads | `groundedd` (this repository, port `23580`, health/erasure `23581`, forwarded by [`nx-baas`](https://github.com/openpak/nx-baas)) |

## Configuration (`groundedd`)

| Env var | Default | Description |
| --- | --- | --- |
| `GROUNDED_ADDR` | `:23580` | HTTP listen address for `SharedSaveAPI` + `UserMapSaveAPI` (dispatched by `Host`) |
| `GROUNDED_HEALTH_ADDR` | `:23581` | Internal listener serving `GET /healthz` and `DELETE /internal/accounts/{id}/data` |
| `GROUNDED_DATABASE_URL` | *(empty = in-memory)* | PostgreSQL DSN for users, shared worlds, host locks, playgrounds, votes, and reports |
| `GROUNDED_STORAGE_DIR` | `./data` (`/app/data` in container) | Directory for atomic save container blob storage (`shared/` and `playgrounds/`) |
| `XBL_INTERNAL_URL` | `http://openpak-xbl:23513` | Internal `openpak/xbl` URL for `POST /internal/v1/xsts/verify` |
| `XBL_INTERNAL_KEY` | — | Shared internal key for `openpak/xbl` |
| `ACCOUNT_ERASE_KEY` | *(falls back to `XBL_INTERNAL_KEY`)* | Internal key authorizing `DELETE /internal/accounts/{id}/data` |
| `GROUNDED_HOST_LOCK_TTL` | `3m` | Heartbeat timeout before an abandoned Shared World host lock returns to `IDLE` |

## Docs

- [Protocol](docs/protocol.md)
- [Xbox gate](docs/xbox-gate.md)
- [Ports](docs/ports.md)

## Licence

AGPL-3.0-only. See [LICENSE](LICENSE).
