package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/teamguess/backend/internal/face"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// faceAdapter wires the local models (internal/face) into the game engine: age/gender (Gesichts-Match) and face
// detection (automatic crop).
type faceAdapter struct{ a face.Analyzer }

func (f faceAdapter) ModelID() string { return f.a.ModelID() }

func (f faceAdapter) AnalyzeFace(ctx context.Context, img []byte) (store.PhotoTraits, error) {
	r, err := f.a.Analyze(ctx, img)
	if errors.Is(err, face.ErrUnavailable) {
		return store.PhotoTraits{}, errors.Join(game.ErrFaceUnavailable, err)
	}
	if err != nil {
		return store.PhotoTraits{}, err
	}
	return store.PhotoTraits{AgeBracket: r.AgeBracket, Gender: r.Gender, GenderConf: r.GenderConf}, nil
}

func (f faceAdapter) DetectFaces(ctx context.Context, img []byte) ([]storage.FaceBox, error) {
	fs, err := f.a.Detect(ctx, img)
	if errors.Is(err, face.ErrUnavailable) {
		return nil, errors.Join(game.ErrFaceUnavailable, err)
	}
	if err != nil {
		return nil, err
	}
	out := make([]storage.FaceBox, len(fs))
	for i, x := range fs {
		// centre between the eyes (landmarks 0 and 1)
		out[i] = storage.FaceBox{X: x.X, Y: x.Y, W: x.W, H: x.H,
			EyeX: (x.Landmarks[0][0] + x.Landmarks[1][0]) / 2, EyeY: (x.Landmarks[0][1] + x.Landmarks[1][1]) / 2}
	}
	return out, nil
}

// loadFace returns the analyzer, or nil when model/runtime are missing (Gesichts-Match effectively off).
func loadFace(dir string) game.FaceAnalyzer {
	a, err := face.Load(dir)
	if err != nil {
		if errors.Is(err, face.ErrUnavailable) {
			slog.Info("face match unavailable (local model not installed)", "dir", dir, "reason", err)
		} else {
			slog.Warn("face match unavailable", "dir", dir, "err", err)
		}
		return nil
	}
	slog.Info("face match model found (loaded lazily on first use)", "model", a.ModelID())
	return faceAdapter{a}
}
