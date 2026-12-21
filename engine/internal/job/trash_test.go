package job

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gemgum/clipper/engine/internal/config"
	"github.com/gemgum/clipper/engine/internal/types"
)

// Hapus = pindah ke tempat sampah (berkas & klip hilang dari job, tercatat di
// log), pulihkan = berkas kembali ke tempat semula dan klipnya ke job, dan
// setelah trashKeep tempat sampahnya disapu.
func TestTrashRestoreAndSweep(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "job_0001_x")
	os.MkdirAll(out, 0o755)
	video, txt := filepath.Join(out, "clip_01.mp4"), filepath.Join(out, "clip_01.txt")
	os.WriteFile(video, []byte("video"), 0o644)
	os.WriteFile(txt, []byte("text"), 0o644)
	m := NewManager(config.Layout{DataDir: dir}, config.Paths{}, 1)
	m.jobs["job_0001"] = &Job{ID: "job_0001", Status: StatusDone, Input: "/v/a.mp4",
		Clips: []types.Clip{{ID: "clip_01", VideoPath: video, VideoPathRaw: video, TranscriptTXT: txt}, {ID: "clip_02"}},
		subs:  map[chan Event]struct{}{}}

	id, err := m.TrashClip("job_0001", "clip_01")
	if err != nil || id == "" {
		t.Fatalf("trash: %q %v", id, err)
	}
	if _, err := os.Stat(video); !os.IsNotExist(err) {
		t.Fatal("video still in place after delete")
	}
	if c := m.jobs["job_0001"].Snapshot().Clips; len(c) != 1 || c[0].ID != "clip_02" {
		t.Fatalf("clips after delete %+v", c)
	}
	if tr := m.Trash(); len(tr) != 1 || tr[0].Clip.ID != "clip_01" || len(tr[0].Files) != 2 || tr[0].Input != "/v/a.mp4" {
		t.Fatalf("trash list %+v", tr)
	}
	if log := strings.Join(m.ReadLog("job_0001"), "\n"); !strings.Contains(log, "clip_01 moved to the trash") {
		t.Fatalf("delete not logged: %q", log)
	}

	if err := m.RestoreClip(id); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(video); string(b) != "video" {
		t.Fatal("video not restored")
	}
	if c := m.jobs["job_0001"].Snapshot().Clips; len(c) != 2 || c[0].ID != "clip_01" {
		t.Fatalf("clips after restore %+v", c)
	}
	if len(m.Trash()) != 0 {
		t.Fatal("trash not empty after restore")
	}
	if log := strings.Join(m.ReadLog("job_0001"), "\n"); !strings.Contains(log, "clip_01 restored from the trash") {
		t.Fatalf("restore not logged: %q", log)
	}

	// Restore tidak menimpa berkas yang muncul di letak asal sesudah dihapus.
	id, _ = m.TrashClip("job_0001", "clip_01")
	os.WriteFile(video, []byte("new"), 0o644)
	if err := m.RestoreClip(id); err == nil {
		t.Fatal("restore overwrote a newer file")
	}
	os.Remove(video)

	// Lewat masanya: disapu.
	if len(m.sweepTrash(time.Now().Add(trashKeep+time.Hour))) != 0 {
		t.Fatal("expired entry listed")
	}
	if left, _ := os.ReadDir(m.trashDir()); len(left) != 0 {
		t.Fatalf("expired entry not removed: %v", left)
	}
	// Pemindahan yang gagal (folder asal tidak bisa dibuat) dilaporkan, dan
	// isi tempat sampahnya tetap utuh.
	os.WriteFile(video, []byte("video"), 0o644)
	m.jobs["job_0001"].AddClip(types.Clip{ID: "clip_01", VideoPath: video})
	if id, err = m.TrashClip("job_0001", "clip_01"); err != nil || id == "" {
		t.Fatalf("trash again: %q %v", id, err)
	}
	os.RemoveAll(out)
	os.WriteFile(out, []byte("now a file"), 0o644)
	if err := m.RestoreClip(id); err == nil {
		t.Fatal("failed move reported as restored")
	}
	if len(m.Trash()) != 1 {
		t.Fatal("trash entry lost after a failed restore")
	}
	if err := m.RestoreClip("../../etc"); err == nil {
		t.Fatal("path in trash id accepted")
	}
}
