"use client";
// Opens the 1:1 chat with a player (family tenants): POST /api/chat/direct → /chat/{id}. Refusals (the person is under
// 14 or may not be written to) come back as a toast with the reason instead.
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { errorCode, useMeQuery } from "@/lib/api";
import { useChatDirectMutation } from "@/lib/chatApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";

export function useOpenChat() {
  const t = useTranslations("chat");
  const router = useRouter();
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  const [direct, state] = useChatDirectMutation();
  /** chat possible for me at all: family tenant and not under 14 */
  const available = me?.tenant.edition === "family" && me.chatAvailable !== false && !me.user.guest;
  const open = async (userId: string) => {
    try {
      const c = await direct(userId).unwrap();
      router.push(`/chat/${c.id}`);
      return true;
    } catch (e) {
      const code = errorCode(e);
      const key = code === "chat_minor" ? "errors.personMinor" : code === "chat_not_available" ? "errors.notAvailable"
        : code === "impersonating" ? "blocked.impersonating" : "errors.open";
      dispatch(pushToast({ message: t(key), severity: "info" }));
      return false;
    }
  };
  return { open, available, loading: state.isLoading };
}
