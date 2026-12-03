// Text of a group timeline event (system message), e.g. "Anna hat Bob und dich hinzugefügt" – the caller is "Du"/"dich".
import { useCallback } from "react";
import { useTranslations } from "next-intl";
import type { ChatSystem } from "@/lib/chatApi";

export function useChatSystemText(meId?: string) {
  const t = useTranslations("chat.groups");
  return useCallback((s: ChatSystem) => {
    const name = (u: { userId: string; name: string }) => (u.userId === meId ? t("youObject") : u.name || t("someone"));
    const names = s.users.map(name);
    const users = names.length <= 1 ? names.join("") : `${names.slice(0, -1).join(", ")} ${t("and")} ${names[names.length - 1]}`;
    const self = s.type === "moderator_auto" ? s.users.some((u) => u.userId === meId) : s.actor.userId === meId;
    if (!t.has(`system.${s.type}`)) return "";
    return t(`system.${s.type}`, { self: self ? "yes" : "no", actor: s.actor.name || t("someone"), users, title: s.title ?? "" });
  }, [t, meId]);
}
