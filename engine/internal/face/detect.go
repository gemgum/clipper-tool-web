package face

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"os/exec"
	"sort"
	"strings"

	"github.com/gemgum/clipper/engine/internal/ffmpeg"
)

// track = satu wajah yang diikuti antar-deteksi dalam satu shot.
type track struct {
	id          int
	cx, cy      float64
	act, peak   float64
	mouth, face []float64 // potongan ternormalkan terakhir (nil = belum ada)
	change      []float64
}

// detectFaces membaca frame klip dari ffmpeg, mendeteksi wajah tiap detEvery
// detik, dan mengukur gerak mulut, perubahan wajah, serta pergantian kamera.
//
// Seek & laju frame sama dengan render (-ss sebelum -i, fps tetap), jadi frame
// ke-i = detik i/fps klip: pergantian kamera jatuh tepat di frame-nya.
func detectFaces(ctx context.Context, d *detector, ff *ffmpeg.Client, video string, start, end float64) ([]Sample, int, int, error) {
	W, H, fps, err := ff.VideoInfo(ctx, video)
	if err != nil {
		return nil, 0, 0, err
	}
	if W == 0 || H == 0 {
		return nil, 0, 0, fmt.Errorf("cannot read video size: %s", video)
	}
	if fps < 1 || fps > 120 {
		fps = 25
	}
	w := even(min(workW, float64(W)))
	h := even(float64(H) * float64(w) / float64(W))
	cmd := exec.CommandContext(ctx, ff.FFmpeg, "-v", "error", "-ss", fmt.Sprintf("%.3f", start),
		"-i", ffmpeg.CLIPath(video), "-t", fmt.Sprintf("%.3f", end-start), "-an",
		"-vf", fmt.Sprintf("fps=%f,scale=%d:%d", fps, w, h), "-f", "rawvideo", "-pix_fmt", "bgr24", "pipe:1")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, 0, err
	}
	if err := cmd.Start(); err != nil {
		return nil, 0, 0, fmt.Errorf("face tracking: start ffmpeg: %w", err)
	}
	// Sisa aliran dibuang bila berhenti di tengah, supaya ffmpeg tidak macet.
	defer func() { io.Copy(io.Discard, pipe); cmd.Wait() }()

	r := bufio.NewReaderSize(pipe, 1<<20)
	frame := make([]byte, w*h*3)
	gray := make([]byte, w*h)
	blob := make([]float32, 3*((w+31)/32*32)*((h+31)/32*32))
	every := max(1, int(math.Round(detEvery*fps)))
	scale := float64(W) / float64(w)

	var samples []Sample
	var tracks []*track
	nextID, lastDet := 0, -every
	var prevHist []float64
	cutPending := false
	for i := 0; ; i++ {
		if _, err := io.ReadFull(r, frame); err != nil {
			break
		}
		t := float64(i) / fps
		toGray(frame, gray)
		hist := histogram(resize(gray, w, h, 160, 90))
		cut := prevHist != nil && correl(prevHist, hist) < cutCorr
		prevHist = hist
		if cut {
			tracks, cutPending = nil, true
		}
		// Deteksi dipaksa di frame pertama sesudah pergantian kamera.
		if !cut && i-lastDet < every {
			continue
		}
		lastDet = i
		found, err := d.detect(frame, w, h, blob, 0.7)
		if err != nil {
			return nil, 0, 0, err
		}
		var keep []box
		for _, b := range found {
			if b.w >= minFace*float64(w) {
				keep = append(keep, b)
			}
		}
		if len(keep) > 0 {
			big := 0.0
			for _, b := range keep {
				big = max(big, b.h)
			}
			var k2 []box
			for _, b := range keep {
				if b.h >= sideFace*big {
					k2 = append(k2, b)
				}
			}
			keep = k2
		}
		sort.SliceStable(keep, func(a, b int) bool { return keep[a].h > keep[b].h })
		var faces []Face
		used := map[int]bool{}
		for _, b := range keep {
			cx, cy := b.x+b.w/2, b.y+b.h/2
			var tr *track
			bestD := 0.0
			for _, c := range tracks {
				dd := math.Abs(c.cx-cx) + math.Abs(c.cy-cy)
				if !used[c.id] && dd < 0.6*b.w && (tr == nil || dd < bestD) {
					tr, bestD = c, dd
				}
			}
			if tr == nil {
				tr = &track{id: nextID}
				nextID++
				tracks = append(tracks, tr)
			}
			used[tr.id] = true
			mouth := mouthPatch(gray, w, h, b)
			if mouth != nil && tr.mouth != nil {
				tr.act = 0.7*tr.act + 0.3*meanAbsDiff(mouth, tr.mouth)
			}
			fp := facePatch(gray, w, h, b)
			if fp != nil && tr.face != nil {
				tr.change = append(tr.change, meanAbsDiff(fp, tr.face))
			}
			tr.cx, tr.cy, tr.mouth, tr.face = cx, cy, mouth, fp
			tr.peak = max(tr.peak, tr.act)
			f := Face{ID: tr.id, CX: cx * scale, CY: cy * scale, FW: b.w * scale, FH: b.h * scale,
				Act: tr.act, Peak: tr.peak, N: len(tr.change)}
			if len(tr.change) > 0 {
				f.Change = median(tr.change)
			}
			faces = append(faces, f)
		}
		samples = append(samples, Sample{T: round3(t), Cut: cutPending, Faces: faces})
		cutPending = false
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, err
	}
	if len(samples) == 0 {
		msg := strings.TrimSpace(stderr.String())
		return nil, 0, 0, fmt.Errorf("face tracking: ffmpeg could not read frames from %s: %s", video, msg)
	}
	return samples, W, H, nil
}

// toGray = cv2.COLOR_BGR2GRAY (bobot BT.601 bertitik tetap, 14 bit).
func toGray(bgr, gray []byte) {
	for i := range gray {
		b, g, r := int(bgr[i*3]), int(bgr[i*3+1]), int(bgr[i*3+2])
		gray[i] = byte((b*1868 + g*9617 + r*4899 + 1<<13) >> 14)
	}
}

// resize = bilinear dengan pemetaan pusat-piksel seperti cv2.INTER_LINEAR.
func resize(src []byte, sw, sh, dw, dh int) []byte {
	return resizeRect(src, sw, 0, 0, sw, sh, dw, dh)
}

// resizeRect mengubah ukuran potongan [x0,x0+cw)×[y0,y0+ch) dari gambar
// selebar stride piksel.
func resizeRect(src []byte, stride, x0, y0, cw, ch, dw, dh int) []byte {
	out := make([]byte, dw*dh)
	fx, fy := float64(cw)/float64(dw), float64(ch)/float64(dh)
	for y := 0; y < dh; y++ {
		sy := max(0, (float64(y)+0.5)*fy-0.5)
		iy := min(int(sy), ch-1)
		iy1 := min(iy+1, ch-1)
		wy := sy - float64(iy)
		for x := 0; x < dw; x++ {
			sx := max(0, (float64(x)+0.5)*fx-0.5)
			ix := min(int(sx), cw-1)
			ix1 := min(ix+1, cw-1)
			wx := sx - float64(ix)
			p := func(xx, yy int) float64 { return float64(src[(y0+yy)*stride+x0+xx]) }
			v := (p(ix, iy)*(1-wx)+p(ix1, iy)*wx)*(1-wy) + (p(ix, iy1)*(1-wx)+p(ix1, iy1)*wx)*wy
			out[y*dw+x] = byte(math.Round(v))
		}
	}
	return out
}

// histogram = 32 kotak abu-abu 0..255 (cv2.calcHist [32], [0,256]).
func histogram(px []byte) []float64 {
	h := make([]float64, 32)
	for _, v := range px {
		h[v>>3]++
	}
	return h
}

// correl = korelasi Pearson dua histogram (cv2.HISTCMP_CORREL); tak peka skala,
// jadi normalisasi histogram tidak mengubahnya.
func correl(a, b []float64) float64 {
	var ma, mb float64
	for i := range a {
		ma += a[i]
		mb += b[i]
	}
	ma /= float64(len(a))
	mb /= float64(len(b))
	var sab, saa, sbb float64
	for i := range a {
		da, db := a[i]-ma, b[i]-mb
		sab += da * db
		saa += da * da
		sbb += db * db
	}
	if saa*sbb == 0 {
		return 1
	}
	return sab / math.Sqrt(saa*sbb)
}

// crop memotong gray[y0:y1, x0:x1] mengikuti aturan irisan numpy (ujung
// dijepit ke tepi gambar, awal sudah >= 0), lalu diubah ukurannya ke dw×dh dan
// dinormalkan. nil = potongan kosong.
func crop(gray []byte, w, h, x0, y0, x1, y1, dw, dh int) []float64 {
	x1, y1 = min(x1, w), min(y1, h)
	if x1 <= x0 || y1 <= y0 {
		return nil
	}
	px := resizeRect(gray, w, x0, y0, x1-x0, y1-y0, dw, dh)
	out := make([]float64, len(px))
	var mean float64
	for i, v := range px {
		out[i] = float64(v)
		mean += out[i]
	}
	mean /= float64(len(out))
	var sd float64
	for _, v := range out {
		sd += (v - mean) * (v - mean)
	}
	sd = math.Sqrt(sd/float64(len(out))) + 8
	for i := range out {
		out[i] = (out[i] - mean) / sd
	}
	return out
}

// facePatch = seluruh wajah, dinormalkan. Wajah orang selalu berubah sedikit
// (kedip, ekspresi, kepala bergeser); wajah di poster/foto tidak, selain derau
// kompresi.
func facePatch(gray []byte, w, h int, b box) []float64 {
	x, y, bw, bh := int(b.x), int(b.y), int(b.w), int(b.h)
	return crop(gray, w, h, max(0, x), max(0, y), x+bw, y+bh, 32, 32)
}

// mouthPatch = potongan mulut yang dinormalkan, diambil RELATIF terhadap titik
// sudut mulut, jadi kepala yang bergeser tidak terbaca sebagai mulut bergerak.
func mouthPatch(gray []byte, w, h int, b box) []float64 {
	rx, ry, lx, ly := b.kps[6], b.kps[7], b.kps[8], b.kps[9]
	mx, my := (rx+lx)/2, (ry+ly)/2
	half := max(4, math.Abs(lx-rx)*0.8, b.w*0.25)
	x0, x1 := int(max(0, mx-half)), int(mx+half)
	y0, y1 := int(max(0, my-b.h*0.15)), int(my+b.h*0.2)
	return crop(gray, w, h, x0, y0, x1, y1, 24, 16)
}

func meanAbsDiff(a, b []float64) float64 {
	var s float64
	for i := range a {
		s += math.Abs(a[i] - b[i])
	}
	return s / float64(len(a))
}
