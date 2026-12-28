# ADR-0002: Remove images with a command, and tell Loganne when images are added or removed

**Date:** 2026-12-28
**Discussion:** [lucas42/lucos_images#22](https://github.com/lucas42/lucos_images/issues/22)
**Amends:** [ADR-0001](0001-a-service-for-storing-and-serving-images.md), section 11

## Context

Section 11 of ADR-0001 left out any feature for removing an image. Its files and database rows are deleted by hand, following steps in the README.

`lucos_media_metadata_api` holds links to these images, for tracks, albums and artists. It isn't told when an image is removed, so its links are left broken until someone clears them too. lucas42 [suggested](https://github.com/lucas42/lucos_media_metadata_api/pull/386#discussion_r5074336750) sending events to Loganne, which `lucos_media_metadata_api` can listen for. Deleting an image by hand can't send one reliably, so removal needs a feature after all.

## Decision

1. **Images are removed with a command run inside the container.** It deletes the image's database rows, then its files, then tells Loganne. It's safe to run again, and sends the event each time, so a failure can be put right by repeating it.

2. **The API still can't remove images.** In particular, `images:write` doesn't allow it.

3. **`lucos_images` tells Loganne when an image is added or removed**, with the events `imageAdded` and `imageDeleted`. Sending an image that's already stored doesn't count as adding it. A problem with Loganne never stops an image from being added.

4. **`lucos_media_metadata_api` clears its own links** when it receives `imageDeleted`. `lucos_images` doesn't need to know what links to an image.

**Until [#22](https://github.com/lucas42/lucos_images/issues/22) is live, images are still removed by hand**, using the steps in the README. That ticket has the details of the command and events.

## Consequences

### Positive

- Removing an image no longer leaves broken links in `lucos_media_metadata_api`.
- One command replaces several manual steps that could be done wrongly or only in part.
- Only people with access to avalon can remove an image, as now. A leaked key can't be used to do it.

### Negative

- Removing an image still needs access to avalon, so it can't be done from a web page or by another system.
- **It doesn't stop an image from coming back.** If it's still in the music library, the next weekly scan sends it again and links to it. Copies may also remain in browsers and backups.
- If `lucos_media_metadata_api` can't be reached when the event is sent, its links stay until the event is sent again.
- Any other system that stores links to images has to listen for the event too.
- `lucos_images` now depends on Loganne to report removals.
- Nothing uses `imageAdded` yet.

## Alternatives considered

- **A `DELETE` request, with its own scope.** Another system or a web page could then remove images, but nothing needs that yet, and it's one more way for images to be lost if a key leaks. It can be added later if it's needed.
- **Allowing `images:write` to remove images.** `lucos_media_import` holds that scope, and never needs to remove anything.
- **Carrying on by hand.** Someone would have to remember to clear the links as well.
- **`lucos_images` clearing the links itself.** It would need write access to `lucos_media_metadata_api`, and to know about every system that links to its images.

## Deferred work

- [lucas42/lucos_media_metadata_api#387](https://github.com/lucas42/lucos_media_metadata_api/issues/387): clear links when an image is removed.
- [lucas42/lucos_loganne#723](https://github.com/lucas42/lucos_loganne/issues/723): send `imageDeleted` to `lucos_media_metadata_api`.
- [#22](https://github.com/lucas42/lucos_images/issues/22): add the command, and send both events.
