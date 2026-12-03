# Local face models (vendored)

Used by `backend/internal/face`: estimates a coarse age bracket and the gender of a profile photo (Gesichts-Match)
and finds the face for the automatic crop – locally on the CPU. Nothing leaves the server, nothing is stored besides
the results (no crops, no embeddings). The files are committed as plain git files (no LFS) so that local runs and the
image build need no download. The API finds them via `FACE_MODEL_DIR` (default `./third_party/agegender`, relative
to `backend/`; image: `/opt/face`).

| File | Source | Licence |
|---|---|---|
| `fairface-age-vit.int8.onnx` | [dima806/fairface_age_image_detection](https://huggingface.co/dima806/fairface_age_image_detection) rev `4e02ab8` (ViT-base fine-tuned on FairFace), exported + int8-quantised by `export_vit.py` | Apache-2.0 (model card; base model google/vit-base-patch16-224-in21k Apache-2.0, `LICENSE.vit-base`); training data FairFace (CC BY 4.0) |
| `fairface-gender-vit.int8.onnx` | [dima806/fairface_gender_image_detection](https://huggingface.co/dima806/fairface_gender_image_detection) rev `a8e129d`, same export | same |
| `face_detection_yunet_2023mar.onnx` | [OpenCV Zoo YuNet](https://github.com/opencv/opencv_zoo/tree/main/models/face_detection_yunet) | MIT (`LICENSE.yunet`) |
| `libonnxruntime.so` | [ONNX Runtime](https://github.com/microsoft/onnxruntime) 1.31.0, official release `onnxruntime-linux-x64-1.31.0.tgz` (`lib/libonnxruntime.so.1.31.0`) | MIT (`LICENSE.onnxruntime`, bundled components: `ThirdPartyNotices.onnxruntime.txt`) |

## Models

- **Age / gender** – input `pixel_values` `[n, 3, 224, 224]`: the displayed square photo, RGB, `(v/255 − 0.5) / 0.5`
  (ViTImageProcessor, bilinear). Output `probs`: softmax over `0-2, 3-9, 10-19, 20-29, 30-39, 40-49, 50-59, 60-69,
  70+` resp. `(female, male)`. ~87 MB each (int8 weights), ~0.1 s per photo for both on two CPU threads.
- **Face detection** – input `input` `[1, 3, 640, 640]` BGR 0..255 (image scaled to fit, padded black); outputs
  `cls/obj/bbox/kps_{8,16,32}` decoded like OpenCV's `FaceDetectorYN` (score = √(cls·obj) ≥ 0.6, NMS 0.3).
- Chosen by a local benchmark (2026-10-26, 205 profile photos with known gender, 27 with a known birth date) against
  Intel age-gender-recognition-retail-0013, InsightFace, FairFace ResNet34, DeepFace, Levi-Hassner and other ViTs:
  gender 98 % correct, age bracket midpoint ±9 years (int8 = fp32 within noise). The Go implementation reproduces the
  Python results (gender 98 %, face boxes within 1 % of OpenCV's).

## Checksums (sha256)

| File | sha256 |
|---|---|
| `fairface-age-vit.int8.onnx` | `6e83c1a1eb1a5d6f557b6b8b6d0832c2aecd8c5a3d656324b42597f31d7cabae` |
| `fairface-gender-vit.int8.onnx` | `a0e727b140d2bf75e948ad183dd8e36279a048db834abe77b94bd03467c594a7` |
| `face_detection_yunet_2023mar.onnx` | `8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4` |
| `onnxruntime-linux-x64-1.31.0.tgz` (download) | `cc5c72baf5ae5c8238a6841f0897227be2d02826b9cf98eaf02fdefaeeb03a57` |
| `libonnxruntime.so` (1.31.0) | `469849977cb60744ea160927e1a3a0643fd4c55c0aff743251c6d293402e334e` |

## Updating

`./update.sh` re-creates missing files: YuNet and ONNX Runtime are downloaded and verified; the ViT models are
exported from the pinned Hugging Face revisions in a temporary venv (torch/transformers/onnx/onnxruntime, see
`PIP_PKGS`). Quantisation is not byte-reproducible across library versions – after a re-export check the accuracy and
update the sums here and in `update.sh`. A model change changes the model id (`face.ModelID`), so the photo traits job
re-analyses all photos. The ONNX Runtime version must match the C API version of `github.com/yalue/onnxruntime_go`
in `go.mod` (v1.38.0 ↔ 1.31.0) – bump both together and update the sums here, in `update.sh` and in
`scripts/gen-sbom.py`.

Note: ONNX Runtime 1.29.x runs `popen("echo `blkid; hostname`")` while creating its environment and crashes in
shell-less images like distroless (fclose on NULL); 1.31.0 does not do that.
