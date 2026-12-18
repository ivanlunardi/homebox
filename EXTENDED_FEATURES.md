# Extended features

Features this fork adds on top of [sysadminsmedia/homebox](https://github.com/sysadminsmedia/homebox).
Each one follows the fields of the upstream ideas template (`.github/DISCUSSION_TEMPLATE/ideas.yml`),
so it can be proposed upstream as is.

All of them run on this fork and have been tested on an iPhone (installed as a home-screen app) and on desktop.

## Configuration

The AI features need an OpenAI-compatible endpoint with a vision model (tested with LocalAI and Qwen3-VL 8B).
Without it, everything else still works and the AI buttons stay hidden.

| Variable          | Default | Description                                                         |
| ----------------- | ------- | ------------------------------------------------------------------- |
| `HBOX_AI_ENABLED`  | `false` | turn the AI features on                                             |
| `HBOX_AI_ENDPOINT` |         | base URL including the version path, e.g. `http://localai:8080/v1`  |
| `HBOX_AI_MODEL`    |         | name of a vision-capable model on that endpoint                     |
| `HBOX_AI_API_KEY`  |         | optional, sent as a Bearer token                                    |
| `HBOX_AI_TIMEOUT`  | `120s`  | how long to wait for the model                                      |

---

## 1. Identify an item from a photo (AI vision)

**Problem:** Typing name, description and quantity for every item is the slowest part of building an inventory.

**Solution:** In the "Create item" dialog, after a photo is added, an optional button sends it to the vision model and fills name, description and quantity (it counts identical objects). If a barcode is visible, the existing barcode lookup refines the result.

**Alternatives:** Barcode lookup only: it fails on most household items, which have no barcode.

**Additional context:** About 1–2 s per photo with Qwen3-VL 8B on a local GPU. Only the photo is sent, only to the endpoint the admin configures.

---

## 2. Several different objects from one photo, each cropped

**Problem:** Photographing items one at a time is slow when a shelf or a drawer holds many different things.

**Solution:** The model returns a list of objects with bounding boxes. One item is created per object: the cropped object becomes the primary photo, and the full photo is attached as a second photo for context.

**Alternatives:** One item per photo with a long description listing everything. Hard to search and to move items later.

**Additional context:** Builds on feature 1. In tests, 13 photos produced 15 items.

---

## 3. Quick capture into a location

**Problem:** Inventorying a room or a box means opening the create dialog again and again.

**Solution:** A "Quick capture" button on the location page opens an in-page camera. The user takes many photos in a row (the newest shows first, a green frame flashes on each shot, thumbnails can be removed) or picks them from the library. Photos are processed in a background queue, so the user can keep shooting. Each becomes an item in that location, tagged for review.

**Alternatives:** The native file picker with multiple selection. On iOS it lets you take only one photo at a time.

**Additional context:** Works without AI too: items get placeholder names. The page warns before closing while photos are still queued.

---

## 4. Review tag with a one-tap "Reviewed" button

**Problem:** Items created in bulk (feature 3) need a quick check, and it is hard to tell which ones were already checked.

**Solution:** The user chooses a review tag in the profile (a preference synced across devices; quick capture picks or creates one on first use). Quick capture adds it to new items. Item cards carrying it show a "Reviewed" button that removes the tag.

**Alternatives:** A dedicated "needs review" field on the item. Cleaner, but it needs a database migration; the tag reuses existing search and filters.

---

## 5. Generate tags with AI

**Problem:** Items created from photos have a name and a description but no tags, so they do not show up when browsing by tag. Tags added over time also drift into near-duplicates.

**Solution:** The model receives the name and description of the items, together with the names of the existing tags, and suggests up to 5 tags per item, reusing existing tags whenever one fits (matched ignoring case); only missing tags are created. Three entry points:

- **Review tag page:** "Generate tags" adds tags to every item in review. Items keep their current tags and stay in review.
- **Item page:** "Generate tags" in the "More actions" menu adds tags to that item only.
- **Collection → Tools:** "Regenerate tags" replaces the tags of every item with the suggested ones (the review tag is kept). It runs in the page with a progress counter and warns before closing.

An item the model gives no tags is left unchanged.

**Alternatives:** Tagging by hand with bulk edit; or letting the model invent tags freely, which quickly fills the tag list with near-duplicates.

**Additional context:** Text only, no photos are sent. Items are sent 20 at a time (about 8 s per batch with Qwen3-VL 8B). Tags left unused after a regeneration are not deleted.

---

## 6. Create numbered boxes in one go

**Problem:** Setting up storage means creating many child locations ("Box 01", "Box 02", …) one by one.

**Solution:** On a location page, a dialog creates N child locations with an optional prefix, a starting number (continues after existing boxes) and a location type. It previews the first and last name, then offers to print labels for the new boxes.

**Alternatives:** Creating them one by one, or through the API with a script.

---

## 7. Reload button when installed as a home-screen app

**Problem:** Installed as a standalone app (iOS "Add to Home Screen"), Homebox has no browser reload, so a stale page can only be fixed by killing the app.

**Solution:** A reload button in the navigation, shown only in standalone display mode.

---

## 8. Hide the bottom pagination when the list fits on one page

**Problem:** Item lists show pagination controls at both top and bottom, even when there is only one page.

**Solution:** Hide the bottom controls when all items fit on one page; keep the top ones.

---

## 9. "Create tag" button on the tags page

**Problem:** The tags page lists tags but offers no way to add one; creating a tag is only possible from the sidebar's "Create" menu.

**Solution:** A "Create tag" button on the tags page opens the same dialog; the list refreshes as soon as the tag is created.
