# Cross-Platform Play & Xbox Live integration

Grounded on Nintendo Switch supports two online modes controlled by the in-game
Cross-Platform Play toggle:

- **Crossplay OFF (Switch-only):** uses `openpak/switch-nex` (`0x46D0AE00`) +
  `openpak/playfab` (`DB8C6` + PlayFab Party 1.8.5 DTLS/XRNM/Cofa relay). No
  Xbox Live calls are made.
- **Crossplay ON:** adds `openpak/xbl` for XAL/SISU/XSTS auth, MPSD
  (`GameSession01`), RTA, friends, and presence, then links the Xbox identity
  to PlayFab via `POST /Client/LinkXboxAccount`.

## How the pieces connect on OpenPak

1. **XAL/SISU/XSTS (`openpak/xbl`):** configured with Grounded's MSA client ID
   `000000004027A245` mapped to Xbox Title ID `2105342780` (`SCID`
   `00000000-0000-0000-0000-00007D7CFB3C`), retail sandbox `"RETAIL"`, and
   `SpeechAccessibility` profile setting support.
2. **PlayFab account linking (`openpak/playfab` -> `openpak/xbl`):**
   `POST /Client/LinkXboxAccount` verifies the `https://playfabapi.com/` XSTS
   token via `openpak/xbl`'s private `POST /internal/v1/xsts/verify` endpoint
   (`XBL_INTERNAL_URL`, `X-Internal-Key`) and stores the `XboxLive` XUID in
   `playfab_platform_links`.
3. **PlayFab Party relay (`openpak/playfab` `internal/party`):**
   `POST /Party/RequestParty` allocates a network on the embedded DTLS 1.2 /
   XRNM 1.5 / Cofa 3.9 relay (`PLAYFAB_PARTY_ADDR` / `PLAYFAB_PARTY_HOST`) in
   relay-only mode, carrying all Unreal gameplay and chat control traffic.

## Remaining scope

- Shared Worlds (`as-maine-sharedsave-prod.azurewebsites.net`) and Playgrounds
  (`as-maine-playground-prod.azurewebsites.net`) are separate Azure storage
  APIs used only for cloud-hosted shared saves and user-generated maps when
  Crossplay is enabled. Standard Co-op Worlds work without them.
