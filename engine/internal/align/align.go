// Package align = forced alignment: memasangkan kata-kata subtitle yang SUDAH
// diketahui (whisper + koreksi LLM) ke audionya, supaya sorot karaoke dan
// kemunculan subtitle jatuh tepat saat kata itu terdengar.
//
// Timestamp token bawaan whisper kasar: diukur pada podcast Wawancanda,
// rata-rata 0,17 dtk terlalu cepat dan 47 dari 150 kata meleset > 0,3 dtk
// (21 Desember 2026). Caranya sama dengan WhisperX: model CTC wav2vec2 memberi
// peluang tiap huruf per 20 ms, lalu Viterbi mencari jalur terbaik untuk TEKS
// YANG SUDAH ADA. Model ini buruk untuk menulis sendiri (±80% kata salah di
// podcast yang sama) — karena itu ia hanya menyelaraskan, bukan mentranskripsi.
//
// Model: indonesian-nlp/wav2vec2-large-xlsr-indonesian (Apache-2.0), versi
// ONNX int8. MMS forced aligner yang lebih terkenal TIDAK dipakai: lisensinya
// CC-BY-NC (non-komersial). Dijalankan lewat paket onnx (purego, tanpa cgo).
package align

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync"
	"unicode"

	"github.com/gemgum/clipper/engine/internal/ffmpeg"
	"github.com/gemgum/clipper/engine/internal/onnx"
	"github.com/gemgum/clipper/engine/internal/types"
)

// ModelFile = model penyelaras di ModelsDir (dipasang resep "aligner").
const ModelFile = "wav2vec2-xlsr-indonesian-int8.onnx"

// vocab model (vocab.json repo yang sama, commit yang dipaku resep setup).
// Tidak ada q: diganti k ("Quran" → "kuran" terdengar sama).
var vocab = map[rune]int{
	'm': 0, 'h': 1, 'r': 2, 'e': 3, 'z': 4, 'a': 5, 'k': 7, 'g': 8, 's': 9, 'x': 10,
	'l': 11, 'f': 12, 'b': 13, 'v': 14, 'n': 15, 'c': 16, 'd': 17, 'p': 18, 'o': 19,
	't': 20, 'y': 21, 'w': 22, 'i': 23, 'j': 24, 'u': 25,
}

// Potongan audio per inferensi + konteks di kedua sisinya (dibuang dari
// hasil). Diukur 21 Desember 2026 pada 57 dtk podcast: 30/2 dtk sama stabilnya
// dengan satu potongan utuh kecuali di kata yang memang ambigu (tergagap,
// bertumpuk), sedangkan satu potongan untuk klip 2 menit butuh ±2 GB memori
// (atensi wav2vec2 kuadrat panjang masukan) — terlalu besar untuk VPS 4 GB.
//
// Audio TIDAK diambil melewati batas klip: kata terakhir "Betul." melompat
// 3,3 dtk ke "betul" milik orang berikutnya begitu 0,5 dtk sesudah klip ikut.
const (
	window = 30 * rate
	margin = 2 * rate
)

const (
	delim = 6  // "|" pemisah kata
	blank = 27 // [PAD] = blank CTC
	// star = token "apa saja" di kedua ujung teks (kolom tambahan berlogit 0,
	// cara torchaudio/ctc-forced-aligner untuk MMS): menyerap suara di ujung
	// klip yang tidak ada di teks — ancang-ancang klip, ekor kalimat sebelumnya.
	// Tanpanya Viterbi memaksa SEMUA audio jadi kata, dan 0,5 dtk audio ekstra
	// menarik kata terakhir 3,3 dtk ke ucapan orang berikutnya (diukur).
	star  = 28
	rate  = 16000
	hop   = 320 // sampel per frame keluaran (20 ms)
	frame = float64(hop) / rate
)

// Aligner = satu sesi model untuk seluruh proses.
type Aligner struct{ s *onnx.Session }

var (
	mu  sync.Mutex
	one *Aligner
)

// Load memuat pustaka + model sekali. Kegagalan TIDAK disimpan: setelah
// komponennya dipasang, job berikutnya langsung bisa jalan.
func Load(lib, model string) (*Aligner, error) {
	mu.Lock()
	defer mu.Unlock()
	if one != nil {
		return one, nil
	}
	if _, err := os.Stat(lib); err != nil {
		return nil, fmt.Errorf("caption aligner missing: ONNX Runtime not found at %s (Settings → Programs & models → Caption aligner, or set Word timing to Whisper)", lib)
	}
	if _, err := os.Stat(model); err != nil {
		return nil, fmt.Errorf("caption aligner missing: %s not found (Settings → Programs & models → Caption aligner, or set Word timing to Whisper)", model)
	}
	s, err := onnx.NewSessionFile(lib, model)
	if err != nil {
		return nil, fmt.Errorf("caption aligner model %s: %w", model, err)
	}
	one = &Aligner{s}
	return one, nil
}

// Words menyelaraskan kata-kata (waktu MUTLAK video) yang diucapkan di
// [start,end) video dan mengembalikan salinannya dengan waktu baru. Teksnya
// tidak berubah.
func (a *Aligner) Words(ctx context.Context, ff *ffmpeg.Client, video string, start, end float64, words []types.Word) ([]types.Word, error) {
	if len(words) == 0 {
		return nil, nil
	}
	from := max(0, start)
	pcm, err := readAudio(ctx, ff, video, from, end-from)
	if err != nil {
		return nil, err
	}
	em, err := a.emissions(pcm)
	if err != nil {
		return nil, err
	}
	toks, owner := tokens(words)
	if len(toks) == 0 {
		return words, nil
	}
	toks = append(append([]int{star, delim}, toks...), delim, star)
	owner = append(append([]int{-1, -1}, owner...), -1, -1)
	path, err := viterbi(em, toks)
	if err != nil {
		return nil, err
	}
	return place(words, owner, path, from), nil
}

// readAudio mengambil audio mono 16 kHz (s16le) satu rentang lewat ffmpeg.
func readAudio(ctx context.Context, ff *ffmpeg.Client, video string, from, dur float64) ([]float32, error) {
	cmd := exec.CommandContext(ctx, ff.FFmpeg, "-v", "error", "-ss", fmt.Sprintf("%.3f", from),
		"-i", ffmpeg.CLIPath(video), "-t", fmt.Sprintf("%.3f", dur), "-vn", "-ac", "1", "-ar", fmt.Sprint(rate),
		"-f", "s16le", "pipe:1")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("caption aligner: ffmpeg could not read the audio: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	pcm := make([]float32, len(raw)/2)
	for i := range pcm {
		pcm[i] = float32(int16(binary.LittleEndian.Uint16(raw[2*i:]))) / 32768
	}
	if len(pcm) < hop {
		return nil, fmt.Errorf("caption aligner: no audio between %.1fs and %.1fs", from, from+dur)
	}
	return pcm, nil
}

// emissions = log-peluang tiap token per frame 20 ms. Audio dipotong per 20
// dtk (+1 dtk konteks di kedua sisi, dibuang dari hasil) — model wav2vec2
// memakan memori kuadrat panjang masukan. Tiap potongan dinormalkan rata-rata
// 0 / simpangan 1 (do_normalize di preprocessor_config model).
func (a *Aligner) emissions(pcm []float32) ([][]float32, error) {
	n := len(pcm) / hop
	em := make([][]float32, 0, n)
	for s := 0; s < len(pcm) && len(em) < n; s += window {
		lo, hi := max(0, s-margin), min(len(pcm), s+window+margin)
		chunk := normalise(pcm[lo:hi])
		out, err := a.s.Run("input_values", chunk, []int64{1, int64(len(chunk))}, "logits")
		if err != nil {
			return nil, fmt.Errorf("caption aligner: %w", err)
		}
		lg := out[0]
		if len(lg.Shape) != 3 || lg.Shape[2] <= blank {
			return nil, fmt.Errorf("caption aligner: unexpected model output %v", lg.Shape)
		}
		T, V := int(lg.Shape[1]), int(lg.Shape[2])
		f0 := (s - lo) / hop
		for f := f0; f < min(T, f0+window/hop) && len(em) < n; f++ {
			em = append(em, logSoftmax(append(append([]float32(nil), lg.Data[f*V:(f+1)*V]...), 0)))
		}
	}
	return em, nil
}

func normalise(x []float32) []float32 {
	var mean, sd float64
	for _, v := range x {
		mean += float64(v)
	}
	mean /= float64(len(x))
	for _, v := range x {
		sd += (float64(v) - mean) * (float64(v) - mean)
	}
	sd = math.Sqrt(sd/float64(len(x)) + 1e-7)
	out := make([]float32, len(x))
	for i, v := range x {
		out[i] = float32((float64(v) - mean) / sd)
	}
	return out
}

func logSoftmax(row []float32) []float32 {
	mx := row[0]
	for _, v := range row {
		mx = max(mx, v)
	}
	var sum float64
	for _, v := range row {
		sum += math.Exp(float64(v - mx))
	}
	ls := float32(math.Log(sum)) + mx
	out := make([]float32, len(row))
	for i, v := range row {
		out[i] = v - ls
	}
	return out
}

// tokens mengubah kata jadi huruf model, dipisah delim. owner[i] = indeks kata
// pemilik token i (-1 untuk delim). Huruf di luar vocab (angka, tanda baca)
// dibuang; kata tanpa huruf sama sekali tidak ikut diselaraskan (lihat place).
func tokens(words []types.Word) (toks, owner []int) {
	for wi, w := range words {
		var ts []int
		for _, r := range strings.ToLower(w.Text) {
			if r == 'q' {
				r = 'k'
			}
			if id, ok := vocab[unicode.ToLower(r)]; ok {
				ts = append(ts, id)
			}
		}
		if len(ts) == 0 {
			continue
		}
		if len(toks) > 0 {
			toks = append(toks, delim)
			owner = append(owner, -1)
		}
		for _, t := range ts {
			toks = append(toks, t)
			owner = append(owner, wi)
		}
	}
	return toks, owner
}

// viterbi = jalur CTC terbaik untuk urutan token yang sudah diketahui.
// Hasilnya keadaan per frame dalam urutan yang diperluas (blank,t1,blank,
// t2,…,blank): keadaan ganjil s = token s/2.
func viterbi(em [][]float32, toks []int) ([]int, error) {
	L, T := 2*len(toks)+1, len(em)
	if T < len(toks) {
		return nil, fmt.Errorf("caption aligner: %d words do not fit in %.1fs of audio", len(toks), float64(T)*frame)
	}
	lab := func(s int) int {
		if s%2 == 0 {
			return blank
		}
		return toks[s/2]
	}
	neg := float32(math.Inf(-1))
	prev, cur := make([]float32, L), make([]float32, L)
	for s := range prev {
		prev[s] = neg
	}
	prev[0], prev[1] = em[0][blank], em[0][toks[0]]
	back := make([][]int8, T)
	back[0] = make([]int8, L)
	for t := 1; t < T; t++ {
		back[t] = make([]int8, L)
		for s := 0; s < L; s++ {
			best, from := prev[s], int8(0)
			if s >= 1 && prev[s-1] > best {
				best, from = prev[s-1], 1
			}
			if s%2 == 1 && s >= 2 && lab(s) != lab(s-2) && prev[s-2] > best {
				best, from = prev[s-2], 2
			}
			cur[s] = best + em[t][lab(s)]
			back[t][s] = from
		}
		prev, cur = cur, prev
	}
	s := L - 1
	if prev[L-2] > prev[L-1] {
		s = L - 2
	}
	if math.IsInf(float64(prev[s]), -1) {
		return nil, fmt.Errorf("caption aligner: the words could not be matched to the audio")
	}
	path := make([]int, T)
	for t := T - 1; t >= 0; t-- {
		path[t] = s
		s -= int(back[t][s])
	}
	return path, nil
}

// place menerjemahkan jalur jadi waktu kata (mutlak: from = detik video di
// frame 0). Kata tanpa huruf yang dikenal (mis. angka "2026") diberi rentang di
// antara tetangganya.
//
// ponytail: angka tidak dieja jadi kata ("dua ribu…"); bila kata berangka
// sering meleset, tambahkan pengeja angka Indonesia di tokens.
func place(words []types.Word, owner, path []int, from float64) []types.Word {
	first := make([]int, len(words))
	last := make([]int, len(words))
	for i := range first {
		first[i], last[i] = -1, -1
	}
	for t, st := range path {
		if st%2 == 1 {
			if w := owner[st/2]; w >= 0 {
				if first[w] < 0 {
					first[w] = t
				}
				last[w] = t
			}
		}
	}
	out := append([]types.Word(nil), words...)
	for i := range out {
		if first[i] >= 0 {
			out[i].Start = from + float64(first[i])*frame
			out[i].End = from + float64(last[i]+1)*frame
		}
	}
	for i := range out {
		if first[i] >= 0 {
			continue
		}
		lo, hi := from, from+float64(len(path))*frame
		if i > 0 {
			lo = out[i-1].End
		}
		for j := i + 1; j < len(out); j++ {
			if first[j] >= 0 {
				hi = out[j].Start
				break
			}
		}
		out[i].Start, out[i].End = lo, max(lo, hi)
	}
	return out
}
