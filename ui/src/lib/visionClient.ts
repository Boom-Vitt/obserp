import { fetchJSON } from "./api";

export interface IdentifiedObject {
  label: string;
  category: string;
  count: number;
  confidence: number;
  notes: string;
  attributes?: string[];
}

export interface VisionIdentifyRequest {
  image_base64: string;
  filename?: string;
  prompt?: string;
  context?: string;
}

export interface VisionIdentifyResponse {
  summary: string;
  summary_th?: string;
  summary_en?: string;
  scene_type?: string;
  objects: IdentifiedObject[];
  model: string;
  elapsed_ms: number;
  filename?: string;
}

export function identifyObjects(
  req: VisionIdentifyRequest,
  signal?: AbortSignal,
): Promise<VisionIdentifyResponse> {
  return fetchJSON<VisionIdentifyResponse>("/api/v2/ai/vision/identify", {
    method: "POST",
    body: JSON.stringify(req),
    signal,
  });
}
