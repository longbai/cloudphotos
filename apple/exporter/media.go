package exporter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple/photos"
)

// Processing controls optional export transformations and bookkeeping.
type Processing struct {
	JPEG, FixOrientation, Preview, PreviewIfMissing, Thumbnail, AAE, SkipBursts bool
	Quality                                                                     int
	JPEGExt                                                                     string
	Hardlink, Touch, OnlyNew, ForceUpdate, Cleanup, Progress, ContinueOnError   bool
	Retry                                                                       int
	RetryWait                                                                   time.Duration
	Report, PostCommand                                                         string
	FinderTags                                                                  bool
	Xattrs                                                                      []string
}

func (o Options) validate() error {
	if o.Retry < 0 || o.RetryWait < 0 || o.Quality < 0 || o.Quality > 100 {
		return fmt.Errorf("invalid quality or retry settings")
	}
	if o.JPEGExt != "" && o.JPEGExt != "jpg" && o.JPEGExt != "jpeg" {
		return fmt.Errorf("JPEG extension must be jpg or jpeg")
	}
	if o.Hardlink && (o.JPEG || o.FixOrientation || o.Touch || o.ExifTool || o.Preview || o.Thumbnail || o.Download != nil || o.FinderTags || len(o.Xattrs) > 0 || o.PostCommand != "") {
		return fmt.Errorf("hard links require unmodified local files")
	}
	if o.OnlyNew && o.ForceUpdate {
		return fmt.Errorf("cannot combine --only-new and --force-update")
	}
	if (o.FinderTags || len(o.Xattrs) > 0) && runtime.GOOS != "darwin" {
		return fmt.Errorf("Finder attributes require macOS")
	}
	return nil
}

func (o Options) transform(a photos.Asset) bool {
	return a.Resource == "preview" || a.Resource == "thumbnail" || (o.JPEG || o.FixOrientation) && !a.Movie && (a.Resource == "original" || a.Resource == "edited")
}

// Decode common formats in Go. Use the platform converter for HEIC/RAW and video frames.
func convert(path, dir string, a photos.Asset, quality int, fix bool) (string, error) {
	if quality == 0 {
		quality = 92
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	im, _, decodeErr := image.Decode(f)
	f.Close()
	if decodeErr != nil {
		intermediate := filepath.Join(dir, "decoded.png")
		var cmd *exec.Cmd
		if runtime.GOOS == "darwin" && !a.Movie {
			cmd = exec.Command("/usr/bin/sips", "-s", "format", "png", path, "--out", intermediate)
		} else {
			cmd = exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-protocol_whitelist", "file,pipe", "-i", path, "-frames:v", "1", intermediate)
		}
		if b, e := cmd.CombinedOutput(); e != nil {
			return "", fmt.Errorf("conversion failed: %w %s", e, b)
		}
		f, err = os.Open(intermediate)
		if err != nil {
			return "", err
		}
		im, _, err = image.Decode(f)
		f.Close()
		if err != nil {
			return "", err
		}
	}
	edge := 0
	if a.Resource == "preview" {
		edge = 2048
	} else if a.Resource == "thumbnail" {
		edge = 320
	}
	orientation := 1
	if fix && decodeErr == nil {
		orientation = a.Orientation
	}
	im = resize(im, edge, orientation)
	dest := filepath.Join(dir, "converted.jpg")
	out, err := os.Create(dest)
	if err != nil {
		return "", err
	}
	err = jpeg.Encode(out, im, &jpeg.Options{Quality: quality})
	closeErr := out.Close()
	if err != nil {
		return "", err
	}
	return dest, closeErr
}
func resize(src image.Image, edge, orientation int) image.Image {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	width, height := w, h
	if orientation >= 5 && orientation <= 8 {
		width, height = h, w
	}
	dw, dh := width, height
	if edge > 0 && max(width, height) > edge {
		dw = max(1, width*edge/max(width, height))
		dh = max(1, height*edge/max(width, height))
	}
	if dw == width && dh == height && orientation <= 1 {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			i, j := x*width/dw, y*height/dh
			switch orientation {
			case 2:
				i = w - 1 - i
			case 3:
				i, j = w-1-i, h-1-j
			case 4:
				j = h - 1 - j
			case 5:
				i, j = j, i
			case 6:
				i, j = j, h-1-i
			case 7:
				i, j = w-1-j, h-1-i
			case 8:
				i, j = w-1-j, i
			}
			c := color.RGBAModel.Convert(src.At(bounds.Min.X+i, bounds.Min.Y+j)).(color.RGBA)
			dst.SetRGBA(x, y, c)
		}
	}
	return dst
}

func (o Options) after(dest string, a photos.Asset) error {
	if o.Touch && !a.Date.IsZero() {
		if err := os.Chtimes(dest, a.Date, a.Date); err != nil {
			return err
		}
	}
	if o.FinderTags && len(a.Keywords) > 0 {
		// Build a binary property list using the macOS plutil tool.
		data, err := finderTags(a.Keywords)
		if err != nil {
			return err
		}
		if b, err := exec.Command("/usr/bin/xattr", "-wx", "com.apple.metadata:_kMDItemUserTags", fmt.Sprintf("%x", data), dest).CombinedOutput(); err != nil {
			return fmt.Errorf("finder tags: %w %s", err, b)
		}
	}
	for _, item := range o.Xattrs {
		k, t, ok := strings.Cut(item, "=")
		if !ok || k == "" {
			return fmt.Errorf("expected attribute=template")
		}
		value, err := RenderText(t, a)
		if err != nil {
			return err
		}
		if b, err := exec.Command("/usr/bin/xattr", "-w", k, value, dest).CombinedOutput(); err != nil {
			return fmt.Errorf("xattr: %w %s", err, b)
		}
	}
	if o.PostCommand != "" {
		cmd := exec.Command(o.PostCommand, dest, a.UUID)
		if b, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("post-command: %w %s", err, b)
		}
	}
	return nil
}

func finderTags(tags []string) ([]byte, error) {
	data, err := json.Marshal(tags)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/usr/bin/plutil", "-convert", "binary1", "-o", "-", "-")
	cmd.Stdin = bytes.NewReader(data)
	return cmd.Output()
}
