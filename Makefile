MODELS_URL := https://media.githubusercontent.com/media/opencv/opencv_zoo/main/models

# /tmp is memory on Fedora and too small for linking GTK and OpenCV.
export GOTMPDIR ?= $(HOME)/.cache/faceunlock-build
export TMPDIR := $(GOTMPDIR)

.PHONY: all models test clean

all: models
	mkdir -p $(GOTMPDIR)
	CGO_ENABLED=0 go build -trimpath -o bin/faceunlock ./cmd/faceunlock
	go build -trimpath -o bin/faceunlockd ./cmd/faceunlockd
	go build -trimpath -o bin/faceunlock-settings ./cmd/faceunlock-settings

models: models/face_detection_yunet_2023mar.onnx models/face_recognition_sface_2021dec.onnx
	sha256sum -c models.sha256

models/face_detection_yunet_2023mar.onnx:
	mkdir -p models
	curl -sfL -o $@ $(MODELS_URL)/face_detection_yunet/$(notdir $@)

models/face_recognition_sface_2021dec.onnx:
	mkdir -p models
	curl -sfL -o $@ $(MODELS_URL)/face_recognition_sface/$(notdir $@)

test:
	go test ./internal/...

clean:
	rm -rf bin
