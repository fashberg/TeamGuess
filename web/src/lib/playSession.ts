// Game session: music plays on /play and stays on when opening profiles/people lists (/people…) from there.
// When returning from such a detour, the game page first shows "Ready? Go!" (not when entering via
// "Play now"). AppShell reports route changes (trackRoute), the game page reports daily limit/lock (setBlocked).
import { audio } from "./audio";

let inGame = false; // on /play or in a detour from there
let away = false; // currently in a detour (/people…)
let blocked = false; // daily limit / question lock → no music

function sync() {
  audio.setPlaying(inGame && !blocked);
}

export function trackRoute(path: string) {
  if (path === "/play") {
    inGame = true;
    away = false;
  } else if (inGame && path.startsWith("/people")) {
    away = true;
  } else {
    inGame = false;
    away = false;
    blocked = false;
  }
  sync();
}

/** Game page: returning from a detour right now? (queried before trackRoute("/play")) */
export function returningToPlay() {
  return away;
}

export function setBlocked(b: boolean) {
  blocked = b;
  sync();
}
