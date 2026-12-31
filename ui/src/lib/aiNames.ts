/**
 * The one place in the UI that knows AI tool and vendor names. The Data Factory shows the hospital's data, not which
 * assistant a record came from, so labels the server sends (agent names, model hints, advice text) get neutral wording
 * at render time. The stored value and the filter value stay as the server sent them.
 */

/** The server's assistant source ids (datafactory store.go sourceDisplayNames), in a fixed order for their numbers. */
const KNOWN = ["claude-code", "codex", "gemini", "antigravity", "chatgpt", "claude-chat", "grok", "cowork"];

/** A tool or vendor name with what usually follows it: "Claude Code", "Claude.ai", "Gemini CLI", "Gemini 4 Carbon",
 * "gemini_4_carbon", "ChatGPT", "GitHub Copilot". Grok and Cowork only as whole words ("coworker" stays). */
const NAMES =
  /\b(?:(?:github[\s-]+)?(?:claude|gemini|codex|chat\s*gpt|openai|anthropic|antigravity|copilot)[\w.-]*(?:\s+(?:code|desktop|chat|cli|\d[\w.]*(?:\s+(?:pro|flash|carbon|ultra|lite))?)\b)?|(?:grok|cowork)\b)/gi;

const word = (th: boolean) => (th ? "ผู้ช่วย AI" : "AI assistant");

/** Free text from the server: each name becomes "AI assistant" in the text's own language, and a list of them
 * ("Claude Code or Codex") becomes one. */
export function neutralAiText(text: string): string {
  const w = word(/[ก-๙]/.test(text));
  const out = text.replace(NAMES, w);
  return out === text ? text : out.replace(new RegExp(`${w}(?:\\s*(?:,|/|&|·|or|and|หรือ|และ)?\\s*${w})+`, "g"), w);
}

/** A record's source as a neutral label. Each known assistant gets a number, so its rows stay apart. */
export function neutralAiSource(source: string, label: string, th: boolean): string {
  const n = KNOWN.indexOf(source);
  return n >= 0 ? `${word(th)} ${n + 1}` : neutralAiText(label || source);
}
