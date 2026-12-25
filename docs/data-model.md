# Data types

This page says what the types of `sonarr` and `radarr` hold, and what Sonarr 4, Sonarr 5 and Radarr each leave out. Read it if your code reads episode numbers, file details, history or the queue, or runs against both versions of Sonarr. Every field is listed on [pkg.go.dev](https://pkg.go.dev/github.com/cplieger/arrapi/v4).

## Both versions of Sonarr

Package `sonarr` returns the same types from Sonarr 4 and Sonarr 5. What Sonarr 4 does not send stays empty:

| Field | Sonarr 4 | Sonarr 5 |
| --- | --- | --- |
| `Series.Order` | always `{Type: "official", Official: true}`: it knows no other order | the order chosen for the series |
| `Series.Language`, `OriginalTitle`, `Translations` | empty | filled |
| `Series.IDs.AniList` | empty | the ids Sonarr knows |

`Info.API` tells the two apart: `arrapi.APIv3` or `arrapi.APIv5`.

## Which server it is

`Info` holds everything the servers offer that could help to tell one install from another. None of it identifies an install:

- `Started` is when the process began. The same value as before means the same server and the same database. Another value means nothing, since every restart gives one.
- `Name` is a setting, and two servers can have the same.
- `DataFolder` is a path in the server's own view, the same in every container of one image.

The other fields of the servers' status answer say less: the operating system, the kind, version and migration number of the database, the package, the branch, the URL base. To learn whether it is another install, compare what its ids stand for: the same id with another TheTVDB or TMDB number.

## Episode orders

`Season`, `Number` and `EpisodeFile.Season` are numbers in the series' own order.

- `Type` is Sonarr's word, such as `official`, `dvd`, `alternate` or `alttwo`.
- `Name` is the order's name, such as "DVD Order" or "Superfan Order". It is empty from Sonarr 4, and from Sonarr 5 until it has refreshed the series once since its update.
- `Official` says that the numbers are those of TheTVDB's aired order. An order Sonarr does not name is never official.

The same word stands for different orders: `alttwo` is "Superfan Order" for The Office and "3 Episode Order" for Shogun. So compare `Name`.

In another order than the aired one, Sonarr does not tell the aired numbers, and `Absolute` is 0. Find those at TheTVDB, by `Series.IDs.TVDB` and `Episode.TVDBID`. `TVDBID` is 0 until Sonarr has refreshed the series with it.

## Episodes and files

- `Episodes` reads every episode of a series, with `HasFile` and `FileID`.
- `EpisodesWithFiles` also sets `File`.
- `EpisodeFiles` reads the files alone, a smaller answer for a long series. Join them by `Episode.FileID`.

A file with several episodes stands at each of them with the same `FileID`. For a series Sonarr does not have, the first two return an empty list, because Sonarr answers so, and the third a 404.

`HasFile` without `File` means that the server knows of a file and did not send it, and not that there is none. Sonarr 5 before 5.0.0.2701 answers `EpisodesWithFiles` with a 500 while an episode names a file whose entry is gone.

`MediaInfo.AudioLanguages` has the language of every audio track that names one, in their order, in lower case, repeats kept. Tracks without a language or with `und` are left out on every server, so an index in the list is no track number. Sonarr 4 sends the languages as one text, Sonarr 5 one entry per track, and Radarr both.

`Revision` is what the server read from the release's name at the import: `Version` 1 is the first one, and a `v2`, PROPER or REPACK raises it. It stays when the file is renamed. It is nil if the server has none.

## History

- `HistorySince` reads every event from a time on, the oldest first. `HistoryForSeries` and `HistoryForMovie` read those of one series or movie, the newest first.
- Each takes the events to keep, or none for all. They are picked out after the answer came, since the servers can filter by one alone.
- The servers leave out the events of what they have no more: a deleted series, episode or movie takes its events along.
- For a movie Radarr does not have, the list is empty. For a series Sonarr does not have, there is a 404.
- Sonarr writes one record per episode, so the grab of a season pack is several records with one `DownloadID`.

The numbers of `EventType` are the servers' own, and Radarr's are not Sonarr's: use the constants of the right package. An event that is not known here has the number 0, and the record is still there.

`DownloadID` joins the grab, the queue item and the later import or failure of one download. `GUID` and `InfoURL` are only on a grab. `Indexer` is there too, and on a failed or ignored download from Radarr and Sonarr 5. `Message` says why a download failed or was ignored.

## Queue

`Queue` reads the whole queue: downloads the server follows, known or not, and releases it holds back, for example until a delay has passed. The servers ask their download clients about once a minute, and 5 seconds after a grab.

- Each download is one item. Sonarr 4 writes one row per episode, and rows with the same `DownloadClient` and `DownloadID` are joined here.
- A release held back has no `DownloadID` and no `State`. Sonarr 4 lists it once per episode, Sonarr 5 once.
- `State` is empty for a state that is not known here.
- `Messages` says, for example, why a download is not imported.
- `SeriesID` or `MovieID` is 0 for a download the server cannot match.

## Releases

`SeasonReleases`, `EpisodeReleases` and `MovieReleases` make the server search its indexers, and return what they offer in the server's order, the best first.

- `GUID` and `IndexerID` are what `Grab` takes.
- `Approved` says that the server would grab it by itself, `TemporarilyRejected` that it would wait, and `Rejected` that it would not. `Rejections` has the reasons.
- `MappedSeriesID` with `MappedEpisodes`, or `MappedMovieID`, is what the server takes the release for.

A release has no download link: see [How arrapi protects the API key](security-model.md).

## Tags, links and posters

- `arrapi.TagIDs(tags, labels...)` returns the ids of the tags with those labels, without regard to case and spaces around them. It returns nil only if no label is given. If labels are given and no tag has them, the result is empty and not nil, so a filter that matches nothing stays visible.
- `arrapi.HasAnyTag(itemTags, ids)` says whether a series or movie has one of them.
- `Series.WebURL(address)` and `Movie.WebURL(address)` are the page in the server's own web interface.
- `Poster` reads the poster's bytes with the key, so that a page never needs it.

## How the types stay right

The tests check every field that is read, and every request that is sent, against the OpenAPI document of its server:

| Server | Document |
| --- | --- |
| Sonarr 4 | branch `v4-develop`, `src/Sonarr.Api.V3/openapi.json` |
| Sonarr 5 | branch `develop`, `src/Sonarr.Api.V5/openapi.json` |
| Radarr | branch `develop`, `src/Radarr.Api.V3/openapi.json` |

They also fail when a document of Sonarr starts to hold a field that only the other version had. If a document cannot be loaded, they use the copy on this repository's branch `schema-mirror`, which a workflow refreshes daily. `go test -short` leaves these tests out.

`testdata` holds answers recorded from Sonarr 4.0.20.3014, Sonarr 5.0.0.2941 and Radarr 6.4.4.10685, reduced to the fields that were read then, with invented names, ids and paths. `testdata/built` holds answers written by hand after the servers' source: searches, because a recorded one would count at the indexers, and full status answers.
