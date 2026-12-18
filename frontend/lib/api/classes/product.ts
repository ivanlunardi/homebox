import { BaseAPI, route } from "../base";
import type {
  BarcodeProduct,
  ImageIdentifyListResult,
  ImageIdentifyRequest,
  ImageIdentifyResult,
  TagSuggestRequest,
  TagSuggestResult,
} from "../types/data-contracts";

export class ProductAPI extends BaseAPI {
  searchFromBarcode(productEAN: string, signal?: AbortSignal) {
    return this.http.get<BarcodeProduct[]>({ url: route(`/products/search-from-barcode`, { productEAN }), signal });
  }

  identifyFromImage(body: ImageIdentifyRequest) {
    return this.http.post<ImageIdentifyRequest, ImageIdentifyResult>({
      url: route(`/products/identify-from-image`),
      body,
    });
  }

  identifyAllFromImage(body: ImageIdentifyRequest) {
    return this.http.post<ImageIdentifyRequest, ImageIdentifyListResult>({
      url: route(`/products/identify-all-from-image`),
      body,
    });
  }

  suggestTags(body: TagSuggestRequest) {
    return this.http.post<TagSuggestRequest, TagSuggestResult>({
      url: route(`/products/suggest-tags`),
      body,
    });
  }
}
