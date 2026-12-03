// Sound of the org chart easter egg (WebAudio only, no assets): the original 8-bit style song from eggSong.ts (intro
// once, then the sections in a loop: lead, bass, pads, drums, cymbal swells), a short, quiet "boing" for collisions (throttled, there are many) and a
// sparkly "bling bling" when a person is tapped (enlarged), a rising "slurp" when tapped again, a pinball "bumper" when
// something hits the logo and a magic "whoosh-pling" when an emoji is tapped (swapped).

import { SONG, SONG_BOARD, SONG_BPM, SONG_INTRO, SONG_VICTORY, type SongSection } from "./eggSong";

const NOTE: Record<string, number> = { C: 0, "C#": 1, D: 2, "D#": 3, E: 4, F: 5, "F#": 6, G: 7, "G#": 8, A: 9, "A#": 10, B: 11 };
const freq = (n: string) => { const m = /^([A-G]#?)(\d)$/.exec(n)!; return 440 * Math.pow(2, (NOTE[m[1]] + (Number(m[2]) + 1) * 12 - 69) / 12); };

const STEP = 60 / SONG_BPM / 4; // 16th notes
// the intro plays once, then the song sections loop
const playlist = (k: number): SongSection => (k === 0 ? SONG_INTRO : SONG[(k - 1) % SONG.length]);
const CALM_SPEED = 0.5, CALM_EASE = 1; // movement factor during calm sections, eased in/out over 1 s

export interface EggAudio {
  boing: (intensity: number, size: number) => void; bumper: (intensity: number) => void; bling: () => void; pling: () => void; slurp: () => void;
  pop: (quiet?: boolean) => void; fanfare: () => void; pfft: () => void; wahwah: () => void; crackle: () => void; ding: () => void; rocket: () => void; plop: () => void; promote: () => void; powerup: () => void;
  /** Cuts the song at once, fanfare, then the victory song once, then silence. board: the board meeting's song instead
   *  (no extra fanfare). */
  victory: (board?: boolean) => void;
  /** Applause and a cheering crowd for the board meeting (seconds). */
  applause: (seconds: number) => void;
  /** Movement factor following the song as heard now (calm sections: half speed, eased). */
  speed: () => number;
  /** What is playing (tests; the board meeting slows down when its song has ended). end: seconds until the finale's
   *  last bar ends (≤ 0: over; null: still scheduling). */
  state: () => { section: string | null; victory: boolean; done: boolean; end: number | null };
  /** Fades out (fade seconds), stops the scheduler and disconnects this player's nodes; the context stays open (its
   *  owner closes it). */
  stop: (fade?: number) => void;
}

export const WHOOSH_S = 1.8;
/** Start of the egg (played right in the tap, before the egg's player exists): a warp "sooouuutschhh" – noise through a
 *  band sweeping up and down, a tone dropping underneath. Disconnects itself. */
export function whoosh(ctx: AudioContext) {
  const now = ctx.currentTime, dur = WHOOSH_S;
  const out = ctx.createGain(); out.gain.value = 0.5; out.connect(ctx.destination);
  const len = Math.floor(ctx.sampleRate * dur), buf = ctx.createBuffer(1, len, ctx.sampleRate), d = buf.getChannelData(0);
  for (let i = 0; i < len; i++) d[i] = Math.random() * 2 - 1;
  const src = ctx.createBufferSource(), bp = ctx.createBiquadFilter(), g = ctx.createGain();
  src.buffer = buf; bp.type = "bandpass"; bp.Q.value = 2.5;
  bp.frequency.setValueAtTime(180, now); bp.frequency.exponentialRampToValueAtTime(2600, now + dur * 0.45); bp.frequency.exponentialRampToValueAtTime(260, now + dur);
  g.gain.setValueAtTime(0.0001, now); g.gain.exponentialRampToValueAtTime(0.7, now + dur * 0.45); g.gain.exponentialRampToValueAtTime(0.0001, now + dur);
  src.connect(bp); bp.connect(g); g.connect(out); src.start(now); src.stop(now + dur + 0.05);
  const o = ctx.createOscillator(), og = ctx.createGain();
  o.type = "sawtooth"; o.frequency.setValueAtTime(520, now); o.frequency.exponentialRampToValueAtTime(55, now + dur);
  const lp = ctx.createBiquadFilter(); lp.type = "lowpass"; lp.frequency.value = 900;
  og.gain.setValueAtTime(0.0001, now); og.gain.exponentialRampToValueAtTime(0.12, now + 0.3); og.gain.exponentialRampToValueAtTime(0.0001, now + dur);
  o.connect(lp); lp.connect(og); og.connect(out); o.start(now); o.stop(now + dur + 0.05);
  window.setTimeout(() => { try { out.disconnect(); } catch { /* gone */ } }, (dur + 0.3) * 1000);
}

/** startAt: audio time at which the song starts (after the start whoosh). */
export function eggAudio(ctx: AudioContext, startAt = 0): EggAudio {
  const master = ctx.createGain();
  master.gain.value = 0.0001;
  master.gain.exponentialRampToValueAtTime(0.5, ctx.currentTime + 0.4);
  master.connect(ctx.destination);
  let music = ctx.createGain(); music.gain.value = 0.55; music.connect(master); // replaced (old one muted) for the victory song
  const sfx = ctx.createGain(); sfx.gain.value = 0.5; sfx.connect(master);

  const noiseBuf = ctx.createBuffer(1, ctx.sampleRate * 0.3, ctx.sampleRate);
  const data = noiseBuf.getChannelData(0);
  for (let i = 0; i < data.length; i++) data[i] = Math.random() * 2 - 1;

  const tone = (type: OscillatorType, f: number, t: number, dur: number, vol: number, out: AudioNode) => {
    const o = ctx.createOscillator(), g = ctx.createGain();
    o.type = type; o.frequency.setValueAtTime(f, t);
    g.gain.setValueAtTime(0.0001, t);
    g.gain.exponentialRampToValueAtTime(vol, t + 0.005);
    g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
    o.connect(g); g.connect(out);
    o.start(t); o.stop(t + dur + 0.02);
  };
  const noise = (t: number, dur: number, vol: number, hp: number) => {
    const s = ctx.createBufferSource(), f = ctx.createBiquadFilter(), g = ctx.createGain();
    s.buffer = noiseBuf; f.type = "highpass"; f.frequency.value = hp;
    g.gain.setValueAtTime(vol, t); g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
    s.connect(f); f.connect(g); g.connect(music);
    s.start(t); s.stop(t + dur + 0.02);
  };
  const kick = (t: number) => {
    const o = ctx.createOscillator(), g = ctx.createGain();
    o.type = "sine"; o.frequency.setValueAtTime(150, t); o.frequency.exponentialRampToValueAtTime(45, t + 0.12);
    g.gain.setValueAtTime(0.5, t); g.gain.exponentialRampToValueAtTime(0.0001, t + 0.15);
    o.connect(g); g.connect(music); o.start(t); o.stop(t + 0.17);
  };

  /** soft sustained chord tone; hold: when the release starts (default 0.2 s before the end; the finale's last chord
   *  holds and then fades over RING seconds) */
  const pad = (f: number, t: number, dur: number, vol: number, wave: OscillatorType, hold = dur - 0.2) => {
    const o = ctx.createOscillator(), g = ctx.createGain();
    o.type = wave; o.frequency.setValueAtTime(f, t);
    g.gain.setValueAtTime(0.0001, t); g.gain.exponentialRampToValueAtTime(vol, t + 0.12);
    g.gain.setValueAtTime(vol, t + Math.max(0.13, hold)); g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
    o.connect(g); g.connect(music); o.start(t); o.stop(t + dur + 0.02);
  };
  const cymbal = (t: number, dur: number) => { // noise swell through a rising highpass, fading at the end of the note
    const s = ctx.createBufferSource(), f = ctx.createBiquadFilter(), g = ctx.createGain();
    s.buffer = noiseBuf; s.loop = true; f.type = "highpass";
    f.frequency.setValueAtTime(3000, t); f.frequency.exponentialRampToValueAtTime(8000, t + dur);
    g.gain.setValueAtTime(0.0001, t); g.gain.exponentialRampToValueAtTime(0.09, t + dur * 0.7); g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
    s.connect(f); f.connect(g); g.connect(music); s.start(t); s.stop(t + dur + 0.05);
  };

  let sec = 0, step = 0, next = Math.max(ctx.currentTime + 0.05, startAt), stopped = false, victoryMode = false, done = false, endAt = 0;
  const RING = 2.6; // the finale's last held chord rings on and fades out over this many seconds (no abrupt stop)
  let finale: SongSection[] = SONG_VICTORY; // played once after a win (victory) or the board meeting
  const current = (): SongSection | null => (victoryMode ? finale[sec] ?? null : playlist(sec));
  const advance = () => {
    step++;
    const S = current();
    if (S && step < S.lead.length) return;
    step = 0;
    if (victoryMode) { sec++; if (sec >= finale.length) { done = true; endAt = next + STEP; } return; } // once, then silence
    sec = sec === 0 ? 1 : sec + 1; if (sec > SONG.length) sec = 1;
  };
  // section starts as heard (audio time): drives the movement speed of the egg
  const changes: { t: number; calm: boolean; name: string }[] = [];
  const schedule = (S: SongSection, i: number, t: number) => {
    const tok = S.lead[i];
    // hold length: following "_" within this section (no wrap into the next one), up to a whole bar
    let len = 1;
    while (i + len < S.lead.length && S.lead[i + len] === "_" && len < 32) len++;
    // the finale's last section: whatever is held to its end rings on and fades out
    const tail = victoryMode && sec === finale.length - 1, lastBar = i + 16 >= S.lead.length;
    const ring = (n: number) => (tail && i + n >= S.lead.length ? RING : 0);
    if (tok && tok !== "_" && tok !== "-") tone(S.leadWave ?? "square", freq(tok), t, len * STEP * 0.95 + ring(len), 0.07 * (S.leadVolume ?? 1), music);
    if (S.cymbal?.includes(i)) cymbal(t, Math.max(len, 4) * STEP);
    const st = S.stabs?.[i];
    if (st && st !== "_" && st !== "-") { // brassy chord stabs, held over following "_"
      let sl = 1;
      while (i + sl < S.stabs!.length && S.stabs![i + sl] === "_" && sl < 32) sl++;
      for (const n of st.split(".").filter(Boolean)) stab(freq(n), t, sl * STEP * 0.92 + ring(sl), sl * STEP * 0.92 - 0.04);
    }
    if (S.toms?.includes(i)) { const k = S.toms.indexOf(i); tom(t, 220 * Math.pow(0.85, k)); }
    const bar = Math.floor(i / 16), s16 = i % 16, root = S.bass[bar];
    const style = S.bassStyle ?? "eighths";
    const bv = S.bassVolume ?? 1;
    if (root && style === "eighths" && s16 % 2 === 0) tone("triangle", freq(root) * (s16 % 4 === 2 ? 2 : 1), t, STEP * 1.8, 0.16 * bv, music);
    if (root && style === "beats" && (s16 === 0 || s16 === 8)) tone("triangle", freq(root), t, STEP * 3, 0.16 * bv, music);
    const padRing = tail && lastBar ? RING : 0;
    if (root && style === "whole" && s16 === 0) pad(freq(root), t, 16 * STEP * 0.98 + padRing, 0.14 * bv, "triangle", 16 * STEP * 0.98 - 0.2);
    if (s16 === 0 && S.pad?.[bar]) for (const n of S.pad[bar].split(" ").filter(Boolean)) pad(freq(n), t, 16 * STEP + padRing, 0.025, "sine", 16 * STEP - 0.2);
    if (S.drums === "none") return;
    if (s16 % 2 === 0) noise(t, 0.03, S.drums === "light" ? 0.04 : 0.06, 7000);
    if (s16 === 0 || s16 === 8) { if (S.drums === "full") kick(t); else softKick(t); }
    if (S.drums === "full" && (s16 === 4 || s16 === 12)) noise(t, 0.12, 0.12, 1800);
  };
  const stab = (f: number, t: number, dur: number, hold = dur - 0.04) => {
    const o = ctx.createOscillator(), lp = ctx.createBiquadFilter(), g = ctx.createGain();
    o.type = "sawtooth"; o.frequency.setValueAtTime(f, t);
    lp.type = "lowpass"; lp.frequency.setValueAtTime(2400, t); lp.frequency.exponentialRampToValueAtTime(900, t + Math.max(0.05, dur));
    g.gain.setValueAtTime(0.0001, t); g.gain.exponentialRampToValueAtTime(0.035, t + 0.01); g.gain.setValueAtTime(0.035, t + Math.max(0.02, hold)); g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
    o.connect(lp); lp.connect(g); g.connect(music); o.start(t); o.stop(t + dur + 0.02);
  };
  const tom = (t: number, f: number) => {
    const o = ctx.createOscillator(), g = ctx.createGain();
    o.type = "sine"; o.frequency.setValueAtTime(f, t); o.frequency.exponentialRampToValueAtTime(f * 0.6, t + 0.18);
    g.gain.setValueAtTime(0.35, t); g.gain.exponentialRampToValueAtTime(0.0001, t + 0.22);
    o.connect(g); g.connect(music); o.start(t); o.stop(t + 0.24);
    noise(t, 0.04, 0.05, 900);
  };
  const softKick = (t: number) => {
    const o = ctx.createOscillator(), g = ctx.createGain();
    o.type = "sine"; o.frequency.setValueAtTime(120, t); o.frequency.exponentialRampToValueAtTime(45, t + 0.1);
    g.gain.setValueAtTime(0.25, t); g.gain.exponentialRampToValueAtTime(0.0001, t + 0.12);
    o.connect(g); g.connect(music); o.start(t); o.stop(t + 0.14);
  };
  // Scheduler: a worker timer (not throttled by a busy main thread or rendering) with a long lookahead; after a stall
  // the missed steps are skipped on the beat grid – never played as a burst – so the tempo stays constant.
  const LOOKAHEAD = 0.7;
  const pump = () => {
    if (stopped) return;
    const now = ctx.currentTime;
    if (next < now + 0.02) { const missed = Math.ceil((now + 0.02 - next) / STEP); for (let k = 0; k < missed; k++) advance(); next += missed * STEP; }
    while (!done && next < now + LOOKAHEAD) {
      const S = current()!;
      if (step === 0) { changes.push({ t: next, calm: !!S.calm, name: S.name }); if (changes.length > 8) changes.shift(); }
      schedule(S, step, next); advance(); next += STEP;
    }
  };
  let worker: Worker | null = null, interval = 0;
  try {
    const url = URL.createObjectURL(new Blob(["setInterval(() => postMessage(0), 100);"], { type: "text/javascript" }));
    worker = new Worker(url);
    URL.revokeObjectURL(url);
    worker.onmessage = pump;
  } catch { worker = null; }
  if (!worker) interval = window.setInterval(pump, 100); // CSP without blob: workers
  pump();
  const stopTimer = () => { worker?.terminate(); worker = null; window.clearInterval(interval); };

  let fading = false;
  let lastBoing = 0, lastBump = 0, lastPop = 0, lastWah = 0, lastCrackle = 0, lastDing = 0;
  return {
    boing(intensity, size) {
      const now = ctx.currentTime;
      if (stopped || now - lastBoing < 0.08) return; // many collisions: at most ~12 per second, quiet
      lastBoing = now;
      const v = Math.min(1, intensity) * 0.072;
      const o = ctx.createOscillator(), g = ctx.createGain();
      const f0 = Math.min(900, 5200 / Math.max(8, size));
      o.type = "triangle";
      o.frequency.setValueAtTime(f0 * 1.6, now); o.frequency.exponentialRampToValueAtTime(f0 * 0.6, now + 0.11);
      g.gain.setValueAtTime(0.0001, now); g.gain.exponentialRampToValueAtTime(v, now + 0.008); g.gain.exponentialRampToValueAtTime(0.0001, now + 0.13);
      o.connect(g); g.connect(sfx); o.start(now); o.stop(now + 0.15);
    },
    bumper(intensity) {
      const now = ctx.currentTime;
      if (stopped || now - lastBump < 0.08) return;
      lastBump = now;
      const v = 0.08 + 0.14 * Math.min(1, intensity);
      tone("square", 520, now, 0.07, v, sfx);
      tone("square", 1040, now + 0.035, 0.09, v * 0.8, sfx);
      tone("triangle", 1560, now + 0.035, 0.2, v * 0.6, sfx);
    },
    bling() {
      if (stopped) return;
      const now = ctx.currentTime;
      // fast rising sparkle arpeggio (major 7th chord over three octaves) with a shimmering tail
      const notes = [72, 76, 79, 83, 84, 88, 91, 95, 96, 100];
      notes.forEach((m, i) => {
        const f = 440 * Math.pow(2, (m - 69) / 12), t = now + i * 0.035;
        tone("sine", f, t, 0.28, 0.12, sfx);
        tone("triangle", f * 2, t, 0.12, 0.04, sfx);
      });
      [96, 100, 103].forEach((m, i) => tone("sine", 440 * Math.pow(2, (m - 69) / 12), now + 0.36 + i * 0.05, 0.3, 0.06, sfx));
    },
    pop(quiet = false) {
      const now = ctx.currentTime;
      if (stopped || now - lastPop < (quiet ? 0.05 : 0.02)) return;
      lastPop = now;
      // balloon pop: a click of noise and a fast falling blip
      const src = ctx.createBufferSource(), hp = ctx.createBiquadFilter(), g = ctx.createGain();
      src.buffer = noiseBuf; hp.type = "highpass"; hp.frequency.value = 1500;
      const v = quiet ? 0.06 : 0.3;
      g.gain.setValueAtTime(v, now); g.gain.exponentialRampToValueAtTime(0.0001, now + 0.06);
      src.connect(hp); hp.connect(g); g.connect(sfx); src.start(now); src.stop(now + 0.08);
      const o = ctx.createOscillator(), og = ctx.createGain();
      o.type = "sine"; o.frequency.setValueAtTime(900, now); o.frequency.exponentialRampToValueAtTime(220, now + 0.05);
      og.gain.setValueAtTime(v * 0.8, now); og.gain.exponentialRampToValueAtTime(0.0001, now + 0.07);
      o.connect(og); og.connect(sfx); o.start(now); o.stop(now + 0.09);
    },
    rocket() {
      if (stopped) return;
      // launch: noise roaring up through a rising band, a tone climbing underneath
      const now = ctx.currentTime, dur = 1.2;
      const s2 = ctx.createBufferSource(), bp = ctx.createBiquadFilter(), g = ctx.createGain();
      s2.buffer = noiseBuf; s2.loop = true; bp.type = "bandpass"; bp.Q.value = 1.2;
      bp.frequency.setValueAtTime(300, now); bp.frequency.exponentialRampToValueAtTime(4000, now + dur);
      g.gain.setValueAtTime(0.0001, now); g.gain.exponentialRampToValueAtTime(0.4, now + 0.1); g.gain.exponentialRampToValueAtTime(0.0001, now + dur);
      s2.connect(bp); bp.connect(g); g.connect(sfx); s2.start(now); s2.stop(now + dur + 0.05);
      const o = ctx.createOscillator(), og = ctx.createGain();
      o.type = "triangle"; o.frequency.setValueAtTime(160, now); o.frequency.exponentialRampToValueAtTime(1400, now + dur);
      og.gain.setValueAtTime(0.0001, now); og.gain.exponentialRampToValueAtTime(0.08, now + 0.1); og.gain.exponentialRampToValueAtTime(0.0001, now + dur);
      o.connect(og); og.connect(sfx); o.start(now); o.stop(now + dur + 0.05);
    },
    powerup() {
      if (stopped) return;
      // retro power-up: a very fast rising square arpeggio
      const now = ctx.currentTime;
      [60, 64, 67, 72, 76, 79, 84, 88, 91, 96].forEach((n, i) => tone("square", 440 * Math.pow(2, (n - 69) / 12), now + i * 0.035, 0.06, 0.09, sfx));
    },
    plop() {
      if (stopped) return;
      const now = ctx.currentTime, o = ctx.createOscillator(), g = ctx.createGain();
      o.type = "sine"; o.frequency.setValueAtTime(420, now); o.frequency.exponentialRampToValueAtTime(140, now + 0.12);
      g.gain.setValueAtTime(0.3, now); g.gain.exponentialRampToValueAtTime(0.0001, now + 0.16);
      o.connect(g); g.connect(sfx); o.start(now); o.stop(now + 0.18);
    },
    promote() {
      if (stopped) return;
      // little royal fanfare: G–C–E then a held G with a bass
      const now = ctx.currentTime, m = (n: number) => 440 * Math.pow(2, (n - 69) / 12);
      [67, 72, 76].forEach((n, i) => tone("square", m(n), now + i * 0.1, 0.09, 0.1, sfx));
      tone("square", m(79), now + 0.3, 0.5, 0.1, sfx); tone("triangle", m(55), now + 0.3, 0.5, 0.16, sfx);
    },
    ding() {
      const now = ctx.currentTime;
      if (stopped || now - lastDing < 0.3) return;
      lastDing = now;
      // happy little "ding-ding" (E6, B6) with a soft bell tail
      tone("sine", 1318.5, now, 0.35, 0.14, sfx); tone("triangle", 2637, now, 0.15, 0.03, sfx);
      tone("sine", 1975.5, now + 0.09, 0.45, 0.12, sfx); tone("triangle", 3951, now + 0.09, 0.15, 0.025, sfx);
    },
    crackle() {
      const now = ctx.currentTime;
      if (stopped || now - lastCrackle < 0.035) return;
      lastCrackle = now;
      // burning fuse: tiny bright noise clicks
      const s2 = ctx.createBufferSource(), bp = ctx.createBiquadFilter(), g = ctx.createGain();
      s2.buffer = noiseBuf; bp.type = "bandpass"; bp.frequency.value = 2500 + Math.random() * 3000; bp.Q.value = 1.5;
      g.gain.setValueAtTime(0.06 + Math.random() * 0.06, now); g.gain.exponentialRampToValueAtTime(0.0001, now + 0.03);
      s2.connect(bp); bp.connect(g); g.connect(sfx); s2.start(now, Math.random() * 0.2); s2.stop(now + 0.04);
    },
    wahwah() {
      const now = ctx.currentTime;
      if (stopped || now - lastWah < 0.5) return;
      lastWah = now;
      // sad trombone: "daaa – dooohhhp", falling sawtooth through a wobbling lowpass
      const syl = (t: number, f0: number, f1: number, dur: number) => {
        const o = ctx.createOscillator(), lp = ctx.createBiquadFilter(), g = ctx.createGain(), lfo = ctx.createOscillator(), lg = ctx.createGain();
        o.type = "sawtooth"; o.frequency.setValueAtTime(f0, t); o.frequency.exponentialRampToValueAtTime(f1, t + dur);
        lp.type = "lowpass"; lp.Q.value = 6; lp.frequency.value = 900;
        lfo.frequency.value = 6; lg.gain.value = 500; lfo.connect(lg); lg.connect(lp.frequency);
        g.gain.setValueAtTime(0.0001, t); g.gain.exponentialRampToValueAtTime(0.22, t + 0.04);
        g.gain.setValueAtTime(0.22, t + dur * 0.7); g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
        o.connect(lp); lp.connect(g); g.connect(sfx);
        o.start(t); lfo.start(t); o.stop(t + dur + 0.03); lfo.stop(t + dur + 0.03);
      };
      syl(now, 233, 220, 0.28);
      syl(now + 0.3, 207, 155, 0.5);
    },
    pfft() {
      if (stopped) return;
      // deflating balloon "pfffffft": noise through a resonant band falling in pitch, flapping like a raspberry
      const now = ctx.currentTime, dur = 1.3;
      const src = ctx.createBufferSource(), bp = ctx.createBiquadFilter(), g = ctx.createGain(), flap = ctx.createGain();
      const lfo = ctx.createOscillator(), lg = ctx.createGain();
      src.buffer = noiseBuf; src.loop = true;
      bp.type = "bandpass"; bp.Q.value = 3;
      bp.frequency.setValueAtTime(1400, now); bp.frequency.exponentialRampToValueAtTime(160, now + dur);
      lfo.type = "square"; lfo.frequency.setValueAtTime(34, now); lfo.frequency.linearRampToValueAtTime(11, now + dur);
      lg.gain.value = 0.5; flap.gain.value = 0.5;
      lfo.connect(lg); lg.connect(flap.gain);
      g.gain.setValueAtTime(0.0001, now); g.gain.exponentialRampToValueAtTime(0.5, now + 0.05);
      g.gain.setValueAtTime(0.5, now + dur * 0.7); g.gain.exponentialRampToValueAtTime(0.0001, now + dur);
      src.connect(bp); bp.connect(flap); flap.connect(g); g.connect(sfx);
      src.start(now); lfo.start(now); src.stop(now + dur + 0.05); lfo.stop(now + dur + 0.05);
    },
    fanfare() {
      if (stopped) return;
      // victory: rising square arpeggio, a held major chord with a triangle bass (the song was cut, see victory())
      const now = ctx.currentTime;
      const m = (n: number) => 440 * Math.pow(2, (n - 69) / 12);
      [72, 76, 79, 84].forEach((n, i) => tone("square", m(n), now + i * 0.11, 0.1, 0.12, sfx));
      [79, 84].forEach((n, i) => tone("square", m(n), now + 0.5 + i * 0.13, 0.12, 0.12, sfx));
      [84, 88, 91].forEach((n) => tone("square", m(n), now + 0.8, 0.9, 0.08, sfx));
      [48, 55].forEach((n, i) => tone("triangle", m(n), now + 0.8 + i * 0.02, 0.9, 0.2, sfx));
    },
    victory(board = false) {
      if (stopped) return;
      finale = board ? SONG_BOARD : SONG_VICTORY;
      const now = ctx.currentTime;
      // cut the song at once (notes already scheduled play on the muted old bus), then a fresh bus
      music.gain.cancelScheduledValues(now); music.gain.setValueAtTime(0, now);
      const old = music;
      window.setTimeout(() => { try { old.disconnect(); } catch { /* gone */ } }, 1500);
      music = ctx.createGain(); music.gain.value = 0.55; music.connect(master);
      if (!board) this.fanfare();
      victoryMode = true; done = false; sec = 0; step = 0; next = now + (board ? 0.05 : 1.9);
      changes.push({ t: now, calm: false, name: "fanfare" });
    },
    applause(seconds) {
      if (stopped) return;
      const now = ctx.currentTime, end = now + seconds;
      const bus = ctx.createGain(); bus.gain.value = 0.55; bus.connect(sfx);
      // claps: many short filtered noise bursts with random timing and panning
      for (let t = now; t < end; t += 0.012 + Math.random() * 0.03) {
        const s2 = ctx.createBufferSource(), bp = ctx.createBiquadFilter(), g = ctx.createGain(), pan = ctx.createStereoPanner();
        s2.buffer = noiseBuf; bp.type = "bandpass"; bp.frequency.value = 900 + Math.random() * 1800; bp.Q.value = 1.2;
        const fade = Math.min(1, (end - t) / 1.5, (t - now) / 0.4 + 0.3);
        g.gain.setValueAtTime(0.0001, t); g.gain.exponentialRampToValueAtTime(Math.max(0.0002, (0.05 + Math.random() * 0.05) * fade), t + 0.004); g.gain.exponentialRampToValueAtTime(0.0001, t + 0.05);
        pan.pan.value = Math.random() * 2 - 1;
        s2.connect(bp); bp.connect(g); g.connect(pan); pan.connect(bus); s2.start(t, Math.random() * 0.25); s2.stop(t + 0.06);
      }
      // crowd roar: band-passed noise swells around vowel formants
      for (const [fq, q] of [[550, 2], [1100, 3], [2400, 4]] as const) {
        const s2 = ctx.createBufferSource(), bp = ctx.createBiquadFilter(), g = ctx.createGain();
        s2.buffer = noiseBuf; s2.loop = true; bp.type = "bandpass"; bp.frequency.value = fq; bp.Q.value = q;
        g.gain.setValueAtTime(0.0001, now); g.gain.exponentialRampToValueAtTime(0.09, now + 0.8);
        for (let t = now + 1; t < end - 1; t += 1 + Math.random()) g.gain.linearRampToValueAtTime(0.05 + Math.random() * 0.06, t);
        g.gain.exponentialRampToValueAtTime(0.0001, end);
        s2.connect(bp); bp.connect(g); g.connect(bus); s2.start(now); s2.stop(end + 0.1);
      }
      // a few whistles
      for (let k = 0; k < 4; k++) {
        const t = now + 0.8 + Math.random() * (seconds - 2), o = ctx.createOscillator(), g = ctx.createGain();
        o.type = "sine"; o.frequency.setValueAtTime(1800, t); o.frequency.linearRampToValueAtTime(2600, t + 0.25); o.frequency.linearRampToValueAtTime(2000, t + 0.5);
        g.gain.setValueAtTime(0.0001, t); g.gain.exponentialRampToValueAtTime(0.05, t + 0.05); g.gain.exponentialRampToValueAtTime(0.0001, t + 0.55);
        o.connect(g); g.connect(bus); o.start(t); o.stop(t + 0.6);
      }
      window.setTimeout(() => { try { bus.disconnect(); } catch { /* gone */ } }, (seconds + 0.5) * 1000);
    },
    speed() {
      const now = ctx.currentTime;
      let cur: { t: number; calm: boolean } | null = null, prev: { calm: boolean } | null = null;
      for (const c of changes) { if (c.t <= now) { prev = cur; cur = c; } }
      if (!cur) return 1;
      const to = cur.calm ? CALM_SPEED : 1, from = prev ? (prev.calm ? CALM_SPEED : 1) : to;
      return from + (to - from) * Math.min(1, (now - cur.t) / CALM_EASE);
    },
    state() {
      const now = ctx.currentTime;
      let name: string | null = null;
      for (const c of changes) if (c.t <= now) name = c.name;
      return { section: name, victory: victoryMode, done, end: done ? endAt - now : null };
    },
    pling() {
      if (stopped) return;
      // magic "whoosh-pling": a short rising noise swoosh, then a bright bell
      const now = ctx.currentTime;
      const src = ctx.createBufferSource(), bp = ctx.createBiquadFilter(), g = ctx.createGain();
      src.buffer = noiseBuf; bp.type = "bandpass"; bp.Q.value = 4;
      bp.frequency.setValueAtTime(400, now); bp.frequency.exponentialRampToValueAtTime(5000, now + 0.16);
      g.gain.setValueAtTime(0.0001, now); g.gain.exponentialRampToValueAtTime(0.25, now + 0.08); g.gain.exponentialRampToValueAtTime(0.0001, now + 0.18);
      src.connect(bp); bp.connect(g); g.connect(sfx); src.start(now); src.stop(now + 0.2);
      tone("sine", 1568, now + 0.15, 0.45, 0.16, sfx);
      tone("sine", 3136, now + 0.15, 0.25, 0.05, sfx);
      tone("triangle", 2349, now + 0.2, 0.35, 0.06, sfx);
    },
    slurp() {
      if (stopped) return;
      // rising, wobbling "sluuuurp": pitch sweep up with a fast vibrato through an opening lowpass
      const now = ctx.currentTime, dur = 0.55;
      const o = ctx.createOscillator(), lfo = ctx.createOscillator(), lg = ctx.createGain(), lp = ctx.createBiquadFilter(), g = ctx.createGain();
      o.type = "triangle";
      o.frequency.setValueAtTime(180, now); o.frequency.exponentialRampToValueAtTime(1400, now + dur);
      lfo.frequency.setValueAtTime(18, now); lfo.frequency.linearRampToValueAtTime(34, now + dur);
      lg.gain.setValueAtTime(25, now); lg.gain.linearRampToValueAtTime(90, now + dur);
      lfo.connect(lg); lg.connect(o.frequency);
      lp.type = "lowpass"; lp.frequency.setValueAtTime(500, now); lp.frequency.exponentialRampToValueAtTime(4000, now + dur);
      g.gain.setValueAtTime(0.0001, now); g.gain.exponentialRampToValueAtTime(0.3, now + 0.05);
      g.gain.setValueAtTime(0.3, now + dur - 0.12); g.gain.exponentialRampToValueAtTime(0.0001, now + dur);
      o.connect(lp); lp.connect(g); g.connect(sfx);
      o.start(now); lfo.start(now); o.stop(now + dur + 0.03); lfo.stop(now + dur + 0.03);
    },
    stop(fade = 0.6) {
      if (stopped || fading) { if (fade < 1) { stopped = true; stopTimer(); } return; }
      // the song keeps playing while it fades (a long fade on the way back), then everything stops
      fading = true;
      window.setTimeout(() => { stopped = true; stopTimer(); }, fade * 1000);
      const now = ctx.currentTime;
      master.gain.cancelScheduledValues(now);
      master.gain.setValueAtTime(Math.max(0.0001, master.gain.value), now);
      master.gain.exponentialRampToValueAtTime(0.0001, now + fade);
      window.setTimeout(() => { try { master.disconnect(); } catch { /* already gone */ } }, fade * 1000 + 200);
    },
  };
}
