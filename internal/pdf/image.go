package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
)

// Image is an image XObject written to the document.
type Image struct {
	ref    Ref
	Width  int
	Height int
}

// AddJPEGFile embeds a JPEG file as is (DCTDecode), without decoding it.
func (w *Writer) AddJPEGFile(path string) (*Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cfg, err := jpeg.DecodeConfig(f)
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var cs, decode string
	switch cfg.ColorModel {
	case color.GrayModel:
		cs = "/DeviceGray"
	case color.CMYKModel:
		// Adobe CMYK JPEGs are stored inverted.
		cs, decode = "/DeviceCMYK", "/Decode[1 0 1 0 1 0 1 0]"
	default:
		cs = "/DeviceRGB"
	}
	img := &Image{ref: w.alloc(), Width: cfg.Width, Height: cfg.Height}
	dict := fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace%s/BitsPerComponent 8/Filter/DCTDecode%s",
		cfg.Width, cfg.Height, cs, decode)
	if _, err := w.copyStream(img.ref, dict, f); err != nil {
		return nil, err
	}
	return img, nil
}

// AddImage embeds a decoded image (RGB, with an alpha mask when the image
// is not opaque), Flate-compressed.
func (w *Writer) AddImage(src image.Image) (*Image, error) {
	b := src.Bounds()
	width, height := b.Dx(), b.Dy()
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("empty image")
	}
	rgb := make([]byte, 0, width*height*3)
	alpha := make([]byte, 0, width*height)
	opaque := true
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			rgb = append(rgb, c.R, c.G, c.B)
			alpha = append(alpha, c.A)
			if c.A != 0xFF {
				opaque = false
			}
		}
	}
	img := &Image{ref: w.alloc(), Width: width, Height: height}
	var smask string
	if !opaque {
		maskRef := w.alloc()
		w.writeStream(maskRef, fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace/DeviceGray/BitsPerComponent 8", width, height), alpha, true)
		smask = "/SMask " + maskRef.String()
	}
	w.writeStream(img.ref, fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace/DeviceRGB/BitsPerComponent 8%s", width, height, smask), rgb, true)
	return img, w.err
}

// EmbeddedFile is a file attached to the document.
type EmbeddedFile struct {
	spec Ref
	Size int64
}

// EmbedFile attaches a file from disk. name is shown in the viewer's
// attachments panel and must be unique within the document.
func (w *Writer) EmbedFile(path, name, mime, description string) (*EmbeddedFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	streamRef := w.alloc()
	dict := "/Type/EmbeddedFile"
	if mime != "" {
		dict += "/Subtype/" + pdfName(mime)
	}
	dict += fmt.Sprintf("/Params<</Size %d/ModDate %s>>", st.Size(), pdfDate(st.ModTime()))
	var r io.Reader = f
	if compressible(path) {
		var buf bytes.Buffer
		zw, _ := zlib.NewWriterLevel(&buf, zlib.DefaultCompression)
		if _, err := io.Copy(zw, f); err != nil {
			return nil, err
		}
		_ = zw.Close()
		r = &buf
		dict += "/Filter/FlateDecode"
	}
	if _, err := w.copyStream(streamRef, dict, r); err != nil {
		return nil, err
	}
	spec := w.alloc()
	base := filepath.Base(name)
	w.writeObj(spec, fmt.Sprintf("<</Type/Filespec/F %s/UF %s/Desc %s/EF<</F %s/UF %s>>>>",
		textString(base), textString(base), textString(description), streamRef, streamRef))
	w.embedded = append(w.embedded, namedRef{name: name, ref: spec})
	return &EmbeddedFile{spec: spec, Size: st.Size()}, nil
}

// compressible reports whether a file is worth compressing (small text-like
// files); media formats are already compressed and stored as is.
func compressible(path string) bool {
	switch filepath.Ext(path) {
	case ".txt", ".vcard", ".vcf", ".json", ".xml", ".html", ".csv", ".md", ".log", ".tgs":
		st, err := os.Stat(path)
		return err == nil && st.Size() < 64<<20
	}
	return false
}
