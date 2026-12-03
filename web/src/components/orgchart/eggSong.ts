// Background tune of the org chart easter egg: an original 8-bit style composition (A minor / C major), played section
// by section and looped. Structure (bars at 144 bpm, 1 bar ≈ 1.67 s):
//   intro 4 (fast major arpeggios) → A, B, A2, B2 (main theme twice)
//   → calm 1–3 (24 bars: relative major, soft lead, pads, no/light drums)
//   → build 1–2 (8) → groove (4) → C, C2 (16, new bridge) → A', B, A2, B-final (16) → outro turnaround (4) → loop.
// 92 bars ≈ 153 s per loop; SONG_INTRO (4-bar fanfare + theme teaser) plays once before the first loop.
// The synthesis lives in eggAudio.ts; this file is data only.

export interface SongSection {
  name: string;
  lead: string[];        // one token per 16th note: note like "E5", "_" hold, "-" rest; length = bars*16
  bass: string[];        // one root per bar ("A2")
  bassStyle?: "eighths" | "beats" | "whole" | "none"; // default "eighths" (root/octave pulse); "beats" = short root on beats 1 and 3
  bassVolume?: number;                // relative, default 1
  drums: "full" | "light" | "none"; // full = kick/snare/hats, light = hats + soft kick
  leadWave?: OscillatorType;          // default "square"
  leadVolume?: number;                // relative, default 1
  pad?: string[];        // optional sustained chord tones per bar, e.g. "A3 C4 E4"
  cymbal?: number[];     // optional 16th indices where a cymbal-ish noise swell starts (fanfare), absent = none
  calm?: boolean;        // calm part: the egg's movement slows to half speed while it plays
  // optional brassy chord stabs (sawtooth), one token per 16th like lead: notes joined by "." ("D4.F4.A4"), "_" hold,
  // "-" nothing; length = bars*16
  stabs?: string[];
  toms?: number[];       // optional 16th indices of a tom fill; the pitch falls from hit to hit
}

export const SONG_BPM = 144;

/** Joins bar strings (16 space-separated tokens each) into one token list. */
const bars = (...b: string[]): string[] => b.join(" ").split(" ");

// main theme, part A (Am F C G)
const A = bars(
  "E5 _ A5 _ C6 _ B5 A5 G5 _ E5 _ A5 _ _ _",
  "F5 _ A5 _ C6 _ D6 C6 A5 _ F5 _ C5 _ _ _",
  "E5 _ G5 _ C6 _ E6 D6 C6 _ G5 _ E5 _ G5 _",
  "D5 _ G5 _ B5 _ D6 _ B5 A5 G5 _ D5 _ _ _",
);
// part A, second time: higher answers at the bar ends, pickup into B
const A2 = bars(
  "E5 _ A5 _ C6 _ B5 A5 G5 _ E5 _ A5 _ _ _",
  "F5 _ A5 _ C6 _ D6 C6 A5 _ C6 _ F6 _ _ _",
  "E5 _ G5 _ C6 _ E6 D6 C6 _ G5 _ C6 _ E6 _",
  "D6 _ B5 _ G5 _ B5 _ D6 C6 B5 _ G5 _ A5 B5",
);
// part A, counter-melody feel: the holds are filled with answering 16ths
const A3 = bars(
  "E5 _ A5 _ C6 _ B5 A5 G5 _ E5 _ A5 C6 E6 C6",
  "F5 _ A5 _ C6 _ D6 C6 A5 _ F5 _ C6 A5 F5 A5",
  "E5 _ G5 _ C6 _ E6 D6 C6 _ G5 _ C6 E6 G6 E6",
  "D6 _ B5 _ G5 _ B5 _ D6 _ G6 _ F6 _ D6 _",
);
const A_BASS = ["A2", "F2", "C3", "G2"];

// main theme, part B (Am F C E)
const B = bars(
  "A5 C6 E6 C6 A5 C6 E6 C6 B5 _ A5 _ G5 _ E5 _",
  "F5 A5 C6 A5 F5 A5 C6 A5 G5 _ F5 _ E5 _ C5 _",
  "C6 _ B5 _ C6 _ E6 _ D6 _ C6 _ B5 _ G5 _",
  "B5 _ G#5 _ E5 _ G#5 _ B5 _ D6 _ E6 _ _ _",
);
// part B, second time: climbs higher, then winds down into the calm part
const B2 = bars(
  "A5 C6 E6 C6 A5 C6 E6 C6 B5 _ A5 _ G5 _ E5 _",
  "F5 A5 C6 A5 F5 A5 C6 A5 G5 _ F5 _ E5 _ C5 _",
  "C6 _ B5 _ C6 _ E6 _ G6 _ E6 _ D6 _ C6 _",
  "B5 _ G#5 _ E5 _ D5 _ B4 _ G#4 _ E4 _ _ _",
);
const B_BASS = ["A2", "F2", "C3", "E2"];

/** Played once when the egg starts (not part of the loop): a quick upward run into a bright "da-da-da-daaa" (C major,
 *  cymbal swell on the long note), sparkling runs, a fast 16th quote of the A motif, then E to lead into SONG.
 *  4 bars ≈ 6.7 s. */
export const SONG_INTRO: SongSection = {
  name: "fanfare",
  lead: bars(
    "C4 E4 G4 C5 E5 G5 C6 - G5 - G5 - G5 - C6 _",
    "_ _ _ _ _ _ - - E6 D6 C6 B5 C6 D6 E6 -",
    "E5 A5 C6 B5 A5 G5 E5 A5 F5 A5 C6 D6 C6 A5 F5 A5",
    "E5 G#5 B5 E6 B5 G#5 E5 G#5 B5 E6 _ _ - - - -",
  ),
  bass: ["C3", "C3", "A2", "E3"], // bouncy staccato root/octave 8ths, kept light
  bassVolume: 0.75,
  drums: "light",
  leadVolume: 0.85,
  cymbal: [14],
};

export const SONG: SongSection[] = [
  {
    // fast and joyful: rapid 16th arpeggios over C G/B F/A E (descending bass), straight into the theme
    name: "intro",
    lead: bars(
      "C5 E5 G5 C6 G5 E5 C5 E5 G5 C6 E6 C6 G5 E5 G5 C6",
      "B4 D5 G5 B5 G5 D5 B4 D5 G5 B5 D6 B5 G5 D5 G5 B5",
      "A4 C5 F5 A5 F5 C5 A4 C5 F5 A5 C6 A5 F5 C5 F5 A5",
      "G#4 B4 E5 G#5 B5 E6 B5 G#5 E6 _ - - D6 _ B5 _",
    ),
    bass: ["C3", "B2", "A2", "G#2"],
    bassVolume: 0.8,
    drums: "full",
    leadVolume: 0.75,
  },
  { name: "A", lead: A, bass: A_BASS, drums: "full" },
  { name: "B", lead: B, bass: B_BASS, drums: "full" },
  { name: "A2", lead: A2, bass: A_BASS, drums: "full" },
  { name: "B2", lead: B2, bass: B_BASS, drums: "full" },
  {
    // relative major, long notes, no drums
    name: "calm 1",
    calm: true,
    lead: bars(
      "E5 _ _ _ _ _ _ _ G5 _ _ _ C6 _ _ _",
      "B5 _ _ _ _ _ _ _ A5 _ _ _ G5 _ _ _",
      "A5 _ _ _ _ _ _ _ E5 _ _ _ C5 _ _ _",
      "F5 _ _ _ _ _ _ _ _ _ _ _ - - - -",
      "E5 _ _ _ _ _ _ _ G5 _ _ _ C6 _ _ _",
      "D6 _ _ _ _ _ _ _ B5 _ _ _ G5 _ _ _",
      "A5 _ _ _ _ _ C6 _ _ _ _ _ A5 _ F5 _",
      "G5 _ _ _ _ _ _ _ _ _ _ _ - - - -",
    ),
    bass: ["C3", "G2", "A2", "F2", "C3", "G2", "F2", "G2"],
    bassStyle: "whole",
    bassVolume: 0.7,
    drums: "none",
    leadWave: "triangle",
    leadVolume: 1.4,
    pad: ["C4 E4 G4", "B3 D4 G4", "A3 C4 E4", "A3 C4 F4", "C4 E4 G4", "B3 D4 G4", "A3 C4 F4", "B3 D4 G4"],
  },
  {
    // a little more motion, soft hats
    name: "calm 2",
    calm: true,
    lead: bars(
      "C6 _ _ _ B5 _ A5 _ _ _ _ _ E5 _ _ _",
      "G5 _ _ _ _ _ _ _ B5 _ _ _ E5 _ _ _",
      "A5 _ _ _ G5 _ F5 _ _ _ _ _ C5 _ _ _",
      "E5 _ _ _ _ _ G5 _ _ _ _ _ - - - -",
      "F5 _ _ _ A5 _ D6 _ _ _ _ _ C6 _ _ _",
      "B5 _ _ _ A5 _ G5 _ _ _ _ _ D5 _ _ _",
      "E5 _ G5 _ C6 _ _ _ _ _ _ _ B5 _ _ _",
      "C6 _ _ _ _ _ _ _ _ _ _ _ - - - -",
    ),
    bass: ["A2", "E2", "F2", "C3", "D3", "G2", "C3", "C3"],
    bassStyle: "whole",
    bassVolume: 0.7,
    drums: "light",
    leadWave: "triangle",
    leadVolume: 1.4,
    pad: ["A3 C4 E4", "G3 B3 E4", "A3 C4 F4", "G3 C4 E4", "A3 D4 F4", "B3 D4 G4", "G3 C4 E4", "G3 C4 E4"],
  },
  {
    // drifts back towards A minor: the A motif slowed down, ends on the dominant (E)
    name: "calm 3",
    calm: true,
    lead: bars(
      "C6 _ _ _ _ _ _ _ A5 _ _ _ F5 _ _ _",
      "D6 _ _ _ _ _ _ _ B5 _ _ _ G5 _ _ _",
      "B5 _ _ _ _ _ G5 _ _ _ _ _ E5 _ _ _",
      "E5 _ _ _ A5 _ _ _ C6 _ _ _ B5 _ A5 _",
      "F5 _ _ _ A5 _ _ _ D6 _ _ _ C6 _ A5 _",
      "C6 _ _ _ _ _ _ _ A5 _ _ _ F5 _ _ _",
      "G#5 _ _ _ _ _ _ _ B5 _ _ _ D6 _ _ _",
      "E6 _ _ _ _ _ _ _ _ _ _ _ - - - -",
    ),
    bass: ["F2", "G2", "E2", "A2", "D3", "F2", "E2", "E2"],
    bassStyle: "whole",
    bassVolume: 0.7,
    drums: "none",
    leadWave: "sine",
    leadVolume: 1.6,
    pad: ["A3 C4 F4", "B3 D4 G4", "G3 B3 E4", "A3 C4 E4", "A3 D4 F4", "A3 C4 F4", "G#3 B3 E4", "G#3 B3 E4"],
  },
  {
    // pulsing 8th arpeggios, bass and hats come back
    name: "build 1",
    lead: bars(
      "A4 - A4 - C5 - A4 - E5 - A4 - C5 - E5 -",
      "A4 - A4 - C5 - A4 - E5 - A4 - G5 - E5 -",
      "F4 - F4 - A4 - F4 - C5 - F4 - A4 - C5 -",
      "G4 - G4 - B4 - G4 - D5 - G4 - B4 - D5 -",
    ),
    bass: ["A2", "A2", "F2", "G2"],
    drums: "light",
    leadVolume: 0.8,
  },
  {
    // full drums, 16th arpeggios climbing to the top
    name: "build 2",
    lead: bars(
      "A4 C5 E5 A5 A4 C5 E5 A5 A4 C5 E5 A5 C6 A5 E5 C5",
      "F4 A4 C5 F5 F4 A4 C5 F5 F4 A4 C5 F5 A5 F5 C5 A4",
      "G4 B4 D5 G5 G4 B4 D5 G5 B4 D5 G5 B5 D6 B5 G5 D5",
      "E5 - E5 - G#5 - G#5 - B5 - B5 - D6 _ E6 _",
    ),
    bass: ["A2", "F2", "G2", "E2"],
    drums: "full",
    leadVolume: 0.9,
  },
  {
    // bass and drums carry the groove, the lead only stabs
    name: "groove",
    lead: bars(
      "- - - - A5 - - - - - - - A5 - C6 -",
      "- - - - G5 - - - - - - - E5 - G5 -",
      "- - - - F5 - - - - - - - A5 - C6 -",
      "- - - - G#5 - - - B5 - - - D6 - E6 -",
    ),
    bass: ["A2", "A2", "F2", "E2"],
    drums: "full",
  },
  {
    // new bridge (Dm G C Am | Dm G E E), syncopated
    name: "C",
    lead: bars(
      "D6 _ _ A5 _ _ F5 _ A5 _ D6 _ E6 _ F6 _",
      "E6 _ D6 _ B5 _ G5 _ - - B5 _ D6 _ - -",
      "C6 _ _ G5 _ _ E5 _ G5 _ C6 _ D6 _ E6 _",
      "C6 _ B5 _ A5 _ E5 _ _ _ _ _ - - - -",
      "F5 _ A5 _ D6 _ F6 _ E6 _ D6 _ C6 _ A5 _",
      "B5 _ D6 _ G6 _ F6 _ E6 _ D6 _ B5 _ G5 _",
      "G#5 _ B5 _ E6 _ _ _ D6 _ B5 _ G#5 _ E5 _",
      "E5 G#5 B5 D6 E6 _ _ _ - - - - - - - -",
    ),
    bass: ["D3", "G2", "C3", "A2", "D3", "G2", "E2", "E2"],
    drums: "full",
  },
  {
    // bridge, second half (F G Em Am | Dm E Am E), leads back into the theme
    name: "C2",
    lead: bars(
      "A5 _ C6 _ F6 _ _ E6 _ _ C6 _ A5 _ C6 _",
      "B5 _ D6 _ G6 _ _ F6 _ _ D6 _ B5 _ D6 _",
      "G5 _ B5 _ E6 _ _ D6 _ _ B5 _ G5 _ B5 _",
      "A5 _ C6 _ E6 _ _ _ D6 _ C6 _ B5 _ A5 _",
      "F5 _ _ A5 _ _ D6 _ _ _ C6 _ A5 _ F5 _",
      "G#5 _ _ B5 _ _ E6 _ _ _ D6 _ B5 _ G#5 _",
      "A5 _ E5 _ A5 _ C6 _ E6 _ C6 _ A5 _ - -",
      "B5 - B5 - G#5 - G#5 - E5 - E5 - D5 - D5 -",
    ),
    bass: ["F2", "G2", "E2", "A2", "D3", "E2", "A2", "E2"],
    drums: "full",
  },
  { name: "A3", lead: A3, bass: A_BASS, drums: "full" },
  { name: "B3", lead: B, bass: B_BASS, drums: "full" },
  { name: "A4", lead: A2, bass: A_BASS, drums: "full" },
  { name: "B4", lead: B, bass: B_BASS, drums: "full" },
  {
    // turnaround (Am F Dm E) back to the intro
    name: "outro",
    lead: bars(
      "A5 _ _ _ E5 _ _ _ C6 _ _ _ A5 _ _ _",
      "F5 _ _ _ C5 _ _ _ A5 _ _ _ F5 _ _ _",
      "D5 _ F5 _ A5 _ D6 _ C6 _ A5 _ F5 _ D5 _",
      "E5 _ _ _ G#5 _ _ _ B5 _ _ _ - - - -",
    ),
    bass: ["A2", "F2", "D3", "E2"],
    drums: "light",
  },
];

/** Played once after the team game is solved (then silence): triumphant C major, fast, 3 bars ≈ 5 s – a punchy
 *  arpeggio call, a run up over G and ONE big held tonic hit (lead, pad, bass and cymbal together). */
export const SONG_VICTORY: SongSection[] = [
  {
    name: "victory call",
    lead: bars(
      "C5 E5 G5 C6 _ _ G5 _ C6 _ E6 _ G6 _ _ _",
      "D6 _ B5 _ G5 _ B5 D6 G5 A5 B5 C6 D6 E6 F6 G6",
    ),
    bass: ["C3", "G2"],
    drums: "full",
    cymbal: [3],
  },
  {
    name: "victory finale",
    lead: bars("C6 _ _ _ _ _ _ _ _ _ _ _ _ _ - -"),
    bass: ["C3"],
    bassStyle: "whole",
    drums: "none",
    pad: ["C4 E4 G4"],
    cymbal: [0],
  },
];

/** Builds stabs for one bar: the chord on the given 16th offsets, each held for `len` 16ths. */
const stabBar = (chord: string, at: number[], len = 2): string[] => {
  const out: string[] = Array(16).fill("-");
  for (const i of at) { out[i] = chord; for (let k = 1; k < len && i + k < 16; k++) out[i + k] = "_"; }
  return out;
};
const STAB_RHYTHM = [0, 6, 10]; // syncopated 80s stab pattern

/** Board meeting bonus (played once, ≈ 11.7 s): an original 80s stadium synth-rock style piece in D minor – a leaping
 *  sawtooth riff over brassy chord stabs and a driving 8th bass, a tom fill on the dominant, then a big held D major
 *  chord with a crash. */
export const SONG_BOARD: SongSection[] = [
  {
    name: "board riff",
    lead: bars(
      "D5 _ _ A4 D5 _ F5 _ A5 _ _ _ G5 _ F5 _",
      "F5 _ _ D5 F5 _ A#5 _ A5 _ _ _ G5 _ F5 _",
      "E5 _ _ C5 E5 _ G5 _ C6 _ _ _ A#5 _ A5 _",
      "A5 _ G5 _ F5 _ E5 _ C#5 _ E5 _ A5 _ _ _",
      "D6 _ _ A5 D6 _ F6 _ E6 _ D6 _ A5 _ _ _",
      "E6 _ _ _ C#6 _ _ _ - - - - - - - -",
    ),
    stabs: [
      ...stabBar("D4.F4.A4", STAB_RHYTHM), ...stabBar("D4.F4.A#4", STAB_RHYTHM), ...stabBar("C4.E4.G4", STAB_RHYTHM),
      ...stabBar("C#4.E4.A4", STAB_RHYTHM), ...stabBar("D4.F4.A4", STAB_RHYTHM), ...stabBar("C#4.E4.A4", [0, 4], 3),
    ],
    bass: ["D3", "A#2", "C3", "A2", "D3", "A2"],
    drums: "full",
    leadWave: "sawtooth",
    leadVolume: 0.7,
    toms: [88, 90, 92, 93, 94, 95],
    cymbal: [0, 64],
  },
  {
    name: "board finale",
    lead: bars("D6 _ _ _ _ _ _ _ _ _ _ _ _ _ _ _"),
    stabs: ["D4.F#4.A4", ...Array(15).fill("_")],
    bass: ["D3"],
    bassStyle: "whole",
    drums: "none",
    leadWave: "sawtooth",
    leadVolume: 0.7,
    pad: ["D4 F#4 A4"],
    cymbal: [0],
  },
];
