// Admin: the personal invitation link of a person to copy and pass on (WhatsApp …) instead of the invitation mail.
import { api, withTenant } from "./api";

export const inviteLinkApi = api.injectEndpoints({
  endpoints: (b) => ({
    adminInviteLink: b.mutation<{ link: string; expiresAt: string }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/users/${id}/invite-link`, tenant), method: "POST" }),
    }),
  }),
});

export const { useAdminInviteLinkMutation } = inviteLinkApi;
