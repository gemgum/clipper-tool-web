package job

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gemgum/clipper/engine/internal/types"
)

// Tempat sampah klip. Menghapus klip dari History dulu langsung os.Remove:
// 21 Desember 2026 klip sembilan job hilang dalam tiga klik "Delete N", tanpa
// jalan kembali dan tanpa catatan kapan. Sekarang berkasnya DIPINDAH ke
// <DataDir>/trash/<id>/ bersama manifest asal-usulnya, bisa dipulihkan ke
// tempat semula selama trashKeep, lalu disapu.
const trashKeep = 7 * 24 * time.Hour

// TrashEntry = satu klip di tempat sampah.
type TrashEntry struct {
	ID        string      `json:"id"`
	JobID     string      `json:"job_id"`
	Input     string      `json:"input"` // video sumber job-nya (judul di History)
	Clip      types.Clip  `json:"clip"`
	Files     []trashFile `json:"files"`
	DeletedAt time.Time   `json:"deleted_at"`
	Until     time.Time   `json:"until"` // setelah ini disapu
}

type trashFile struct {
	From string `json:"from"` // letak aslinya
	Name string `json:"name"` // nama di folder tempat sampah
}

func (m *Manager) trashDir() string { return filepath.Join(m.layout.DataDir, "trash") }

// TrashClip memindahkan semua berkas satu klip ke tempat sampah dan membuang
// klipnya dari job. id kosong = berkasnya memang sudah tidak ada (tidak ada
// yang bisa dipulihkan).
func (m *Manager) TrashClip(jobID, clipID string) (string, error) {
	j, ok := m.Get(jobID)
	if !ok {
		return "", os.ErrNotExist
	}
	snap := j.Snapshot()
	var cl *types.Clip
	for i := range snap.Clips {
		if snap.Clips[i].ID == clipID {
			cl = &snap.Clips[i]
		}
	}
	if cl == nil {
		return "", os.ErrNotExist
	}
	now := time.Now()
	id := fmt.Sprintf("%s_%s_%d", jobID, clipID, now.UnixNano())
	dir := filepath.Join(m.trashDir(), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	ent := TrashEntry{ID: id, JobID: jobID, Input: snap.Input, Clip: *cl, DeletedAt: now, Until: now.Add(trashKeep)}
	seen := map[string]bool{}
	for _, p := range []string{cl.VideoPath, cl.VideoPathRaw, cl.SubtitleSRT, cl.TranscriptTXT} {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if _, err := os.Stat(p); err != nil {
			continue
		}
		name := fmt.Sprintf("%d_%s", len(ent.Files), filepath.Base(p))
		if err := moveFile(p, filepath.Join(dir, name)); err != nil {
			// Yang sudah terpindah dikembalikan: klip setengah terhapus lebih
			// buruk daripada penghapusan yang gagal utuh.
			for _, f := range ent.Files {
				_ = moveFile(filepath.Join(dir, f.Name), f.From)
			}
			os.RemoveAll(dir)
			return "", fmt.Errorf("could not move %s to the trash: %w", filepath.Base(p), err)
		}
		ent.Files = append(ent.Files, trashFile{From: p, Name: name})
	}
	if len(ent.Files) == 0 {
		os.RemoveAll(dir)
		id = ""
	} else if err := writeJSONFile(filepath.Join(dir, "manifest.json"), ent); err != nil {
		for _, f := range ent.Files {
			_ = moveFile(filepath.Join(dir, f.Name), f.From)
		}
		os.RemoveAll(dir)
		return "", err
	}
	j.ForgetClip(clipID)
	m.Persist(jobID)
	if id == "" {
		m.logf(jobID, "%s removed from the history (its files were already gone)", clipID)
	} else {
		m.logf(jobID, "%s moved to the trash on %s; restorable until %s", clipID,
			now.Format("2 Jan 2006 15:04:05"), ent.Until.Format("2 Jan 2006 15:04"))
	}
	return id, nil
}

// RestoreClip mengembalikan berkas klip ke letak aslinya dan klipnya ke job.
func (m *Manager) RestoreClip(id string) error {
	if id == "" || strings.ContainsAny(id, `/\.`) {
		return errors.New("invalid trash id")
	}
	dir := filepath.Join(m.trashDir(), id)
	ent, err := readTrash(dir)
	if err != nil {
		return os.ErrNotExist
	}
	j, ok := m.Get(ent.JobID)
	if !ok {
		return fmt.Errorf("job %s is no longer in the history, so %s cannot go back to it", ent.JobID, ent.Clip.ID)
	}
	for _, c := range j.Snapshot().Clips {
		if c.ID == ent.Clip.ID {
			return fmt.Errorf("%s already has a %s", ent.JobID, ent.Clip.ID)
		}
	}
	// Tidak menimpa apa pun: berkas baru di letak asal berarti ada yang
	// memakainya sejak klip ini dihapus.
	for _, f := range ent.Files {
		if _, err := os.Stat(f.From); err == nil {
			return fmt.Errorf("%s already exists: move it away first", f.From)
		}
	}
	for i, f := range ent.Files {
		err := os.MkdirAll(filepath.Dir(f.From), 0o755)
		if err == nil {
			err = moveFile(filepath.Join(dir, f.Name), f.From)
		}
		if err != nil {
			for _, g := range ent.Files[:i] {
				_ = moveFile(g.From, filepath.Join(dir, g.Name))
			}
			return fmt.Errorf("could not restore %s: %w", filepath.Base(f.From), err)
		}
	}
	j.AddClip(ent.Clip)
	m.Persist(ent.JobID)
	os.RemoveAll(dir)
	m.logf(ent.JobID, "%s restored from the trash", ent.Clip.ID)
	return nil
}

// Trash = isi tempat sampah, terbaru dulu. Yang lewat masanya disapu di sini
// (dipanggil saat engine mulai dan tiap History dibuka).
func (m *Manager) Trash() []TrashEntry {
	return m.sweepTrash(time.Now())
}

func (m *Manager) sweepTrash(now time.Time) []TrashEntry {
	out := []TrashEntry{}
	dirs, _ := os.ReadDir(m.trashDir())
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		p := filepath.Join(m.trashDir(), d.Name())
		ent, err := readTrash(p)
		if err != nil {
			// Folder tanpa manifest = sisa pemindahan yang gagal: tidak bisa
			// dipulihkan, jadi umurnya diukur dari waktu foldernya.
			if info, e2 := d.Info(); e2 == nil && now.Sub(info.ModTime()) > trashKeep {
				os.RemoveAll(p)
			}
			continue
		}
		if now.After(ent.Until) {
			os.RemoveAll(p)
			continue
		}
		out = append(out, ent)
	}
	sort.Slice(out, func(i, k int) bool { return out[i].DeletedAt.After(out[k].DeletedAt) })
	return out
}

func readTrash(dir string) (TrashEntry, error) {
	var ent TrashEntry
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err == nil {
		err = json.Unmarshal(b, &ent)
	}
	return ent, err
}

func writeJSONFile(p string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, p)
}

// moveFile = rename, atau salin+hapus bila beda sistem berkas (folder keluaran
// pilihan pengguna bisa di /mnt/c, tempat sampah di DataDir).
func moveFile(from, to string) error {
	if err := os.Rename(from, to); err == nil {
		return nil
	}
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	tmp := to + ".tmp"
	dst, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, to)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Remove(from)
}
