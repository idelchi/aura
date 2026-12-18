package image

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/idelchi/godyl/pkg/path/file"
)

// Image represents a collection of image byte slices.
type Image []byte

// New reads the image file from the given path and returns its raw bytes.
func New(path string) (Image, error) {
	data, err := file.New(path).Read()
	if err != nil {
		return nil, err
	}

	return Image(data), nil
}

// Crop selects a rectangle in original pixels, before downscaling.
type Crop struct {
	X      int `json:"x" jsonschema:"required,minimum=0"`
	Y      int `json:"y" jsonschema:"required,minimum=0"`
	Width  int `json:"width" jsonschema:"required,minimum=1"`
	Height int `json:"height" jsonschema:"required,minimum=1"`
}

func (i Image) Compress(dimension, quality int) (Image, error) {
	out, _, err := i.compress(dimension, quality, nil)
	return out, err
}

func (i Image) compress(dimension, quality int, crop *Crop) (Image, image.Point, error) {
	if dimension < 1 {
		dimension = 384
	}

	if quality < 1 || quality > 100 {
		quality = 75
	}

	src, _, err := image.Decode(bytes.NewReader(i))
	if err != nil {
		return nil, image.Point{}, fmt.Errorf("decoding image: %w", err)
	}

	size := src.Bounds().Size()
	if crop != nil {
		b := src.Bounds()
		if crop.X < 0 || crop.Y < 0 || crop.Width <= 0 || crop.Height <= 0 ||
			crop.X > b.Dx()-crop.Width || crop.Y > b.Dy()-crop.Height {
			return nil, image.Point{}, fmt.Errorf("crop outside %dx%d image", b.Dx(), b.Dy())
		}
		dst := image.NewRGBA(image.Rect(0, 0, crop.Width, crop.Height))
		draw.Draw(dst, dst.Bounds(), src, b.Min.Add(image.Pt(crop.X, crop.Y)), draw.Src)
		src = dst
	}
	src = resizeImage(src, dimension)

	var buf bytes.Buffer

	err = jpeg.Encode(&buf, src, &jpeg.Options{Quality: quality})
	if err != nil {
		return nil, image.Point{}, fmt.Errorf("encoding jpeg: %w", err)
	}

	return Image(buf.Bytes()), size, nil
}

func (i Image) Save(path string) error {
	return file.New(path).Write(i)
}

func resizeImage(src image.Image, maxDim int) image.Image {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()

	if w <= maxDim && h <= maxDim {
		return src
	}

	var newW, newH int

	if w > h {
		newW = maxDim
		newH = max(1, h*maxDim/w)
	} else {
		newH = maxDim
		newW = max(1, w*maxDim/h)
	}

	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	draw.BiLinear.Scale(dst, dst.Rect, src, bounds, draw.Over, nil)

	return dst
}
