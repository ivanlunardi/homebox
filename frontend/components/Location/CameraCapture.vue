<template>
  <Teleport to="body">
    <div
      class="fixed inset-0 z-50 flex flex-col bg-black pt-[env(safe-area-inset-top)] text-white"
      role="dialog"
      aria-modal="true"
      :aria-label="$t('components.location.quick_capture.camera_title')"
    >
      <div class="flex items-center justify-between p-2">
        <Button variant="ghost" size="icon" :aria-label="$t('global.cancel')" @click="cancel">
          <MdiClose class="size-6" />
        </Button>
        <Button variant="secondary" @click="emit('library', takenFiles())">
          <MdiImageMultiple />
          {{ $t("components.location.quick_capture.library") }}
        </Button>
      </div>

      <div class="relative min-h-0 flex-1">
        <video ref="video" class="size-full object-contain" autoplay playsinline muted />
        <div v-if="flash" class="pointer-events-none absolute inset-0 border-8 border-green-500" />
        <p v-if="failed" class="absolute inset-0 flex items-center justify-center p-6 text-center">
          {{ $t("components.location.quick_capture.camera_failed") }}
        </p>
      </div>

      <div v-if="photos.length > 0" class="flex gap-2 overflow-x-auto p-2">
        <div v-for="(photo, i) in photos" :key="photo.url" class="relative size-16 shrink-0">
          <img :src="photo.url" alt="" class="size-full rounded object-cover" />
          <button
            type="button"
            class="absolute -right-1 -top-1 rounded-full bg-black/70 p-0.5"
            :aria-label="$t('components.location.quick_capture.remove_photo')"
            @click="remove(i)"
          >
            <MdiClose class="size-4" />
          </button>
        </div>
      </div>

      <div class="grid grid-cols-3 items-center p-4 pb-[max(1rem,env(safe-area-inset-bottom))]">
        <span class="text-sm text-white/70">{{ photos.length }}</span>
        <button
          type="button"
          class="mx-auto size-16 rounded-full border-4 border-white bg-white/80 transition-transform active:scale-90 disabled:opacity-40"
          :disabled="!ready"
          :aria-label="$t('components.location.quick_capture.shutter')"
          @click="shoot"
        />
        <Button class="justify-self-end" :disabled="photos.length === 0" @click="emit('done', takenFiles())">
          {{ $t("components.location.quick_capture.finish", { count: photos.length }) }}
        </Button>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { useEventListener } from "@vueuse/core";
  import { Button } from "@/components/ui/button";
  import MdiClose from "~icons/mdi/close";
  import MdiImageMultiple from "~icons/mdi/image-multiple";

  const emit = defineEmits<{ done: [files: File[]]; library: [files: File[]]; cancel: [] }>();

  const { t } = useI18n();

  const video = ref<HTMLVideoElement | null>(null);
  const photos = ref<{ file: File; url: string }[]>([]);
  const ready = ref(false);
  const failed = ref(false);
  const flash = ref(false);
  let flashTimer: ReturnType<typeof setTimeout> | undefined;
  let stream: MediaStream | null = null;

  function stop() {
    stream?.getTracks().forEach(track => track.stop());
    stream = null;
    ready.value = false;
  }

  async function start() {
    stop();
    failed.value = false;
    try {
      stream = await navigator.mediaDevices.getUserMedia({
        audio: false,
        video: { facingMode: { ideal: "environment" }, width: { ideal: 1920 }, height: { ideal: 1080 } },
      });
      if (!video.value) return stop();
      video.value.srcObject = stream;
      await video.value.play().catch(() => {});
      ready.value = true;
    } catch (err) {
      console.error(err);
      failed.value = true;
    }
  }

  async function shoot() {
    const v = video.value;
    if (!v || !v.videoWidth) return;
    const canvas = document.createElement("canvas");
    canvas.width = v.videoWidth;
    canvas.height = v.videoHeight;
    canvas.getContext("2d")?.drawImage(v, 0, 0);
    const blob = await new Promise<Blob | null>(resolve => canvas.toBlob(resolve, "image/jpeg", 0.9));
    // Free the canvas right away: iOS Safari caps total canvas memory.
    canvas.width = 0;
    canvas.height = 0;
    if (!blob) return;
    const file = new File([blob], `capture-${Date.now()}.jpg`, { type: "image/jpeg" });
    // Newest first, so the last shot is visible without scrolling the strip.
    photos.value.unshift({ file, url: URL.createObjectURL(blob) });
    flash.value = true;
    clearTimeout(flashTimer);
    flashTimer = setTimeout(() => (flash.value = false), 1000);
  }

  function remove(index: number) {
    const [photo] = photos.value.splice(index, 1);
    if (photo) URL.revokeObjectURL(photo.url);
  }

  function takenFiles() {
    // Hand them back in shooting order.
    return photos.value.map(p => p.file).reverse();
  }

  function cancel() {
    if (photos.value.length > 0 && !window.confirm(t("components.location.quick_capture.discard_confirm"))) return;
    emit("cancel");
  }

  // iOS ends the camera track when the screen locks or the app goes to the background.
  useEventListener(document, "visibilitychange", () => {
    if (document.visibilityState !== "visible") return;
    if (!stream?.getVideoTracks().some(track => track.readyState === "live")) void start();
  });

  onMounted(start);
  onBeforeUnmount(() => {
    clearTimeout(flashTimer);
    stop();
    photos.value.forEach(p => URL.revokeObjectURL(p.url));
  });
</script>
