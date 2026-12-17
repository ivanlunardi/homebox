<template>
  <Button class="w-9 md:w-auto" @click="open">
    <MdiPackageVariantPlus />
    <span class="hidden md:inline">{{ $t("components.location.create_boxes.button") }}</span>
  </Button>

  <Dialog :dialog-id="DialogID.CreateBoxes">
    <DialogContent>
      <DialogHeader>
        <DialogTitle>{{ $t("components.location.create_boxes.title") }}</DialogTitle>
      </DialogHeader>

      <form class="flex flex-col gap-4" @submit.prevent="create">
        <div class="grid grid-cols-2 gap-4">
          <div class="flex flex-col gap-2">
            <Label for="create-boxes-count">{{ $t("components.location.create_boxes.count") }}</Label>
            <Input id="create-boxes-count" v-model="count" type="number" min="1" :max="MAX_BOXES" required />
          </div>
          <div class="flex flex-col gap-2">
            <Label for="create-boxes-start">{{ $t("components.location.create_boxes.start") }}</Label>
            <Input id="create-boxes-start" v-model="start" type="number" min="0" required />
          </div>
        </div>

        <div class="flex flex-col gap-2">
          <Label for="create-boxes-prefix">{{ $t("components.location.create_boxes.prefix") }}</Label>
          <Input id="create-boxes-prefix" v-model="prefix" maxlength="200" />
        </div>

        <div class="flex flex-col gap-2">
          <Label for="create-boxes-type">{{ $t("components.location.create_boxes.type") }}</Label>
          <Select v-model="entityTypeId">
            <SelectTrigger id="create-boxes-type">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem v-for="type in entityTypeStore.locationTypes" :key="type.id" :value="type.id">
                {{ type.name }}
              </SelectItem>
            </SelectContent>
          </Select>
        </div>

        <p v-if="names.length > 0" class="text-sm text-muted-foreground">
          {{ $t("components.location.create_boxes.preview", { first: names[0], last: names[names.length - 1] }) }}
        </p>

        <DialogFooter>
          <Button type="submit" :disabled="creating || names.length === 0 || !entityTypeId">
            <MdiLoading v-if="creating" class="animate-spin" />
            {{ $t("components.location.create_boxes.create", { count: names.length }) }}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>

<script setup lang="ts">
  import { useI18n } from "vue-i18n";
  import { toast } from "@/components/ui/sonner";
  import { Button } from "@/components/ui/button";
  import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
  import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
  import { Input } from "@/components/ui/input";
  import { Label } from "@/components/ui/label";
  import { useDialog } from "@/components/ui/dialog-provider";
  import { DialogID } from "~/components/ui/dialog-provider/utils";
  import { useEntityTypeStore } from "~~/stores/entityTypes";
  import MdiPackageVariantPlus from "~icons/mdi/package-variant-plus";
  import MdiLoading from "~icons/mdi/loading";
  import { boxNames, nextBoxNumber } from "./box-names";

  const MAX_BOXES = 200;

  const props = defineProps<{ locationId: string; existingNames: string[] }>();
  const emit = defineEmits<{ done: [] }>();

  const { t } = useI18n();
  const api = useUserApi();
  const { openDialog, closeDialog } = useDialog();
  const entityTypeStore = useEntityTypeStore();

  // Input emits strings for type="number"; Number() below normalizes.
  const count = ref<string | number>(10);
  const start = ref<string | number>(1);
  const prefix = ref("");
  const entityTypeId = ref("");
  const creating = ref(false);

  const names = computed(() => {
    const n = Number(count.value);
    const s = Number(start.value);
    if (!Number.isInteger(n) || n < 1 || n > MAX_BOXES || !Number.isInteger(s) || s < 0) return [];
    return boxNames(prefix.value, s, n);
  });

  // Continue the numbering of boxes already in this location, so a second batch has no duplicates.
  watch(prefix, p => {
    start.value = nextBoxNumber(p, props.existingNames);
  });

  async function open() {
    prefix.value = t("components.location.create_boxes.default_prefix");
    start.value = nextBoxNumber(prefix.value, props.existingNames);
    await entityTypeStore.ensureFetched();
    if (!entityTypeStore.locationTypes.some(type => type.id === entityTypeId.value)) {
      entityTypeId.value = entityTypeStore.locationTypes[0]?.id ?? "";
    }
    openDialog(DialogID.CreateBoxes);
  }

  async function create() {
    if (creating.value) return;
    creating.value = true;
    const created: string[] = [];
    try {
      for (const name of names.value) {
        const { data, error } = await api.items.createLocation({
          name,
          description: "",
          parentId: props.locationId,
          entityTypeId: entityTypeId.value,
          quantity: 1,
          tagIds: [],
        });
        // Stop at the first failure: the rest would most likely fail the same way.
        if (error) {
          toast.error(
            t("components.location.create_boxes.failed", { created: created.length, total: names.value.length })
          );
          break;
        }
        created.push(data.id);
      }

      if (created.length > 0) {
        toast.success(t("components.location.create_boxes.done", { count: created.length }), {
          action: {
            label: t("components.location.create_boxes.print"),
            onClick: () => openDialog(DialogID.PrintLabelTemplate, { params: { locationIds: created } }),
          },
        });
        emit("done");
      }
      closeDialog(DialogID.CreateBoxes);
    } finally {
      creating.value = false;
    }
  }
</script>
