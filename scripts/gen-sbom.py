#!/usr/bin/env python3
"""Generates backend/internal/assets/sbom.json (embedded in the API binary, GET /api/about/sbom for signed-in users only): runtime dependencies (npm + Go) with version and license.
Usage: python3 scripts/gen-sbom.py   (also runs automatically in deploy/k8s/03-images.sh)"""
import json, os, re, subprocess, sys, datetime

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

def npm():
    out = subprocess.run(["npx", "-y", "pnpm@9.15.9", "licenses", "list", "--prod", "--json"],
                         cwd=os.path.join(ROOT, "web"), capture_output=True, text=True, check=True).stdout
    pkgs = []
    for lic, items in json.loads(out).items():
        for it in items:
            for v in it.get("versions", []):
                pkgs.append({"name": it["name"], "version": v, "license": lic, "url": it.get("homepage") or ""})
    return pkgs

PATTERNS = [
    ("Apache-2.0", r"Apache License,?\s+Version 2\.0"),
    ("MPL-2.0", r"Mozilla Public License,? (v\. |version )?2\.0"),
    ("BSD-3-Clause", r"Neither the name|names of (its|the) contributors"),
    ("BSD-2-Clause", r"Redistributions in binary form"),
    ("ISC", r"Permission to use, copy, modify, and(/or)? distribute"),
    ("MIT", r"Permission is hereby granted, free of charge"),
]

def detect(directory):
    if not directory or not os.path.isdir(directory):
        return "unknown"
    for f in sorted(os.listdir(directory)):
        if re.match(r"(?i)^(licen[cs]e|copying)", f):
            text = open(os.path.join(directory, f), errors="ignore").read()
            for name, pat in PATTERNS:
                if re.search(pat, text):
                    return name
            return "see " + f
    return "unknown"

def gomods():
    backend = os.path.join(ROOT, "backend")
    # only modules that are actually linked into the binary
    used = set(subprocess.run(["go", "list", "-deps", "-f", "{{with .Module}}{{.Path}}{{end}}", "./cmd/server"],
                              cwd=backend, capture_output=True, text=True, check=True).stdout.split())
    out = subprocess.run(["go", "list", "-m", "-json", "all"], cwd=backend, capture_output=True, text=True, check=True).stdout
    dec, i, mods = json.JSONDecoder(), 0, []
    while True:
        rest = out[i:].lstrip()
        if not rest:
            break
        m, j = dec.raw_decode(rest)
        i = len(out) - len(rest) + j
        if m.get("Main") or m["Path"] not in used:
            continue
        mods.append({"name": m["Path"], "version": m.get("Version", ""), "license": detect(m.get("Dir")),
                     "url": "https://pkg.go.dev/" + m["Path"]})
    return mods

# Vendored non-Go runtime components (backend/third_party/agegender, see its README.md) – listed with the backend
VENDORED = [
    {"name": "ONNX Runtime (libonnxruntime.so)", "version": "1.31.0", "license": "MIT",
     "url": "https://github.com/microsoft/onnxruntime"},
    {"name": "dima806/fairface_age_image_detection (ViT model, int8 ONNX export)", "version": "4e02ab8", "license": "Apache-2.0",
     "url": "https://huggingface.co/dima806/fairface_age_image_detection"},
    {"name": "dima806/fairface_gender_image_detection (ViT model, int8 ONNX export)", "version": "a8e129d", "license": "Apache-2.0",
     "url": "https://huggingface.co/dima806/fairface_gender_image_detection"},
    {"name": "OpenCV Zoo YuNet face detector (face_detection_yunet_2023mar)", "version": "2023mar", "license": "MIT",
     "url": "https://github.com/opencv/opencv_zoo/tree/main/models/face_detection_yunet"},
]

sbom = {"generated": datetime.date.today().isoformat(), "npm": sorted(npm(), key=lambda p: p["name"]),
        "go": sorted(gomods() + VENDORED, key=lambda p: p["name"])}
path = os.path.join(ROOT, "backend", "internal", "assets", "sbom.json")
json.dump(sbom, open(path, "w"), indent=1)
print(f"{path}: {len(sbom['npm'])} npm, {len(sbom['go'])} go", file=sys.stderr)
