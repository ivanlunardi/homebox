import { BarcodeDetector } from "barcode-detector";
import type { UserClient } from "~~/lib/api/user";

// Product barcodes only: a QR code on a photo is usually a Homebox label, not a product.
const PRODUCT_BARCODE_FORMATS = ["ean_13", "ean_8", "upc_a", "upc_e", "code_128", "code_39", "itf"] as const;
const AI_MAX_SIDE = 1024;
// Big enough to keep small barcodes readable, small enough for iOS Safari's canvas memory cap.
const WORK_MAX_SIDE = 2048;
// The model's boxes tend to be a little loose, rarely tight; a margin keeps edges of the object in.
const CROP_MARGIN = 0.05;

export interface PhotoSuggestion {
  name: string;
  description: string;
  manufacturer: string;
  modelNumber: string;
  quantity: number;
}

/** One object found in a photo, with the photo cut down to it when the model gave a usable box. */
export interface PhotoObject extends PhotoSuggestion {
  crop: Blob | null;
}

export interface PhotoIdentifyOutcome {
  suggestion: PhotoSuggestion | null;
  aiFailed: boolean;
}

/** Whether the server has an AI vision model configured (HBOX_AI_ENABLED). */
export function useServerAIIdentify() {
  const pubApi = usePublicApi();
  const { data: status } = useAsyncData("server-ai-identify-status", async () => {
    const { data, error } = await pubApi.status();
    return error ? null : data;
  });
  return computed(() => status.value?.aiIdentify === true);
}

async function loadImage(dataUrl: string): Promise<HTMLImageElement> {
  const img = new Image();
  await new Promise<void>((resolve, reject) => {
    img.onload = () => resolve();
    img.onerror = () => reject(new Error("Failed to load image"));
    img.src = dataUrl;
  });
  return img;
}

/** Re-encodes the photo as a JPEG no larger than maxSide, to keep the model request small. */
export async function downscaleImage(dataUrl: string, maxSide = AI_MAX_SIDE): Promise<string> {
  // createImageBitmap waits for a full decode; iOS Safari fires <img> onload before large
  // photos are decoded, and drawImage then paints a blank canvas.
  const img = await createImageBitmap(await (await fetch(dataUrl)).blob());
  const scale = Math.min(1, maxSide / Math.max(img.width, img.height));
  const canvas = document.createElement("canvas");
  canvas.width = Math.round(img.width * scale);
  canvas.height = Math.round(img.height * scale);
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new Error("Canvas not supported");
  ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
  img.close();
  const out = canvas.toDataURL("image/jpeg", 0.85);
  canvas.width = 0;
  canvas.height = 0;
  return out;
}

/**
 * Cuts the box ([x1, y1, x2, y2] on a 0-1000 scale, as the model returns it) out of the photo,
 * grown by CROP_MARGIN on each side and kept inside the image.
 */
export async function cropImage(dataUrl: string, box: number[]): Promise<Blob> {
  const img = await createImageBitmap(await (await fetch(dataUrl)).blob());
  const [x1 = 0, y1 = 0, x2 = 1000, y2 = 1000] = box;
  const mx = (x2 - x1) * CROP_MARGIN;
  const my = (y2 - y1) * CROP_MARGIN;
  const left = Math.max(0, Math.round(((x1 - mx) / 1000) * img.width));
  const top = Math.max(0, Math.round(((y1 - my) / 1000) * img.height));
  const right = Math.min(img.width, Math.round(((x2 + mx) / 1000) * img.width));
  const bottom = Math.min(img.height, Math.round(((y2 + my) / 1000) * img.height));

  const canvas = document.createElement("canvas");
  canvas.width = right - left;
  canvas.height = bottom - top;
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new Error("Canvas not supported");
  ctx.drawImage(img, left, top, canvas.width, canvas.height, 0, 0, canvas.width, canvas.height);
  img.close();
  const blob = await new Promise<Blob | null>(resolve => canvas.toBlob(resolve, "image/jpeg", 0.9));
  // Free the canvas right away: iOS Safari caps total canvas memory.
  canvas.width = 0;
  canvas.height = 0;
  if (!blob) throw new Error("Failed to encode crop");
  return blob;
}

/** Returns every product barcode found in the photo. */
async function readBarcodes(dataUrl: string): Promise<string[]> {
  const img = await loadImage(dataUrl);
  const detector = new BarcodeDetector({ formats: [...PRODUCT_BARCODE_FORMATS] });
  const codes = await detector.detect(img);
  return [...new Set(codes.map(c => c.rawValue).filter(Boolean))];
}

async function lookupBarcode(api: UserClient, photo: string) {
  const codes = await readBarcodes(photo).catch(() => [] as string[]);
  for (const code of codes) {
    const { data, error } = await api.products.searchFromBarcode(code);
    const product = !error && Array.isArray(data) ? data.find(p => p.item?.name) : undefined;
    if (product) return product;
  }
  return null;
}

async function askModel(api: UserClient, photo: string, language: string) {
  const image = await downscaleImage(photo);
  const { data, error } = await api.products.identifyFromImage({ image, language });
  if (error || !data) throw new Error("AI identification failed");
  return data;
}

/**
 * Lists every object in the photo, one suggestion per distinct kind of object.
 * Returns an empty list when nothing is recognized or the model fails: the caller
 * then falls back to a placeholder.
 */
export async function identifyPhotoObjects(api: UserClient, photo: string, language: string): Promise<PhotoObject[]> {
  let work: string;
  try {
    work = await downscaleImage(photo, WORK_MAX_SIDE);
  } catch (err) {
    console.error(err);
    return [];
  }

  const [product, items] = await Promise.all([
    lookupBarcode(api, work),
    downscaleImage(work)
      .then(image => api.products.identifyAllFromImage({ image, language }))
      .then(({ data, error }) => (error || !data ? [] : data.items))
      .catch(err => {
        console.error(err);
        return [];
      }),
  ]);

  // A barcode belongs to one product, so it only refines the answer when the photo holds one object.
  if (product && items.length <= 1) {
    return [
      {
        name: product.item.name || items[0]?.name || "",
        description: product.item.description || items[0]?.description || "",
        manufacturer: product.manufacturer ?? "",
        modelNumber: product.modelNumber ?? "",
        quantity: items[0]?.quantity || 1,
        crop: items[0]?.box ? await cropImage(work, items[0].box).catch(() => null) : null,
      },
    ];
  }

  // One crop at a time: iOS Safari caps total canvas memory.
  const objects: PhotoObject[] = [];
  for (const item of items) {
    const crop = item.box ? await cropImage(work, item.box).catch(() => null) : null;
    objects.push({
      name: item.name,
      description: item.description,
      manufacturer: "",
      modelNumber: "",
      quantity: item.quantity || 1,
      crop,
    });
  }
  return objects;
}

/**
 * Reads any product barcode in the photo and asks the AI model what the object
 * is, in parallel. Barcode product data wins over the AI guess because it
 * identifies the exact product.
 */
export async function identifyPhoto(api: UserClient, photo: string, language: string): Promise<PhotoIdentifyOutcome> {
  // iOS Safari caps total canvas memory and silently draws blank images past it, so the
  // full-resolution photo is decoded once, sequentially, and everything else works on the copy.
  // shortcut: browsers that cannot decode the format (e.g. HEIC outside Safari) fail here and report an AI error.
  let work: string;
  try {
    work = await downscaleImage(photo, WORK_MAX_SIDE);
  } catch (err) {
    console.error(err);
    return { suggestion: null, aiFailed: true };
  }

  let aiFailed = false;
  const [product, ai] = await Promise.all([
    lookupBarcode(api, work),
    askModel(api, work, language).catch(err => {
      console.error(err);
      aiFailed = true;
      return null;
    }),
  ]);

  const name = product?.item.name || ai?.name || "";
  const description = product?.item.description || ai?.description || "";

  if (!name && !description) {
    return { suggestion: null, aiFailed };
  }

  return {
    suggestion: {
      name,
      description,
      manufacturer: product?.manufacturer ?? "",
      modelNumber: product?.modelNumber ?? "",
      quantity: ai?.quantity || 1,
    },
    aiFailed,
  };
}
