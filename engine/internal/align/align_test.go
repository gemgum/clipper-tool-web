package align

import (
	"math"
	"testing"

	"github.com/gemgum/clipper/engine/internal/types"
)

func TestTokens(t *testing.T) {
	toks, owner := tokens([]types.Word{{Text: "Al-Quran,"}, {Text: "2026"}, {Text: "itu."}})
	want := []int{vocab['a'], vocab['l'], vocab['k'], vocab['u'], vocab['r'], vocab['a'], vocab['n'], delim, vocab['i'], vocab['t'], vocab['u']}
	if len(toks) != len(want) {
		t.Fatalf("toks %v want %v", toks, want)
	}
	for i := range want {
		if toks[i] != want[i] {
			t.Fatalf("toks %v want %v", toks, want)
		}
	}
	if owner[0] != 0 || owner[7] != -1 || owner[8] != 2 {
		t.Fatalf("owner %v", owner)
	}
}

// Emisi buatan: "ab" diucapkan di frame 10-14, diam, "ba" di frame 30-34.
// Viterbi harus menempatkan kata tepat di sana, dan kata angka di antaranya.
func TestViterbiPlacesWords(t *testing.T) {
	const T, V = 50, 28
	em := make([][]float32, T)
	low := float32(math.Log(0.001))
	for f := range em {
		em[f] = make([]float32, V)
		for v := range em[f] {
			em[f][v] = low
		}
		em[f][blank] = 0
	}
	say := func(f int, r rune) { em[f][vocab[r]], em[f][blank] = 0, low }
	for f := 10; f < 12; f++ {
		say(f, 'a')
	}
	for f := 12; f < 15; f++ {
		say(f, 'b')
	}
	for f := 30; f < 32; f++ {
		say(f, 'b')
	}
	for f := 32; f < 35; f++ {
		say(f, 'a')
	}
	for f := 20; f < 22; f++ {
		em[f][delim], em[f][blank] = 0, low
	}
	words := []types.Word{{Text: "Ab"}, {Text: "12"}, {Text: "ba."}}
	toks, owner := tokens(words)
	path, err := viterbi(em, toks)
	if err != nil {
		t.Fatal(err)
	}
	got := place(words, owner, path, 100)
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	if !near(got[0].Start, 100+10*frame) || !near(got[0].End, 100+15*frame) {
		t.Fatalf("ab at %+v", got[0])
	}
	if !near(got[2].Start, 100+30*frame) || !near(got[2].End, 100+35*frame) {
		t.Fatalf("ba at %+v", got[2])
	}
	if got[1].Start != got[0].End || got[1].End != got[2].Start || got[1].Text != "12" {
		t.Fatalf("number word not placed between neighbours: %+v", got[1])
	}
}

func TestViterbiRejectsTooShortAudio(t *testing.T) {
	em := [][]float32{make([]float32, 28)}
	if _, err := viterbi(em, []int{vocab['a'], vocab['b']}); err == nil {
		t.Fatal("want error")
	}
}
