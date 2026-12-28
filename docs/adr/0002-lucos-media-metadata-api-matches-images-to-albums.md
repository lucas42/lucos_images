# ADR-0002: lucos_media_metadata_api matches images to albums

**Date:** 2026-12-28
**Discussion:** [lucas42/lucos_media_import#244](https://github.com/lucas42/lucos_media_import/issues/244)
**Amends:** [ADR-0001](0001-a-service-for-storing-and-serving-images.md), section 10

## Context

Section 10 of ADR-0001 has `lucos_media_import` match each folder's cover to an album, using the tracks in the folder. To do that, it would have to read which tracks are on each album from `lucos_media_metadata_api`, every week.

That conflicts with a constraint that ADR-0001 didn't take into account. lucas42 wants [ongoing imports to have write-only access](https://github.com/lucas42/lucos_media_import/pull/248#issuecomment-8149449267) to `lucos_media_metadata_api`, so that they rely on idempotent requests, and not on checking first and then updating.

## Decision

1. **`lucos_media_import` only has write access to `lucos_media_metadata_api`** (`media-metadata:write`) for its ongoing imports. One-off scripts may be given read access temporarily.

2. **`lucos_media_metadata_api` matches images to albums.** After each weekly scan, `lucos_media_import` makes one request, listing every cover with the tracks it goes with. In a single transaction, `lucos_media_metadata_api` sets the image of each album that matches, and removes it from all the others.

3. **The matching rules stay the same**, but no longer mention folders. An image belongs to an album if more than half of the tracks listed with it are on that album, and more than half of that album's tracks are listed with it. A track can only be listed with one image, so an album can't match two.

4. **The API doesn't mention folders or files.** Reading from a filesystem is only `lucos_media_import`'s concern, and the API should make sense to a client that doesn't. `lucos_media_import` still chooses each folder's cover, using the rules in ADR-0001.

5. **Nothing is sent unless the list is complete.** If a folder couldn't be listed, or `lucos_images` wasn't working, `lucos_media_import` sends nothing, and every album keeps its image until the next scan. `lucos_media_metadata_api` refuses an empty list.

The rest of section 10 still applies. The request and response are defined in [lucas42/lucos_media_metadata_api#383](https://github.com/lucas42/lucos_media_metadata_api/issues/383).

## Consequences

### Positive

- The importer never needs to know what's already stored. It only reports what it found.
- Matching uses the albums as they are now, including any corrections made by hand, in the system that holds them.
- The request is safe to repeat. A failure partway through changes nothing, so there are no half-finished updates.
- The result is the same. On live data, the new rules pick the same 239 albums and covers as those in ADR-0001.

### Negative

- `lucos_media_metadata_api` gets a new endpoint and matching logic, which only one client uses today.
- **Each request replaces every album's image.** If a second system starts supplying album images, the two would overwrite each other, so this would need changing first.
- If `lucos_images` fails during a scan, no album's image is updated that week, even if most covers were sent.
- If `lucos_images` refuses a cover as invalid, that cover is left out of the list. An album that already had an image would lose it.

## Alternatives considered

- **Giving `lucos_media_import` read access.** It's the least work, but it's what lucas42 wants to avoid.
- **Using the track details that `lucos_media_metadata_api` returns after each write.** It would work with write-only access, but it's still reading data to decide what to write.
- **Matching with the album names inside the music files.** That would miss albums which have been renamed, merged or corrected by hand. It also has no simple way to remove old images.
- **Sending each folder's URL instead of its tracks.** The request would be smaller, and it gives the same 239 albums. But the API would have to understand folders.
