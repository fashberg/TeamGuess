"use client";
// Profile photo: file or camera → crop square (proposed around the detected face by the server, then drag/pinch +
// zoom) → upload the original (≤ 2000 px) plus the crop;
// the server renders the 512×512 square and keeps the original, so the crop can be adjusted later
// (PhotoAdjustDialog: "Ausschnitt anpassen").
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslations } from "next-intl";
import FileDrop from "@/components/FileDrop";
import GuardedDialog from "@/components/GuardedDialog";
import {
  Alert, Box, Button, CircularProgress, DialogActions, DialogContent, DialogTitle, IconButton, Slider, Stack, Tooltip, Typography,
  useMediaQuery, useTheme,
} from "@mui/material";
import PhotoCameraRoundedIcon from "@mui/icons-material/PhotoCameraRounded";
import ImageRoundedIcon from "@mui/icons-material/ImageRounded";
import ZoomInRoundedIcon from "@mui/icons-material/ZoomInRounded";
import ZoomOutRoundedIcon from "@mui/icons-material/ZoomOutRounded";
import RotateRightRoundedIcon from "@mui/icons-material/RotateRightRounded";
import AutoFixHighRoundedIcon from "@mui/icons-material/AutoFixHighRounded";
import { type PhotoBase, type PhotoCrop, type PhotoMeta, type UploadPhoto, photoUrl, useRecropPhotoMutation } from "@/lib/photoApi";
import { errorCode, withTenant } from "@/lib/api";

const OUT = 512;
const VIEW = 260;
const MAX_ZOOM = 6;
/** The crop may reach beyond the image (zoom < 1) up to this factor of its long side (storage.MaxCropFactor);
 *  the rest is filled with a blurred enlargement of the photo – e.g. a tight portrait that should show the head. */
const MAX_CROP_FACTOR = 1.5;
/** Long side of the uploaded original (the server keeps it for re-cropping). */
const ORIGINAL_MAX = 2000;

interface View { zoom: number; x: number; y: number; rot: number } // x/y: image center relative to crop center (view pixels)

/** Image size after rotation. */
const dims = (img: HTMLImageElement, rot: number) =>
  rot % 180 !== 0 ? { w: img.naturalHeight, h: img.naturalWidth } : { w: img.naturalWidth, h: img.naturalHeight };

/** Smallest zoom: the crop square is MAX_CROP_FACTOR × the long side. */
const minZoom = (w: number, h: number) => Math.min(1, Math.min(w, h) / (MAX_CROP_FACTOR * Math.max(w, h)));

/** Draws the image with zoom/offset/rotation into a square context of the given size; when zoomed out beyond the
 *  image, a blurred and darkened enlargement fills the rest (like the server's rendering). */
function draw(ctx: CanvasRenderingContext2D, img: HTMLImageElement, v: View, size: number) {
  const { w, h } = dims(img, v.rot);
  const k = size / VIEW;
  const scale = Math.max(VIEW / w, VIEW / h) * v.zoom * k;
  ctx.fillStyle = "#fff";
  ctx.fillRect(0, 0, size, size);
  if (v.zoom < 1) {
    const cover = Math.max(size / w, size / h);
    ctx.save();
    ctx.filter = `blur(${Math.round(size / 24)}px) brightness(0.8)`;
    ctx.translate(size / 2, size / 2);
    ctx.rotate((v.rot * Math.PI) / 180);
    ctx.scale(cover * 1.1, cover * 1.1); // a bit larger so the blurred edges don't show
    ctx.drawImage(img, -img.naturalWidth / 2, -img.naturalHeight / 2);
    ctx.restore();
  }
  ctx.save();
  ctx.translate(size / 2 + v.x * k, size / 2 + v.y * k);
  ctx.rotate((v.rot * Math.PI) / 180);
  ctx.scale(scale, scale);
  ctx.drawImage(img, -img.naturalWidth / 2, -img.naturalHeight / 2);
  ctx.restore();
}

/** Clamp zoom and offset: on each axis the image either covers the crop area or lies completely inside it
 *  (zoomed out: padding only where the image is too small, like storage.PhotoCrop.Clamp). */
function clamp(img: HTMLImageElement, v: View): View {
  const { w, h } = dims(img, v.rot);
  const zoom = Math.min(MAX_ZOOM, Math.max(minZoom(w, h), v.zoom));
  const scale = Math.max(VIEW / w, VIEW / h) * zoom;
  const mx = Math.abs(w * scale - VIEW) / 2;
  const my = Math.abs(h * scale - VIEW) / 2;
  return { ...v, zoom, x: Math.min(mx, Math.max(-mx, v.x)), y: Math.min(my, Math.max(-my, v.y)) };
}

/** Crop position on one axis (see clamp): inside the image, or the image inside the square. */
const fitAxis = (pos: number, dim: number, size: number) =>
  size <= dim ? Math.max(0, Math.min(dim - size, pos)) : Math.max(dim - size, Math.min(0, pos));

/** View → crop square in pixels of the (rotated) image. */
export function cropFromView(w: number, h: number, v: View): PhotoCrop {
  const s = Math.max(VIEW / w, VIEW / h) * v.zoom; // view pixels per image pixel
  const size = Math.min(Math.floor(MAX_CROP_FACTOR * Math.max(w, h)), Math.round(VIEW / s));
  const x = Math.round(w / 2 - v.x / s - size / 2);
  const y = Math.round(h / 2 - v.y / s - size / 2);
  return { x: fitAxis(x, w, size), y: fitAxis(y, h, size), size };
}

/** Crop square (original pixels) → view (inverse of cropFromView, no rotation). */
export function viewFromCrop(w: number, h: number, c: PhotoCrop): View {
  const zoom = Math.min(w, h) / Math.max(1, c.size);
  const s = VIEW / Math.max(1, c.size);
  return { zoom, x: (w / 2 - (c.x + c.size / 2)) * s, y: (h / 2 - (c.y + c.size / 2)) * s, rot: 0 };
}

const toBlob = (c: HTMLCanvasElement, q: number) => new Promise<Blob | null>((res) => c.toBlob(res, "image/jpeg", q));

/** Rendered square (512 px) of the current view – preview/fallback. */
async function renderSquare(img: HTMLImageElement, v: View) {
  const c = document.createElement("canvas");
  c.width = OUT;
  c.height = OUT;
  const ctx = c.getContext("2d");
  if (!ctx) return null;
  ctx.imageSmoothingQuality = "high";
  draw(ctx, img, v, OUT);
  return toBlob(c, 0.9);
}

/** Upload body: rotated original scaled to ≤ ORIGINAL_MAX px + crop in its pixels + square preview. */
async function buildUpload(img: HTMLImageElement, v: View): Promise<UploadPhoto | null> {
  const { w, h } = dims(img, v.rot);
  const f = Math.min(1, ORIGINAL_MAX / Math.max(w, h));
  const c = document.createElement("canvas");
  c.width = Math.max(1, Math.round(w * f));
  c.height = Math.max(1, Math.round(h * f));
  const ctx = c.getContext("2d");
  if (!ctx) return null;
  ctx.imageSmoothingQuality = "high";
  ctx.fillStyle = "#fff";
  ctx.fillRect(0, 0, c.width, c.height);
  ctx.translate(c.width / 2, c.height / 2);
  ctx.rotate((v.rot * Math.PI) / 180);
  ctx.scale(f, f);
  ctx.drawImage(img, -img.naturalWidth / 2, -img.naturalHeight / 2);
  const crop = cropFromView(w, h, v);
  const k = c.width / w;
  const [original, square] = await Promise.all([toBlob(c, 0.92), renderSquare(img, v)]);
  if (!original || !square) return null;
  const size = Math.min(Math.floor(MAX_CROP_FACTOR * Math.max(c.width, c.height)), Math.round(crop.size * k));
  return { original, square, crop: { x: fitAxis(Math.round(crop.x * k), c.width, size), y: fitAxis(Math.round(crop.y * k), c.height, size), size } };
}

/** Server suggestion (POST /api/photo/suggest-crop): the crop around the detected face, as a view of the (unrotated)
 *  image – null without a face or on errors (the centred square stays). */
async function suggestView(img: HTMLImageElement): Promise<View | null> {
  const up = await buildUpload(img, { zoom: 1, x: 0, y: 0, rot: 0 });
  if (!up) return null;
  const body = new FormData();
  body.append("file", up.original, "photo.jpg");
  const res = await fetch("/api/photo/suggest-crop", { method: "POST", body, credentials: "same-origin" }).catch(() => null);
  if (!res?.ok) return null;
  const s = (await res.json()) as PhotoMeta & { face: boolean };
  if (!s.face || !s.width) return null;
  const k = img.naturalWidth / s.width; // server pixels → image pixels
  return clamp(img, viewFromCrop(img.naturalWidth, img.naturalHeight, { x: s.crop.x * k, y: s.crop.y * k, size: s.crop.size * k }));
}

/** Square crop area: drag (mouse/touch) to move, pinch or mouse wheel to zoom; circle = avatar preview. */
function Cropper({ img, view, setView }: { img: HTMLImageElement; view: View; setView: (v: View) => void }) {
  const ref = useRef<HTMLCanvasElement>(null);
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const gesture = useRef<{ v: View; x: number; y: number; dist: number } | null>(null);
  useEffect(() => {
    const c = ref.current;
    if (!c) return;
    const dpr = Math.min(window.devicePixelRatio || 1, 3);
    c.width = VIEW * dpr;
    c.height = VIEW * dpr;
    const ctx = c.getContext("2d");
    if (ctx) draw(ctx, img, view, VIEW * dpr);
  }, [img, view]);
  // gesture start: centroid + finger distance of the current pointers
  const start = (v: View) => {
    const ps = [...pointers.current.values()];
    const x = ps.reduce((a, p) => a + p.x, 0) / ps.length;
    const y = ps.reduce((a, p) => a + p.y, 0) / ps.length;
    const dist = ps.length > 1 ? Math.hypot(ps[0].x - ps[1].x, ps[0].y - ps[1].y) : 0;
    gesture.current = { v, x, y, dist };
  };
  const end = (e: React.PointerEvent) => {
    pointers.current.delete(e.pointerId);
    if (pointers.current.size) start(view);
    else gesture.current = null;
  };
  return (
    <Box sx={{ position: "relative", width: VIEW, height: VIEW, mx: "auto", alignSelf: "center", flexShrink: 0, touchAction: "none", cursor: "grab", borderRadius: 2, overflow: "hidden",
      "&:active": { cursor: "grabbing" } }}
      onPointerDown={(e) => {
        (e.target as Element).setPointerCapture(e.pointerId);
        pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
        start(view);
      }}
      onPointerMove={(e) => {
        const g = gesture.current;
        if (!g || !pointers.current.has(e.pointerId)) return;
        pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
        const ps = [...pointers.current.values()];
        const x = ps.reduce((a, p) => a + p.x, 0) / ps.length;
        const y = ps.reduce((a, p) => a + p.y, 0) / ps.length;
        let zoom = g.v.zoom;
        let k = 1;
        if (ps.length > 1 && g.dist > 0) { // pinch: zoom around the crop center
          zoom = Math.min(MAX_ZOOM, Math.max(minZoom(img.naturalWidth, img.naturalHeight), g.v.zoom * (Math.hypot(ps[0].x - ps[1].x, ps[0].y - ps[1].y) / g.dist)));
          k = zoom / g.v.zoom;
        }
        setView(clamp(img, { ...g.v, zoom, x: g.v.x * k + x - g.x, y: g.v.y * k + y - g.y }));
      }}
      onPointerUp={end} onPointerCancel={end}
      onWheel={(e) => {
        const zoom = Math.min(MAX_ZOOM, Math.max(minZoom(img.naturalWidth, img.naturalHeight), view.zoom * (e.deltaY < 0 ? 1.1 : 1 / 1.1)));
        const k = zoom / view.zoom;
        setView(clamp(img, { ...view, zoom, x: view.x * k, y: view.y * k }));
      }}
      data-testid="photo-cropper">
      <canvas ref={ref} style={{ width: VIEW, height: VIEW, display: "block" }} />
      {/* Circle mask: shows how the photo appears as an avatar */}
      <Box sx={{ position: "absolute", inset: 0, pointerEvents: "none",
        background: "radial-gradient(circle at center, transparent 0, transparent 69.5%, rgba(0,0,0,0.45) 70%)",
        boxShadow: "inset 0 0 0 2px rgba(255,255,255,0.8)" }} />
    </Box>
  );
}

/** Zoom slider (+ optional rotate and "Auto" buttons) below the crop area. */
function ZoomBar({ img, view, setView, rotate, onAuto }: { img: HTMLImageElement; view: View; setView: (v: View) => void; rotate?: boolean; onAuto?: () => void }) {
  const t = useTranslations("photo");
  return (
    <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
      <ZoomOutRoundedIcon fontSize="small" />
      <Slider min={minZoom(img.naturalWidth, img.naturalHeight)} max={MAX_ZOOM} step={0.01} value={view.zoom} aria-label={t("zoom")} data-testid="photo-zoom"
        onChange={(_, z) => { const k = (z as number) / view.zoom; setView(clamp(img, { ...view, zoom: z as number, x: view.x * k, y: view.y * k })); }} />
      <ZoomInRoundedIcon fontSize="small" />
      {rotate && (
        <Tooltip title={t("rotate")}>
          <IconButton aria-label={t("rotate")} onClick={() => setView(clamp(img, { ...view, rot: (view.rot + 90) % 360, x: 0, y: 0 }))}>
            <RotateRightRoundedIcon />
          </IconButton>
        </Tooltip>
      )}
      {onAuto && (
        <Tooltip title={t("auto")}>
          <IconButton aria-label={t("auto")} onClick={onAuto} data-testid="photo-auto"><AutoFixHighRoundedIcon /></IconButton>
        </Tooltip>
      )}
    </Stack>
  );
}

function Camera({ onShot, onFallback }: { onShot: (url: string) => void; onFallback: () => void }) {
  const t = useTranslations("photo");
  const video = useRef<HTMLVideoElement>(null);
  const [ready, setReady] = useState(false);
  const [err, setErr] = useState(false);
  useEffect(() => {
    let stream: MediaStream | null = null;
    let cancelled = false;
    (async () => {
      try {
        stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: "user", width: { ideal: 1280 }, height: { ideal: 1280 } }, audio: false });
        if (cancelled) { stream.getTracks().forEach((x) => x.stop()); return; }
        if (video.current) {
          video.current.srcObject = stream;
          await video.current.play().catch(() => undefined);
          setReady(true);
        }
      } catch {
        setErr(true);
      }
    })();
    return () => { cancelled = true; stream?.getTracks().forEach((x) => x.stop()); };
  }, []);
  const shoot = () => {
    const v = video.current;
    if (!v || !v.videoWidth) return;
    const c = document.createElement("canvas");
    c.width = v.videoWidth;
    c.height = v.videoHeight;
    const ctx = c.getContext("2d");
    if (!ctx) return;
    ctx.translate(c.width, 0); // like the (mirrored) preview
    ctx.scale(-1, 1);
    ctx.drawImage(v, 0, 0);
    onShot(c.toDataURL("image/jpeg", 0.92));
  };
  if (err) {
    return (
      <Stack spacing={2}>
        <Alert severity="warning">{t("cameraError")}</Alert>
        <Button variant="outlined" onClick={onFallback}>{t("cameraFallback")}</Button>
      </Stack>
    );
  }
  return (
    <Stack spacing={2} sx={{ alignItems: "center" }}>
      <Box sx={{ position: "relative", width: "100%", maxWidth: 360, aspectRatio: "1", bgcolor: "black", borderRadius: 2, overflow: "hidden" }}>
        <video ref={video} playsInline muted style={{ width: "100%", height: "100%", objectFit: "cover", transform: "scaleX(-1)" }} />
        {!ready && <CircularProgress sx={{ position: "absolute", top: "50%", left: "50%", ml: "-20px", mt: "-20px" }} />}
      </Box>
      <Button variant="contained" size="large" startIcon={<PhotoCameraRoundedIcon />} onClick={shoot} disabled={!ready} data-testid="photo-shoot">
        {t("shoot")}
      </Button>
    </Stack>
  );
}

/** Dialog for capturing/selecting and cropping; onSave receives the original (≤ 2000 px), the crop and a 512 px preview. */
export default function PhotoCropper({ open, onClose, onSave, initialFile }: {
  open: boolean; onClose: () => void; onSave: (photo: UploadPhoto) => Promise<void>; initialFile?: File | null;
}) {
  const t = useTranslations("photo");
  const tc = useTranslations("common");
  const [mode, setMode] = useState<"choose" | "camera" | "crop">("choose");
  const [img, setImg] = useState<HTMLImageElement | null>(null);
  const [view, setView] = useState<View>({ zoom: 1, x: 0, y: 0, rot: 0 });
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const captureInput = useRef<HTMLInputElement>(null);
  const theme = useTheme();
  const small = useMediaQuery(theme.breakpoints.down("sm"));

  const [suggested, setSuggested] = useState(false); // crop proposed around the detected face
  const suggestion = useRef<View | null>(null); // the server's face crop ("Auto" goes back to it)
  const touched = useRef(false); // the person moved/zoomed already → a late suggestion must not jump
  const setViewByUser = useCallback((v: View) => { touched.current = true; setView(v); }, []);
  const load = useCallback((src: string) => {
    const i = new Image();
    i.onload = () => {
      setImg(i); setView({ zoom: 1, x: 0, y: 0, rot: 0 }); setMode("crop"); setErr(null); setSuggested(false);
      touched.current = false;
      suggestion.current = null;
      void suggestView(i).then((v) => { suggestion.current = v; if (v && !touched.current) { setView(v); setSuggested(true); } });
    };
    i.onerror = () => setErr(t("invalidImage"));
    i.src = src;
  }, [t]);
  const loadFile = useCallback((f?: File | null) => {
    if (!f) return;
    if (!f.type.startsWith("image/")) { setErr(t("invalidImage")); return; }
    const r = new FileReader();
    r.onload = () => load(r.result as string);
    r.readAsDataURL(f);
  }, [load, t]);

  useEffect(() => {
    if (!open) { setMode("choose"); setImg(null); setErr(null); setBusy(false); return; }
    if (initialFile) loadFile(initialFile);
  }, [open, initialFile, loadFile]);

  const hasCamera = typeof navigator !== "undefined" && !!navigator.mediaDevices?.getUserMedia;
  const save = async () => {
    if (!img) return;
    setBusy(true);
    setErr(null);
    try {
      const photo = await buildUpload(img, view);
      if (!photo) throw new Error(t("invalidImage"));
      await onSave(photo);
      onClose();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <GuardedDialog open={open} onClose={busy ? undefined : onClose} dirty={mode === "crop"} fullWidth maxWidth="xs" fullScreen={small} data-testid="photo-dialog">
      <DialogTitle>{mode === "crop" ? t("cropTitle") : t("title")}</DialogTitle>
      <DialogContent>
        <input ref={fileInput} hidden type="file" accept="image/*" data-testid="photo-file"
          onChange={(e) => { loadFile(e.target.files?.[0]); e.target.value = ""; }} />
        <input ref={captureInput} hidden type="file" accept="image/*" capture="user"
          onChange={(e) => { loadFile(e.target.files?.[0]); e.target.value = ""; }} />
        {mode === "choose" && (
          <FileDrop onFile={(f) => loadFile(f)} testId="photo-drop" sx={{ mt: 1, p: 1 }}>
          <Stack spacing={1.5}>
            <Button variant="contained" size="large" startIcon={<ImageRoundedIcon />} onClick={() => fileInput.current?.click()}>{t("fromFile")}</Button>
            <Button variant="outlined" size="large" startIcon={<PhotoCameraRoundedIcon />} data-testid="photo-camera"
              onClick={() => (hasCamera ? setMode("camera") : captureInput.current?.click())}>{t("fromCamera")}</Button>
            <Typography variant="caption" color="text.secondary">{t("hint")}</Typography>
          </Stack>
          <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 1, textAlign: "center" }}>{tc("dropHint")}</Typography>
          </FileDrop>
        )}
        {mode === "camera" && <Camera onShot={load} onFallback={() => captureInput.current?.click()} />}
        {mode === "crop" && img && (
          <Stack spacing={1.5} sx={{ mt: 1 }}>
            <Cropper img={img} view={view} setView={setViewByUser} />
            <Typography variant="caption" color="text.secondary" sx={{ textAlign: "center" }} data-testid="photo-crop-hint">
              {suggested ? t("faceSuggested") : t("cropHint")}</Typography>
            <ZoomBar img={img} view={view} setView={setViewByUser} rotate
              onAuto={() => setView(suggestion.current ?? { zoom: 1, x: 0, y: 0, rot: 0 })} />
            <Typography variant="caption" color="text.secondary" sx={{ textAlign: "center" }}>{t("originalKept")}</Typography>
          </Stack>
        )}
        {err && <Alert severity="error" sx={{ mt: 2 }} data-testid="photo-error">{err}</Alert>}
      </DialogContent>
      <DialogActions>
        {mode !== "choose" && <Button onClick={() => { setMode("choose"); setImg(null); }} disabled={busy}>{t("back")}</Button>}
        <Box sx={{ flex: 1 }} />
        <Button onClick={onClose} disabled={busy}>{tc("cancel")}</Button>
        {mode === "crop" && (
          <Button variant="contained" onClick={save} disabled={busy} data-testid="photo-save"
            startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}>{t("use")}</Button>
        )}
      </DialogActions>
    </GuardedDialog>
  );
}

/** "Ausschnitt anpassen": loads the kept original of an uploaded photo and saves a new crop (re-rendered server-side).
 *  Photos without original (uploaded earlier) show a hint; onReupload then opens the upload dialog. */
export function PhotoAdjustDialog({ open, onClose, target, onReupload }: {
  open: boolean; onClose: () => void; target: PhotoBase; onReupload?: () => void;
}) {
  const t = useTranslations("photo");
  const tc = useTranslations("common");
  const theme = useTheme();
  const small = useMediaQuery(theme.breakpoints.down("sm"));
  const [state, setState] = useState<"loading" | "ready" | "missing" | "error">("loading");
  const [img, setImg] = useState<HTMLImageElement | null>(null);
  const [view, setView] = useState<View>({ zoom: 1, x: 0, y: 0, rot: 0 });
  const [initial, setInitial] = useState<View | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [recrop, recropState] = useRecropPhotoMutation();
  const { base, tenant } = target;

  useEffect(() => {
    if (!open) { setState("loading"); setImg(null); setErr(null); setInitial(null); return; }
    let cancelled = false;
    let url: string | null = null;
    (async () => {
      try {
        const m = await fetch(photoUrl({ base, tenant }, "crop"), { credentials: "include", cache: "no-store" });
        if (m.status === 404) { if (!cancelled) setState("missing"); return; }
        if (!m.ok) throw new Error(String(m.status));
        const meta = (await m.json()) as PhotoMeta;
        const o = await fetch(photoUrl({ base, tenant }, "original"), { credentials: "include", cache: "no-store" });
        if (!o.ok) throw new Error(String(o.status));
        url = URL.createObjectURL(await o.blob());
        const i = new Image();
        await new Promise<void>((res, rej) => { i.onload = () => res(); i.onerror = () => rej(new Error("image")); i.src = url!; });
        if (cancelled) return;
        const v = clamp(i, viewFromCrop(i.naturalWidth, i.naturalHeight, meta.crop));
        setImg(i);
        setView(v);
        setInitial(v);
        setState("ready");
      } catch {
        if (!cancelled) setState("error");
      }
    })();
    return () => { cancelled = true; if (url) URL.revokeObjectURL(url); };
  }, [open, base, tenant]);

  // "Auto": back to the crop the automatic crop computes for the original (around the face)
  const [autoBusy, setAutoBusy] = useState(false);
  const auto = async () => {
    if (!img) return;
    setAutoBusy(true);
    setErr(null);
    try {
      const res = await fetch(`/api${withTenant(`${base}/autocrop`, tenant)}`, { credentials: "include", cache: "no-store" });
      if (!res.ok) throw new Error(String(res.status));
      const s = (await res.json()) as PhotoMeta;
      const k = img.naturalWidth / Math.max(1, s.width); // original pixels → image pixels
      setView(clamp(img, viewFromCrop(img.naturalWidth, img.naturalHeight, { x: s.crop.x * k, y: s.crop.y * k, size: s.crop.size * k })));
    } catch {
      setErr(t("adjustError"));
    } finally {
      setAutoBusy(false);
    }
  };
  const changed = !!initial && (initial.zoom !== view.zoom || initial.x !== view.x || initial.y !== view.y);
  const save = async () => {
    if (!img) return;
    setErr(null);
    try {
      await recrop({ base, tenant, crop: cropFromView(img.naturalWidth, img.naturalHeight, view) }).unwrap();
      onClose();
    } catch (e) {
      const c = errorCode(e);
      setErr(c && t.has(`errors.${c}`) ? t(`errors.${c}`) : t("adjustError"));
    }
  };
  const busy = recropState.isLoading;

  return (
    <GuardedDialog open={open} onClose={busy ? undefined : onClose} dirty={changed} fullWidth maxWidth="xs" fullScreen={small} data-testid="photo-adjust-dialog">
      <DialogTitle>{t("adjustTitle")}</DialogTitle>
      <DialogContent>
        {state === "loading" && <Box sx={{ display: "flex", justifyContent: "center", py: 6 }}><CircularProgress /></Box>}
        {state === "missing" && <Alert severity="info" sx={{ mt: 1 }} data-testid="photo-no-original">{t("noOriginal")}</Alert>}
        {state === "error" && <Alert severity="error" sx={{ mt: 1 }}>{t("adjustLoadError")}</Alert>}
        {state === "ready" && img && (
          <Stack spacing={1.5} sx={{ mt: 1 }}>
            <Cropper img={img} view={view} setView={setView} />
            <Typography variant="caption" color="text.secondary" sx={{ textAlign: "center" }}>{t("cropHint")}</Typography>
            <ZoomBar img={img} view={view} setView={setView} />
          </Stack>
        )}
        {err && <Alert severity="error" sx={{ mt: 2 }} data-testid="photo-error">{err}</Alert>}
      </DialogContent>
      <DialogActions>
        {state === "missing" && onReupload && (
          <Button onClick={() => { onClose(); onReupload(); }} startIcon={<ImageRoundedIcon />} data-testid="photo-reupload">{t("reupload")}</Button>
        )}
        {state === "ready" && (
          <Button onClick={auto} disabled={busy || autoBusy} data-testid="photo-adjust-auto"
            startIcon={autoBusy ? <CircularProgress size={16} color="inherit" /> : <AutoFixHighRoundedIcon />}>{t("auto")}</Button>
        )}
        <Box sx={{ flex: 1 }} />
        <Button onClick={onClose} disabled={busy}>{tc("cancel")}</Button>
        {state === "ready" && (
          <Button variant="contained" onClick={save} disabled={busy || !changed} data-testid="photo-adjust-save"
            startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}>{tc("save")}</Button>
        )}
      </DialogActions>
    </GuardedDialog>
  );
}
