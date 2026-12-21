package face

import (
	"math"
	"testing"

	"github.com/gemgum/clipper/engine/internal/ffmpeg"
)

func tf(id int, cx, act float64) Face {
	return Face{ID: id, CX: cx, CY: 300, FW: 100, FH: 100, Act: act, Peak: act, Change: 0.2, N: 10}
}

// Dua orang: kiri bicara 0-5 dtk, lalu kanan bicara 5-12 dtk.
func twoSpeakers() []Sample {
	var sm []Sample
	for k := 0; k < 60; k++ {
		a, b := 1.0, 0.1
		if k >= 25 {
			a, b = 0.1, 1.0
		}
		sm = append(sm, Sample{T: float64(k) * 0.2, Faces: []Face{tf(0, 300, a), tf(1, 1000, b)}})
	}
	return sm
}

func TestPlanFollowsSpeaker(t *testing.T) {
	p := plan(twoSpeakers(), "face", 1280, 720, 9.0/16, 12, false)
	s := p.Segments
	if len(s) != 2 || s[0].Kind != "one" || s[1].Kind != "one" {
		t.Fatalf("segments %+v", s)
	}
	if !(s[0].XY[0][0] < 400 && 400 < s[1].XY[0][0]) { // kiri dulu, lalu kanan
		t.Fatalf("order %+v", s)
	}
	if math.Abs(s[1].Start-5) >= 0.21 {
		t.Fatalf("switch at %v", s[1].Start)
	}
	if p.One.W != 404 || p.One.H != 718 {
		t.Fatalf("one box %+v", p.One)
	}
}

func TestPlanSplitAndAuto(t *testing.T) {
	p := plan(twoSpeakers(), "split", 1280, 720, 9.0/16, 12, false)
	if len(p.Segments) != 1 || p.Segments[0].Kind != "two" {
		t.Fatalf("split %+v", p.Segments)
	}
	if top, bottom := p.Segments[0].XY[0], p.Segments[0].XY[1]; top[0] >= bottom[0] {
		t.Fatalf("left must be on top: %v %v", top, bottom)
	}
	if p.Two.W*2 > 1280+2 {
		t.Fatalf("two box %+v", p.Two)
	}
	// auto: ikut kiri, atas-bawah sesudah pergantian, lalu ikut kanan.
	p = plan(twoSpeakers(), "auto", 1280, 720, 9.0/16, 12, false)
	var got []string
	for _, s := range p.Segments {
		got = append(got, s.Kind)
	}
	if len(got) != 3 || got[0] != "one" || got[1] != "two" || got[2] != "one" {
		t.Fatalf("auto %v", got)
	}
}

// Pergantian kamera memaksa batas walau rentangnya pendek.
func TestPlanCutForcesBoundary(t *testing.T) {
	sm := []Sample{
		{T: 0, Faces: []Face{tf(0, 300, 0)}},
		{T: 0.4, Cut: true, Faces: []Face{tf(5, 1000, 0)}},
		{T: 0.6, Faces: []Face{tf(5, 1000, 0)}},
	}
	p := plan(sm, "face", 1280, 720, 9.0/16, 0.8, false)
	if len(p.Segments) != 2 || p.Segments[0].Start != 0 || p.Segments[1].Start != 0.4 {
		t.Fatalf("%+v", p.Segments)
	}
}

// Tiga wajah: poster besar yang tak pernah bicara (id 9) + dua orang. Pasangan
// atas-bawah = dua orang yang bicara, bukan poster walau wajahnya terbesar.
func TestPlanIgnoresPoster(t *testing.T) {
	var sm []Sample
	for k := 0; k < 60; k++ {
		a, b, pb := 1.0, 0.1, 0.1
		if k >= 25 {
			a, b, pb = 0.1, 1.0, 1.0
		}
		poster := Face{ID: 9, CX: 640, CY: 300, FW: 190, FH: 190, Act: 0.25, Peak: 0.25, Change: 0.05, N: 10}
		l := tf(0, 300, a)
		l.Peak = 1
		r := tf(1, 1000, b)
		r.Peak = pb
		sm = append(sm, Sample{T: float64(k) * 0.2, Faces: []Face{poster, l, r}})
	}
	for _, mode := range []string{"split", "auto", "face"} {
		for _, s := range plan(sm, mode, 1280, 720, 9.0/16, 12, false).Segments {
			for _, xy := range s.XY {
				if 640-300 < xy[0] && xy[0] < 640+50 { // kotak tidak berpusat di poster
					t.Fatalf("%s: box on the poster %+v", mode, s)
				}
			}
		}
	}
}

// Auto zoom: satu tingkat zoom per klip dari tinggi wajah, dijepit supaya
// potongan sumber 720p tidak lebih pendek dari minCropH; wajah di oneFaceAt;
// punch-in berselang-seling dan polanya berganti tiap giliran bicara.
func TestPlanAutoZoom(t *testing.T) {
	off := plan(twoSpeakers(), "face", 1280, 720, 9.0/16, 12, false)
	p := plan(twoSpeakers(), "face", 1280, 720, 9.0/16, 12, true)
	if off.Zoom != 0 || len(off.Punch) != 0 {
		t.Fatalf("zoom off must not zoom: %+v", off)
	}
	// wajah 100 px di 718 px = 14% < 22% → ingin 1,58×, dijepit 718/540 = 1,33×
	if p.Zoom < 1.32 || p.Zoom > 1.34 || p.One.H < 536 || p.One.H > 540 || p.One.W >= off.One.W {
		t.Fatalf("zoom %.2f box %+v", p.Zoom, p.One)
	}
	s := p.Segments[0]
	if fy := s.Focus[1]; fy < oneFaceAt-0.01 || fy > oneFaceAt+0.01 {
		t.Fatalf("face not at %.2f of the box: %+v", oneFaceAt, s)
	}
	// rentang 0-5 (ke-0): [4,5) dekat; rentang 5-12 (ke-1): [5,9) dekat, mulai di batas shot.
	want := []ffmpeg.FacePunch{{Start: 4, End: 5, EaseIn: true}, {Start: 5, End: 9, EaseOut: true}}
	if len(p.Punch) != len(want) || p.PunchZoom != punchZoom {
		t.Fatalf("punch %+v", p.Punch)
	}
	for i := range want {
		if p.Punch[i] != want[i] {
			t.Fatalf("punch %d = %+v, want %+v", i, p.Punch[i], want[i])
		}
	}
	// Split tidak ikut di-zoom.
	if sp := plan(twoSpeakers(), "split", 1280, 720, 9.0/16, 12, true); len(sp.Punch) != 0 || sp.Zoom != 0 {
		t.Fatalf("split zoomed: %+v", sp)
	}
}
