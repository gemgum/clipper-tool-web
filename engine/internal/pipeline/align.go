package pipeline

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/gemgum/clipper/engine/internal/align"
	"github.com/gemgum/clipper/engine/internal/config"
	"github.com/gemgum/clipper/engine/internal/onnx"
	"github.com/gemgum/clipper/engine/internal/types"
)

// aligner memuat penyelaras bila Word timing = precise (nil bila whisper).
// Dipanggil di awal Run supaya komponen yang belum terpasang ketahuan SEBELUM
// transkripsi berjam-jam, bukan saat render.
func (p *Pipeline) aligner() (*align.Aligner, error) {
	if p.Opts.WordTiming != config.WordTimingPrecise {
		return nil, nil
	}
	if p.Opts.Language != "id" {
		return nil, fmt.Errorf("precise word timing only supports Indonesian (language %q): set Word timing to Whisper", p.Opts.Language)
	}
	return align.Load(onnx.LibPath(p.Paths.ToolsDir), filepath.Join(p.Paths.ModelsDir, align.ModelFile))
}

// alignSegments mengembalikan salinan segs dengan waktu kata di [start,end)
// diselaraskan ulang ke audio klip. Teksnya tidak berubah.
func (p *Pipeline) alignSegments(ctx context.Context, input string, segs []types.TranscriptSegment, start, end float64) ([]types.TranscriptSegment, error) {
	a, err := p.aligner()
	if a == nil || err != nil {
		return segs, err
	}
	out := make([]types.TranscriptSegment, len(segs))
	type ref struct{ s, w int }
	var refs []ref
	var words []types.Word
	for i, s := range segs {
		out[i] = s
		out[i].Words = append([]types.Word(nil), s.WordList()...)
		for j, w := range out[i].Words {
			if w.End > start && w.Start < end {
				refs = append(refs, ref{i, j})
				words = append(words, w)
			}
		}
	}
	got, err := a.Words(ctx, p.ff, input, start, end, words)
	if err != nil {
		return nil, err
	}
	for k, r := range refs {
		out[r.s].Words[r.w] = got[k]
	}
	return out, nil
}
