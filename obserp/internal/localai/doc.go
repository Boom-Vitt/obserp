// Package localai holds the model-independent parts of local document AI that
// obserpd's OCR and knowledge-base code share.
//
// OCR: OCRPage and the page limits, the review warning, Typhoon OCR prompts and
// output normalization, and field parsing. ParseOCRFields and
// ParseFallbackFields turn a transcription into OCRFields; FieldMetadata
// explains where each field came from; OCRStructureSchema is the JSON schema
// for structured extraction. All transcription is unverified and review-only:
// unknown fields serialize as JSON null, and exact integer satang never travels
// through float. Field confidence is a validation heuristic, not recognition
// probability.
//
// Thai text: SegmentThai and LexicalWords find word boundaries with a pinned,
// licensed ICU dictionary and bounded pure-Go dynamic segmentation, not
// substrings or exceptions; see THIRD-PARTY-NOTICES.txt.
//
// The package runs no model. Inference goes through obserpd's OpenAI-compatible
// backends (MLX, llama.cpp or vLLM).
package localai
