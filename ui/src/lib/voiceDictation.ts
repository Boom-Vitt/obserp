// Re-export multi-segment voice dictation helpers from the lazy VoiceToKbButton module
// so Vite's /src/lib/ -> app-core manualChunk rule does not bloat the initial entry JS bundle.
export {
  DICTATION_SEGMENT_MS,
  appendTranscriptSegment,
  createSegmentedDictation,
  suggestTitleFromTranscript,
  transcribeDictationClip,
  voiceDictationSupported,
  type DictationState,
  type SegmentedDictationController,
  type SegmentedDictationOptions,
  type VoiceTranscriptResult,
} from "../components/ai/VoiceToKbButton";
