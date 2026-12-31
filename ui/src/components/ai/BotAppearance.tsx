import { useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { BOT_AVATAR_KEYS, type BotCatalog } from "../../lib/aiBotsApi";
import { BotIcon } from "./BotIcon";
import { fetchAIModels } from "./streamClient";

type ModelChoice = Partial<BotCatalog["models"][number]> & { id?: string; role?: string };

// Keep live roles until after the merge. A catalog entry may lack capabilities for the same ID.
async function loadModels() {
  const data: { installed?: ModelChoice[]; models?: ModelChoice[] } = await fetchAIModels();
  return data.installed ?? data.models ?? [];
}

function chatModels(sources: ModelChoice[]) {
  const models = new Map<string, string>();
  const chat = new Set<string>();
  const excluded = new Set<string>();
  for (const m of sources) {
    const id = m.id || m.name;
    if (!id) continue;
    models.set(id, m.name || id);
    const caps = m.capabilities ?? [];
    if (m.role === "chat" || caps.includes("completion") || caps.includes("chat")) chat.add(id);
    else if (m.role || caps.includes("embedding") || caps.includes("embeddings")) excluded.add(id);
  }
  for (const id of excluded) if (!chat.has(id)) models.delete(id);
  return models;
}

interface AppearanceProps {
  avatar: string;
  model: string;
  setAvatar: (key: string) => void;
  setModel: (id: string) => void;
  catalog?: BotCatalog;
  tx: (th: string, en: string) => string;
}

export function BotAppearance({ avatar, setAvatar, model, setModel, catalog, tx }: AppearanceProps) {
  const group = useId();
  const live = useQuery({ queryKey: ["ai-bots", "models"], queryFn: loadModels, retry: false });
  const models = chatModels([...(catalog?.models ?? []), ...(live.data ?? [])]);
  const stale = model && !models.has(model);

  return (
    <>
      <fieldset className="bb-field">
        <legend id={group}>{tx("มาสคอต", "Mascot")}</legend>
        <p className="bb-muted" id={`${group}-mascot`}>
          {tx("มาสคอตเปลี่ยนเฉพาะรูปบอท ตั้งค่าโมเดลและคำสั่ง (SOUL.md) แยกกัน",
            "The mascot changes only the bot’s appearance. Set the model and instructions (SOUL.md) separately.")}
        </p>
        <div className="bb-mascots" role="radiogroup" aria-labelledby={group} aria-describedby={`${group}-mascot`}>
          {BOT_AVATAR_KEYS.map((key) => {
            const label = key[0].toUpperCase() + key.slice(1, key.indexOf("-"));
            return (
              <label key={key}>
                <input
                  type="radio"
                  name={group}
                  aria-label={label}
                  data-testid={`mascot-${key}`}
                  value={key}
                  checked={avatar === key}
                  onChange={() => setAvatar(key)}
                />
                <BotIcon avatarKey={key} name={label} size={36} />
                {label}
              </label>
            );
          })}
        </div>
      </fieldset>
      <label className="bb-field">
        <span>{tx("โมเดล", "Model")}</span>
        <select
          className="cl-input"
          data-testid="bot-model"
          value={model}
          aria-describedby={`${group}-models`}
          ref={(el) => el?.setCustomValidity?.(stale ? tx("เลือกโมเดลใหม่หรือใช้ค่าเริ่มต้น", "Choose another model or the system default.") : "")}
          onChange={(e) => setModel(e.target.value)}
        >
          <option value="">{tx("ค่าเริ่มต้นของระบบ (อัตโนมัติ)", "System default (automatic)")}</option>
          {stale ? <option disabled value={model}>{model} ({tx("ไม่พร้อมใช้งาน", "Unavailable")})</option> : null}
          {Array.from(models, ([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </select>
      </label>
      <p className="bb-muted" id={`${group}-models`}>
        {!live.isPending && !models.size ? tx("ไม่มีโมเดลสนทนาให้เลือกในขณะนี้ ", "No chat models to choose from right now. ") : null}
        {tx("ซ่อนโมเดลที่ใช้ทำ Embedding อย่างเดียว เพราะตอบแชตไม่ได้", "Embedding-only models are hidden because they cannot chat.")}
      </p>
    </>
  );
}
