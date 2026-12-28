package main

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"runtime"

	"golang.org/x/image/draw"
)

const (
	maxFileBytes = 10 << 20
	maxPixels    = 16_000_000
	maxSide      = 65_535 // the resize's working memory grows with the height, so a very thin image needs a limit too
	maxWebEdge   = 1000
)

var errUnacceptable = errors.New("not a JPEG or PNG of at most 16 million pixels and 65,535 on a side")

// webVersion re-encodes an original at no more than 1,000px, which also drops all its metadata.
func webVersion(original []byte) ([]byte, string, error) {
	var decode func(*bytes.Reader) (image.Image, error)
	var decodeConfig func(*bytes.Reader) (image.Config, error)
	switch http.DetectContentType(original) {
	case "image/jpeg":
		decode = func(r *bytes.Reader) (image.Image, error) { return jpeg.Decode(r) }
		decodeConfig = func(r *bytes.Reader) (image.Config, error) { return jpeg.DecodeConfig(r) }
	case "image/png":
		decode = func(r *bytes.Reader) (image.Image, error) { return png.Decode(r) }
		decodeConfig = func(r *bytes.Reader) (image.Config, error) { return png.DecodeConfig(r) }
	default:
		return nil, "", errUnacceptable
	}
	// Check the size from the header, before decoding allocates memory for it.
	config, err := decodeConfig(bytes.NewReader(original))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > maxSide || config.Height > maxSide || config.Width > maxPixels/config.Height {
		return nil, "", errUnacceptable
	}
	source, err := decode(bytes.NewReader(original))
	if err != nil {
		return nil, "", errUnacceptable
	}

	// Free the decoder's working memory before the resize needs more. A progressive JPEG's is large.
	runtime.GC()

	opaque := true
	if o, ok := source.(interface{ Opaque() bool }); ok {
		opaque = o.Opaque()
	}

	width, height := config.Width, config.Height
	if longest := max(width, height); longest > maxWebEdge {
		width, height = max(1, width*maxWebEdge/longest), max(1, height*maxWebEdge/longest)
	}
	resized := image.NewRGBA(image.Rect(0, 0, width, height))
	scaler := draw.Interpolator(draw.CatmullRom)
	if width == config.Width && height == config.Height {
		scaler = draw.NearestNeighbor
	}
	scaler.Scale(resized, resized.Bounds(), source, source.Bounds(), draw.Src, nil)

	output := &bytes.Buffer{}
	if opaque {
		err = jpeg.Encode(output, resized, &jpeg.Options{Quality: 85})
		return output.Bytes(), "image/jpeg", err
	}
	err = png.Encode(output, resized)
	return output.Bytes(), "image/png", err
}
