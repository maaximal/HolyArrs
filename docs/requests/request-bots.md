---
title: Request apps and bots
description: Let phone apps and chat bots made for Seerr or Overseerr search and ask through HolyArrs.
level: Setup
---

Phone request apps and chat bots were made to talk to Seerr or Overseerr. HolyArrs answers them in Seerr's place at `/seerr/`, one more side of the [Old-app API](../reference/old-app-api.md). People search and ask in the app, and the request lands in HolyArrs **Requests**.

Every ask goes through the normal request rules: permissions, weekly limits and age-rating limits.

## Make a key

The owner or an admin makes the key. The app then asks as the person who made the key.

1. Open **Settings > API**.
2. On the **Requests from Seerr and Overseerr** card, switch on **Answer Seerr and Overseerr**.
3. Click **Make key** next to **Requests**. Copy it now. It is shown only once.

HolyArrs API keys (`hak_`) don't work here. Only the card's key does.

## Set up the app

In the app's Seerr or Overseerr settings, enter:

| App field | Value |
|---|---|
| Server address | HolyArrs's address and port with `/seerr` added, such as `http://your-server:6262/seerr`. Under a URL base, use the address the card shows, such as `/holyarrs/seerr` |
| API key | The **Requests** key from the card |

Save in the app and search for a title.
You should see results, and titles already in HolyArrs marked as available.

## How a request moves

| Seerr shows | In HolyArrs |
|---|---|
| Pending | **Waiting for approval** |
| Approved, Processing | Approved, being added or searched for |
| Available | In the Library |
| Declined | Declined |

People who may auto-approve get their asks approved at once. HolyArrs then adds the title and searches for it. Everyone else waits for the owner or an admin, as in [Requests](index.md).

## What works

| App action | In HolyArrs |
|---|---|
| Connect | The status, public settings and signed-in person answers apps read first |
| Search | Finds movies and shows by name |
| Show a movie or show | Title details, with whether HolyArrs has it or someone asked for it |
| Ask for a movie | A movie request |
| Ask for a show | A show request, for chosen seasons or all seasons |
| Ask in 4K | A 4K request, if that person may ask for 4K |
| List requests | The requests the key's maker may see. Approvers see everyone's |

## What does not work

- Music. Apps built for Seerr have no music, and music requests are left out of the lists.
- Browsing, trending and genre pages. Only search by name.
- Approving, declining or deleting from the app. Do that on **Requests**.
- Signing in with a name and password, Plex or Jellyfin in the app. Use the card's key.
- Asking as each person. Everyone using the app asks as the key's maker.

## If it does not work

| Symptom | Cause | Fix |
|---|---|---|
| The app gets 404 | **Answer Seerr and Overseerr** is off, the address misses `/seerr`, or the URL base is wrong | Switch it on, and add `/seerr` after the address and port |
| The app gets 401 | Wrong or removed key, or a `hak_` API key | Paste the card's current **Requests** key, or make a new one |
| A request is refused | The person hit a weekly limit or has no permission to ask | See [Weekly limits and Request rules](settings.md) |
| Search finds no shows or no movies | That part is off, or the title source is down | Check the part in Settings and try again |
| A title shows as available before it plays | HolyArrs has added it, and the file is still on its way | Wait for the download, or check **Downloads** |

## For experts

<details class="ha-more"><summary>How the app talks to HolyArrs</summary>

- Address: `/seerr/api/v1/...`, the same paths Seerr uses: `status`, `settings/public`, `auth/me`, `search`, `movie/{tmdbId}`, `tv/{tmdbId}`, `request` and `request/{id}`.
- Key: the `X-Api-Key` header or the `apikey` query value, as on the other old-app sides.
- Each call runs one HolyArrs route as the key's maker, with read and write in place of the key's compat scope, so every HolyArrs rule applies. A request is `POST /api/v1/asks`.
- Search answers everything on page 1, the most voted first.

</details>
