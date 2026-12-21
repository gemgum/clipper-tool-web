// Package fontmetrics mengukur lebar teks dari berkas font yang SAMA dengan
// yang dipakai libass, bukan dari tebakan lebar huruf rata-rata.
//
// Dipakai kotak judul berita (subtitle.NewsBox): tebakan rata-rata meleset
// pada teks huruf kecil yang panjang dan teksnya keluar dari kotak (notes/44).
// Yang dibaca cuma tabel head, OS/2, hhea, hmtx, dan cmap format 4 — cukup
// untuk huruf Latin; ditulis tangan karena proyek ini memakai pustaka standar
// saja. Kerning diabaikan, jadi hasilnya sedikit LEBIH lebar dari render:
// arah aman untuk menjaga teks di dalam kotak.
package fontmetrics

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Face = lebar maju tiap huruf satu font, dalam satuan Fontsize .ass.
type Face struct {
	box  float64 // winAscent + winDescent: satu "Fontsize" .ass (lihat Scale)
	upem float64 // unitsPerEm (tabel head)
	adv  []uint16
	cmap map[rune]uint16
}

// Scale = piksel CSS per satuan "Fontsize" .ass — dan kenapa itu bukan 1.
//
// ASS mengartikan Fontsize sebagai TINGGI KOTAK font (winAscent + winDescent),
// sedangkan CSS mengartikan font-size sebagai ukuran em. Untuk Montserrat
// kotaknya 1379 per 1000 em, jadi "Fontsize 72" di .ass sama besarnya dengan
// "font-size 52,2px" di browser. Diukur, bukan diturunkan dari teori: Fontsize
// 99 di libass menghasilkan lebar tinta yang sama persis dengan 72px di Chrome
// (484 vs 485 piksel), dan 72/99 = 0,727 ≈ 1000/(1109+270) = 0,725.
//
// Angkanya berbeda tiap font (Anton 0,577, Bebas Neue 0,769), jadi engine yang
// menghitungnya: pratinjau GUI memakainya untuk ukuran huruf, garis tepi, dan
// bayangan (em), dan subtitle.assHeader memakai angka YANG SAMA untuk garis
// tepi & bayangan .ass — keduanya dihitung libass dalam piksel PlayRes, bukan
// relatif terhadap huruf. Akibat lain: jarak antarbaris libass persis sebesar
// Fontsize, jadi di CSS line-height 1/Scale.
func (f *Face) Scale() float64 { return f.upem / f.box }

// Width = lebar s dalam satuan Fontsize: kalikan dengan ukuran huruf untuk
// mendapat piksel ruang PlayRes.
func (f *Face) Width(s string) float64 {
	w := 0
	for _, r := range s {
		g := int(f.cmap[r]) // huruf yang tidak ada = glyph 0 (.notdef)
		if g >= len(f.adv) {
			g = len(f.adv) - 1
		}
		w += int(f.adv[g])
	}
	return float64(w) / f.box
}

var cache sync.Map // path → *Face

// Catalog = font bawaan proyek (assets/fonts). Nama harus cocok dengan family
// internal font, sebab nama itulah yang ditulis ke .ass dan dicari libass.
//
// File menunjuk face TEGAK. Untuk Montserrat itu berkas statis, bukan berkas
// variabel yang juga ada di folder yang sama: yang variabel menyebut dirinya
// family "Montserrat Thin", jadi libass tidak pernah mengenalinya sebagai
// "Montserrat" (lihat fetch-fonts.sh). Yang variabel tetap dipakai kartu berita,
// yang dirender Chrome dan memang memahami sumbu variabel.
//
// Bold kosong = font itu hanya punya satu bobot. Anton dan Bebas Neue memang
// begitu — keduanya huruf display yang tidak diterbitkan dalam versi tebal.
var Catalog = []struct{ File, Bold, Name string }{
	{"Montserrat-Regular.ttf", "Montserrat-Bold.ttf", "Montserrat"},
	{"Anton.ttf", "", "Anton"},
	{"BebasNeue.ttf", "", "Bebas Neue"},
	// Font preset caption: satu bobot statis tiap font (fetch-fonts.sh).
	// Poppins-Black menyebut dirinya family "Poppins Black", bukan "Poppins".
	{"Inter-Bold.ttf", "", "Inter"},
	{"Figtree-SemiBold.ttf", "", "Figtree"},
	{"LeagueSpartan.ttf", "", "League Spartan"},
	{"Poppins-Black.ttf", "", "Poppins Black"},
	{"Oswald-Bold.ttf", "", "Oswald"},
	{"JetBrainsMono-Bold.ttf", "", "JetBrains Mono"},
	{"Bangers.ttf", "", "Bangers"},
	{"PermanentMarker.ttf", "", "Permanent Marker"},
	{"TitanOne.ttf", "", "Titan One"},
	{"Bungee.ttf", "", "Bungee"},
	{"PressStart2P.ttf", "", "Press Start 2P"},
	{"Pacifico.ttf", "", "Pacifico"},
	{"ArchivoBlack.ttf", "", "Archivo Black"},
	{"Caveat-Bold.ttf", "", "Caveat"},
}

// ForFamily mencari berkas font sebuah family di dir: berkas katalog lebih dulu
// (nama berkasnya tidak selalu bisa ditebak dari family, mis. "BebasNeue.ttf"),
// lalu cara libass memilih face lewat fontsdir: "<Family>-Bold.ttf" untuk teks
// tebal, "<Family>-Regular.ttf", "<Family>.ttf". nil = tidak ketemu.
func ForFamily(dir, family string, bold bool) *Face {
	if dir == "" || family == "" {
		return nil
	}
	var names []string
	for _, c := range Catalog {
		if strings.EqualFold(c.Name, family) {
			names = append(names, c.File)
		}
	}
	names = append(names, family+"-Regular.ttf", family+".ttf")
	if bold {
		names = append([]string{family + "-Bold.ttf"}, names...)
	}
	for _, n := range names {
		if f, err := Load(filepath.Join(dir, n)); err == nil {
			return f
		}
	}
	return nil
}

// Load membaca satu berkas .ttf/.otf (bukan koleksi .ttc).
func Load(path string) (*Face, error) {
	if f, ok := cache.Load(path); ok {
		return f.(*Face), nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	cache.Store(path, f)
	return f, nil
}

func parse(raw []byte) (*Face, error) {
	u16 := func(o int) int { return int(binary.BigEndian.Uint16(raw[o:])) }
	if len(raw) < 12 {
		return nil, fmt.Errorf("font file is too short")
	}
	n := u16(4)
	tables := map[string]int{}
	for i := 0; i < n && 12+16*i+16 <= len(raw); i++ {
		e := 12 + 16*i
		tables[string(raw[e:e+4])] = int(binary.BigEndian.Uint32(raw[e+8:]))
	}
	need := func(tag string, size int) (int, error) {
		o, ok := tables[tag]
		if !ok || o+size > len(raw) {
			return 0, fmt.Errorf("font has no usable %s table", tag)
		}
		return o, nil
	}
	head, err := need("head", 20)
	if err != nil {
		return nil, err
	}
	os2, err := need("OS/2", 78)
	if err != nil {
		return nil, err
	}
	hhea, err := need("hhea", 36)
	if err != nil {
		return nil, err
	}
	hmtx, err := need("hmtx", 0)
	if err != nil {
		return nil, err
	}
	cmapAt, err := need("cmap", 4)
	if err != nil {
		return nil, err
	}

	f := &Face{box: float64(u16(os2+74) + u16(os2+76)), upem: float64(u16(head + 18)), cmap: map[rune]uint16{}}
	if f.box == 0 || f.upem == 0 {
		return nil, fmt.Errorf("font has no line box")
	}
	nh := u16(hhea + 34)
	if nh == 0 || hmtx+4*nh > len(raw) {
		return nil, fmt.Errorf("font hmtx table is out of range")
	}
	for i := 0; i < nh; i++ {
		f.adv = append(f.adv, uint16(u16(hmtx+4*i)))
	}

	// cmap format 4 dari subtabel Unicode BMP (platform 3/1 atau 0/x).
	sub := -1
	for i := 0; i < u16(cmapAt+2) && cmapAt+4+8*i+8 <= len(raw); i++ {
		e := cmapAt + 4 + 8*i
		plat, enc := u16(e), u16(e+2)
		o := cmapAt + int(binary.BigEndian.Uint32(raw[e+4:]))
		if (plat == 3 && enc == 1 || plat == 0) && o+14 <= len(raw) && u16(o) == 4 {
			sub = o
			break
		}
	}
	if sub < 0 {
		return nil, fmt.Errorf("font has no Unicode cmap (format 4)")
	}
	segs := u16(sub+6) / 2
	ends, starts := sub+14, sub+16+2*segs
	deltas, ranges := starts+2*segs, starts+4*segs
	if ranges+2*segs > len(raw) {
		return nil, fmt.Errorf("font cmap is out of range")
	}
	for i := 0; i < segs; i++ {
		end, start := u16(ends+2*i), u16(starts+2*i)
		delta, ro := u16(deltas+2*i), u16(ranges+2*i)
		for c := start; c <= end && c != 0xFFFF; c++ {
			g := 0
			if ro == 0 {
				g = (c + delta) & 0xFFFF
			} else {
				at := ranges + 2*i + ro + 2*(c-start)
				if at+2 > len(raw) {
					continue
				}
				if g = u16(at); g != 0 {
					g = (g + delta) & 0xFFFF
				}
			}
			if g != 0 {
				f.cmap[rune(c)] = uint16(g)
			}
		}
	}
	return f, nil
}
