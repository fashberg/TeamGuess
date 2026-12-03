"use client";
// Admin mode (backend api/admin_mode.go): staff act as ordinary players unless they switch it on. Switching resets
// the cached API data, because the effective role – and with it lists, ranges and admin routes – changes.
import { useCallback } from "react";
import { api, useSetAdminModeMutation } from "./api";
import { useAppDispatch } from "./hooks";

const adminTodosApi = api.injectEndpoints({
  endpoints: (b) => ({
    // staff: open to-dos of the own tenant – also while admin mode is off (header shield); refreshed by "admin_todo"
    adminTodos: b.query<{ todos: number }, void>({ query: () => "/me/admin-todos", providesTags: ["Overview"] }),
  }),
});
export const { useAdminTodosQuery } = adminTodosApi;

export function useAdminModeSwitch() {
  const [set, state] = useSetAdminModeMutation();
  const dispatch = useAppDispatch();
  const toggle = useCallback(async (on: boolean) => {
    await set(on).unwrap();
    dispatch(api.util.resetApiState());
  }, [set, dispatch]);
  return { toggle, busy: state.isLoading };
}
