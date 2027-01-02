# lucos_images
Handling of images for use across lucOS systems

## Running it

```bash
scp -P 2202 "creds.l42.eu:lucos_images/development/.env" .
docker compose up --build
```

The service is then on `$PORT`.

The service and the removal command won't run without `KEY_LUCOS_LOGANNE`.

## API

Every request for an image needs basic auth. The user name is the client's system and environment, such as `lucos_media_seinn-production`, and the password is its key. Keys and scopes come from `CLIENT_KEYS`, which lucos_creds builds from linked credentials. With no `CLIENT_KEYS`, every request for an image is refused.

An image's ID is the SHA-256 of its original file, as 64 lowercase hexadecimal characters.

| Request | Scope | What it does |
|---|---|---|
| `GET /images/{sha256}` | `images:read` | Serves the web version: at most 1,000px, without metadata, PNG if transparent and otherwise JPEG |
| `PUT /images/{sha256}` | `images:write` | Adds the image if it's new, and its provenance if that's new |

`PUT` takes `multipart/form-data` with these fields, all required:

| Field | Value |
|---|---|
| `file` | A JPEG or PNG, at most 10MB, 16 million pixels and 65,535 pixels on a side |
| `source_uri` | The exact file the image was taken from, at most 2,000 bytes |
| `provenance` | One of the values below |

It returns `{"url": "…"}`, with status 201 for a new image and 200 for one we already had. Repeating a request changes nothing.

```bash
curl -u "lucos_media_import-development:$KEY" -X PUT "$APP_ORIGIN/images/$(sha256sum cover.jpg | cut -d' ' -f1)" \
	-F file=@cover.jpg -F source_uri=https://example.org/cover.jpg -F provenance=ambiguous
```

## Provenance

| Field | Set by | Meaning |
|---|---|---|
| `source_uri` | Client | The exact file the image was taken from |
| `provenance` | Client | Where the image came to us from. `ambiguous` if we don't know |
| `source_system` | Service | The system which sent it, from the key it used |
| `uploaded_at` | Service | When it was uploaded |

`provenance` takes the values of the `provenance` tag in lucos_media_metadata_api (`7digital`, `amazon`, `ambiguous`, `audio-software`, `bandcamp`, `cd-rip`, `charity-auction`, `download`, `game`, `itunes`, `live`, `newgrounds`, `qobuz`, `radio`, `sample`, `vinyl`), plus `bbc-music` and `self-made`. A value added there also needs adding to `src/images.go`.

One image can have several provenance records. The API can't change or delete them.

## Removing an image

On avalon, run:

```bash
docker exec lucos_images /lucos_images --delete <sha256>
```

This deletes the image's database rows and files, then tells Loganne. It's safe to run again, and sends the event again even if the image has already gone, so repeat it if it fails.

Then:

* lucos_media_import will send it again, if the art is still in the music library.
* Links to the image in lucos_media_metadata_api need clearing by hand until [lucas42/lucos_loganne#723](https://github.com/lucas42/lucos_loganne/issues/723) is live.
* Copies may remain in browsers and backups.

## Events

These are sent to Loganne with [lucos_loganne_goclient](https://github.com/lucas42/lucos_loganne_goclient), each with the image's `imageUrl`. lucos_images won't start unless `SYSTEM`, `LOGANNE_ENDPOINT` and `KEY_LUCOS_LOGANNE` are set.

| Type | When | `level` |
|---|---|---|
| `imageAdded` | An image is stored for the first time | `detail` |
| `imageDeleted` | An image is removed with the command above | `routine` |

Sending an image we already have sends nothing. `imageAdded` is sent in the background, so a problem with Loganne never affects an upload.

## Storage

| Volume | Contents |
|---|---|
| `db` | SQLite database of images and their provenance |
| `files` | Original image files, and the web versions made from them |

Tests: `go test ./...`
