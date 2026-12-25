// Package vision reads the infrared camera and turns a face into numbers.
package vision

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"faceunlock/internal/core"

	"gocv.io/x/gocv"
	"golang.org/x/sys/unix"
)

const (
	vidiocEnumFmt = 0xC0405602
	fourccGrey    = 0x59455247
	width         = 640
	height        = 360
	// Infrared cameras of this kind also send frames with the light off.
	darkMean = 15
	// A face narrower than this is too far away to compare.
	minFace = 80
)

// FindIR returns the number of the first video device that offers only
// greyscale, which is how infrared cameras show themselves.
func FindIR() (int, error) {
	paths, _ := filepath.Glob("/dev/video*")
	best := -1
	for _, p := range paths {
		n, err := strconv.Atoi(strings.TrimPrefix(p, "/dev/video"))
		if err == nil && greyOnly(p) && (best < 0 || n < best) {
			best = n
		}
	}
	if best < 0 {
		return 0, errors.New("no infrared camera found")
	}
	return best, nil
}

func greyOnly(path string) bool {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	formats := 0
	for i := uint32(0); ; i++ {
		var desc [64]byte
		binary.NativeEndian.PutUint32(desc[0:], i)
		binary.NativeEndian.PutUint32(desc[4:], 1) // video capture
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), vidiocEnumFmt, uintptr(unsafe.Pointer(&desc[0])))
		if errno != 0 {
			break
		}
		if binary.NativeEndian.Uint32(desc[44:]) != fourccGrey {
			return false
		}
		formats++
	}
	return formats > 0
}

// Engine holds the models. It is not safe for use from two goroutines.
type Engine struct {
	detector   gocv.FaceDetectorYN
	recognizer gocv.FaceRecognizerSF
}

func NewEngine(modelDir string) (*Engine, error) {
	det := filepath.Join(modelDir, "face_detection_yunet_2023mar.onnx")
	rec := filepath.Join(modelDir, "face_recognition_sface_2021dec.onnx")
	for _, p := range []string{det, rec} {
		if _, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("model missing: %w", err)
		}
	}
	return &Engine{
		detector:   gocv.NewFaceDetectorYNWithParams(det, "", image.Pt(width, height), 0.85, 0.3, 50, 0, 0),
		recognizer: gocv.NewFaceRecognizerSF(rec, ""),
	}, nil
}

type Camera struct {
	cap *gocv.VideoCapture
}

func OpenCamera(n int) (*Camera, error) {
	c, err := gocv.OpenVideoCaptureWithAPI(n, gocv.VideoCaptureV4L2)
	if err != nil {
		return nil, errors.New("camera cannot be opened")
	}
	c.Set(gocv.VideoCaptureFOURCC, c.ToCodec("GREY"))
	c.Set(gocv.VideoCaptureFrameWidth, width)
	c.Set(gocv.VideoCaptureFrameHeight, height)
	return &Camera{c}, nil
}

func (c *Camera) Close() { c.cap.Close() }

// Frame is one lit picture. Shot is nil when no usable face is in it.
type Frame struct {
	JPEG  []byte
	Shot  []float32
	Crop  []byte      // aligned grey face, for blink detection
	Marks core.Points // landmarks, for head turn detection
}

// ErrDark means the infrared light is off or the shutter is closed.
var ErrDark = errors.New("infrared picture is black: check the camera shutter and infrared light")

// Next reads until a lit frame arrives and looks for one face in it.
func (e *Engine) Next(c *Camera, preview bool) (Frame, error) {
	raw := gocv.NewMat()
	defer raw.Close()
	for range 15 {
		if !c.cap.Read(&raw) || raw.Empty() {
			return Frame{}, errors.New("camera stopped sending pictures")
		}
		m := raw.Mean()
		if m.Val1 < darkMean {
			continue
		}
		return e.look(raw, preview)
	}
	return Frame{}, ErrDark
}

func (e *Engine) look(raw gocv.Mat, preview bool) (Frame, error) {
	var out Frame
	img := raw
	if raw.Channels() == 1 {
		img = gocv.NewMat()
		defer img.Close()
		gocv.CvtColor(raw, &img, gocv.ColorGrayToBGR)
	}
	if preview {
		buf, err := gocv.IMEncode(gocv.JPEGFileExt, img)
		if err != nil {
			return out, err
		}
		out.JPEG = append([]byte(nil), buf.GetBytes()...)
		buf.Close()
	}
	faces := gocv.NewMat()
	defer faces.Close()
	e.detector.SetInputSize(image.Pt(img.Cols(), img.Rows()))
	e.detector.Detect(img, &faces)
	// Exactly one face: two people in the picture is not a clear request.
	if faces.Empty() || faces.Rows() != 1 || faces.GetFloatAt(0, 2) < minFace {
		return out, nil
	}
	aligned, feature := gocv.NewMat(), gocv.NewMat()
	defer aligned.Close()
	defer feature.Close()
	e.recognizer.AlignCrop(img, faces, &aligned)
	e.recognizer.Feature(aligned, &feature)
	data, err := feature.DataPtrFloat32()
	if err != nil {
		return out, err
	}
	out.Shot = append([]float32(nil), data...)
	// The detector gives the box, then x and y of each landmark.
	for i := range out.Marks {
		out.Marks[i] = [2]float64{float64(faces.GetFloatAt(0, 4+2*i)), float64(faces.GetFloatAt(0, 5+2*i))}
	}
	grey := gocv.NewMat()
	defer grey.Close()
	gocv.CvtColor(aligned, &grey, gocv.ColorBGRToGray)
	out.Crop = grey.ToBytes()
	return out, nil
}

// newFrame is for tests that read the camera directly.
func newFrame() gocv.Mat { return gocv.NewMat() }
