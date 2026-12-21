// Package face melacak wajah di satu klip dan menghasilkan rencana potong
// (ffmpeg.FacePlan) untuk mode reframe face/split/auto.
//
// Deteksi wajah = model YuNet (OpenCV Zoo) yang dijalankan ONNX Runtime
// (paket onnx, purego) — tanpa Python dan tanpa cgo. Komponennya (pustaka +
// model) dipasang resep "face" di internal/setup.
package face

import (
	"context"
	"path/filepath"

	"github.com/gemgum/clipper/engine/internal/ffmpeg"
	"github.com/gemgum/clipper/engine/internal/onnx"
)

// ModelFile = model YuNet di ModelsDir. Sumber:
// huggingface.co/opencv/face_detection_yunet (= opencv_zoo),
// sha256 8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4.
const ModelFile = "face_detection_yunet_2023mar.onnx"

// Request = satu klip yang dilacak. Mode = face | split | auto (config.Reframe).
type Request struct {
	FF                  *ffmpeg.Client
	ToolsDir, ModelsDir string
	Input               string
	Start, End          float64
	Mode                string
	W, H                int  // ukuran bingkai keluaran
	Zoom                bool // auto zoom: potongan rapat ke wajah + punch-in (mode face/auto)
}

// Plan melacak wajah lalu menyusun rencana potong. Gagal = job berhenti dengan
// sebabnya (notes/12): mode wajah yang diminta tidak diam-diam diganti potong
// tengah.
func Plan(ctx context.Context, r Request) (*ffmpeg.FacePlan, error) {
	d, err := loadDetector(onnx.LibPath(r.ToolsDir), filepath.Join(r.ModelsDir, ModelFile))
	if err != nil {
		return nil, err
	}
	samples, W, H, err := detectFaces(ctx, d, r.FF, r.Input, r.Start, r.End)
	if err != nil {
		return nil, err
	}
	return plan(samples, r.Mode, W, H, float64(r.W)/float64(r.H), r.End-r.Start, r.Zoom), nil
}
