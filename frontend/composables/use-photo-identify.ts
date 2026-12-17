import { BarcodeDetector } from "barcode-detector";
import type { UserClient } from "~~/lib/api/user";

// Product barcodes only: a QR code on a photo is usually a Homebox label, not a product.
const PRODUCT_BARCODE_FORMATS = ["ean_13", "ean_8", "upc_a", "upc_e", "code_128", "code_39", "itf"] as const;
const AI_MAX_SIDE = 1024;
// Big enough to keep small barcodes readable, small enough for iOS Safari's canvas memory cap.
const WORK_MAX_SIDE = 2048;

export interface PhotoSuggestion {
  name: string;
  description: string;
  manufacturer: string;
  modelNumber: string;
  quantity: number;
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
