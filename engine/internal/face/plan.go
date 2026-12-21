package face

import (
	"math"
	"sort"

	"github.com/gemgum/clipper/engine/internal/ffmpeg"
)

// Kenop kalibrasi. Angka ini hasil tebakan awal pada satu podcast 720p; ubah di
// sini bila hasil di video lain terasa terlalu cepat/lambat pindah.
const (
	detEvery = 0.2  // detik antar-deteksi wajah
	hold     = 1.5  // pembicara ditahan minimal sekian detik sebelum boleh pindah
	switchBy = 1.3  // penantang harus 30% lebih aktif mulutnya dari pembicara sekarang ...
	speakMin = 0.3  // ... dan benar-benar bicara (diam/poster: act 0,05-0,25, bicara: 0,4-0,7)
	static   = 0.07 // median perubahan wajah di bawah ini = poster/foto (orang diam: >= 0,087,
	//                   poster: 0,05-0,07; diukur di podcast Wawancanda 720p)
	autoWindow = 4.0   // mode auto: atas-bawah selama sekian detik setelah pembicara berganti
	minSeg     = 1.0   // rentang lebih pendek dilebur ke rentang sebelumnya (kecuali pergantian kamera)
	cutCorr    = 0.6   // korelasi histogram antar-frame di bawah ini = pergantian kamera
	workW      = 960   // lebar frame kerja
	minFace    = 0.025 // wajah lebih sempit dari 2,5% lebar frame diabaikan
	sideFace   = 0.4   // wajah lebih kecil dari 40% wajah terbesar = orang di latar, diabaikan
	panelFace  = 3.5   // tinggi panel atas/bawah = sekian kali tinggi wajah ...
	panelMin   = 0.45  // ... tapi minimal sekian bagian tinggi video (supaya tidak terlalu pecah)
	faceAt     = 0.42  // posisi tegak wajah di dalam panel (0 = tepi atas)

	// Auto zoom (Request.Zoom). Satu tingkat zoom per klip — crop ffmpeg tidak
	// bisa berganti ukuran — dari tinggi wajah pembicara, lalu punch-in.
	oneFace    = 0.22 // tinggi wajah yang diincar, bagian dari tinggi bingkai (kepala + bahu)
	minCropH   = 540  // potongan sumber tidak lebih pendek dari ini (720p → zoom maks 1,33×)
	maxZoom    = 1.8  // batas zoom untuk sumber besar
	oneFaceAt  = 0.40 // posisi tegak wajah di bingkai yang di-zoom (0 = tepi atas)
	punchZoom  = 0.15 // punch-in: +15% di atas zoom dasar
	punchEvery = 4.0  // detik per blok: blok berselang-seling dekat / normal
	punchMin   = 1.0  // blok punch lebih pendek dari ini dilewati
	// transisi masuk/keluar punch = ffmpeg.punchEase (di batas shot: langsung)
)

// Face = satu wajah di satu sampel, dalam piksel SUMBER.
//
// Act = gerak mulut sekarang (dihaluskan), Peak = Act tertinggi wajah itu
// sejauh ini di shot yang sama, Change = median perubahan seluruh wajah
// (N kali diukur; tak berarti bila N = 0).
type Face struct {
	ID                int
	CX, CY, FW, FH    float64
	Act, Peak, Change float64
	N                 int
}

// Sample = hasil deteksi satu frame; Cut = frame pertama sesudah pergantian kamera.
type Sample struct {
	T     float64
	Cut   bool
	Faces []Face
}

// key = keadaan satu sampel: none | one (A) | two (A kiri, B kanan).
type key struct {
	kind string
	a, b int
}

func (k key) ids() []int {
	switch k.kind {
	case "one":
		return []int{k.a}
	case "two":
		return []int{k.a, k.b}
	}
	return nil
}

func even(n float64) int { return max(2, int(n)/2*2) }

func clamp(v, lo, hi float64) float64 { return max(lo, min(hi, v)) }

// median = elemen tengah (atas) setelah diurutkan, sama dengan faces.py lama.
func median(xs []float64) float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	return s[len(s)/2]
}

// maxBy = elemen pertama yang nilainya terbesar (seri: yang paling awal menang).
func maxBy(fs []Face, v func(Face) float64) Face {
	best := fs[0]
	for _, f := range fs[1:] {
		if v(f) > v(best) {
			best = f
		}
	}
	return best
}

// states memberi satu keadaan per sampel.
//
// Pasangan atas-bawah = pembicara + wajah lain yang paling "hidup" (pernah
// bicara, wajahnya berubah), BUKAN dua wajah terbesar: wajah di poster/layar
// dan orang ketiga yang diam tidak ikut terpilih.
func states(samples []Sample, mode string) []key {
	// Ukuran "hidup" dipakai dari pengukuran TERAKHIR tiap wajah (median seluruh
	// umurnya), berlaku mundur ke awal shot: poster tidak sempat terpilih di
	// detik pertama, dan pasangan atas-bawah tidak berganti-ganti.
	final := map[int]Face{}
	for _, s := range samples {
		for _, f := range s.Faces {
			final[f.ID] = f
		}
	}
	live := func(f Face) bool { g := final[f.ID]; return g.N < 5 || g.Change >= static }
	alive := func(f Face) float64 { g := final[f.ID]; return g.Peak + g.Change }
	act := func(f Face) float64 { return f.Act }

	out := make([]key, 0, len(samples))
	prev := key{kind: "none"}
	speaker, since, warm, lastSwitch := -1, -1e9, -1e9, -1e9
	for _, s := range samples {
		t := s.T
		if s.Cut {
			prev, speaker, since, warm, lastSwitch = key{kind: "none"}, -1, -1e9, -1e9, -1e9
		}
		// Wajah yang tidak pernah berubah (poster, foto, layar diam) bukan orang.
		// Butuh 5 pengukuran (1 detik) sebelum diputuskan.
		var faces []Face
		for _, f := range s.Faces {
			if live(f) {
				faces = append(faces, f)
			}
		}
		if len(faces) == 0 {
			// Wajah sesaat hilang (menoleh, tertutup tangan): tetap di keadaan
			// terakhir dalam satu shot yang sama.
			out = append(out, prev)
			continue
		}
		find := func(id int) (Face, bool) {
			for _, f := range faces {
				if f.ID == id {
					return f, true
				}
			}
			return Face{}, false
		}
		without := func(id int) []Face {
			var o []Face
			for _, f := range faces {
				if f.ID != id {
					o = append(o, f)
				}
			}
			return o
		}
		if _, ok := find(speaker); !ok {
			// Pilihan pertama belum berdasar gerak mulut: selama hold detik
			// pertama boleh langsung dikoreksi, dan koreksi itu bukan "pergantian".
			speaker, since, warm = maxBy(faces, act).ID, t, t+hold
		}
		others := without(speaker)
		if len(others) > 0 {
			ch := maxBy(others, act)
			me, _ := find(speaker)
			if ch.Act >= speakMin && ch.Act > me.Act*switchBy && (t < warm || t-since >= hold) {
				if t >= warm {
					lastSwitch = t
				}
				speaker, since = ch.ID, t
				others = without(speaker)
			}
		}
		if len(others) == 0 {
			prev = key{kind: "one", a: speaker}
			out = append(out, prev)
			continue
		}
		me, _ := find(speaker)
		partner := maxBy(others, alive)
		l, r := me, partner
		if r.CX < l.CX {
			l, r = r, l
		}
		if mode == "split" || (mode == "auto" && t-lastSwitch < autoWindow) {
			prev = key{kind: "two", a: l.ID, b: r.ID}
		} else {
			prev = key{kind: "one", a: speaker}
		}
		out = append(out, prev)
	}
	return out
}

type span struct {
	key        key
	start, end float64
	cut        bool
	idx        []int
}

// segments menggabung sampel berurutan berkeadaan sama jadi rentang dan
// meleburkan yang pendek.
func segments(samples []Sample, keys []key, dur float64) []*span {
	var segs []*span
	for i, s := range samples {
		k := keys[i]
		if len(segs) > 0 && segs[len(segs)-1].key == k && !s.Cut {
			segs[len(segs)-1].idx = append(segs[len(segs)-1].idx, i)
			continue
		}
		start := s.T
		if len(segs) == 0 {
			start = 0
		}
		segs = append(segs, &span{key: k, start: start, cut: s.Cut, idx: []int{i}})
	}
	for i := 0; i+1 < len(segs); i++ {
		segs[i].end = segs[i+1].start
	}
	if len(segs) > 0 {
		segs[len(segs)-1].end = dur
	}
	var merged []*span
	for _, g := range segs {
		short := g.end-g.start < minSeg
		if n := len(merged); n > 0 && ((short && !g.cut) || (merged[n-1].key == g.key && !g.cut)) {
			merged[n-1].end = g.end
			// Sampelnya ikut dipakai hanya bila wajahnya sama.
			if merged[n-1].key == g.key {
				merged[n-1].idx = append(merged[n-1].idx, g.idx...)
			}
			continue
		}
		merged = append(merged, g)
	}
	// Rentang pendek di AWAL shot (awal klip / sesudah pergantian kamera) dilebur
	// ke rentang sesudahnya: keputusannya dibuat sebelum ada data gerak mulut.
	var out []*span
	for i, g := range merged {
		if i+1 < len(merged) && g.end-g.start < minSeg && !merged[i+1].cut {
			merged[i+1].start, merged[i+1].cut = g.start, g.cut
			continue
		}
		out = append(out, g)
	}
	return out
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

// plan menyusun rencana potong dalam piksel SUMBER. aspect = lebar/tinggi
// bingkai keluaran.
func plan(samples []Sample, mode string, W, H int, aspect, dur float64, zoom bool) *ffmpeg.FacePlan {
	segs := segments(samples, states(samples, mode), dur)
	fw, fh := float64(W), float64(H)
	facesOf := func(g *span, id int) []Face {
		var o []Face
		for _, i := range g.idx {
			for _, f := range samples[i].Faces {
				if f.ID == id {
					o = append(o, f)
				}
			}
		}
		return o
	}
	centre := func(fs []Face) (float64, float64) {
		var xs, ys []float64
		for _, f := range fs {
			xs, ys = append(xs, f.CX), append(ys, f.CY)
		}
		return median(xs), median(ys)
	}

	// Satu kotak: setinggi video (paling tajam), lebar mengikuti rasio bingkai.
	w1 := even(min(fw, fh*aspect))
	h1 := even(float64(w1) / aspect)
	// Dua kotak: rasio panel = setengah bingkai. Ukurannya SATU untuk seluruh klip
	// (crop ffmpeg tidak bisa berganti ukuran di tengah jalan).
	pa := aspect * 2
	var fhs []float64
	for _, g := range segs {
		if g.key.kind == "two" {
			for _, id := range g.key.ids() {
				for _, f := range facesOf(g, id) {
					fhs = append(fhs, f.FH)
				}
			}
		}
	}
	hp := fh * panelMin
	if len(fhs) > 0 {
		hp = clamp(median(fhs)*panelFace, fh*panelMin, fh)
	}
	hp = min(hp, fw/2/pa)
	w2, h2 := even(hp*pa), even(hp)

	// Auto zoom: kotak satu wajah dikecilkan (= diperbesar di layar) sampai
	// wajah setinggi oneFace bingkai, dijepit supaya sumbernya tidak pecah.
	z := 1.0
	if zoom {
		var one []float64
		for _, g := range segs {
			if g.key.kind == "one" {
				for _, f := range facesOf(g, g.key.a) {
					one = append(one, f.FH)
				}
			}
		}
		if len(one) > 0 {
			z = clamp(oneFace*float64(h1)/median(one), 1, clamp(float64(h1)/minCropH, 1, maxZoom))
		}
	}
	w1z, h1z := w1, h1
	if z > 1 {
		w1z, h1z = even(float64(w1)/z), even(float64(h1)/z)
	}
	p := &ffmpeg.FacePlan{One: ffmpeg.FaceBox{W: w1z, H: h1z}, Two: ffmpeg.FaceBox{W: w2, H: h2}}
	if z > 1 {
		p.Zoom = math.Round(z*100) / 100
	}
	for _, g := range segs {
		s := ffmpeg.FaceSegment{Start: round3(g.start), End: round3(g.end), Kind: "one"}
		if g.key.kind == "two" {
			s.Kind = "two"
			for _, id := range g.key.ids() {
				cx, cy := centre(facesOf(g, id))
				s.XY = append(s.XY, [2]int{
					int(clamp(cx-float64(w2)/2, 0, fw-float64(w2))),
					int(clamp(cy-float64(h2)*faceAt, 0, fh-float64(h2))),
				})
			}
		} else {
			cx, cy := fw/2, fh/2
			if g.key.kind == "one" {
				if fs := facesOf(g, g.key.a); len(fs) > 0 {
					cx, cy = centre(fs)
				}
			}
			x, y := int(clamp(cx-float64(w1)/2, 0, fw-float64(w1))), int(clamp(cy-float64(h1)/2, 0, fh-float64(h1)))
			if z > 1 {
				x = int(clamp(cx-float64(w1z)/2, 0, fw-float64(w1z)))
				y = int(clamp(cy-float64(h1z)*oneFaceAt, 0, fh-float64(h1z)))
			}
			s.XY = [][2]int{{x, y}}
			// Titik wajah di dalam kotak: pusat punch-in.
			s.Focus = []float64{round3((cx - float64(x)) / float64(w1z)), round3((cy - float64(y)) / float64(h1z))}
		}
		p.Segments = append(p.Segments, s)
	}
	if zoom {
		p.Punch, p.PunchZoom = punches(p.Segments), punchZoom
	}
	return p
}

// punches menjadwalkan punch-in di rentang satu wajah: blok punchEvery detik
// berselang-seling normal / dekat, dan pola itu berganti tiap giliran bicara
// (rentang ke-n mulai dekat bila n ganjil) — potongan "jump zoom" yang lazim
// di klip pendek. Atas-bawah tidak ikut: panelnya sudah dipotong rapat.
func punches(segs []ffmpeg.FaceSegment) []ffmpeg.FacePunch {
	var out []ffmpeg.FacePunch
	n := 0
	for _, s := range segs {
		if s.Kind != "one" || len(s.Focus) == 0 {
			continue
		}
		for b, a := 0, s.Start; a < s.End; b, a = b+1, a+punchEvery {
			e := min(a+punchEvery, s.End)
			if (b+n)%2 == 1 && e-a >= punchMin {
				out = append(out, ffmpeg.FacePunch{Start: round3(a), End: round3(e), EaseIn: a > s.Start, EaseOut: e < s.End})
			}
		}
		n++
	}
	return out
}
