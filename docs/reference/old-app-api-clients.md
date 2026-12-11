---
title: Old-app API clients
description: Connect Seerr, Overseerr, Agregarr, Bazarr, Prowlarr, Unpackerr, InfiniDysk, Homepage and Helmarr to HolyArrs step by step.
level: Expert
sidebar: { order: 2 }
---

Set up each app that talks to HolyArrs as Sonarr or Radarr. First turn the feature on and make both keys: see [Old-app API](../reference/old-app-api/#turn-it-on).

Every app uses the Sonarr-side key on `/sonarr` and the Radarr-side key on `/radarr`. Under a URL base, put it in front: `/holyarrs/sonarr`.

## Seerr or Overseerr

1. In Seerr, open **Settings > Services**.
2. Click **Add Sonarr Server** and fill in the fields below.
3. Click **Test**. Seerr lists your pick rules as its quality profiles and your show Library folders as its root folders. Pick the ones new requests use.
4. Save.
5. Click **Add Radarr Server** and repeat with the Radarr-side key and `/radarr`.

| Field | Sonarr server | Radarr server |
|---|---|---|
| Hostname or IP | Your HolyArrs host, or `holyarrs` on the same Docker network | same |
| Port | `6262`, or yours | same |
| Use SSL | Only over HTTPS | same |
| API key | Sonarr-side key | Radarr-side key |
| URL base | `/sonarr` | `/radarr` |

:::danger
Add each side once. Don't also add `/radarr` as Seerr's 4K server. HolyArrs keeps every copy of a movie on one title, so removing the "4K" one in Seerr removes the whole movie.
:::

If it does not work:

| Symptom | Fix |
|---|---|
| **Test** fails with 404 | The feature is off, or the URL base is wrong. Check the switch and copy the URL base from the card. |
| **Test** fails with 401 or 403 | The key is wrong or replaced, or its owner lost permission to manage the Library. Make a new key. |
| Changing the root folder in Seerr does nothing | Expected. Move titles in HolyArrs. |

<details class="ha-more"><summary>What Seerr does in HolyArrs</summary>

| Seerr action | In HolyArrs |
|---|---|
| Approved show request | Adds the show and keeps only the asked seasons up to date. A later season ask switches that season on. Anime is added with absolute numbering. |
| Approved movie request | Adds the movie with the release gate matching Seerr's minimum availability. |
| Search on request | Checks the title's folder first, then searches. Files you have are not grabbed again. "Search now" starts a hand search. |
| Progress bars | Read HolyArrs downloads, one line per episode. |
| Available | A movie with a file. A season once every episode has a file; a season still airing stays partly available. |
| Remove | Takes the title out of the Library. Files follow **Let these apps delete files**. An exclusion puts it on the Never-add list. |
| Per-user tags | Made and kept, not attached to titles. |
| Open in Sonarr/Radarr | Opens the title in HolyArrs. |

</details>

## Agregarr

Agregarr has the same server form as Seerr. It fills in Sonarr's and Radarr's own ports, so change **Port**.

1. In Agregarr, open **Settings > Downloads**, add a Sonarr server and fill in the fields as in the [Seerr table](#seerr-or-overseerr). Use `/sonarr` as **URL Base**.
2. Click **Test**, pick a root folder and quality profile, then save.
3. Add a Radarr server with the Radarr-side key and `/radarr`.

Through a reverse proxy or Cloudflare, use port `443` with **Use SSL** on.

| Symptom | Fix |
|---|---|
| **Test** times out on port 7878 or 8989 | Change **Port** to `6262`, or `443` through a proxy. |
| **Test** fails with 401 | **URL Base** is empty, or the key is the other side's. |
| **Test** fails with 404 | The feature is off, or **URL Base** is wrong. |

The calls Agregarr's test makes have been checked against HolyArrs. Agregarr itself has not been tried.

## Bazarr

1. In Bazarr, open **Settings > Sonarr**.
2. Enter your HolyArrs host and port, `/sonarr` as the URL base, and the Sonarr-side key.
3. Click **Test**, then save.
4. Repeat in **Settings > Radarr** with `/radarr` and the Radarr-side key.
5. Turn Bazarr's live feed off. HolyArrs has none; its scheduled sync finds new files.

The built-in subtitle search is held back in this release, so use Bazarr for subtitles.

<details class="ha-more"><summary>What syncs and what doesn't</summary>

| Works | Detail |
|---|---|
| Library sync | Every show and movie with the main Version's file: path, size, release name, languages, quality, video codec. Items without a file are skipped. |
| Pictures | Posters and wide pictures from HolyArrs. |
| Rescans | After a subtitle change, HolyArrs looks at that title's folder again. |
| Folders and tags | Read for Bazarr's health checks. |

| Doesn't work | Instead |
|---|---|
| Live updates | Scheduled full sync and subtitle search. |
| Folder browser in path mapping | Type paths by hand. |
| Grab history | Subtitle sites that need the indexer page link can't use it. |
| Webhooks into Bazarr | Scheduled sync. |

</details>

## Prowlarr

Prowlarr fills your HolyArrs Sources from its indexers. Each indexer becomes one Newznab or Torznab Source pointing at Prowlarr.

The easiest way is **Link** on the **Prowlarr or Jackett** card in **Settings > Sources**. It adds the apps in Prowlarr for you: a Sonarr app for shows, a Radarr app for movies and a Lidarr app for music, one for each part you have on. Prowlarr then sends each app only the indexers that have its categories, so your music indexers become music Sources. The steps below add the Sonarr and Radarr apps by hand.

1. In Prowlarr, open **Settings > Apps**.
2. Add a **Sonarr** app for shows, a **Radarr** app for movies, or one of them.
3. Fill in the fields below.
4. Click **Test**, then **Save**. Prowlarr writes its indexers into HolyArrs.
5. Open **Sources** in HolyArrs. You should see the new Sources, paused. Resume the ones you want.

| Field | Sonarr app | Radarr app |
|---|---|---|
| Prowlarr server | Prowlarr's address as HolyArrs reaches it, such as `http://prowlarr:9696` | same |
| Sonarr / Radarr server | `http://your-server:6262/sonarr` | `http://your-server:6262/radarr` |
| API key | Sonarr-side key | Radarr-side key |

The key's maker must be allowed to change settings and manage the Library, or Prowlarr gets 403.

<details class="ha-more"><summary>How synced Sources behave</summary>

| Topic | Behaviour |
|---|---|
| Paused again | When Prowlarr moves a Source to another address, or turns local network access back on after you turned it off. |
| Local network | Prowlarr Sources may reach the local network. Other Sources need their own **May reach the local network** tick. |
| Used | Address and feed path, key (stored encrypted, shown masked), categories, least seeders, priority, the feed, automatic search and hand search switches, and the seed ratio, seed time and season pack or discography seed time, which become the Source's seeding goal. |
| Stored only | Tags and other values, kept so the next sync sees no change. |
| Your edits | Prowlarr puts its own name, address, categories and priority back at its next full sync. |
| Removing | Removing an indexer in Prowlarr removes its Source. Prowlarr never touches Sources you added by hand. |
| Both sides | One indexer sent to both makes 2 Sources. A taken name gets "(shows)" or "(movies)" added. |
| Testing | Each Test and save asks Prowlarr's feed for its capabilities. If that fails, Prowlarr's force save still makes the Source, paused. |

</details>

## Unpackerr

You don't need it. HolyArrs unpacks RAR sets itself during import, and imports only the files the download listed, so files Unpackerr unpacks beside them are never imported.

If you run it anyway, point its Sonarr and Radarr entries at `/sonarr` and `/radarr` with the keys. It reads the download list: a finished download waiting for import shows as completed with its folder; after import it leaves the list. Unpackerr changes nothing in HolyArrs.

## InfiniDysk

InfiniDysk can ask the Arr that imported a file for a replacement when the file loses articles on Usenet. With HolyArrs, that Arr is HolyArrs.

1. In HolyArrs, add InfiniDysk as a SABnzbd Downloader, so downloads go through it.
2. In InfiniDysk, add a **Sonarr** instance with your HolyArrs address and `/sonarr`, and the Sonarr-side key. Add a **Radarr** instance with `/radarr` and the Radarr-side key.
3. In HolyArrs, turn on **Let these apps delete files** in Settings > API. InfiniDysk deletes a broken file when no replacement comes in time; with the switch off, that step is refused.
4. InfiniDysk should list HolyArrs' SABnzbd Downloader as its client and confirm it. It confirms it by having HolyArrs test the client at a changed URL base; HolyArrs sends the Downloader's key only to that Downloader's own host and port.

When a file breaks, InfiniDysk finds the import in History by its download and file. It then marks the grab failed: HolyArrs turns that release down and searches the episodes or the movie again. If nothing is grabbed in time, InfiniDysk deletes the file and asks for a search itself.

Episodes from season packs imported before HolyArrs kept the episode of each file cannot be matched. InfiniDysk reports those files as not owned by any Arr.

## Helmarr

Helmarr is a phone app for Sonarr and Radarr. Add HolyArrs to it as both.

1. In Helmarr, add a **Sonarr** instance with your HolyArrs address, `/sonarr` as the URL base and the Sonarr-side key.
2. Add a **Radarr** instance with `/radarr` and the Radarr-side key.
3. Open each instance. You should see your shows and movies.

Searching and adding titles, the calendar, the download list, History, episode files, disk space and health all work. History lists sends to a Downloader, imports, failures and renames. Push alerts work: Helmarr adds its own hook, and HolyArrs tells it about grabs, imports, upgrades, renames, titles added or deleted, deleted episode files, health problems and fixes, and items that need a decision. Application updates are not sent: HolyArrs is updated with its image.

## Homepage

1. Add the Sonarr widget with `http://your-server:6262/sonarr` and the Sonarr-side key.
2. You should see the show count, the download list, aired episodes with no file, and the calendar. Lists show 10 per page, newest first.

The Radarr side answers the same lists as the Sonarr side: movies with no file (`/wanted/missing`), movies by release date (`/calendar`), the download list (`/queue/details`), its counts (`/queue/status`) and what is wrong (`/health`). Lists show 10 per page. A movie that is not out yet is listed as missing too, as in Radarr. The Homepage Radarr widget asks for the movies and the download list and its counts each time it draws, and HolyArrs answers all of them. It has not been tried against HolyArrs itself yet.

For the Lidarr widget, use `http://your-server:6262/lidarr` and the Lidarr-side key. The widget shows the Library artist count, wanted album count, and music download count.

### Monitoring

- To see if HolyArrs is up, point Uptime Kuma or another monitor at `/healthz` on the main address. It answers without a key.
- To list problems the way Sonarr and Radarr do, call `/sonarr/api/v3/health` or `/radarr/api/v3/health` with the key. A healthy HolyArrs gives an empty list. Each problem is a warning or an error with the same text as the Health page.

## Related

- [Old-app API](../reference/old-app-api/)
- [Old-app API limits](../reference/old-app-api-limits/)
- [Requests](../requests/)
