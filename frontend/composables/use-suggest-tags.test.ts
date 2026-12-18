import { describe, expect, test, vi } from "vitest";
import type { UserClient } from "~~/lib/api/user";
import type { EntitySummary, TagOut } from "~~/lib/api/types/data-contracts";
import { suggestAndApplyTags } from "./use-suggest-tags";

const tag = (id: string, name: string) => ({ id, name }) as TagOut;
const item = (id: string, tagIds: string[]) =>
  ({ id, name: id, description: "", tags: tagIds.map(t => ({ id: t })) }) as unknown as EntitySummary;

describe("suggestAndApplyTags", () => {
  test("reuses existing tags ignoring case, creates missing ones once and keeps the review tag", async () => {
    const patch = vi.fn().mockResolvedValue({ error: false });
    const create = vi.fn().mockResolvedValue({ data: { id: "new-garage" }, error: false });
    const api = {
      products: {
        suggestTags: vi.fn().mockResolvedValue({
          error: false,
          data: {
            items: [
              { id: "a", tags: ["attrezzi", "Garage", "Da revisionare"] },
              { id: "b", tags: ["GARAGE"] },
              // Nothing new: no patch.
              { id: "c", tags: ["Attrezzi"] },
            ],
          },
        }),
      },
      tags: { create },
      items: { patch },
    } as unknown as UserClient;

    const updated = await suggestAndApplyTags(
      api,
      [item("a", ["review"]), item("b", ["review"]), item("c", ["review", "tools"])],
      [tag("review", "Da revisionare"), tag("tools", "Attrezzi")],
      { keepTagId: "review", language: "it" }
    );

    expect(updated).toBe(2);
    expect(create).toHaveBeenCalledTimes(1);
    expect(create).toHaveBeenCalledWith(expect.objectContaining({ name: "Garage" }));
    expect(patch).toHaveBeenCalledWith("a", { id: "a", tagIds: ["review", "tools", "new-garage"] });
    expect(patch).toHaveBeenCalledWith("b", { id: "b", tagIds: ["review", "new-garage"] });
    // The review tag is not offered to the model.
    expect(vi.mocked(api.products.suggestTags).mock.calls[0]![0].tags).toEqual(["Attrezzi"]);
  });

  test("replace drops old tags but keeps the review tag, and leaves items without suggestions alone", async () => {
    const patch = vi.fn().mockResolvedValue({ error: false });
    const onProgress = vi.fn();
    const api = {
      products: {
        suggestTags: vi.fn().mockResolvedValue({
          error: false,
          data: { items: [{ id: "a", tags: ["Attrezzi"] }] },
        }),
      },
      tags: { create: vi.fn() },
      items: { patch },
    } as unknown as UserClient;

    const updated = await suggestAndApplyTags(
      api,
      [item("a", ["review", "old"]), item("b", ["old"])],
      [tag("review", "Da revisionare"), tag("tools", "Attrezzi"), tag("old", "Vecchio")],
      { keepTagId: "review", language: "it", replace: true, onProgress }
    );

    expect(updated).toBe(1);
    expect(patch).toHaveBeenCalledTimes(1);
    expect(patch).toHaveBeenCalledWith("a", { id: "a", tagIds: ["review", "tools"] });
    expect(onProgress).toHaveBeenCalledWith(2);
  });
});
