# lucos_images
Handling of images for use across lucOS systems

## Running it

```bash
scp -P 2202 "creds.l42.eu:lucos_images/development/.env" .
docker compose up --build
```

The service is then on `$PORT`. So far it only serves `/_info`; the API is [#10](https://github.com/lucas42/lucos_images/issues/10).

## Storage

| Volume | Contents |
|---|---|
| `db` | SQLite database of images and their provenance |
| `files` | Original image files, and the web versions made from them |

Tests: `go test ./...`
