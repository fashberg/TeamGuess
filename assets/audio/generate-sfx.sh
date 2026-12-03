#!/usr/bin/env bash
# Generates the game sounds (correct/wrong/level-up) reproducibly with sox + ffmpeg.
# Output: backend/internal/assets/audio/*.mp3 (served to signed-in users only via GET /api/media/audio/<file>)
set -euo pipefail
cd "$(dirname "$0")"
OUT=../../backend/internal/assets/audio
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
R=48000

# Bell tone: fundamental + overtones (slightly inharmonic → bell character), logarithmic decay
bell() { # name freq dur
  local f=$2
  sox -n -r $R -c 1 "$TMP/$1.wav" synth "$3" sine "$f" sine "$(echo "$f*2.01" | bc)" sine "$(echo "$f*3.02" | bc)" sine "$(echo "$f*4.2" | bc)" \
    remix 1v0.55,2v0.22,3v0.12,4v0.05 fade l 0.008 "$3" "$(echo "$3-0.02" | bc)"
}

# ---- Correct: B5 → E6, plus sparkle ----
bell c1 987.77 0.9
bell c2 1318.51 1.2
sox -n -r $R -c 1 "$TMP/sparkle.wav" synth 0.5 sine 2637 sine 3951 remix 1v0.08,2v0.05 fade q 0.03 0.5 0.45
sox "$TMP/c2.wav" "$TMP/c2d.wav" pad 0.09
sox "$TMP/sparkle.wav" "$TMP/sd.wav" pad 0.12
sox -m -v 0.5 "$TMP/c1.wav" -v 0.5 "$TMP/c2d.wav" -v 0.5 "$TMP/sd.wav" "$TMP/correct_mono.wav"
sox "$TMP/correct_mono.wav" -V1 -c 2 "$TMP/correct.wav" gain -8 highpass 300 reverb 35 50 80 100 8 \
  trim 0 1.25 fade t 0 1.25 0.35 gain -n -2

# ---- Wrong: two soft, descending tones with a slight pitch bend ----
sox -n -r $R -c 1 "$TMP/w1.wav" synth 0.16 triangle 311 triangle 313.5 remix 1v0.5,2v0.5 fade h 0.006 0.16 0.05
sox -n -r $R -c 1 "$TMP/w2.wav" synth 0.42 triangle 233-200 triangle 235-201 remix 1v0.5,2v0.5 fade h 0.006 0.42 0.25
sox "$TMP/w2.wav" "$TMP/w2d.wav" pad 0.17
sox -m -v 0.5 "$TMP/w1.wav" -v 0.5 "$TMP/w2d.wav" "$TMP/wrong_mono.wav"
sox "$TMP/wrong_mono.wav" -V1 -c 2 "$TMP/wrong.wav" gain -8 lowpass 1600 bass +4 reverb 20 50 60 100 5 trim 0 0.75 fade t 0 0.75 0.15 gain -n -7

# ---- Level-up: C5-E5-G5-C6 arpeggio + final chord ----
i=0
for f in 523.25 659.25 783.99 1046.5; do
  bell "l$i" "$f" 0.7
  sox "$TMP/l$i.wav" "$TMP/l${i}d.wav" pad "$(echo "$i*0.085" | bc)"
  i=$((i+1))
done
bell chord1 1046.5 1.4; bell chord2 1318.51 1.4; bell chord3 1567.98 1.4
sox -m -v 0.33 "$TMP/chord1.wav" -v 0.33 "$TMP/chord2.wav" -v 0.33 "$TMP/chord3.wav" "$TMP/chord.wav"
sox "$TMP/chord.wav" "$TMP/chordd.wav" pad 0.36
sox -m -v 0.3 "$TMP/l0d.wav" -v 0.3 "$TMP/l1d.wav" -v 0.3 "$TMP/l2d.wav" -v 0.3 "$TMP/l3d.wav" -v 0.4 "$TMP/chordd.wav" "$TMP/levelup_mono.wav"
sox "$TMP/levelup_mono.wav" -V1 -c 2 "$TMP/levelup.wav" gain -8 highpass 200 reverb 45 50 90 100 10 trim 0 2.0 fade t 0 2.0 0.5 gain -n -2

for n in correct wrong levelup; do
  ffmpeg -hide_banner -loglevel error -y -i "$TMP/$n.wav" -c:a libmp3lame -q:a 3 "$OUT/$n.mp3"
done
ls -la "$OUT"
