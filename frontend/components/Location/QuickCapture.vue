<template>
  <input
    ref="fileInput"
    type="file"
    multiple
    accept="image/png,image/jpeg,image/gif,image/avif,image/webp"
    class="hidden"
    @change="onFilesSelected"
  />
  <LocationCameraCapture
    v-if="cameraOpen"
    @done="onCameraDone"
    @library="onCameraLibrary"
    @cancel="cameraOpen = false"
  />
  <Button class="w-9 md:w-auto" :class="{ 'w-auto': progress }" @click="openCapture">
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
  import { identifyPhotoObjects, useServerAIIdentify } from "~/composables/use-photo-identify";
  import LocationCameraCapture from "~/components/Location/CameraCapture.vue";

  const props = defineProps<{ locationId: string }>();
  const emit = defineEmits<{ done: [] }>();

  const { t, locale } = useI18n();
  const api = useUserApi();
  const preferences = useViewPreferences();
  const aiEnabled = useServerAIIdentify();
  const entityTypeStore = useEntityTypeStore();

  const fileInput = ref<HTMLInputElement | null>(null);
  const progress = ref<{ done: number; total: number } | null>(null);
  const cameraOpen = ref(false);

  // Without camera access (no HTTPS, old browser) fall back to the system file picker.
  function openCapture() {
    // mediaDevices is typed as always present, but browsers leave it undefined outside HTTPS.
    if ("mediaDevices" in navigator && navigator.mediaDevices) cameraOpen.value = true;
    else fileInput.value?.click();
  }

  function onCameraDone(files: File[]) {
    cameraOpen.value = false;
    enqueue(files);
  }

  function onCameraLibrary(files: File[]) {
    cameraOpen.value = false;
    enqueue(files);
    // Still inside the tap that pressed "Library", so the browser lets the picker open.
    fileInput.value?.click();
  }

  // The review tag is chosen in the profile; until then it is found or created by its localized name
  // and remembered, so renaming it or switching language later keeps using the same tag.
  async function findOrCreateReviewTag(): Promise<string | null> {
    const { data: tags, error } = await api.tags.getAll();
    if (error) return null;
    const chosen = tags.find(tag => tag.id === preferences.value.reviewTagId);
    if (chosen) return chosen.id;

    const name = t("components.location.quick_capture.review_tag");
    let id = tags.find(tag => tag.name === name)?.id;
    if (!id) {
      const { data: created, error: createError } = await api.tags.create({
        name,
        description: "",
        color: "",
        icon: "",
      });
      if (createError) return null;
      id = created.id;
    }
    preferences.value.reviewTagId = id;
    return id;
  }

  /** Creates one item per object found in the photo (a placeholder if none) and returns how many. */
  async function addItemsFromPhoto(file: File, index: number, entityTypeId: string, tagId: string) {
    const photo = await fileToPhotoPreview(file, true);
    const suggestions = aiEnabled.value ? await identifyPhotoObjects(api, photo.fileBase64, locale.value) : [];
    const drafts = suggestions.length > 0 ? suggestions : [null];

    for (const suggestion of drafts) {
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

      // The crop shows just this object; the whole photo stays as a second photo for context.
      if (suggestion?.crop) {
        const cropName = photo.photoName.replace(/(\.[^.]+)?$/, "-crop.jpg");
        const { error: cropError } = await api.items.attachments.add(
          data.id,
          suggestion.crop,
          cropName,
          AttachmentTypes.Photo,
          true
        );
        if (cropError) throw new Error("Failed to upload cropped photo");
      }

      const { error: attachError } = await api.items.attachments.add(
        data.id,
        photo.file,
        photo.photoName,
        AttachmentTypes.Photo,
        !suggestion?.crop
      );
      if (attachError) throw new Error("Failed to upload photo");
    }
    return drafts.length;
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
    enqueue(files);
  }

  function enqueue(files: File[]) {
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
      let added = 0;
      let file: File | undefined;
      while ((file = queue.shift())) {
        try {
          added += await addItemsFromPhoto(file, progress.value!.done, entityTypeId, tagId);
        } catch (err) {
          console.error(err);
          failed++;
        }
        progress.value!.done++;
        emit("done");
      }

      const total = progress.value!.total;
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
