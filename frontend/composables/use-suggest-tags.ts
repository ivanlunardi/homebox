import type { UserClient } from "~~/lib/api/user";
import type { EntitySummary, TagOut } from "~~/lib/api/types/data-contracts";

// Same cap as the backend's tagSuggestMaxItems.
const SUGGEST_BATCH = 20;

/**
 * Asks the model for up to 5 tags per item, reusing existing tags (matched ignoring case)
 * and creating only the missing ones, then adds them to each item. The review tag is never
 * sent nor added, so the items stay in review. Returns how many items got new tags.
 */
export async function suggestAndApplyTags(
  api: UserClient,
  items: EntitySummary[],
  allTags: TagOut[],
  reviewTagId: string,
  language: string
): Promise<number> {
  const byName = new Map(allTags.filter(tag => tag.id !== reviewTagId).map(tag => [tag.name.toLowerCase(), tag.id]));
  const reviewName = allTags.find(tag => tag.id === reviewTagId)?.name.toLowerCase();
  const tagNames = allTags.filter(tag => tag.id !== reviewTagId).map(tag => tag.name);

  let updated = 0;
  for (let i = 0; i < items.length; i += SUGGEST_BATCH) {
    const batch = items.slice(i, i + SUGGEST_BATCH);
    const { data, error } = await api.products.suggestTags({
      items: batch.map(item => ({ id: item.id, name: item.name, description: item.description })),
      tags: [...tagNames],
      language,
    });
    if (error) throw new Error("Tag suggestion failed");

    for (const suggestion of data.items) {
      const item = batch.find(it => it.id === suggestion.id);
      if (!item) continue;

      const ids: string[] = [];
      for (const name of suggestion.tags) {
        const key = name.toLowerCase();
        if (key === reviewName) continue;
        let id = byName.get(key);
        if (!id) {
          const { data: created, error: createError } = await api.tags.create({
            name,
            description: "",
            color: "",
            icon: "",
          });
          if (createError) continue;
          id = created.id;
          byName.set(key, id);
          // Later batches may reuse a tag created by an earlier one.
          tagNames.push(name);
        }
        ids.push(id);
      }

      const current = item.tags.map(tag => tag.id);
      const merged = [...new Set([...current, ...ids])];
      if (merged.length === current.length) continue;
      const { error: patchError } = await api.items.patch(item.id, { id: item.id, tagIds: merged });
      if (!patchError) updated++;
    }
  }
  return updated;
}
