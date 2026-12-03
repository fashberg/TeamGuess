import { configureStore, createSlice, isRejectedWithValue, type PayloadAction } from "@reduxjs/toolkit";
import { api } from "./api";

export interface Toast { id: number; message: string; severity: "success" | "info" | "warning" | "error"; action?: { label: string; href: string } }

const uiSlice = createSlice({
  name: "ui",
  initialState: { toasts: [] as Toast[], nextId: 1, tenantInactive: false },
  reducers: {
    pushToast: (state, a: PayloadAction<Omit<Toast, "id">>) => {
      state.toasts.push({ ...a.payload, id: state.nextId++ });
    },
    dropToast: (state, a: PayloadAction<number>) => {
      state.toasts = state.toasts.filter((t) => t.id !== a.payload);
    },
  },
  extraReducers: (b) => {
    // Tenant was deactivated: any API response with tenant_inactive turns on the full-screen notice
    b.addMatcher(api.endpoints.me.matchFulfilled, (state) => { state.tenantInactive = false; });
    b.addMatcher(isRejectedWithValue, (state, a) => {
      if ((a.payload as { data?: { error?: string } } | undefined)?.data?.error === "tenant_inactive") state.tenantInactive = true;
    });
  },
});

export const { pushToast, dropToast } = uiSlice.actions;

export const makeStore = () =>
  configureStore({
    reducer: { [api.reducerPath]: api.reducer, ui: uiSlice.reducer },
    middleware: (getDefault) => getDefault().concat(api.middleware),
  });

export type AppStore = ReturnType<typeof makeStore>;
export type RootState = ReturnType<AppStore["getState"]>;
export type AppDispatch = AppStore["dispatch"];
