// Web Push for chat messages: VAPID key and the account's subscribed devices (backend: internal/api/push.go).
import { api } from "./api";

export interface PushDevice { id: string; label: string; createdAt: string; lastUsedAt: string | null }
export interface PushSubscriptionInput { endpoint: string; keys: { p256dh: string; auth: string } }

export const pushApi = api.enhanceEndpoints({ addTagTypes: ["PushDevices"] }).injectEndpoints({
  endpoints: (b) => ({
    /** The installation's VAPID application server key (base64url). */
    pushKey: b.query<{ publicKey: string }, void>({ query: () => "/push/key" }),
    pushDevices: b.query<{ devices: PushDevice[] }, void>({ query: () => "/push/subscriptions", providesTags: ["PushDevices"] }),
    /** 400 invalid_subscription / unsupported_push_service, 403 impersonating. */
    pushSubscribe: b.mutation<{ id: string }, PushSubscriptionInput>({
      query: (body) => ({ url: "/push/subscriptions", method: "POST", body }), invalidatesTags: ["PushDevices"],
    }),
    pushUnsubscribe: b.mutation<{ ok: boolean }, string>({
      query: (endpoint) => ({ url: "/push/unsubscribe", method: "POST", body: { endpoint } }), invalidatesTags: ["PushDevices"],
    }),
    pushDeleteDevice: b.mutation<{ ok: boolean }, string>({
      query: (id) => ({ url: `/push/subscriptions/${id}`, method: "DELETE" }), invalidatesTags: ["PushDevices"],
    }),
  }),
});

export const { usePushKeyQuery, usePushDevicesQuery, usePushSubscribeMutation, usePushUnsubscribeMutation, usePushDeleteDeviceMutation } = pushApi;
