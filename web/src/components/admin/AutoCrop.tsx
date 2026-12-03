"use client";
// Admin → Auto crop (tenant admins): all profile photos of the tenant with a live preview of the automatic face crop
// for the slider values, saving them as the tenant default and applying the auto crop to selected photos.
// The preview ports storage.AutoCrop/PhotoCrop.Clamp (backend/internal/storage/photo.go); faces and originals load
// lazily (IntersectionObserver) with limited concurrency, originals are downscaled once and rendered via CSS.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslations } from "next-intl";
import {
  Alert, Box, Button, Card, Checkbox, Chip, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle,
  LinearProgress, Paper, Slider, Stack, Typography,
} from "@mui/material";
import {
  AUTOCROP_CHUNK, autoCropFaceUrl, autoCropOriginalUrl, invalidatePhotoTags, useApplyAutoCropMutation, useAutoCropQuery,
  useSaveAutoCropParamsMutation, type AutoCropParamKey, type AutoCropParams, type AutoCropPhoto, type AutoCropResultStatus,
  type AutoCropTarget, type FaceBox, type FaceInfo,
} from "@/lib/autocropApi";
import { mediaUrl, useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useErrorMessage } from "@/lib/useSafe";

// ---- crop geometry (exact port of backend/internal/storage/photo.go) ----

/** storage.MinCropSide / storage.MaxCropFactor */
const MIN_CROP_SIDE = 32;
const MAX_CROP_FACTOR = 1.5;
export interface Crop { x: number; y: number; size: number }

/** Go's math.Round: half away from zero (Math.round rounds -2.5 to -2). */
const goRound = (v: number) => Math.sign(v) * Math.round(Math.abs(v));

/** storage.CenterCrop */
export const centerCrop = (w: number, h: number): Crop => {
  const n = Math.min(w, h);
  return { x: Math.trunc((w - n) / 2), y: Math.trunc((h - n) / 2), size: n };
};

/** storage.PhotoCrop.Clamp */
export function clampCrop(c: Crop, w: number, h: number): Crop {
  const size = Math.max(Math.min(c.size, Math.trunc(MAX_CROP_FACTOR * Math.max(w, h))), Math.min(MIN_CROP_SIDE, w, h));
  const axis = (pos: number, dim: number) => (size <= dim ? Math.max(0, Math.min(pos, dim - size)) : Math.max(dim - size, Math.min(pos, 0)));
  return { x: axis(c.x, w), y: axis(c.y, h), size };
}

/** storage.AutoCrop with the given parameters. */
export function autoCrop(w: number, h: number, f: FaceBox, p: AutoCropParams): Crop {
  const size = Math.min(f.h / p.faceShare, Math.max(p.maxPad * Math.min(w, h), f.h));
  const x = f.eyeX - size / 2;
  const y = f.eyeY - p.eyeLine * size;
  const c = clampCrop({ x: goRound(x), y: goRound(y), size: goRound(size) }, w, h);
  if (c.size > w) c.x = Math.trunc((w - c.size) / 2);
  if (c.size > h) c.y = Math.trunc((h - c.size) / 2);
  return c;
}

// ---- lazy face/original loading ----

type Entry =
  | { status: "loading" }
  | { status: "ready"; src: string; width: number; height: number; face: FaceBox | null }
  | { status: "no_original" | "unavailable" | "error" };

const PREVIEW_SIDE = 480; // long side of the downscaled original kept for the preview
const CONCURRENCY = 4;
const keyOf = (t: AutoCropTarget) => `${t.kind}:${t.id}`;

async function loadOriginal(url: string): Promise<string> {
  const res = await fetch(url, { credentials: "include", cache: "no-store" });
  if (!res.ok) throw Object.assign(new Error(String(res.status)), { status: res.status });
  const full = URL.createObjectURL(await res.blob());
  try {
    const img = new Image();
    await new Promise<void>((ok, fail) => { img.onload = () => ok(); img.onerror = () => fail(new Error("image")); img.src = full; });
    // keep only a small copy: hundreds of decoded 2000 px originals would exhaust the memory
    const k = Math.min(1, PREVIEW_SIDE / Math.max(img.naturalWidth, img.naturalHeight));
    const c = document.createElement("canvas");
    c.width = Math.max(1, Math.round(img.naturalWidth * k));
    c.height = Math.max(1, Math.round(img.naturalHeight * k));
    c.getContext("2d")!.drawImage(img, 0, 0, c.width, c.height);
    const blob = await new Promise<Blob | null>((ok) => c.toBlob(ok, "image/jpeg", 0.85));
    if (!blob) throw new Error("canvas");
    return URL.createObjectURL(blob);
  } finally {
    URL.revokeObjectURL(full);
  }
}

/** Face + original per photo, loaded on request (tile visible) with at most CONCURRENCY parallel loads. */
function useFaceLoader(tenant: string | undefined, onUnavailable: () => void) {
  const [entries, setEntries] = useState<Record<string, Entry>>({});
  const queue = useRef<AutoCropTarget[]>([]);
  const requested = useRef(new Set<string>());
  const running = useRef(0);
  const urls = useRef<string[]>([]);
  const unavailable = useRef(false);
  const alive = useRef(true);
  const onUnavailableRef = useRef(onUnavailable);
  onUnavailableRef.current = onUnavailable;

  useEffect(() => {
    alive.current = true;
    return () => { alive.current = false; urls.current.forEach((u) => URL.revokeObjectURL(u)); urls.current = []; };
  }, []);

  const set = useCallback((k: string, e: Entry) => { if (alive.current) setEntries((m) => ({ ...m, [k]: e })); }, []);

  const pump = useCallback(() => {
    while (running.current < CONCURRENCY && queue.current.length > 0) {
      const t = queue.current.shift()!;
      const k = keyOf(t);
      if (unavailable.current) { set(k, { status: "unavailable" }); continue; }
      running.current++;
      (async () => {
        try {
          const res = await fetch(autoCropFaceUrl(t, tenant), { credentials: "include", cache: "no-store" });
          if (res.status === 404) { set(k, { status: "no_original" }); return; }
          if (res.status === 503) {
            unavailable.current = true;
            set(k, { status: "unavailable" });
            onUnavailableRef.current();
            return;
          }
          if (!res.ok) throw new Error(String(res.status));
          const info = (await res.json()) as FaceInfo;
          const src = await loadOriginal(autoCropOriginalUrl(t, tenant));
          if (!alive.current) { URL.revokeObjectURL(src); return; }
          urls.current.push(src);
          set(k, { status: "ready", src, width: info.width, height: info.height, face: info.face });
        } catch (e) {
          set(k, { status: (e as { status?: number }).status === 404 ? "no_original" : "error" });
        } finally {
          running.current--;
          if (alive.current) pump();
        }
      })();
    }
  }, [tenant, set]);

  const request = useCallback((t: AutoCropTarget) => {
    const k = keyOf(t);
    if (requested.current.has(k)) return;
    requested.current.add(k);
    set(k, { status: "loading" });
    queue.current.push(t);
    pump();
  }, [pump, set]);

  return { entries, request };
}

// ---- UI ----

const PARAM_KEYS: AutoCropParamKey[] = ["faceShare", "eyeLine", "maxPad"];
const fmt = (k: AutoCropParamKey, v: number) => (k === "maxPad" ? `× ${v.toFixed(2)}` : `${Math.round(v * 100)} %`);
const sameParams = (a?: AutoCropParams, b?: AutoCropParams) => !!a && !!b && PARAM_KEYS.every((k) => Math.abs(a[k] - b[k]) < 1e-9);
const selectable = (p: AutoCropPhoto) => p.hasOriginal;

/** Square preview of the crop: the original positioned via percentages; padded areas show a blurred enlargement. */
function CropPreview({ entry, params }: { entry: Extract<Entry, { status: "ready" }>; params: AutoCropParams }) {
  const { width: w, height: h, face, src } = entry;
  const c = face ? autoCrop(w, h, face, params) : centerCrop(w, h);
  const padded = c.x < 0 || c.y < 0 || c.x + c.size > w || c.y + c.size > h;
  const pct = (v: number) => `${(v / c.size) * 100}%`;
  return (
    <>
      {padded && (
        <Box component="img" src={src} alt="" sx={{ position: "absolute", inset: 0, width: "100%", height: "100%", objectFit: "cover",
          filter: "blur(6px) brightness(0.8)", transform: "scale(1.1)" }} />
      )}
      <Box component="img" src={src} alt="" sx={{ position: "absolute", maxWidth: "none", left: pct(-c.x), top: pct(-c.y), width: pct(w), height: pct(h) }} />
    </>
  );
}

function Tile({ photo, entry, params, checked, onToggle, onVisible }: {
  photo: AutoCropPhoto; entry?: Entry; params: AutoCropParams; checked: boolean; onToggle: () => void; onVisible: () => void;
}) {
  const t = useTranslations("autocrop");
  const ref = useRef<HTMLDivElement>(null);
  const noOriginal = !photo.hasOriginal || entry?.status === "no_original";
  useEffect(() => {
    if (noOriginal || entry) return;
    const el = ref.current;
    if (!el) return;
    if (typeof IntersectionObserver === "undefined") { onVisible(); return; }
    const io = new IntersectionObserver((xs) => { if (xs.some((x) => x.isIntersecting)) { io.disconnect(); onVisible(); } }, { rootMargin: "200px" });
    io.observe(el);
    return () => io.disconnect();
  }, [noOriginal, entry, onVisible]);
  const current = mediaUrl(photo.photo);
  const stateKey = noOriginal ? "noOriginal" : photo.state || null;
  return (
    <Card ref={ref} variant="outlined" data-testid={`autocrop-tile-${photo.id}`} data-state={photo.state}
      sx={{ p: 1, opacity: noOriginal ? 0.6 : 1, display: "flex", flexDirection: "column", gap: 0.75 }}>
      <Box sx={{ position: "relative", width: "100%", aspectRatio: "1", overflow: "hidden", borderRadius: 1, bgcolor: "action.hover" }}>
        {entry?.status === "ready" ? <CropPreview entry={entry} params={params} />
          : (noOriginal || entry?.status === "unavailable" || entry?.status === "error") && current
            ? <Box component="img" src={current} alt="" sx={{ position: "absolute", inset: 0, width: "100%", height: "100%", objectFit: "cover" }} />
            : null}
        {(!entry || entry.status === "loading") && !noOriginal && (
          <Box sx={{ position: "absolute", inset: 0, display: "grid", placeItems: "center" }}><CircularProgress size={24} /></Box>
        )}
        {entry?.status === "ready" && current && (
          <Box component="img" src={current} alt={t("current")} title={t("current")}
            sx={{ position: "absolute", right: 4, bottom: 4, width: "28%", aspectRatio: "1", objectFit: "cover", borderRadius: 1,
              border: 2, borderColor: "background.paper", boxShadow: 1 }} />
        )}
        {entry?.status === "ready" && !entry.face && (
          <Typography variant="caption" sx={{ position: "absolute", left: 0, right: 0, top: 0, px: 0.5, bgcolor: "rgba(0,0,0,0.55)", color: "#fff", textAlign: "center" }}>
            {t("noFaceHint")}
          </Typography>
        )}
        {entry?.status === "error" && (
          <Typography variant="caption" sx={{ position: "absolute", left: 0, right: 0, bottom: 0, px: 0.5, bgcolor: "rgba(0,0,0,0.55)", color: "#fff", textAlign: "center" }}>
            {t("previewError")}
          </Typography>
        )}
      </Box>
      <Stack direction="row" spacing={0.5} sx={{ alignItems: "center", minWidth: 0 }}>
        <Checkbox size="small" checked={checked && !noOriginal} disabled={noOriginal} onChange={onToggle} sx={{ p: 0.25 }}
          slotProps={{ input: { "aria-label": photo.name, ...({ "data-testid": `autocrop-check-${photo.id}` } as object) } }} />
        <Typography variant="body2" noWrap title={photo.name} sx={{ flex: 1, minWidth: 0 }}>{photo.name}</Typography>
      </Stack>
      {stateKey && (
        <Chip size="small" variant="outlined" label={t(`state.${stateKey}`)} sx={{ alignSelf: "flex-start" }}
          color={stateKey === "manual" ? "warning" : stateKey === "auto" ? "success" : "default"} />
      )}
    </Card>
  );
}

export default function AutoCrop({ tenant }: { tenant?: string }) {
  const t = useTranslations("autocrop");
  const tc = useTranslations("common");
  const errMsg = useErrorMessage();
  const dispatch = useAppDispatch();
  const { data, error, isLoading } = useAutoCropQuery({ tenant });
  const [saveParams, saveState] = useSaveAutoCropParamsMutation();
  const [applyChunk] = useApplyAutoCropMutation();
  const [params, setParams] = useState<AutoCropParams | null>(null);
  const [selected, setSelected] = useState<Set<string> | null>(null);
  const [faceUnavailable, setFaceUnavailable] = useState(false);
  const { entries, request } = useFaceLoader(tenant, useCallback(() => setFaceUnavailable(true), []));
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [progress, setProgress] = useState<{ done: number; total: number } | null>(null);
  const [summary, setSummary] = useState<Record<AutoCropResultStatus, number> | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  // initial slider values + default selection once the list arrived (refetches keep the admin's choice)
  useEffect(() => {
    if (!data) return;
    setParams((p) => p ?? data.params);
    setSelected((s) => s ?? new Set(data.photos.filter((p) => selectable(p) && p.state !== "manual").map(keyOf)));
  }, [data]);

  const photos = useMemo(() => data?.photos ?? [], [data]);
  const byKey = useMemo(() => new Map(photos.map((p) => [keyOf(p), p])), [photos]);
  const isSelectable = useCallback((p: AutoCropPhoto) => selectable(p) && entries[keyOf(p)]?.status !== "no_original", [entries]);
  const chosen = useMemo(() => [...(selected ?? [])].map((k) => byKey.get(k)).filter((p): p is AutoCropPhoto => !!p && isSelectable(p)),
    [selected, byKey, isSelectable]);
  const manualChosen = chosen.filter((p) => p.state === "manual").length;
  const visibleCallbacks = useRef(new Map<string, () => void>());
  const onVisible = (p: AutoCropPhoto) => {
    const k = keyOf(p);
    let cb = visibleCallbacks.current.get(k);
    if (!cb) { cb = () => request({ kind: p.kind, id: p.id }); visibleCallbacks.current.set(k, cb); }
    return cb;
  };

  if (isLoading) return <CircularProgress />;
  if (error || !data) return <Alert severity="error">{errMsg(error)}</Alert>;
  if (!params || !selected) return null;

  const selectWhere = (pred: (p: AutoCropPhoto) => boolean) => setSelected(new Set(photos.filter((p) => isSelectable(p) && pred(p)).map(keyOf)));
  const toggle = (p: AutoCropPhoto) => setSelected((s) => {
    const n = new Set(s);
    const k = keyOf(p);
    if (n.has(k)) n.delete(k); else n.add(k);
    return n;
  });
  const save = async () => {
    setActionError(null);
    try {
      const res = await saveParams({ tenant, params }).unwrap();
      setParams(res.params);
      dispatch(pushToast({ message: t("saved"), severity: "success" }));
    } catch (e) {
      setActionError(errMsg(e));
    }
  };
  const apply = async () => {
    setConfirmOpen(false);
    setActionError(null);
    setSummary(null);
    const targets = chosen.map((p) => ({ kind: p.kind, id: p.id }));
    const counts: Record<AutoCropResultStatus, number> = { cropped: 0, unchanged: 0, noface: 0, no_original: 0, error: 0 };
    setProgress({ done: 0, total: targets.length });
    for (let i = 0; i < targets.length; i += AUTOCROP_CHUNK) {
      const chunk = targets.slice(i, i + AUTOCROP_CHUNK);
      try {
        const res = await applyChunk({ tenant, targets: chunk, params }).unwrap();
        res.results.forEach((r) => { counts[r.status] = (counts[r.status] ?? 0) + 1; });
      } catch (e) {
        counts.error += chunk.length;
        setActionError(errMsg(e));
      }
      setProgress({ done: Math.min(i + chunk.length, targets.length), total: targets.length });
    }
    dispatch(invalidatePhotoTags());
    setProgress(null);
    setSummary(counts);
  };
  const busy = !!progress;
  const ranges = data.ranges;

  return (
    <Stack spacing={2} data-testid="autocrop-page">
      <Paper variant="outlined" sx={{ p: 2, position: { md: "sticky" }, top: { md: 72 }, zIndex: 2 }}>
        <Stack spacing={1.5}>
          <Typography variant="h6">{t("title")}</Typography>
          <Typography variant="body2" color="text.secondary">{t("intro")}</Typography>
          <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", md: "repeat(3, 1fr)" }, columnGap: 3, rowGap: 1 }}>
            {PARAM_KEYS.map((k) => (
              <Box key={k}>
                <Stack direction="row" sx={{ justifyContent: "space-between", alignItems: "baseline" }}>
                  <Typography variant="body2" sx={{ fontWeight: 600 }} id={`autocrop-label-${k}`}>{t(k)}</Typography>
                  <Typography variant="body2" sx={{ fontVariantNumeric: "tabular-nums" }} data-testid={`autocrop-value-${k}`}>{fmt(k, params[k])}</Typography>
                </Stack>
                <Slider size="small" value={params[k]} min={ranges[k][0]} max={ranges[k][1]} step={0.01} disabled={busy}
                  onChange={(_, v) => setParams((p) => (p ? { ...p, [k]: v as number } : p))} data-testid={`autocrop-slider-${k}`}
                  valueLabelDisplay="auto" valueLabelFormat={(v) => fmt(k, v)} slotProps={{ input: { "aria-labelledby": `autocrop-label-${k}` } }} />
                <Typography variant="caption" color="text.secondary">{t(`${k}Hint`)}</Typography>
              </Box>
            ))}
          </Box>
          <Stack direction={{ xs: "column", sm: "row" }} spacing={1}>
            <Button variant="outlined" onClick={() => setParams(data.defaults)} disabled={busy || sameParams(params, data.defaults)} data-testid="autocrop-reset">
              {t("reset")}
            </Button>
            <Button variant="contained" onClick={() => void save()} disabled={busy || saveState.isLoading || sameParams(params, data.params)} data-testid="autocrop-save">
              {t("save")}
            </Button>
          </Stack>
        </Stack>
      </Paper>

      {faceUnavailable && <Alert severity="warning" data-testid="autocrop-face-unavailable">{t("faceUnavailable")}</Alert>}
      {actionError && <Alert severity="error" onClose={() => setActionError(null)}>{actionError}</Alert>}
      {summary && (
        <Alert severity={summary.error > 0 ? "warning" : "success"} onClose={() => setSummary(null)} data-testid="autocrop-summary">
          {t("summary", { cropped: summary.cropped, unchanged: summary.unchanged, noface: summary.noface, errors: summary.error + summary.no_original })}
        </Alert>
      )}

      {photos.length === 0 ? <Alert severity="info">{t("empty")}</Alert> : (
        <>
          <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ alignItems: { sm: "center" }, flexWrap: "wrap" }}>
            <Stack direction="row" spacing={1}>
              <Button size="small" onClick={() => selectWhere(() => true)} disabled={busy} data-testid="autocrop-select-all">{t("selectAll")}</Button>
              <Button size="small" onClick={() => setSelected(new Set())} disabled={busy} data-testid="autocrop-select-none">{t("selectNone")}</Button>
              <Button size="small" onClick={() => selectWhere((p) => p.state === "auto")} disabled={busy} data-testid="autocrop-select-auto">{t("selectAuto")}</Button>
            </Stack>
            <Typography variant="body2" color="text.secondary" sx={{ flex: 1 }} data-testid="autocrop-count">
              {t("selected", { count: chosen.length, total: photos.filter(isSelectable).length })}
            </Typography>
            <Button variant="contained" onClick={() => setConfirmOpen(true)} disabled={busy || chosen.length === 0} data-testid="autocrop-apply">
              {t("apply", { count: chosen.length })}
            </Button>
          </Stack>
          {progress && (
            <Box data-testid="autocrop-progress">
              <LinearProgress variant="determinate" value={(progress.done / Math.max(1, progress.total)) * 100} />
              <Typography variant="caption" color="text.secondary">{t("progress", progress)}</Typography>
            </Box>
          )}
          <Typography variant="caption" color="text.secondary">{t("legend")}</Typography>
          <Box sx={{ display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(140px, 1fr))", gap: 1.5 }}>
            {photos.map((p) => (
              <Tile key={keyOf(p)} photo={p} entry={entries[keyOf(p)]} params={params} checked={selected.has(keyOf(p))}
                onToggle={() => toggle(p)} onVisible={onVisible(p)} />
            ))}
          </Box>
        </>
      )}

      <Dialog open={confirmOpen} onClose={() => setConfirmOpen(false)} maxWidth="xs" fullWidth>
        <DialogTitle>{t("confirmTitle")}</DialogTitle>
        <DialogContent>
          <Stack spacing={1}>
            <Typography>{t("confirmText", { count: chosen.length })}</Typography>
            {manualChosen > 0 && <Alert severity="warning" data-testid="autocrop-confirm-manual">{t("confirmManual", { count: manualChosen })}</Alert>}
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirmOpen(false)}>{tc("cancel")}</Button>
          <Button variant="contained" onClick={() => void apply()} data-testid="autocrop-confirm">{t("confirm")}</Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
}
