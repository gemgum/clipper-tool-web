package api

import (
	"net/http"
	"strings"
)

// Daftar kunci API MESIN AI (Settings → AI, di bawah "Engine & keys"; GUI
// menampilkan yang sudah diisi saja — keputusan pemilik 21 Desember 2026):
// slot mana yang sudah diisi dan dipakai untuk apa. Isi kunci TIDAK PERNAH
// dikirim — hanya 4 huruf terakhir, dan itu pun hanya untuk kunci yang cukup
// panjang. Kunci layanan lain (Serper, SociaVault, Cobalt) dan rahasia sistem
// sengaja tidak ada.

// keyInfo = satu slot kunci.
type keyInfo struct {
	ID   string   `json:"id"` // id mesin
	Name string   `json:"name"`
	Use  []string `json:"use"` // engine | transcribe
	Set  bool     `json:"set"`
	Tail string   `json:"tail,omitempty"`
	Env  string   `json:"env"` // nama variabel .env-nya
}

// keyTail = 4 huruf terakhir kunci yang panjangnya ≥ 12 (kunci pendek: tidak
// ada, supaya potongannya tidak membuka sebagian besar kunci).
func keyTail(v string) string {
	if len(v) < 12 {
		return ""
	}
	return v[len(v)-4:]
}

// apiKeys merakit daftar dari tabel mesin yang sudah ada (allEngineDefs), bukan
// dari salinan nama variabel.
func apiKeys() []keyInfo {
	var out []keyInfo
	for _, d := range allEngineDefs() {
		k := engineKey(d)
		// Mesin lokal tidak butuh kunci: hanya tampil bila memang diberi.
		if d.EnvKey == "" || (d.Kind == kindLocal && k == "") {
			continue
		}
		use := []string{"engine"}
		// Kunci Gemini = kunci transkripsi AI Studio (transcribe.AIStudioFromEnv).
		if d.ID == "gemini" {
			use = append(use, "transcribe")
		}
		out = append(out, keyInfo{ID: d.ID, Name: strings.TrimSpace(strings.Split(d.Name, " (")[0]), Use: use,
			Set: k != "", Tail: keyTail(k), Env: d.EnvKey})
	}
	return out
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"keys": apiKeys()})
}
