package api

import "github.com/gemgum/clipper/engine/internal/fontmetrics"

// fontScale = piksel CSS per satuan Fontsize .ass berkas font ini (lihat
// fontmetrics.Face.Scale). 0 bila berkasnya tidak bisa dibaca — pemanggil
// memperlakukannya sebagai "tidak tahu" dan tidak mengubah apa pun, sebab
// menebak di sini berarti pratinjau berbohong dengan percaya diri.
func fontScale(path string) float64 {
	f, err := fontmetrics.Load(path)
	if err != nil {
		return 0
	}
	return f.Scale()
}
