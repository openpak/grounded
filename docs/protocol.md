# Grounded (Switch) — network protocol

Wire facts verified from Grounded Switch v1.13 (`01006F301AE9C000`, UE4 project
`Maine`, NintendoSDK 16.2.x, PlayFab Party 1.8.5 `Party.nro`).

## 1. Architecture overview

Grounded uses a three-tier `UOnlineManager` architecture (`PlatformSubsystem=Switch`,
`BridgeSubsystem=PlayFab`, `SubsystemToLink=XSAPI`) where **`PlayFabPartyNetDriver`
carries 100% of gameplay and VOIP traffic in both Switch-only and Crossplay modes**:

1. **Switch-only mode (Crossplay OFF):**
   - `OnlineSubsystemSwitch` logs into Nintendo NEX (`GameServerId=0x46D0AE00`,
     `g46d0ae00-lp1.s.n.srv.nintendo.net`, served by `openpak/switch-nex` `grounded`)
     and manages platform session handles (`SearchHandleId`) via NEX `MatchmakeExtension`.
   - `OnlineSubsystemPlayFab` authenticates via `POST https://db8c6.playfabapi.com/Client/LoginWithNintendoServiceAccount`
     (PlayFab TitleId `DB8C6`, served by `openpak/playfab` behind `openpak/nx-baas`),
     fetches profile/title/read-only data, syncs friends via `GetPlayFabIDsFromNintendoServiceAccountIds`,
     and registers/discovers co-op worlds via `ExecuteCloudScript` (`SpecificRevision: 80`:
     `CreateGameRoom`, `UpdateGameRoom`, `GetUserGameRooms`, `DestroyGameRoom`).
   - `Party.nro` (PlayFab Party 1.8.5) probes UDP port `3075` (`ListPartyQosServers`),
     allocates a relay via `POST /Party/RequestParty`, and carries all Unreal replication
     over DTLS 1.2 / XRNM 1.5 / Cofa 3.9 (`openpak/playfab` `internal/party`).
   - `OnlineSubsystemXSAPI` is skipped completely when Crossplay is OFF.

2. **Cross-Platform Play mode (Crossplay ON):**
   - `OnlineSubsystemSwitch` still logs into NEX `0x46D0AE00` first.
   - `OnlineSubsystemXSAPI` authenticates via `openpak/xbl` (`ClientId=000000004027A245`,
     `TitleId=2105342780`, `PrimaryServiceConfigId=00000000-0000-0000-0000-00007D7CFB3C`,
     retail `Sandbox="RETAIL"`), acquires XSTS tokens for `http://xboxlive.com` and
     `https://playfabapi.com/`, connects RTA (`rta.xboxlive.com.V2`), and switches the
     active session adapter from NEX to Xbox Live MPSD (`GameSession01`).
   - `OnlineSubsystemPlayFab` links the Xbox identity via `POST /Client/LinkXboxAccount`
     (verified against `openpak/xbl` `/internal/v1/xsts/verify`) and merges Xbox friends via
     `GetPlayFabIDsFromXboxLiveIDs`.
   - Gameplay transport remains PlayFab Party 1.8.5.

## 2. Recovered identifiers

| Component | Identifier | Value |
| --- | --- | --- |
| Nintendo Switch | Application ID | `01006F301AE9C000` |
| Nintendo NEX | `GameServerId` | `0x46D0AE00` (`g46d0ae00-lp1.s.n.srv.nintendo.net`) |
| PlayFab | `TitleId` | `DB8C6` (`db8c6.playfabapi.com`) |
| PlayFab | `CloudScriptRevision` | `80` (`CreateGameRoom`, `UpdateGameRoom`, `GetUserGameRooms`, `DestroyGameRoom`) |
| Xbox Live / XAL | `ClientId` | `000000004027A245` (`ms-xal-000000004027A245://auth`) |
| Xbox Live / XSAPI | `TitleId` | `2105342780` (`0x7D7CFB3C`) |
| Xbox Live / MPSD | `PrimaryServiceConfigId` | `00000000-0000-0000-0000-00007D7CFB3C` (template `GameSession01`) |
| Xbox Live / XAL | Retail `Sandbox` | `RETAIL` (INI `XNQUNP.35` is used only with `-UseDevSandbox`) |

## 3. Separate Azure UGC services (Crossplay ON only)

- **Shared Worlds (`SharedSaveAPI`):** `https://as-maine-sharedsave-prod.azurewebsites.net`
  (XSTS relying party `https://as-maine-sharedsave-dev.azurewebsites.net/`).
- **Playgrounds (`UserMapSaveAPI`):** `https://as-maine-playground-prod.azurewebsites.net`
  (XSTS relying party `https://as-maine-playground-dev.azurewebsites.net/`).

Standard Co-op Worlds (both Switch-only and Crossplay ON) do not depend on these
Azure storage services.
