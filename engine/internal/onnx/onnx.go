// Package onnx menjalankan model ONNX lewat ONNX Runtime yang dimuat dengan
// purego, bukan cgo: biner VPS dibangun CGO_ENABLED=0 (glibc VPS lebih tua),
// dan purego tetap bisa dlopen tanpa cgo. Satu-satunya dependency engine
// (notes: CLAUDE.md). Dipakai pelacak wajah (paket face) dan penyelaras
// subtitle (paket align); pustakanya dipasang resep setup.
package onnx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// ORTVersion = rilis ONNX Runtime yang dipasang internal/setup. Menaikkannya =
// menghitung ulang sha256 arsipnya di resep itu, satu paket.
const ORTVersion = "1.32.0"

// LibFile = pustaka ONNX Runtime di ToolsDir.
const LibFile = "libonnxruntime.so." + ORTVersion

// LibPath = letak pustaka ONNX Runtime: CLIPPER_ORT_LIB menang, lalu ToolsDir.
func LibPath(toolsDir string) string {
	if p := os.Getenv("CLIPPER_ORT_LIB"); p != "" {
		return p
	}
	return filepath.Join(toolsDir, LibFile)
}

// Nomor di bawah = urutan fungsi di struct OrtApi (onnxruntime_c_api.h); urutan
// itu hanya pernah DITAMBAH di ujung, jadi tetap untuk versi API yang diminta.
const apiVersion = 16 // pustaka >= 1.16

var ort struct {
	getErrorMessage   func(st uintptr) uintptr
	releaseStatus     func(st uintptr)
	createEnv         func(level int32, id string, out *uintptr) uintptr
	createSession     func(env uintptr, path string, opts uintptr, out *uintptr) uintptr
	createSessionData func(env uintptr, data unsafe.Pointer, n uintptr, opts uintptr, out *uintptr) uintptr
	run               func(s, ro uintptr, in *uintptr, vals *uintptr, nin uintptr, out *uintptr, nout uintptr, outv *uintptr) uintptr
	createOpts        func(out *uintptr) uintptr
	createTensor      func(mi uintptr, data unsafe.Pointer, n uintptr, shape *int64, sl uintptr, typ int32, out *uintptr) uintptr
	getData           func(v uintptr, out *unsafe.Pointer) uintptr
	getShape          func(v uintptr, out *uintptr) uintptr
	dimsCount         func(info uintptr, out *uintptr) uintptr
	dims              func(info uintptr, out *int64, n uintptr) uintptr
	createCPUMem      func(alloc, mem int32, out *uintptr) uintptr
	releaseValue      func(v uintptr)
	releaseShape      func(info uintptr)
	env, opts, mem    uintptr
}

var (
	loadMu sync.Mutex
	loaded string // pustaka yang sudah dimuat (satu per proses)
)

// load memuat pustaka sekali per proses. Kegagalan TIDAK disimpan: setelah
// pengguna memasang komponennya, job berikutnya langsung bisa jalan.
func load(lib string) error {
	loadMu.Lock()
	defer loadMu.Unlock()
	if loaded != "" {
		return nil
	}
	if _, err := os.Stat(lib); err != nil {
		return fmt.Errorf("ONNX Runtime not found at %s", lib)
	}
	h, err := dlopen(lib)
	if err != nil {
		return fmt.Errorf("cannot load ONNX Runtime %s: %w", lib, err)
	}
	sym, err := dlsym(h, "OrtGetApiBase")
	if err != nil {
		return fmt.Errorf("%s is not ONNX Runtime: %w", lib, err)
	}
	var apiBase func() uintptr
	purego.RegisterFunc(&apiBase, sym)
	var getAPI func(v uint32) uintptr
	purego.RegisterFunc(&getAPI, *(*uintptr)(cptr(apiBase())))
	tbl := getAPI(apiVersion)
	if tbl == 0 {
		return fmt.Errorf("ONNX Runtime at %s is too old (need 1.16 or newer)", lib)
	}
	fn := func(p any, i uintptr) {
		purego.RegisterFunc(p, *(*uintptr)(unsafe.Add(cptr(tbl), i*unsafe.Sizeof(uintptr(0)))))
	}
	fn(&ort.getErrorMessage, 2)
	fn(&ort.createEnv, 3)
	fn(&ort.createSession, 7)
	fn(&ort.createSessionData, 8)
	fn(&ort.run, 9)
	fn(&ort.createOpts, 10)
	fn(&ort.createTensor, 49)
	fn(&ort.getData, 51)
	fn(&ort.dimsCount, 61)
	fn(&ort.dims, 62)
	fn(&ort.getShape, 65)
	fn(&ort.createCPUMem, 69)
	fn(&ort.releaseStatus, 93)
	fn(&ort.releaseValue, 96)
	fn(&ort.releaseShape, 99)
	// Env, opsi, dan memori CPU hidup selama proses: tidak pernah dilepas.
	if err := status(ort.createEnv(3, "clipper", &ort.env)); err != nil { // 3 = ERROR saja
		return err
	}
	if err := status(ort.createOpts(&ort.opts)); err != nil {
		return err
	}
	if err := status(ort.createCPUMem(1, 0, &ort.mem)); err != nil { // arena, default
		return err
	}
	loaded = lib
	return nil
}

// Session = satu model yang sudah dimuat. Aman dipakai banyak goroutine
// sekaligus (Run ONNX Runtime thread-safe). Tidak pernah dilepas: tiap model
// dimuat sekali per proses oleh pemakainya.
type Session struct{ s uintptr }

// NewSession memuat model dari memori (mis. model yang sudah ditambal).
func NewSession(lib string, model []byte) (*Session, error) {
	if err := load(lib); err != nil {
		return nil, err
	}
	s := &Session{}
	err := status(ort.createSessionData(ort.env, unsafe.Pointer(&model[0]), uintptr(len(model)), ort.opts, &s.s))
	runtime.KeepAlive(model)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// NewSessionFile memuat model langsung dari berkas (model besar tidak perlu
// lewat memori Go).
func NewSessionFile(lib, path string) (*Session, error) {
	if err := load(lib); err != nil {
		return nil, err
	}
	s := &Session{}
	if err := status(ort.createSession(ort.env, path, ort.opts, &s.s)); err != nil {
		return nil, err
	}
	return s, nil
}

// Tensor = keluaran float32 yang sudah disalin ke memori Go.
type Tensor struct {
	Data  []float32
	Shape []int64
}

// Run menjalankan model dengan satu masukan float32 dan mengembalikan
// keluaran bernama outputs, berurutan.
func (s *Session) Run(input string, data []float32, shape []int64, outputs ...string) ([]Tensor, error) {
	var keep [][]byte
	cstr := func(v string) uintptr {
		b := append([]byte(v), 0)
		keep = append(keep, b)
		return uintptr(unsafe.Pointer(&b[0]))
	}
	in := []uintptr{cstr(input)}
	outNames := make([]uintptr, len(outputs))
	for i, o := range outputs {
		outNames[i] = cstr(o)
	}
	var val uintptr
	if err := status(ort.createTensor(ort.mem, unsafe.Pointer(&data[0]), uintptr(len(data)*4), &shape[0], uintptr(len(shape)), 1, &val)); err != nil { // 1 = float
		return nil, err
	}
	defer ort.releaseValue(val)
	vals := make([]uintptr, len(outputs))
	err := status(ort.run(s.s, 0, &in[0], &val, 1, &outNames[0], uintptr(len(outputs)), &vals[0]))
	runtime.KeepAlive(data)
	runtime.KeepAlive(keep)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, v := range vals {
			if v != 0 {
				ort.releaseValue(v)
			}
		}
	}()
	out := make([]Tensor, len(vals))
	for i, v := range vals {
		var p unsafe.Pointer
		var info, n uintptr
		if err := status(ort.getData(v, &p)); err != nil {
			return nil, err
		}
		if err := status(ort.getShape(v, &info)); err != nil {
			return nil, err
		}
		err := status(ort.dimsCount(info, &n))
		if err == nil && n > 0 {
			out[i].Shape = make([]int64, n)
			err = status(ort.dims(info, &out[i].Shape[0], n))
		}
		ort.releaseShape(info)
		if err != nil {
			return nil, err
		}
		cnt := int64(1)
		for _, d := range out[i].Shape {
			cnt *= d
		}
		out[i].Data = append([]float32(nil), unsafe.Slice((*float32)(p), cnt)...)
	}
	return out, nil
}

func status(st uintptr) error {
	if st == 0 {
		return nil
	}
	defer ort.releaseStatus(st)
	return errors.New("onnxruntime: " + goString(ort.getErrorMessage(st)))
}

func goString(p uintptr) string {
	var b []byte
	for q := cptr(p); *(*byte)(q) != 0; q = unsafe.Add(q, 1) {
		b = append(b, *(*byte)(q))
	}
	return string(b)
}

// cptr = alamat milik C (bukan memori Go) sebagai unsafe.Pointer. Lewat
// variabel supaya go vet tidak salah membacanya sebagai pointer Go yang hilang.
func cptr(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }
