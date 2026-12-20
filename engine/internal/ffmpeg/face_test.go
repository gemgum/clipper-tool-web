package ffmpeg

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func mixedPlan() *FacePlan {
	return &FacePlan{
		One: FaceBox{W: 180, H: 320}, Two: FaceBox{W: 160, H: 142},
		Segments: []FaceSegment{
			{Start: 0, End: 0.5, Kind: "one", XY: [][2]int{{10, 0}}},
			{Start: 0.5, End: 1, Kind: "two", XY: [][2]int{{0, 20}, {400, 30}}},
			{Start: 1, End: 1.5, Kind: "one", XY: [][2]int{{380, 0}}},
		},
	}
}

// Posisi crop berganti tepat di batas rentang, dan tampilan atas-bawah hanya
// menyala selama rentang "two".
func TestFaceChainSwitchesAtSegmentEdges(t *testing.T) {
	got := ReframeFilter(Layout{Mode: "auto", Faces: mixedPlan()}, 1080, 1920)
	for _, part := range []string{
		"crop=180:320:x='if(lt(t,0.500),10,380)'",
		"x='0':y='20',scale=1080:960", // panel atas = wajah kiri
		"x='400':y='30',scale=1080:960",
		"vstack",
		"enable='gte(t,0.500)*lt(t,1.000)'",
	} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q in %s", part, got)
		}
	}
	// Tanpa rencana (pratinjau satu frame) = potong tengah biasa.
	if got := ReframeFilter(Layout{Mode: "face", Zoom: 100}, 1080, 1920); got != ReframeFilter(Layout{Mode: "center", Zoom: 100}, 1080, 1920) {
		t.Errorf("face mode without plan should crop centre, got %s", got)
	}
}

// ffmpeg sungguhan: rencana campuran + subtitle-less render harus jadi 1080x1920.
func TestClipReframeWithFacePlan(t *testing.T) {
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not found")
		}
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=640x360:rate=25:duration=1.5",
		"-pix_fmt", "yuv420p", src).CombinedOutput(); err != nil {
		t.Fatalf("make source: %v %s", err, out)
	}
	c := New("ffmpeg", "ffprobe")
	out := filepath.Join(dir, "out.mp4")
	if err := c.ClipReframe(context.Background(), src, 0, 1.5, 1080, 1920, EncodeOpts{Preset: "ultrafast", Faces: mixedPlan()}, out); err != nil {
		t.Fatal(err)
	}
	w, h, err := c.Dimensions(context.Background(), out)
	if err != nil || w != 1080 || h != 1920 {
		t.Fatalf("got %dx%d %v, want 1080x1920", w, h, err)
	}
}
