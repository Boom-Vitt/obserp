// Re-export from the lazy-loaded OCR feature module so app-core stays within the 250 KB entry JS budget.
export {
  DIGITAL_DOC_MODEL_KEY,
  DIGITAL_DOC_TEMPLATE_ID,
  ensureDigitalDocumentModel,
  findSavedDigitalDocumentByScanId,
  saveOcrToDigitalDb,
  type SaveDigitalDocumentInput,
  type SaveDigitalDocumentResult,
} from "../components/ai/ocrDigitalDb";
