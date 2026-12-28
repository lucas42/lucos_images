# lucos_images
Handling of images for use across lucOS systems

## Running it

```bash
scp -P 2202 "creds.l42.eu:lucos_images/development/.env" .
docker compose up --build
```

The service is then on `$PORT`.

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

There's no feature for this. To remove one by hand:

1. Delete `originals/{sha256}` and `web/{sha256}` from the `files` volume.
2. Delete the database rows: `DELETE FROM provenance WHERE sha256 = '{sha256}'; DELETE FROM image WHERE sha256 = '{sha256}';`

Then:

* lucos_media_import will send it again, unless the art is also removed from the music files.
* Links to the image in lucos_media_metadata_api need removing.
* Copies may remain in browsers and backups.

## Storage

| Volume | Contents |
|---|---|
| `db` | SQLite database of images and their provenance |
| `files` | Original image files, and the web versions made from them |

Tests: `go test ./...`
