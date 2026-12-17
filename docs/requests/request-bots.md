---
title: Request apps and bots
description: Let phone apps and chat bots made for Seerr or Overseerr search and ask through HolyArrs.
level: Setup
---

Phone request apps and chat bots were made to talk to Seerr or Overseerr. HolyArrs answers them in Seerr's place at `/seerr/`. People search and ask in the app with their own HolyArrs API key, and the request lands in HolyArrs **Requests** as theirs.

Every ask goes through the normal request rules: permissions, weekly limits and age-rating limits.

## Turn it on

Add `seerr_api` to [HOLYARRS_FLAGS](../run/updates.md#held-back-features) and restart HolyArrs. The owner or an admin can then turn it on.

1. Check that [**Requests** is on](../run/parts-safe-mode.md) in **Settings > Features**.
2. Open **Settings > API Keys**.
3. On the **Seerr API** card, switch on **Answer request apps**. The card then shows the server address for the apps.

It does not need the Old-app API switch, and arr API keys don't work here.

## Make your key

Each person makes their own key:

1. Open **My account** and find **API keys**.
2. Give the key a name, such as `Seerr app`, and click **Make a key**. Copy it now. It is shown only once.

The app then asks as you, with your permissions and limits. To reset the key, revoke it and make a new one.

## Set up the app

In the app's Seerr or Overseerr settings, enter:

| App field | Value |
|---|---|
| Server address | HolyArrs's address and port with `/seerr` added, such as `http://your-server:6262/seerr`. Under a URL base, use the address the **Seerr API** card shows, such as `/holyarrs/seerr` |
| API key | Your own key from **My account > API keys** |

Save in the app and search for a title.
Search shows the status of the regular and 4K copies separately.

## How a request moves

| Seerr shows | In HolyArrs |
|---|---|
| Pending | **Waiting for approval** |
| Approved, Processing | Approved, being added or searched for |
| Partially available | Some episodes are in the Library |
| Available | The requested copy has files in the Library |
| Failed | HolyArrs could not add the title, or it was removed |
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
| List requests | Your movie and show requests with a TMDB ID. Approvers also see other people's requests with a TMDB ID |

## What does not work

- Music. Apps built for Seerr have no music, and music requests are left out of the lists.
- Separate custom copies, such as a dub kept beside the original. The app can distinguish only regular and 4K requests.
- Requests without a TMDB ID, such as a show added using only TVDB. If you ask for that show using a TMDB ID, the app can confirm that you joined the existing request. The original request keeps its TVDB ID, so it still does not appear in the app’s list or request details. Open **Requests** in HolyArrs to follow it.
- Browsing, trending and genre pages. Only search by name.
- Approving, declining or deleting from the app. Do that on **Requests**.
- Signing in with a name and password, Plex or Jellyfin in the app. Use your API key.

## If it does not work

| Symptom | Cause | Fix |
|---|---|---|
| The app gets 404 | **Requests** or **Answer request apps** is off, the address misses `/seerr`, or the URL base is wrong | Ask an admin to switch it on, and add `/seerr` after the address and port |
| The app gets 401 | Wrong or revoked key | Make a new key in **My account > API keys** and paste it |
| The app gets 403 when asking | The key may only look (read scope) | Make a key with read and write |
| A request is refused | The person hit a weekly limit or has no permission to ask | See [Weekly limits and Request rules](settings.md) |
| Search finds no shows or no movies | That part is off, or the title source is down | Check the part in Settings and try again |

## For experts

<details class="ha-more"><summary>How the app talks to HolyArrs</summary>

- Address: `/seerr/api/v1/...`, the same paths Seerr uses: `status`, `settings/public`, `auth/me`, `search`, `movie/{tmdbId}`, `tv/{tmdbId}`, `request` and `request/{id}`.
- Key: a HolyArrs API key in the `X-Api-Key` header. `status` and `settings/public` answer without one, as in Seerr, because apps test the address with them first.
- Search and requests use the key holder's permissions and the key's scopes. Apps send `POST /seerr/api/v1/request`. HolyArrs passes it to `POST /api/v1/asks`.
- Search answers everything on page 1, the most voted first.

</details>
