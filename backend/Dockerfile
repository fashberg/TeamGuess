# cgo (glibc) build: the local age/gender model runs via ONNX Runtime (github.com/yalue/onnxruntime_go, dlopen)
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server
RUN mkdir -p /out/media

# cc = glibc + libstdc++ (needed by libonnxruntime.so); same Debian release as the build image
FROM gcr.io/distroless/cc-debian12:nonroot
# Vendored model + ONNX Runtime library (third_party/agegender/README.md), copied before the binary so this layer
# stays cached across code changes. Nothing is downloaded at build time.
COPY third_party/agegender/fairface-age-vit.int8.onnx third_party/agegender/fairface-gender-vit.int8.onnx \
     third_party/agegender/face_detection_yunet_2023mar.onnx third_party/agegender/libonnxruntime.so \
     third_party/agegender/LICENSE.vit-base third_party/agegender/LICENSE.yunet third_party/agegender/LICENSE.onnxruntime \
     third_party/agegender/ThirdPartyNotices.onnxruntime.txt /opt/face/
ENV FACE_MODEL_DIR=/opt/face
COPY --from=build /out/server /server
# Media directory owned by the "nonroot" user: a fresh docker volume mounted here inherits the ownership
# (Kubernetes uses fsGroup instead)
COPY --from=build --chown=65532:65532 /out/media /data/media
ENV STORAGE_DIR=/data/media
ENV HTTP_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/server"]
