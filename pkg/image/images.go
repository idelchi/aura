package image

import (
	"errors"
	"image"
	"strings"

	"github.com/idelchi/godyl/pkg/path/file"
)

type Images []Image

func (is Images) Compress(dimension, quality int) (Images, error) {
	var compressed Images

	for _, img := range is {
		cImg, err := img.Compress(dimension, quality)
		if err != nil {
			return nil, err
		}

		compressed = append(compressed, cImg)
	}

	return compressed, nil
}

// Load reads the file at path and returns compressed images and the original pixel size (zero for PDFs).
// For PDFs, returns one image per page. For regular images, returns a single-element slice.
func Load(path string, dimension, quality int, crop *Crop) (Images, image.Point, error) {
	ext := file.New(path).Extension()

	if strings.EqualFold(ext, "pdf") {
		if crop != nil {
			return nil, image.Point{}, errors.New("crop requires an image, not a PDF")
		}
		imgs, err := FromPDF(path)
		if err != nil {
			return nil, image.Point{}, err
		}

		pages, err := imgs.Compress(dimension, quality)
		return pages, image.Point{}, err
	}

	img, err := New(path)
	if err != nil {
		return nil, image.Point{}, err
	}

	compressed, size, err := img.compress(dimension, quality, crop)
	if err != nil {
		return nil, image.Point{}, err
	}

	return Images{compressed}, size, nil
}
