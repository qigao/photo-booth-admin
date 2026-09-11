package image

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"time"

	"github.com/disintegration/imaging"
	"github.com/rwcarlsen/goexif/exif"
)

type Metadata struct {
	Width       int
	Height      int
	Format      string
	Size        int64
	EXIF        map[string]interface{}
	Placeholder string
	Latitude    *float64
	Longitude   *float64
	Tags        []string
}

type Processor struct{}

func NewProcessor() *Processor {
	return &Processor{}
}

func (p *Processor) Process(reader io.Reader) ([]byte, *Metadata, error) {
	// Read full image into memory (for processing)
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read image: %w", err)
	}

	// 1. Extract dimensions and format
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to decode image: %w", err)
	}

	bounds := img.Bounds()
	meta := &Metadata{
		Width:  bounds.Dx(),
		Height: bounds.Dy(),
		Format: format,
		Size:   int64(len(data)),
		EXIF:   make(map[string]interface{}),
	}

	// 2. Extract EXIF
	x, err := exif.Decode(bytes.NewReader(data))
	if err == nil {
		// Basic EXIF extraction - can be expanded
		if lat, long, err := x.LatLong(); err == nil {
			meta.Latitude = &lat
			meta.Longitude = &long
			meta.EXIF["latitude"] = lat
			meta.EXIF["longitude"] = long
		}
		if tm, err := x.DateTime(); err == nil {
			meta.EXIF["date_time"] = tm
		}
	}

	// 3. Generate tiny placeholder for blurred loading
	placeholder := imaging.Resize(img, 20, 0, imaging.Lanczos)
	pBuf := new(bytes.Buffer)
	_ = imaging.Encode(pBuf, placeholder, imaging.JPEG, imaging.JPEGQuality(30))
	meta.Placeholder = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(pBuf.Bytes())

	// 4. Generate Smart Tags
	meta.Tags = p.suggestTags(meta)

	return data, meta, nil
}

func (p *Processor) suggestTags(meta *Metadata) []string {
	tags := []string{}

	// Resolution tags
	if meta.Width > 3000 || meta.Height > 3000 {
		tags = append(tags, "High Res")
	}

	// Aspect ratio tags
	if meta.Height > 0 {
		ratio := float64(meta.Width) / float64(meta.Height)
		if ratio > 1.8 {
			tags = append(tags, "Panorama")
		} else if ratio < 0.7 {
			tags = append(tags, "Portrait")
		}
	}

	// GPS tags
	if meta.Latitude != nil && meta.Longitude != nil {
		tags = append(tags, "Geotagged")
	}

	// Time-based tags (using EXIF date if available)
	if val, ok := meta.EXIF["date_time"]; ok {
		if dt, ok := val.(time.Time); ok {
			hour := dt.Hour()
			if hour >= 5 && hour < 8 {
				tags = append(tags, "Golden Hour")
			} else if hour >= 20 || hour < 5 {
				tags = append(tags, "Night")
			}

			month := dt.Month()
			if month >= 6 && month <= 8 {
				tags = append(tags, "Summer")
			} else if month == 12 || month <= 2 {
				tags = append(tags, "Winter")
			}
		}
	}

	return tags
}

// Transform applies multiple operations to an image
func (p *Processor) Transform(data []byte, ops map[string]interface{}) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to decode: %w", err)
	}

	// Apply operations in order
	if rotate, ok := ops["rotate"].(float64); ok && rotate != 0 {
		img = imaging.Rotate(img, rotate, image.Transparent)
	}

	if brightness, ok := ops["brightness"].(float64); ok && brightness != 0 {
		img = imaging.AdjustBrightness(img, brightness)
	}

	if contrast, ok := ops["contrast"].(float64); ok && contrast != 0 {
		img = imaging.AdjustContrast(img, contrast)
	}

	if saturation, ok := ops["saturation"].(float64); ok && saturation != 0 {
		img = imaging.AdjustSaturation(img, saturation)
	}

	if flip, ok := ops["flip"].(string); ok {
		if flip == "horizontal" {
			img = imaging.FlipH(img)
		} else if flip == "vertical" {
			img = imaging.FlipV(img)
		}
	}

	// Crop if requested
	if crop, ok := ops["crop"].(map[string]interface{}); ok {
		x := int(crop["x"].(float64))
		y := int(crop["y"].(float64))
		w := int(crop["width"].(float64))
		h := int(crop["height"].(float64))
		img = imaging.Crop(img, image.Rect(x, y, x+w, y+h))
	}

	buf := new(bytes.Buffer)
	err = imaging.Encode(buf, img, imaging.JPEG)
	if err != nil {
		return nil, fmt.Errorf("failed to encode: %w", err)
	}

	return buf.Bytes(), nil
}
