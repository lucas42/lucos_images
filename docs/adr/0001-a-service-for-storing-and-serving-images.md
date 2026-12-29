# ADR-0001: A service that stores images with their provenance and serves them to other systems

**Date:** 2026-12-28
**Discussion:** [lucas42/lucos_media_import#241](https://github.com/lucas42/lucos_media_import/issues/241)

## Context

lucOS systems want to show images of music: album covers and photos of artists.

- **Artist photos** are 246 files on the NAS, served publicly by `lucos_static_media`. That was set up quickly when the BBC closed its music site, and was only meant to be temporary. Other systems build the URLs themselves from an artist's MusicBrainz ID (MBID).
- **Album art** exists only inside music files, or as image files next to them on the NAS. In a random sample of 200 tracks, 68 had some. No other system can see it.

lucas42 chose a new service on avalon over hosting the images from the NAS. The four options are compared in [this comment](https://github.com/lucas42/lucos_media_import/issues/241#issuecomment-8129826456), with [a correction](https://github.com/lucas42/lucos_media_import/issues/241#issuecomment-8132845205).

He also set one requirement: **provenance must be tracked from the start**, because it's hard to add afterwards. The artist photos show why. None of the 247 files (246 photos and a placeholder) has any embedded information about its source, so we only know where they came from because lucas42 remembers: all of them, placeholder included, are from the old BBC Music website (Project Elvis).

## Decision

### 1. One service, for storing and serving images

`lucos_images` runs on avalon at `images.l42.eu`. It stores images, records where each one came from, and serves them. In this version it doesn't choose which image to show for something, fetch images from other websites, or have any web pages.

### 2. No image is stored without provenance

A request to add an image must include its provenance. The image and its provenance are saved in a single transaction, and the request is refused if anything is missing.

| Field | Set by | Meaning |
|---|---|---|
| `source_uri` | Client | The exact file we took the image from: the track it was embedded in, or the image file itself |
| `provenance` | Client | Where the image came to us from, such as `bandcamp`. If we don't know, this must say `ambiguous`. It can't be left out |
| `source_system` | Service | Which system sent it, taken from the key it used |
| `uploaded_at` | Service | When it was uploaded |

`provenance` uses the same values as the `provenance` tag in `lucos_media_metadata_api`, including `ambiguous`, which that system already uses for a source that isn't clear. There are two new values, only used for images: `bbc-music`, and `self-made` for images lucas42 made himself.

One image can have several provenance records, because the same cover is often found in every track on an album. Sending the same details again doesn't add another record.

The API can add records, but can't change or delete them. That's a limit on the API's clients, not a permanent rule about the data: a future migration could change existing records.

### 3. What we record for the first images

| | `source_uri` | `provenance` |
|---|---|---|
| **Album art inside a track** | The track's URL | The shop whose folder the track is in, otherwise `ambiguous` |
| **Album art in a folder** | The image file's URL | The shop whose folder it's in, otherwise `ambiguous` |
| **Artist photos**, and the placeholder for a missing one | The image's current `staticmedia.l42.eu` URL | `bbc-music`, as lucas42 has confirmed |
| **Default images** | The image's current `staticmedia.l42.eu` URL | `self-made`, as lucas42 has confirmed |

`lucos_media_import` already works out a track's shop from its folder. It uses the same folder mapping for tracks and for art, so the two can't disagree.

### 4. The original file is always kept

The service stores the exact bytes it was sent, and separately a version for the web. That's at most 1,000px on its longest side, with all metadata removed. It's a PNG if the original has transparency, as the default images do, and otherwise a JPEG. An image is never enlarged.

Only the web version is served. Originals are stored apart from it, where no route can read them. They're kept because they may contain credits that conversion removes, and so that better web versions can be made later.

### 5. The API

| Request | Scope | What it does |
|---|---|---|
| `GET /images/{sha256}` | `images:read` | Serves the web version of an image |
| `PUT /images/{sha256}` | `images:write` | Adds the image if we don't have it, and its provenance if that's new. Returns the image's URL |

**An image's ID is the SHA-256 of its original file.** A client can work that out for itself, so adding an image takes one request, which is safe to repeat. The client doesn't need to check first whether we already have the image. The service refuses a file that doesn't match its ID.

A client always sends the file. If the samples are typical, that's about 0.5GB for each weekly scan. If that proves too much, a way to skip files we already have can be added later.

Artist photos and default images are ordinary images, with no endpoints of their own. Section 10 covers how other systems find the right one.

An ID that isn't exactly 64 lowercase hexadecimal characters gets a 404, before it's used in a file path. The web version of an image can be cached for a year, but only by the browser that requested it (`Cache-Control: private`).

### 6. Access

**Every image needs a login**, using the same method as `lucos_private` does for tracks: a linked credential from `lucos_creds`, sent as basic auth.

| System | Scope |
|---|---|
| `lucos_media_import` | `images:write` |
| `lucos_media_seinn` | `images:read` |
| `lucos_arachne` | `images:read` |

These are the clients planned when this was decided, not a complete list of all future ones.

- The service enforces the scopes, and only accepts the token part of a `CLIENT_KEYS` entry (see [lucas42/lucos#351](https://github.com/lucas42/lucos/issues/351)).
- The key is checked first, so the response doesn't show whether an image exists.
- Like `lucos_private`, it allows requests from any origin (CORS `*`) with an `Authorization` header, and answers `OPTIONS` requests without a key. Browsers need both for the music player to send its credential.
- `lucos_media_seinn` sends its credential to the browser of anyone allowed to use it. It already does this for tracks. That's why its key can only read images.

**A credential is only ever sent to `lucos_images`.** An image's URL comes from a tag that could be edited to point anywhere. So before sending its credential, a system parses the URL and checks that its origin is exactly that of `lucos_images` (`https://images.l42.eu` in production). Any other image is loaded without a credential.

Nothing needs to read provenance through the API yet, so there's no endpoint for it. It's in the database, and an endpoint can be added when something needs one.

### 7. Handling images safely

Images come from outside lucOS, so they aren't trusted.

- Check the key before reading the request body. Limit the body to 10MB, and images to 16 million pixels, checked before decoding.
- Accept only JPEG and PNG, identified by content and not by name.
- Decode one image at a time, in a container with a memory limit, no root access, and no access to the NAS. The limit is tested with a progressive JPEG of the maximum size, which needs the most memory.
- Never accept a file name, path or URL to fetch from the client. `source_uri` is only stored, and has a maximum length.
- Serve every image with `X-Content-Type-Options: nosniff`.

### 8. Built in Go, with SQLite

- **Go's image decoders are memory-safe.** The riskiest job here is reading untrusted images. Most other languages, Python included, use C libraries for that, where a bug can let an attacker run code.
- **They read our images.** Go's standard decoders read all 247 artist files and 83 of a sample of 85 covers. The other two weren't images: one was empty, and one was four zero bytes.
- **lucOS already has services like this.** `lucos_media_metadata_api` is also in Go with SQLite, and can be used as a guide for keys and scopes.

### 9. Storage, backups and health

There are two volumes, both backed up daily by `lucos_backups` as full snapshots:

- **`lucos_images_db`**, the SQLite database, paused while it's backed up.
- **`lucos_images_files`**, the originals and web versions. Files are never changed after they're written, so it doesn't need pausing.

A file is written before the database refers to it. If something fails in between, the worst case is an unused file.

Judging by the sample, I'd expect less than 1GB in total: up to about 5,000 images averaging 114KB, plus their web versions. If backups of the files ever become a problem, the web versions could move to their own volume with lighter backups, as they can be made again from the originals.

`/_info` reports a problem if any image has no provenance, or if a stored file is missing. It's public, so it gives **counts only**, and never an ID, source or file path. Those go to the container's log.

### 10. How other systems use it

> **Partly replaced by [`lucos_media_metadata_api` ADR-0003](https://github.com/lucas42/lucos_media_metadata_api/blob/main/docs/adr/0003-match-images-to-albums-and-only-fill-in-missing-ones.md) (2026-12-28):**
>
> - `lucos_media_metadata_api` matches covers to albums, not `lucos_media_import`.
> - `lucos_media_import` only fills in missing images, for both tracks and albums. It never replaces or removes one.
> - A track's `img` is sent with its other tags, not in its own request.

Images belong to one of three things, each with its own record in `lucos_media_metadata_api`: a track, an album or an artist.

**Art embedded in a music file belongs to the track.** For every file it scans, `lucos_media_import` sends the art to `lucos_images`, then sets the track's `img` tag to the URL it gets back.

- **It sets `img` on every scan, whether or not the track already has one**, so the tag always matches the file. If the file no longer has any embedded art, the tag is removed. `lucos_media_metadata_api` already does nothing when the value hasn't changed.
- That needs its own request. The importer's existing request asks the API to fill in only missing tags, to protect changes made by hand, and that stays as it is for the other tags.

**An image file in a folder belongs to an album.** Album records get a new `image` field. Once the weekly scan has finished, `lucos_media_import` looks at each folder that has both music and images, and matches it to an album using the tracks inside it. A folder matches an album only if both of these are true:

- More than half of the music files in the folder are on that album.
- More than half of that album's tracks are in the folder.

So a folder can't match two albums, and an album can't match two folders. If nothing matches, no album gets the image, and the folder is listed in the log.

The tracks are used because folder names aren't reliable: in the live library, only 24 of 264 folders have exactly the same name as an album. The second condition is needed because `lucos_media_metadata_api` has one album record for each name, so "Greatest Hits" covers records by several artists.

If a folder has several images, the one named as the cover, folder or front is used. If none is, and there's more than one image, none is used. Images in a subfolder with no music, such as `covers`, are ignored for now.

On live data, these rules give an image to 239 albums, which have 2,920 tracks between them. Of the other 25 folders, 19 don't match an album and 6 have no clear front cover.

As with tracks, an album's `image` is set again every week, and removed if there's no longer a match. A new folder's image is added by the next weekly scan, not straight away.

**For both tracks and albums:**

- These images aren't for editing by hand, because the next scan would undo it.
- Nothing is removed because of an error. If a file can't be read or `lucos_images` can't be reached, the existing image is left alone, and the next weekly scan tries again. Albums' images are only removed if every folder could be listed, and every request to `lucos_media_metadata_api` worked.

**A photo of an artist belongs to the artist.** `lucos_media_metadata_api` already has a record for each artist, and that gets a new `image` field too.

- It also works for the many tracks with no MusicBrainz ID. Only 2,334 of 14,786 have one.
- The existing photos are added by a one-off script, which uses the tracks' MBIDs to find each photo's artist. If an MBID could mean more than one artist, the script lists it for a person to decide.
- Scans don't change it, as the photos aren't in the music library.

Wherever `lucos_media_metadata_api` returns a track, it includes the images of its album and artist. All three kinds are published as RDF (`foaf:depiction`).

**Showing images:**

- **`lucos_media_manager`** uses the first it finds of the track's `img`, its album's `image`, its artist's `image`, and the default image. It no longer builds URLs from MBIDs. In the longer term, that choice should move into `lucos_images`, so that every system makes it the same way ([#2](https://github.com/lucas42/lucos_images/issues/2)). That isn't part of this version.
- **`lucos_media_seinn`** sends its credential when it loads an image, as it does for tracks. That covers saving images for offline use, the image on the page, and the artwork it gives to the device's media controls.
- **`lucos_arachne`** finds images from the RDF. Its server fetches them with its own credential and passes them to the browser, so people using it don't need another permission.

**The default images** (`music-pic.png` and `music-error.png`) move here too. `lucos_media_manager` and `lucos_media_seinn` refer to them by ID. The player needs to have saved the error image in advance, as it may be offline when it's needed.

The placeholder for a missing artist photo moves as well. Nothing in this version uses it, but it may be useful later, for example on an artist page in `lucos_media_metadata_manager`.

The `/artists/` folder and the default images are removed from `lucos_static_media` once nothing uses them. That service has to stay, because `lucos_time` gets its videos from it.

### 11. Removing an image

> **Replaced by [ADR-0002](0002-remove-images-with-a-command-and-tell-loganne.md) (2026-12-28):** images will be removed with a command. Until [#22](https://github.com/lucas42/lucos_images/issues/22) is live, they're still removed by hand, as described here.

There's no feature for this. The README will explain how to delete an image's files and database rows by hand, and that `lucos_media_import` will send it again unless the art is removed from the music file too. If removing images turns out to be a regular need, we can build something then.

## Consequences

### Positive

- Every image has a stated source, or says that we don't know it.
- Images can only be loaded by systems with a credential. Today, all the artist photos are public.
- Sending an image again is always safe. If one is lost, the next weekly scan restores it with the same URL.
- Every track by an artist can show that artist's photo, not only those with an MBID.
- Tracks without art of their own can show their album's cover.
- Other systems use an API, and don't need to know where files are on the NAS.
- A bug in handling an image can't expose the music library, or any other system's keys apart from those this service checks.

### Negative

- It's another service to run and keep up to date, for a Low priority need.
- **Most provenance will be weak at first.** We'll know which file each image came from, but often not where it came from before that. This design makes that visible, but can't fix it.
- `provenance` doesn't say how sure we are. A cover in a shop's folder is recorded as from that shop, though someone could have changed it since. `source_uri` shows what that was based on.
- **More systems have to change than if images were public**: `lucos_media_seinn` and `lucos_arachne` both need a credential and new code to load images.
- Anyone who can use `lucos_media_seinn` can get its credential, and load any image whose ID they know. They can't list images.
- Keeping originals roughly doubles the storage needed.
- Go ignores embedded colour profiles, so a few covers may look slightly different. In the sample, 4 of 85 had a profile.
- avalon has one disk. After a failure, images added since the last nightly backup are missing until the next weekly scan.
- **Some covers on disk won't be used**: those in folders which don't match an album, and those in `covers` subfolders.
- Albums by different artists with the same name share one record, so in rare cases a track could show another album's cover. Fixing that means changing how `lucos_media_metadata_api` stores albums.
- The first full scan will update several thousand tracks, and each update notifies three other systems. It may need spreading out.

## Alternatives considered

- **Hosting from the NAS**, through `lucos_static_media`, `lucos_private` or a new service on xwing. See the comparison linked above.
- **Images that anyone can load if they know the URL.** An earlier draft had this, with IDs that couldn't be guessed. It needs fewer changes in other systems, but copyrighted covers would be public, and lucOS already has a simple way to protect files.
- **Loading images with a personal login, through `lucos_aithne`.** Every viewer would need a new permission, and `lucos_images` would need a second way of checking access.
- **UUIDs for image IDs.** They'd work, but a client couldn't work one out from the file, so it would have to ask for it or save it. They'd suit images that need an ID nobody can guess, which doesn't matter when every request needs a login.
- **A separate URL for artist photos, using the MBID.** That's how it works today, but `lucos_images` would have to know which artist each photo shows, and it would only work for tracks with an MBID.
- **More provenance fields**: how the file was obtained, how sure we are and why, credit, and licence. We'd have no credit or licence for the first images, and `source_uri` already shows most of the rest. As we keep the originals, any credits inside them can be read later.
- **Matching a folder to an album by name.** Most folder names include the artist or year too, and albums with the same name can't be told apart.
- **Using a folder's image for every track in it.** That works without matching an album, but the same image would be set on every track, and a folder with a mix of albums would get the wrong covers.
- **Making provenance optional, to be filled in later.** That's how the artist photos ended up with none.
- **Keeping provenance in `lucos_media_metadata_api`.** It only knows about music, and one image can belong to many tracks. The record could also get separated from the image.
- **Keeping only the web version.** It would halve the storage, but destroy any credits inside the file.
- **Python with Pillow**, as in `lucos_photos`. It supports more formats and handles colour profiles, but it decodes images in C.

## Deferred work

- [#1](https://github.com/lucas42/lucos_images/issues/1): investigate the extra images in the 2024 archive.
- [#2](https://github.com/lucas42/lucos_images/issues/2): choose the most relevant image for any item.
- [#3](https://github.com/lucas42/lucos_images/issues/3): keep our own copies of images from other websites.
- [#4](https://github.com/lucas42/lucos_images/issues/4): consider fanart.tv as a source.
- [#5](https://github.com/lucas42/lucos_images/issues/5): give some images stricter access than others.
- [#6](https://github.com/lucas42/lucos_images/issues/6): describe what images show, and publish that and their provenance as RDF.
