#!/usr/bin/env bash
# Re-creates the vendored files in this directory from their pinned upstream sources (only needed for updates –
# the files are committed). Files that are already present with the expected sha256 are not downloaded again.
#   - fairface-{age,gender}-vit.int8.onnx: dima806 FairFace ViT classifiers (Apache-2.0, pinned HF revisions in
#     export_vit.py) → ONNX + int8 via export_vit.py (temporary venv with torch/transformers, ~1 GB, removed afterwards;
#     quantisation is not byte-reproducible across library versions – check accuracy, then update the sums below)
#   - face_detection_yunet_2023mar.onnx: OpenCV Zoo YuNet face detector (MIT)
#   - libonnxruntime.so (+ LICENSE / ThirdPartyNotices): official ONNX Runtime linux-x64 release (MIT)
# When bumping ORT_VERSION also bump github.com/yalue/onnxruntime_go in go.mod (C API version must match)
# and update the sums below and in README.md.
set -euo pipefail
cd "$(dirname "$0")"

ORT_VERSION=1.31.0 # github.com/yalue/onnxruntime_go v1.38.0 = ORT C API 1.31
ORT_URL=https://github.com/microsoft/onnxruntime/releases/download/v${ORT_VERSION}/onnxruntime-linux-x64-${ORT_VERSION}.tgz
ORT_TGZ_SHA256=cc5c72baf5ae5c8238a6841f0897227be2d02826b9cf98eaf02fdefaeeb03a57
ORT_LIB_SHA256=469849977cb60744ea160927e1a3a0643fd4c55c0aff743251c6d293402e334e

YUNET_URL=https://github.com/opencv/opencv_zoo/raw/main/models/face_detection_yunet/face_detection_yunet_2023mar.onnx
YUNET=face_detection_yunet_2023mar.onnx
YUNET_SHA256=8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4
AGE=fairface-age-vit.int8.onnx
AGE_SHA256=6e83c1a1eb1a5d6f557b6b8b6d0832c2aecd8c5a3d656324b42597f31d7cabae
GENDER=fairface-gender-vit.int8.onnx
GENDER_SHA256=a0e727b140d2bf75e948ad183dd8e36279a048db834abe77b94bd03467c594a7
PIP_PKGS=(torch==2.14.1 transformers==5.20.2 onnx==1.23.2 onnxruntime==1.31.0)

ok() { [ -f "$2" ] && echo "$1  $2" | sha256sum -c --status -; }
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

if ok "$ORT_LIB_SHA256" libonnxruntime.so; then
  echo "==> libonnxruntime.so $ORT_VERSION up to date"
else
  echo "==> ONNX Runtime $ORT_VERSION"
  curl -fsSL -o "$TMP/ort.tgz" "$ORT_URL"
  echo "$ORT_TGZ_SHA256  $TMP/ort.tgz" | sha256sum -c -
  tar xzf "$TMP/ort.tgz" -C "$TMP"
  d="$TMP/onnxruntime-linux-x64-$ORT_VERSION"
  cp "$d/lib/libonnxruntime.so.$ORT_VERSION" libonnxruntime.so
  cp "$d/LICENSE" LICENSE.onnxruntime
  cp "$d/ThirdPartyNotices.txt" ThirdPartyNotices.onnxruntime.txt
  echo "$ORT_LIB_SHA256  libonnxruntime.so" | sha256sum -c -
fi

if ok "$YUNET_SHA256" "$YUNET"; then
  echo "==> $YUNET up to date"
else
  echo "==> YuNet"
  curl -fsSL -o "$YUNET" "$YUNET_URL"
  echo "$YUNET_SHA256  $YUNET" | sha256sum -c -
fi

if ok "$AGE_SHA256" "$AGE" && ok "$GENDER_SHA256" "$GENDER"; then
  echo "==> FairFace ViT models up to date"
else
  echo "==> FairFace ViT → ONNX int8"
  python3 -m venv "$TMP/venv"
  "$TMP/venv/bin/pip" install -q --extra-index-url https://download.pytorch.org/whl/cpu "${PIP_PKGS[@]}"
  "$TMP/venv/bin/python" -I export_vit.py .
  sha256sum "$AGE" "$GENDER"
fi
[ -f LICENSE.yunet ] || curl -fsSL -o LICENSE.yunet https://raw.githubusercontent.com/opencv/opencv_zoo/main/models/face_detection_yunet/LICENSE
[ -f LICENSE.vit-base ] || curl -fsSL -o LICENSE.vit-base https://www.apache.org/licenses/LICENSE-2.0.txt
echo "Done ($(du -sh . | cut -f1))"
