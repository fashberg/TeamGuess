"use client";
// Audio manager: background music (loop) + sound effects via WebAudio (low latency).
// Browsers only allow audio after a user interaction → unlock() on the first click/tap.

export type AudioMode = "all" | "sfx" | "off";
export type Sfx = "correct" | "wrong" | "levelup";

// Background music: random first song, then an endless loop in random order (signed in only, see Go API)
const PLAYLIST = ["/api/media/audio/quiz-quest.mp3", "/api/media/audio/quiz-time-2.mp3", "/api/media/audio/quiz-time-3.mp3", "/api/media/audio/grosse-herausforderung.mp3"];
const MUSIC_VOLUME = 0.38;
const MUSIC_DUCKED = 0.22; // only duck slightly on correct/wrong
const FADE_OUT_MS = 3000;  // leaving the game page → fade music out gently
// Volume per effect ("correct" quieter, otherwise it sounds too loud next to the music)
const SFX_GAIN: Record<Sfx, number> = { correct: 0.32, wrong: 0.9, levelup: 0.9 };
const SFX_URLS: Record<Sfx, string> = { correct: "/api/media/audio/correct.mp3", wrong: "/api/media/audio/wrong.mp3", levelup: "/api/media/audio/levelup.mp3" };

class AudioManager {
  private mode: AudioMode = "all";
  private unlocked = false;
  private ctx: AudioContext | null = null;
  private buffers: Partial<Record<Sfx, AudioBuffer>> = {};
  private loading: Promise<void> | null = null;
  private music: HTMLAudioElement | null = null;
  private queue: string[] = [];
  private lastTrack: string | null = null;
  private duckTimer: ReturnType<typeof setTimeout> | null = null;
  private listeners = new Set<() => void>();
  private theme: HTMLAudioElement | null = null; // page music (e.g. /about) instead of the playlist
  private playing = false; // background music only while playing (/play)
  private special: HTMLAudioElement | null = null; // dedicated game song instead of the playlist (question of the day)
  private fadeTimer: ReturnType<typeof setInterval> | null = null;
  private blocked = false; // a play() was refused by the autoplay policy (e.g. after a reload) → retry on the next gesture
  private once: HTMLAudioElement | null = null; // one-off song on every page (own birthday), plays to the end, then normal music
  private onceStarted = new Set<string>(); // per app start: a one-off song plays only once per load

  getMode() { return this.mode; }

  subscribe(fn: () => void) {
    this.listeners.add(fn);
    return () => { this.listeners.delete(fn); };
  }

  setMode(mode: AudioMode) {
    if (mode === this.mode && (mode !== "all" || this.music?.paused === false || !this.unlocked)) return;
    this.mode = mode;
    this.syncMusic();
    this.listeners.forEach((l) => l());
  }

  /** Call on user gestures; cheap no-op once audio runs (retries while the browser still blocks playback). */
  unlock() {
    if (typeof window === "undefined") return;
    if (this.unlocked && !this.blocked && this.ctx?.state === "running") return;
    if (!this.ctx) this.ctx = new AudioContext();
    void this.ctx.resume();
    this.unlocked = true;
    void this.loadSfx();
    this.syncMusic();
  }

  private loadSfx() {
    if (this.loading || !this.ctx) return this.loading;
    const ctx = this.ctx;
    this.loading = Promise.all(
      (Object.keys(SFX_URLS) as Sfx[]).map(async (k) => {
        try {
          const res = await fetch(SFX_URLS[k]);
          this.buffers[k] = await ctx.decodeAudioData(await res.arrayBuffer());
        } catch { /* sound missing → continue silently */ }
      }),
    ).then(() => undefined);
    return this.loading;
  }

  /**
   * Page music: replaces the background playlist while set (loop).
   * Plays with "music & effects" and also with "effects only" – just not with "off".
   */
  setTheme(url: string | null) {
    if (typeof window === "undefined") return;
    if (url === null) {
      this.theme?.pause();
      this.theme = null;
    } else if (!this.theme || !this.theme.src.endsWith(url)) {
      this.theme?.pause();
      this.theme = new Audio(url);
      this.theme.loop = true;
      this.theme.volume = MUSIC_VOLUME;
    }
    this.syncMusic();
  }

  /**
   * Dedicated song for a game situation (e.g. question of the day, loop) instead of the playlist – same rules as the
   * playlist (only with "music & effects" and while playing). The playlist pauses meanwhile and resumes afterwards.
   */
  setSpecial(url: string | null) {
    if (typeof window === "undefined") return;
    if (url === null) {
      this.special?.pause();
      this.special = null;
    } else if (!this.special || !this.special.src.endsWith(url)) {
      this.special?.pause();
      this.special = new Audio(url);
      this.special.loop = true;
      this.special.volume = MUSIC_VOLUME;
    }
    this.syncMusic();
  }

  /**
   * One-off song (e.g. own birthday): starts with the first user gesture, plays to the end on every page – also during
   * the game – and has priority over page music and the playlist; afterwards the normal music takes over. Once per app
   * start (a reload plays it again). Plays unless sound is off.
   */
  playOnce(url: string) {
    if (typeof window === "undefined" || this.onceStarted.has(url)) return;
    this.onceStarted.add(url);
    this.once = new Audio(url);
    this.once.volume = MUSIC_VOLUME;
    this.once.addEventListener("ended", () => { this.once = null; this.syncMusic(); });
    this.syncMusic();
  }

  /** Entering/leaving the game page: music only plays while playing. */
  setPlaying(on: boolean) {
    this.playing = on;
    this.syncMusic();
  }

  private stopFade() {
    if (this.fadeTimer) clearInterval(this.fadeTimer);
    this.fadeTimer = null;
  }

  /** Fade music out over FADE_OUT_MS, then pause. */
  private fadeOut() {
    const m = this.music;
    if (!m || m.paused || this.fadeTimer) return;
    const start = m.volume, t0 = Date.now();
    this.fadeTimer = setInterval(() => {
      const k = Math.min(1, (Date.now() - t0) / FADE_OUT_MS);
      m.volume = start * (1 - k);
      if (k >= 1) {
        this.stopFade();
        m.pause();
        m.volume = MUSIC_VOLUME;
      }
    }, 50);
  }

  /** play() that remembers an autoplay refusal (NotAllowedError) so the next user gesture starts the music. */
  private tryPlay(el: HTMLAudioElement) {
    el.play().then(() => { this.blocked = false; }).catch((e: unknown) => {
      if ((e as { name?: string })?.name === "NotAllowedError") this.blocked = true;
    });
  }

  private syncMusic() {
    if (typeof window === "undefined") return;
    const visible = document.visibilityState === "visible";
    if (this.once) { // one-off song first: everything else waits until it is over
      this.stopFade();
      this.music?.pause(); this.theme?.pause(); this.special?.pause();
      if (this.mode !== "off" && this.unlocked && visible) this.tryPlay(this.once);
      else this.once.pause();
      return;
    }
    if (this.theme) {
      this.music?.pause();
      if (this.mode !== "off" && this.unlocked && visible) this.tryPlay(this.theme);
      else this.theme.pause();
      return;
    }
    const shouldPlay = this.mode === "all" && this.unlocked && visible && this.playing;
    if (this.special) {
      this.stopFade();
      this.music?.pause();
      if (shouldPlay) this.tryPlay(this.special);
      else this.special.pause();
      return;
    }
    if (shouldPlay) {
      if (this.fadeTimer) { // back in the game during the fade-out
        this.stopFade();
        if (this.music) this.music.volume = MUSIC_VOLUME;
      }
      if (!this.music) {
        this.music = new Audio();
        this.music.preload = "auto";
        this.music.volume = MUSIC_VOLUME;
        this.music.addEventListener("ended", () => this.nextTrack(true));
        this.nextTrack(false);
      }
      this.tryPlay(this.music);
    } else if (visible && this.mode === "all" && !this.playing) {
      this.fadeOut(); // leaving the game page → fade out gently
    } else {
      this.stopFade();
      this.music?.pause(); // tab in background or sound off → immediately
      if (this.music) this.music.volume = MUSIC_VOLUME;
    }
  }

  /** Next song from a shuffled queue; never the same one twice in a row. */
  private nextTrack(autoplay: boolean) {
    if (!this.music) return;
    if (this.queue.length === 0) {
      this.queue = shuffle(PLAYLIST);
      if (this.queue.length > 1 && this.queue[0] === this.lastTrack) this.queue.push(this.queue.shift()!);
    }
    const track = this.queue.shift()!;
    this.lastTrack = track;
    this.music.src = track;
    if (autoplay && this.mode === "all" && !this.theme && this.playing) this.tryPlay(this.music);
  }

  onVisibilityChange = () => this.syncMusic();

  async play(name: Sfx) {
    if (this.mode === "off" || !this.ctx) return;
    if (!this.buffers[name]) await this.loadSfx();
    const buf = this.buffers[name];
    if (!buf) return;
    const src = this.ctx.createBufferSource();
    const gain = this.ctx.createGain();
    gain.gain.value = SFX_GAIN[name];
    src.buffer = buf;
    src.connect(gain).connect(this.ctx.destination);
    src.start();
    this.duck(buf.duration);
  }

  /**
   * Short synthesized two-tone chime ("somebody is here", e.g. a new player on the 1:1 waiting list). Generated with
   * WebAudio oscillators – no audio file. Like every effect only with sound "music" or "effects" on.
   */
  chime() {
    if (this.mode === "off" || !this.ctx) return;
    const ctx = this.ctx;
    const t0 = ctx.currentTime + 0.01;
    [[659.25, 0], [987.77, 0.14]].forEach(([freq, delay]) => { // E5 → B5
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = "sine";
      osc.frequency.value = freq;
      const t = t0 + delay;
      gain.gain.setValueAtTime(0.0001, t);
      gain.gain.exponentialRampToValueAtTime(0.35, t + 0.015);
      gain.gain.exponentialRampToValueAtTime(0.0001, t + 0.6);
      osc.connect(gain).connect(ctx.destination);
      osc.start(t);
      osc.stop(t + 0.65);
    });
    this.duck(0.8);
  }

  /** Short bright "bing" (synthesized, no file) – e.g. a 1:1 duel question starts. Only with music or effects on. */
  bing() {
    if (this.mode === "off" || !this.ctx) return;
    const ctx = this.ctx;
    const t = ctx.currentTime + 0.01;
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.type = "triangle";
    osc.frequency.value = 1318.5; // E6
    gain.gain.setValueAtTime(0.0001, t);
    gain.gain.exponentialRampToValueAtTime(0.3, t + 0.01);
    gain.gain.exponentialRampToValueAtTime(0.0001, t + 0.45);
    osc.connect(gain).connect(ctx.destination);
    osc.start(t);
    osc.stop(t + 0.5);
    this.duck(0.5);
  }

  /** Briefly duck the music during an effect. */
  private duck(seconds: number) {
    if (!this.music || this.music.paused || this.fadeTimer) return;
    this.music.volume = MUSIC_DUCKED;
    if (this.duckTimer) clearTimeout(this.duckTimer);
    this.duckTimer = setTimeout(() => {
      if (this.music && !this.fadeTimer) this.music.volume = MUSIC_VOLUME;
    }, Math.min(seconds, 2) * 1000);
  }
}

function shuffle<T>(xs: T[]): T[] {
  const a = [...xs];
  for (let i = a.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [a[i], a[j]] = [a[j], a[i]];
  }
  return a;
}

export const audio = new AudioManager();

export const nextMode = (m: AudioMode): AudioMode => (m === "all" ? "sfx" : m === "sfx" ? "off" : "all");
