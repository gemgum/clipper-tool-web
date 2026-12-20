package face

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/gemgum/clipper/engine/internal/ffmpeg"
)

// Uji manual: render ketiga mode wajah dari satu video sungguhan, untuk dilihat
// mata (dan untuk menyetel kenop di faces.py):
//
//	CLIPPER_FACE_VIDEO=/path/video.mp4 CLIPPER_FACE_START=370 CLIPPER_FACE_OUT=/tmp/faces \
//	  go test ./internal/face -run TestRenderModesManual -v
func TestRenderModesManual(t *testing.T) {
	video := os.Getenv("CLIPPER_FACE_VIDEO")
	if video == "" {
		t.Skip("set CLIPPER_FACE_VIDEO untuk menjalankan uji ini")
	}
	start, _ := strconv.ParseFloat(os.Getenv("CLIPPER_FACE_START"), 64)
	out := os.Getenv("CLIPPER_FACE_OUT")
	if out == "" {
		out = t.TempDir()
	}
	models, _ := filepath.Abs("../../../models")
	tools, _ := filepath.Abs("../../../bin")
	ff := ffmpeg.New("ffmpeg", "ffprobe")
	for _, mode := range []string{"face", "split", "auto"} {
		plan, err := Plan(context.Background(), Request{FF: ff, ToolsDir: tools, ModelsDir: models, Input: video,
			Start: start, End: start + 60, Mode: mode, W: 1080, H: 1920})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range plan.Segments {
			t.Logf("%s %6.2f-%6.2f %s %v", mode, s.Start, s.End, s.Kind, s.XY)
		}
		dst := filepath.Join(out, mode+".mp4")
		if err := ff.ClipReframe(context.Background(), video, start, start+60, 1080, 1920,
			ffmpeg.EncodeOpts{Preset: "veryfast", Faces: plan}, dst); err != nil {
			t.Fatal(err)
		}
		t.Log(dst)
	}
}
