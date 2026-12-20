package face

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// ORTVersion = rilis ONNX Runtime yang dipasang resep "face" (internal/setup).
// Menaikkannya = menghitung ulang sha256 arsipnya di resep itu, satu paket.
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

// ONNX Runtime dipanggil lewat C API-nya (tabel fungsi OrtApi) memakai purego,
// bukan cgo: biner VPS dibangun CGO_ENABLED=0 (glibc VPS lebih tua), dan
// purego tetap bisa dlopen tanpa cgo. Nomor di bawah = urutan fungsi di
// struct OrtApi (onnxruntime_c_api.h); urutan itu hanya pernah DITAMBAH di
// ujung, jadi tetap untuk versi API yang diminta.
const ortAPIVersion = 16 // versi tabel minimum yang dipakai; pustaka >= 1.16

var ort struct {
	getErrorMessage func(st uintptr) uintptr
	releaseStatus   func(st uintptr)
	createEnv       func(level int32, id string, out *uintptr) uintptr
	createSession   func(env uintptr, data unsafe.Pointer, n uintptr, opts uintptr, out *uintptr) uintptr
	run             func(s, ro uintptr, in *uintptr, vals *uintptr, nin uintptr, out *uintptr, nout uintptr, outv *uintptr) uintptr
	createOpts      func(out *uintptr) uintptr
	createTensor    func(mi uintptr, data unsafe.Pointer, n uintptr, shape *int64, sl uintptr, typ int32, out *uintptr) uintptr
	getData         func(v uintptr, out *unsafe.Pointer) uintptr
	getShape        func(v uintptr, out *uintptr) uintptr
	dimsCount       func(info uintptr, out *uintptr) uintptr
	dims            func(info uintptr, out *int64, n uintptr) uintptr
	createCPUMem    func(alloc, mem int32, out *uintptr) uintptr
	releaseValue    func(v uintptr)
	releaseShape    func(info uintptr)
}

// detector = satu sesi YuNet untuk seluruh proses. Sesi ONNX Runtime aman
// dipakai banyak goroutine sekaligus (Run thread-safe).
type detector struct {
	sess, mem uintptr
	in, out   []uintptr // nama masukan/keluaran sebagai C string
	names     [][]byte  // penahan memori nama di atas
}

var (
	detMu  sync.Mutex
	detOne *detector
)

// loadDetector memuat pustaka + model sekali. Kegagalan TIDAK disimpan: setelah
// pengguna memasang komponennya, job berikutnya langsung bisa jalan.
func loadDetector(lib, model string) (*detector, error) {
	detMu.Lock()
	defer detMu.Unlock()
	if detOne != nil {
		return detOne, nil
	}
	if _, err := os.Stat(lib); err != nil {
		return nil, fmt.Errorf("face tracker missing: ONNX Runtime not found at %s (Settings → Programs & models → Face tracker)", lib)
	}
	raw, err := os.ReadFile(model)
	if err != nil {
		return nil, fmt.Errorf("face model missing: put %s (opencv_zoo, face_detection_yunet) in %s", ModelFile, filepath.Dir(model))
	}
	h, err := dlopen(lib)
	if err != nil {
		return nil, fmt.Errorf("cannot load ONNX Runtime %s: %w", lib, err)
	}
	sym, err := dlsym(h, "OrtGetApiBase")
	if err != nil {
		return nil, fmt.Errorf("%s is not ONNX Runtime: %w", lib, err)
	}
	var apiBase func() uintptr
	purego.RegisterFunc(&apiBase, sym)
	var getAPI func(v uint32) uintptr
	purego.RegisterFunc(&getAPI, *(*uintptr)(cptr(apiBase())))
	tbl := getAPI(ortAPIVersion)
	if tbl == 0 {
		return nil, fmt.Errorf("ONNX Runtime at %s is too old (need 1.16 or newer)", lib)
	}
	fn := func(p any, i uintptr) {
		purego.RegisterFunc(p, *(*uintptr)(unsafe.Add(cptr(tbl), i*unsafe.Sizeof(uintptr(0)))))
	}
	fn(&ort.getErrorMessage, 2)
	fn(&ort.createEnv, 3)
	fn(&ort.createSession, 8) // CreateSessionFromArray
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
	d := &detector{}
	var env, opts uintptr
	if err := status(ort.createEnv(3, "clipper", &env)); err != nil { // 3 = ERROR saja
		return nil, err
	}
	if err := status(ort.createOpts(&opts)); err != nil {
		return nil, err
	}
	m, err := dynamicInput(raw)
	if err != nil {
		return nil, fmt.Errorf("face model %s: %w", model, err)
	}
	if err := status(ort.createSession(env, unsafe.Pointer(&m[0]), uintptr(len(m)), opts, &d.sess)); err != nil {
		return nil, fmt.Errorf("face model %s: %w", model, err)
	}
	if err := status(ort.createCPUMem(1, 0, &d.mem)); err != nil { // arena, default
		return nil, err
	}
	cstr := func(s string) uintptr {
		b := append([]byte(s), 0)
		d.names = append(d.names, b)
		return uintptr(unsafe.Pointer(&b[0]))
	}
	d.in = []uintptr{cstr("input")}
	for _, k := range []string{"cls", "obj", "bbox", "kps"} {
		for _, s := range strides {
			d.out = append(d.out, cstr(fmt.Sprintf("%s_%d", k, s)))
		}
	}
	detOne = d
	return d, nil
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

var strides = []int{8, 16, 32}

// box = satu wajah dari YuNet, dalam piksel frame kerja: x,y,w,h + 5 titik
// (mata kanan, mata kiri, hidung, sudut mulut kanan, sudut mulut kiri).
type box struct {
	x, y, w, h, score float64
	kps               [10]float64
}

// detect menjalankan YuNet pada satu frame BGR (w×h, 3 byte per piksel).
// Pra- dan pascaprosesnya sama dengan cv::FaceDetectorYN (OpenCV 4.x): frame
// dilapisi nol sampai kelipatan 32, skor = √(cls·obj), lalu NMS IoU 0,3.
// Diuji sama persis dengan OpenCV pada podcast 720p (58 wajah, 20 frame).
func (d *detector) detect(bgr []byte, w, h int, blob []float32, thr float64) ([]box, error) {
	pw, ph := (w+31)/32*32, (h+31)/32*32
	plane := pw * ph
	clear(blob)
	for y := 0; y < h; y++ {
		row := bgr[y*w*3:]
		for x := 0; x < w; x++ {
			o := y*pw + x
			blob[o] = float32(row[x*3])
			blob[plane+o] = float32(row[x*3+1])
			blob[2*plane+o] = float32(row[x*3+2])
		}
	}
	shape := []int64{1, 3, int64(ph), int64(pw)}
	var in uintptr
	if err := status(ort.createTensor(d.mem, unsafe.Pointer(&blob[0]), uintptr(len(blob)*4), &shape[0], 4, 1, &in)); err != nil { // 1 = float
		return nil, err
	}
	defer ort.releaseValue(in)
	outs := make([]uintptr, len(d.out))
	err := status(ort.run(d.sess, 0, &d.in[0], &in, 1, &d.out[0], uintptr(len(d.out)), &outs[0]))
	runtime.KeepAlive(blob)
	runtime.KeepAlive(d)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, v := range outs {
			if v != 0 {
				ort.releaseValue(v)
			}
		}
	}()
	tensor := func(i int) ([]float32, error) {
		var p unsafe.Pointer
		var info, n uintptr
		if err := status(ort.getData(outs[i], &p)); err != nil {
			return nil, err
		}
		if err := status(ort.getShape(outs[i], &info)); err != nil {
			return nil, err
		}
		defer ort.releaseShape(info)
		if err := status(ort.dimsCount(info, &n)); err != nil || n == 0 {
			return nil, fmt.Errorf("face model: bad output shape: %v", err)
		}
		dim := make([]int64, n)
		if err := status(ort.dims(info, &dim[0], n)); err != nil {
			return nil, err
		}
		cnt := int64(1)
		for _, v := range dim {
			cnt *= v
		}
		return unsafe.Slice((*float32)(p), cnt), nil
	}
	var found []box
	ns := len(strides)
	for si, stride := range strides {
		var t [4][]float32
		for k := range t {
			if t[k], err = tensor(k*ns + si); err != nil {
				return nil, err
			}
		}
		cls, obj, bb, kp := t[0], t[1], t[2], t[3]
		cols, rows := pw/stride, ph/stride
		if len(cls) < rows*cols || len(bb) < rows*cols*4 || len(kp) < rows*cols*10 {
			return nil, fmt.Errorf("face model: output %d is smaller than %dx%d", stride, cols, rows)
		}
		s := float64(stride)
		for r := 0; r < rows; r++ {
			for c := 0; c < cols; c++ {
				i := r*cols + c
				sc := math.Sqrt(clamp(float64(cls[i]), 0, 1) * clamp(float64(obj[i]), 0, 1))
				if sc < thr {
					continue
				}
				cx, cy := (float64(c)+float64(bb[i*4]))*s, (float64(r)+float64(bb[i*4+1]))*s
				bw, bh := math.Exp(float64(bb[i*4+2]))*s, math.Exp(float64(bb[i*4+3]))*s
				b := box{x: cx - bw/2, y: cy - bh/2, w: bw, h: bh, score: sc}
				for k := 0; k < 5; k++ {
					b.kps[2*k] = (float64(kp[i*10+2*k]) + float64(c)) * s
					b.kps[2*k+1] = (float64(kp[i*10+2*k+1]) + float64(r)) * s
				}
				found = append(found, b)
			}
		}
	}
	return nms(found, 0.3), nil
}

// nms membuang kotak yang bertumpuk (IoU > thr) dengan kotak berskor lebih tinggi.
func nms(bs []box, thr float64) []box {
	sort.SliceStable(bs, func(i, j int) bool { return bs[i].score > bs[j].score })
	var keep []box
	for _, a := range bs {
		ok := true
		for _, b := range keep {
			ix := max(0, min(a.x+a.w, b.x+b.w)-max(a.x, b.x))
			iy := max(0, min(a.y+a.h, b.y+b.h)-max(a.y, b.y))
			in := ix * iy
			if in/(a.w*a.h+b.w*b.h-in) > thr {
				ok = false
				break
			}
		}
		if ok {
			keep = append(keep, a)
		}
	}
	return keep
}

// dynamicInput membuka kunci ukuran masukan model (YuNet 2023mar dikunci
// 1×3×640×640; OpenCV diam-diam mengubahnya, ONNX Runtime tidak). Tinggi &
// lebar masukan diganti dimensi bernama "h"/"w" — cukup itu: Reshape di dalam
// model memakai -1. Dikerjakan di memori, jadi berkas aslinya (dan sidik
// jarinya di resep setup) tetap utuh.
//
// Jalurnya: ModelProto.graph(7) → GraphProto.input(11) → ValueInfoProto.type(2)
// → TypeProto.tensor_type(1) → shape(2) → dim(1).
func dynamicInput(model []byte) ([]byte, error) {
	done := false
	out, err := pbRewrite(model, []int{7, 11, 2, 1, 2}, func(shape []byte) ([]byte, error) {
		if done { // hanya masukan pertama
			return shape, nil
		}
		done = true
		i := 0
		return pbRewriteField(shape, 1, func(dim []byte) ([]byte, error) {
			i++
			switch i {
			case 3:
				return pbString(2, "h"), nil
			case 4:
				return pbString(2, "w"), nil
			}
			return dim, nil
		})
	})
	if err == nil && !done {
		err = errors.New("no graph input found")
	}
	return out, err
}

// pbRewrite menelusuri protobuf mengikuti path nomor field (semuanya pesan
// bersarang) dan mengganti isi pesan di ujungnya dengan hasil f.
func pbRewrite(msg []byte, path []int, f func([]byte) ([]byte, error)) ([]byte, error) {
	if len(path) == 0 {
		return f(msg)
	}
	return pbRewriteField(msg, path[0], func(sub []byte) ([]byte, error) {
		return pbRewrite(sub, path[1:], f)
	})
}

// pbRewriteField mengganti setiap field LEN bernomor num di msg dengan hasil f
// (f menerima & mengembalikan ISI field, tanpa tag/panjang); field lain disalin.
func pbRewriteField(msg []byte, num int, f func([]byte) ([]byte, error)) ([]byte, error) {
	out := make([]byte, 0, len(msg))
	for i := 0; i < len(msg); {
		start := i
		tag, n := pbVarint(msg[i:])
		if n == 0 {
			return nil, errors.New("bad protobuf")
		}
		i += n
		var body []byte
		switch tag & 7 {
		case 0:
			_, n = pbVarint(msg[i:])
			if n == 0 {
				return nil, errors.New("bad protobuf varint")
			}
			i += n
		case 1:
			i += 8
		case 5:
			i += 4
		case 2:
			l, n := pbVarint(msg[i:])
			if n == 0 || i+n+int(l) > len(msg) {
				return nil, errors.New("bad protobuf length")
			}
			i += n
			body = msg[i : i+int(l)]
			i += int(l)
		default:
			return nil, fmt.Errorf("protobuf wire type %d not supported", tag&7)
		}
		if i > len(msg) {
			return nil, errors.New("truncated protobuf")
		}
		if tag&7 == 2 && int(tag>>3) == num {
			nb, err := f(body)
			if err != nil {
				return nil, err
			}
			out = append(out, pbAppendVarint(nil, uint64(num)<<3|2)...)
			out = append(out, pbAppendVarint(nil, uint64(len(nb)))...)
			out = append(out, nb...)
			continue
		}
		out = append(out, msg[start:i]...)
	}
	return out, nil
}

func pbVarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i] < 0x80 {
			return v, i + 1
		}
	}
	return 0, 0
}

func pbAppendVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func pbString(num int, s string) []byte {
	b := pbAppendVarint(nil, uint64(num)<<3|2)
	b = pbAppendVarint(b, uint64(len(s)))
	return append(b, s...)
}
