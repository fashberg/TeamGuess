"use client";
import { useEffect, useSyncExternalStore } from "react";
import { useTranslations } from "next-intl";
import { IconButton, Tooltip } from "@mui/material";
import MusicNoteRoundedIcon from "@mui/icons-material/MusicNoteRounded";
import VolumeUpRoundedIcon from "@mui/icons-material/VolumeUpRounded";
import VolumeOffRoundedIcon from "@mui/icons-material/VolumeOffRounded";
import { audio, nextMode, type AudioMode } from "@/lib/audio";
import { usePutSettingsMutation } from "@/lib/api";
import type { UserSettings } from "@/lib/types";

const icons: Record<AudioMode, React.ReactNode> = {
  all: <MusicNoteRoundedIcon />,
  sfx: <VolumeUpRoundedIcon />,
  off: <VolumeOffRoundedIcon />,
};

/** Header toggle: music + effects → effects only → off. */
export default function AudioToggle({ settings }: { settings: UserSettings }) {
  const t = useTranslations("audio");
  const [save] = usePutSettingsMutation();
  const mode = useSyncExternalStore((cb) => audio.subscribe(cb), () => audio.getMode(), () => settings.audio);

  useEffect(() => { audio.setMode(settings.audio); }, [settings.audio]);

  const cycle = () => {
    const next = nextMode(mode);
    audio.unlock();
    audio.setMode(next);
    void save({ ...settings, audio: next }).unwrap().catch(() => audio.setMode(mode));
  };

  return (
    <Tooltip title={`${t(mode)} – ${t("change")}`}>
      <IconButton onClick={cycle} aria-label={t(mode)} data-testid="audio-toggle" data-mode={mode}
        color={mode === "off" ? "default" : "primary"}>
        {icons[mode]}
      </IconButton>
    </Tooltip>
  );
}
