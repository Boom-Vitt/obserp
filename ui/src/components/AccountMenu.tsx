import { CircleUserRound, Languages, LogOut, Moon, Sparkles, Sun } from "lucide-react";
import { lazy, Suspense, useState } from "react";
import { useI18n } from "../lib/i18n";
import { useTheme } from "../lib/theme";
import { useAccess } from "./AuthGate";
import { MenuButton, MenuItem } from "./Menu";

const LazyAiSettings = lazy(() => import("./ai/AiSettingsDialog"));

// Personal preferences (language, theme) and the AI settings live here; the 2D/3D switch is the one top-bar toggle.
export function AccountMenu({ email, signOut }: { email: string; signOut: () => Promise<void> }) {
  const { locale, toggleLocale, t } = useI18n();
  const { resolvedTheme, toggleTheme } = useTheme();
  const access = useAccess();
  const th = locale === "th";
  const [aiSettings, setAiSettings] = useState(false);

  return (
    <>
      <MenuButton
        className="cl-account"
        label={t("account")}
        testId="account-menu-trigger"
        trigger={
          <>
            <CircleUserRound size={17} aria-hidden />
            <span className="cl-toolbar-label">{t("account")}</span>
          </>
        }
        header={<strong data-testid="session-email">{email}</strong>}
      >
        {access.can("assistant") ? (
          <MenuItem testId="ai-settings-open" onSelect={() => setAiSettings(true)}>
            <Sparkles size={16} aria-hidden />
            {th ? "ตั้งค่า AI" : "AI settings"}
          </MenuItem>
        ) : null}
        <MenuItem testId="locale-toggle" keepOpen onSelect={toggleLocale}>
          <Languages size={16} aria-hidden />
          {th ? "ภาษา: ไทย → English" : "Language: English → ไทย"}
        </MenuItem>
        <MenuItem testId="theme-toggle" keepOpen onSelect={toggleTheme}>
          {resolvedTheme === "light" ? <Moon size={16} aria-hidden /> : <Sun size={16} aria-hidden />}
          {resolvedTheme === "light" ? (th ? "โหมดมืด" : "Dark mode") : th ? "โหมดสว่าง" : "Light mode"}
        </MenuItem>
        <MenuItem testId="logout-button" onSelect={() => void signOut()}>
          <LogOut size={16} aria-hidden />
          {t("signOut")}
        </MenuItem>
      </MenuButton>
      {aiSettings ? (
        <Suspense fallback={null}>
          <LazyAiSettings onClose={() => setAiSettings(false)} />
        </Suspense>
      ) : null}
    </>
  );
}
