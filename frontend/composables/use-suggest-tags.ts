import type { UserClient } from "~~/lib/api/user";
import type { TagOut } from "~~/lib/api/types/data-contracts";

// Same cap as the backend's tagSuggestMaxItems.
const SUGGEST_BATCH = 20;

export type TaggableItem = {
  id: string;
  name: string;
  description: string;
  tags: { id: string }[];
};

export type SuggestTagsOptions = {
  /** Never sent to the model nor suggested, and always kept on the item (the review tag). */
  keepTagId: string | null;
  language: string;
  /** Replace the item's tags with the suggested ones instead of adding them. */
  replace?: boolean;
  /** Called after each batch with how many items have been processed. */
  onProgress?: (done: number) => void;
};

/**
 * Asks the model for up to 5 tags per item, reusing existing tags (matched ignoring case)
 * and creating only the missing ones, then saves them on each item. An item the model
 * gives no tags is left as it is. Returns how many items changed.
 */
export async function suggestAndApplyTags(
  api: UserClient,
  items: TaggableItem[],
  allTags: TagOut[],
  { keepTagId, language, replace = false, onProgress }: SuggestTagsOptions
): Promise<number> {
  const offered = allTags.filter(tag => tag.id !== keepTagId);
  const byName = new Map(offered.map(tag => [tag.name.toLowerCase(), tag.id]));
  const keepName = allTags.find(tag => tag.id === keepTagId)?.name.toLowerCase();
  const tagNames = offered.map(tag => tag.name);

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
        if (key === keepName) continue;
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
      if (ids.length === 0) continue;

      const current = item.tags.map(tag => tag.id);
      const base = replace ? current.filter(id => id === keepTagId) : current;
      const next = [...new Set([...base, ...ids])];
      const unchanged = next.length === current.length && next.every(id => current.includes(id));
      if (unchanged) continue;

      const { error: patchError } = await api.items.patch(item.id, { id: item.id, tagIds: next });
      if (!patchError) updated++;
    }
    onProgress?.(Math.min(i + SUGGEST_BATCH, items.length));
  }
  return updated;
}
