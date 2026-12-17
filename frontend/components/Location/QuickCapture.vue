<template>
  <input
    ref="fileInput"
    type="file"
    multiple
    accept="image/png,image/jpeg,image/gif,image/avif,image/webp"
    class="hidden"
    @change="onFilesSelected"
  />
  <Button class="w-9 md:w-auto" :class="{ 'w-auto': progress }" @click="fileInput?.click()">
    <MdiLoading v-if="progress" class="animate-spin" />
    <MdiCameraPlus v-else />
    <span v-if="progress" role="status">
      {{ $t("components.location.quick_capture.progress", progress) }}
    </span>
    <span v-else class="hidden md:inline">
      {{ $t("components.location.quick_capture.button") }}
    </span>
  </Button>
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { useEventListener } from "@vueuse/core";
  import { toast } from "@/components/ui/sonner";
  import { Button } from "@/components/ui/button";
  import MdiCameraPlus from "~icons/mdi/camera-plus";
  import MdiLoading from "~icons/mdi/loading";
  import { AttachmentTypes } from "~~/lib/api/types/non-generated";
  import { fileToPhotoPreview } from "~/components/Form/photo-uploader";
  import { useEntityTypeStore } from "~~/stores/entityTypes";
  import { identifyPhoto, useServerAIIdentify } from "~/composables/use-photo-identify";

  const props = defineProps<{ locationId: string }>();
  const emit = defineEmits<{ done: [] }>();

  const { t, locale } = useI18n();
  const api = useUserApi();
  const aiEnabled = useServerAIIdentify();
  const entityTypeStore = useEntityTypeStore();

  const fileInput = ref<HTMLInputElement | null>(null);
  const progress = ref<{ done: number; total: number } | null>(null);

  // shortcut: the review tag is matched by its localized name, so switching UI language starts a new tag;
  // upgrade to a dedicated "needs review" flag on the entity if this gets upstream.
  async function findOrCreateReviewTag(): Promise<string | null> {
    const name = t("components.location.quick_capture.review_tag");
    const { data: tags, error } = await api.tags.getAll();
    if (error) return null;
    const existing = tags.find(tag => tag.name === name);
    if (existing) return existing.id;

    const { data: created, error: createError } = await api.tags.create({ name, description: "", color: "", icon: "" });
    return createError ? null : created.id;
  }

  async function addItemFromPhoto(file: File, index: number, entityTypeId: string, tagId: string) {
    const photo = await fileToPhotoPreview(file, true);
    const suggestion = aiEnabled.value ? (await identifyPhoto(api, photo.fileBase64, locale.value)).suggestion : null;

    const { data, error } = await api.items.create({
      parentId: props.locationId,
      name: suggestion?.name || t("components.location.quick_capture.placeholder_name", { n: index + 1 }),
      description: suggestion?.description ?? "",
      manufacturer: suggestion?.manufacturer ?? "",
      modelNumber: suggestion?.modelNumber ?? "",
      quantity: suggestion?.quantity ?? 1,
      tagIds: [tagId],
      entityTypeId,
    });
    if (error) throw new Error("Failed to create item");

    const { error: attachError } = await api.items.attachments.add(
      data.id,
      photo.file,
      photo.photoName,
      AttachmentTypes.Photo,
      true
    );
    if (attachError) throw new Error("Failed to upload photo");
  }

  // Photos picked while earlier ones are still processing join this queue, so the user can
  // keep shooting without waiting for the model.
  const queue: File[] = [];

  // Queued photos live only in this tab; warn before a reload or close throws them away.
  useEventListener(window, "beforeunload", (e: BeforeUnloadEvent) => {
    if (progress.value) e.preventDefault();
  });

  function onFilesSelected(event: Event) {
    const input = event.target as HTMLInputElement;
    const files = Array.from(input.files ?? []);
    input.value = "";
    if (files.length === 0) return;

    queue.push(...files);
    if (progress.value) {
      progress.value.total += files.length;
      return;
    }
    progress.value = { done: 0, total: files.length };
    void drainQueue();
  }

  async function drainQueue() {
    try {
      await entityTypeStore.ensureFetched();
      const entityTypeId = entityTypeStore.itemTypes[0]?.id;
      const tagId = await findOrCreateReviewTag();
      if (!entityTypeId || !tagId) {
        queue.length = 0;
        toast.error(t("components.location.quick_capture.setup_failed"));
        return;
      }

      // One photo at a time: keeps the local model and iOS Safari's canvas memory within limits.
      let failed = 0;
      let file: File | undefined;
      while ((file = queue.shift())) {
        try {
          await addItemFromPhoto(file, progress.value!.done, entityTypeId, tagId);
        } catch (err) {
          console.error(err);
          failed++;
        }
        progress.value!.done++;
        emit("done");
      }

      const total = progress.value!.total;
      const added = total - failed;
      if (failed > 0) {
        toast.warning(t("components.location.quick_capture.some_failed", { failed, total }));
      }
      if (added > 0) {
        toast.success(t("components.location.quick_capture.done", { count: added }), {
          action: {
            label: t("components.location.quick_capture.review"),
            onClick: () => navigateTo(`/tag/${tagId}`),
          },
        });
      }
    } finally {
      progress.value = null;
    }
  }
</script>
