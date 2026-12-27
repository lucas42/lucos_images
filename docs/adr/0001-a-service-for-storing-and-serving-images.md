# ADR-0001: A service that stores images with their provenance and serves them to other systems

**Date:** 2026-12-28
**Discussion:** [lucas42/lucos_media_import#241](https://github.com/lucas42/lucos_media_import/issues/241)

## Context

lucOS systems want to show images of music: album covers and photos of artists.

- **Artist photos** are 246 files on the NAS, served publicly by `lucos_static_media`. That was set up quickly when the BBC closed its music site, and was only meant to be temporary. Other systems build the URLs themselves from an artist's MusicBrainz ID (MBID).
- **Album art** exists only inside music files, or as image files next to them on the NAS. In a random sample of 200 tracks, 68 had some. No other system can see it.

lucas42 chose a new service on avalon over hosting the images from the NAS. The four options are compared in [this comment](https://github.com/lucas42/lucos_media_import/issues/241#issuecomment-8129826456), with [a correction](https://github.com/lucas42/lucos_media_import/issues/241#issuecomment-8132845205).

He also set one requirement: **provenance must be tracked from the start**, because it's hard to add afterwards. The artist photos show why. None of the 247 files (246 photos and a placeholder) has any embedded information about its source, so everything we know about where they came from is in people's memories.

## Decision

### 1. One service, for storing and serving images

`lucos_images` runs on avalon at `images.l42.eu`. It stores images, records where each one came from, and serves them. In this version it doesn't choose which image to show for something, fetch images from other websites, or have any web pages.

### 2. No image is stored without provenance

An image has one or more **provenance records**. A request to add an image must include one, and the image and its record are saved in a single transaction. If the record is missing or incomplete, the request is refused.

One image can have several records, because the same cover is often found in every track on an album. Sending the same image, method and source again doesn't add a duplicate.

Each record keeps two questions apart, because we can usually answer the first but not the second:

| Question | Field | Required? | Meaning |
|---|---|---|---|
| **Where did we get this file?** | `method` | Yes | `embedded-in-audio`, `file-beside-audio` or `manual-import` |
| | `source_uri` | Yes | The exact file we took it from, such as the track's URL |
| **Where did it come from originally?** | `origin` | Unless unknown | The shop, website or person that supplied it |
| | `origin_certainty` | Yes | `known`, `inferred` or `unknown` |
| | `origin_evidence` | Yes | Why we believe that, or what we checked if it's unknown |
| **Who made it, and how may it be used?** | `credit`, `licence` | No | Left empty if we don't know. Empty never means it's free to use |
| **Who recorded this?** | `recorded_by`, `recorded_at` | Set by the service | The client system, taken from its key, and the time |

**"Unknown" has to be stated, never left blank.** A sender that doesn't know the origin must set `origin_certainty` to `unknown` and say what it checked. Leaving out `origin` without that is an error.

**Records are only ever added.** Nothing in the API changes or deletes one. If we learn more later, that's a new record. Text fields have a maximum length, because a sender's mistakes can't be tidied up afterwards.

### 3. What we record for the first images

| | Artist photos | Album art |
|---|---|---|
| `method` | `manual-import` | `embedded-in-audio` or `file-beside-audio` |
| `source_uri` | The photo's current `staticmedia.l42.eu` URL | The URL of the track, or of the image file beside it |
| `origin` | BBC Music website | The shop, if the track is in that shop's folder (such as Bandcamp) |
| `origin_certainty` | `inferred` | `inferred` if there's a shop, otherwise `unknown` |
| `origin_evidence` | lucas42's description of why the collection was made, and the files' dates (December 2020) | The folder it was in, or that it wasn't in a known shop's folder |
| `credit`, `licence` | Empty: the files don't say | Empty |

A shop is only `inferred` because a file's artwork can be changed after it's bought.

### 4. The original file is always kept

The service stores the exact bytes it was sent, and separately a version for the web: a JPEG, at most 1,000px on its longest side, with all metadata removed. An image is never enlarged.

Only the web version is served. Originals are stored apart from it, where no route can read them. They're kept because they may contain credits that conversion removes, and so that better web versions can be made later.

### 5. URLs

| URL | Who can use it | What it does |
|---|---|---|
| `GET /images/{id}.jpg` | Anyone | Serves an image. Its content never changes, so it can be cached permanently |
| `GET /artists/{mbid}.jpg` | Anyone | Serves the photo for an artist, cached for a day. If there isn't one, returns a 404 with the placeholder image as its body, as now |
| `GET /provenance/{id}` | `images:read` | Returns the image's details and provenance as JSON |
| `POST /images` | `images:write` | Adds an image and a provenance record. Returns the image's URL |
| `POST /originals/{sha256}/provenance` | `images:write` | Adds a record to an image we already hold, so that the file isn't sent again. Returns the image's URL, or a 404 if we don't have it |

- `{id}` is 128 random bits, so it can't be guessed. The service finds duplicates by the SHA-256 of the original, which it never publishes.
- **Public images and private provenance have separate paths**, so access never depends on how a URL ends. Under `/images/`, anything that isn't exactly a well-formed ID and `.jpg` gets a 404. Tests cover near misses, such as a trailing slash, `.JPG` and encoded characters.
- `{mbid}` must be a valid UUID, checked before it's used for anything.
- **There's no public list of images.**
- **Provenance isn't public**, because it includes the locations of files in the music library.
- Only the two public image URLs allow requests from any origin (CORS `*`). The music player's offline cache needs that.

### 6. Access

- `images:write` is held by `lucos_media_import`, through a linked credential. The server enforces the scope, and only accepts the token part of a `CLIENT_KEYS` entry (see [lucas42/lucos#351](https://github.com/lucas42/lucos/issues/351)).
- `images:read` is for people and agents checking provenance, through aithne.
- The key for adding images can't be used to read provenance.

### 7. Withdrawing an image

An image can be withdrawn with a command run inside the container, for example if a rights holder complains. There's no API for it.

- Both files are deleted, and the image's URL returns a 410 (gone).
- Its database row, SHA-256 and provenance are kept, along with the date and reason. If the same file is sent again, it's refused.
- A withdrawn artist photo is replaced by the placeholder.
- The command doesn't change other systems. Any `img` tag that links to the image has to be removed by hand.

### 8. Handling images safely

Images come from outside lucOS, so they aren't trusted.

- Check the key before reading the request body. Limit the body to 10MB, and images to 16 million pixels, checked before decoding.
- Accept only JPEG and PNG, identified by content and not by name.
- Decode one image at a time, in a container with a memory limit, no root access, and no access to the NAS. The limit is tested with a progressive JPEG of the maximum size, which needs the most memory.
- Never accept a file name, path or URL to fetch from the client.
- Serve every image with `X-Content-Type-Options: nosniff`.

### 9. Built in Go, with SQLite

- **Go's image decoders are memory-safe.** The riskiest job here is reading untrusted images. Most other languages, Python included, use C libraries for that, where a bug can let an attacker run code.
- **They read our images.** Go's standard decoders read all 247 artist files and 83 of a sample of 85 covers. The other two weren't images: one was empty, and one was four zero bytes.
- **lucOS already has services like this.** `lucos_aithne` and `lucos_media_metadata_api` are both in Go with SQLite, and can be used as a guide for keys, scopes and logins.

### 10. Storage and backups

There are two volumes, both backed up daily by `lucos_backups` as full snapshots:

- **`lucos_images_db`**, the SQLite database, paused while it's backed up.
- **`lucos_images_files`**, the originals and web versions. Files are never changed after they're written, so it doesn't need pausing.

A file is written before the database refers to it. If something fails in between, the worst case is an unused file.

Judging by the sample, I'd expect less than 1GB in total: up to about 5,000 images averaging 114KB, plus their web versions.

### 11. Health

`/_info` reports a problem if any image has no provenance record, or if a stored file is missing. It also counts images by `origin_certainty`, so we can see how many have an unknown origin. Withdrawn images don't count as missing.

`/_info` is public, so it gives **counts only**. It never includes an image ID, hash, source or file path, not even in `debug` or `techDetail`. Those details go to the container's log instead.

### 12. How other systems use it

- **`lucos_media_import`** sends the art it finds during its scans, then saves the returned URL in the track's `img` tag. It prefers embedded art to a file beside the track. If `lucos_images` can't be reached, the track is still imported, and the next weekly scan tries again. If an image is refused because it was withdrawn, the track is left without one.
- **`lucos_media_metadata_api`** stores that tag, and publishes it as `foaf:depiction`.
- **`lucos_media_manager`** and **`lucos_arachne`** use the track's `img` if there is one. For artist photos, they change host name and keep the same path.
- **The existing artist photos** are added by a one-off command run inside the container, not through the API.

The `/artists/` folder in `lucos_static_media` is removed once nothing uses it. That service stays for now, as it also holds the default images that the music player uses.

## Consequences

### Positive

- Every image has a stated source, or a stated reason why we don't know it.
- Other systems use an API, and don't need to know where files are on the NAS.
- New images are backed up automatically.
- A bug in handling an image can't expose the music library, or any other system's keys apart from those this service checks.

### Negative

- It's another service to run and keep up to date, for a Low priority need.
- **Most provenance will be weak at first.** We'll know which file each image came from, but the original source will often be `inferred` or `unknown`. This design makes that visible, but can't fix it.
- **Anyone with an image's URL can load it**, although covers are usually copyrighted. Anyone can also test whether we have a photo of a particular artist, because MBIDs are public. That's still less than today, when all the artist photos are listed publicly.
- Keeping originals roughly doubles the storage needed.
- Go ignores embedded colour profiles, so a few covers may look slightly different. In the sample, 4 of 85 had a profile.
- avalon has one disk. After a failure, images added since the last nightly backup would be lost. Album art would only return if the tracks' `img` tags were cleared first, because scans only fill in missing tags.
- The first full scan will update several thousand tracks, and each update notifies three other systems. It may need spreading out.
- Withdrawing an image can't recall copies already in browsers, music players or older backups. It also only blocks that exact file, so a slightly different copy of the same cover would be accepted.
- If the key for adding images leaked, someone could add false provenance that can't be deleted. `recorded_by` would help to find it.

## Alternatives considered

- **Hosting from the NAS**, through `lucos_static_media`, `lucos_private` or a new service on xwing. See the comparison linked above.
- **One free-text provenance field.** Quicker, but we couldn't count the images with an unknown source, or tell a guess from a fact.
- **Making provenance optional, to be filled in later.** That's how the artist photos ended up with none.
- **Keeping provenance in `lucos_media_metadata_api`.** It only knows about music, and one image can belong to many tracks. The record could also get separated from the image.
- **Storing provenance as RDF from the start.** Nothing would read it yet. These fields should convert to a standard vocabulary, such as the W3C's PROV, when something does.
- **Keeping only the web version.** It would halve the storage, but destroy any credits inside the file.
- **Names based on the image's content.** Someone could hash well-known covers to find out which ones we have. A secret would prevent that, but random names are simpler now that there's a database.
- **Python with Pillow**, as in `lucos_photos`. It supports more formats and handles colour profiles, but it decodes images in C.
- **Requiring a login to load images.** Every viewer would need a new permission, and the music player's offline cache would need changes, all to protect album covers.

## Deferred work

- [#1](https://github.com/lucas42/lucos_images/issues/1): investigate the extra images in the 2024 archive.
- [#2](https://github.com/lucas42/lucos_images/issues/2): choose the most relevant image for any item.
- [#3](https://github.com/lucas42/lucos_images/issues/3): keep our own copies of images from other websites.
- [#4](https://github.com/lucas42/lucos_images/issues/4): consider fanart.tv as a source.
- [#5](https://github.com/lucas42/lucos_images/issues/5): support private images.
- [#6](https://github.com/lucas42/lucos_images/issues/6): describe what images show, and publish that as RDF.
