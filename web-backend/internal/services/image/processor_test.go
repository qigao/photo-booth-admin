package image

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Helper to create a dummy image with known properties
func createTestImage(width, height int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	// Fill with something so it's not transparent/black if format matters
	for x := 0; x < width; x++ {
		for y := 0; y < height; y++ {
			img.Set(x, y, color.RGBA{255, 0, 0, 255})
		}
	}

	buf := new(bytes.Buffer)
	jpeg.Encode(buf, img, nil)
	return buf.Bytes()
}

func TestProcessor_Process(t *testing.T) {
	processor := NewProcessor()

	width, height := 800, 600
	imgData := createTestImage(width, height)
	reader := bytes.NewReader(imgData)

	original, meta, err := processor.Process(reader)

	assert.NoError(t, err)
	assert.NotNil(t, original)
	assert.NotNil(t, meta)

	// Check Metadata
	assert.Equal(t, width, meta.Width)
	assert.Equal(t, height, meta.Height)
	assert.Equal(t, "jpeg", meta.Format)
	assert.Greater(t, meta.Size, int64(0))
	assert.NotEmpty(t, meta.Placeholder)

}

func TestSuggestTags(t *testing.T) {
	processor := NewProcessor()

	tests := []struct {
		name     string
		meta     *Metadata
		expected []string
	}{
		{
			name:     "High Res",
			meta:     &Metadata{Width: 4000, Height: 3000},
			expected: []string{"High Res"},
		},
		{
			name:     "Panorama",
			meta:     &Metadata{Width: 2000, Height: 1000}, // Ratio 2.0 > 1.8
			expected: []string{"Panorama"},
		},
		{
			name:     "Portrait",
			meta:     &Metadata{Width: 1000, Height: 2000}, // Ratio 0.5 < 0.7
			expected: []string{"Portrait"},
		},
		{
			name: "Geotagged",
			meta: &Metadata{
				Latitude:  new(float64),
				Longitude: new(float64),
			},
			expected: []string{"Geotagged"},
		},
		{
			name: "Night Time",
			meta: &Metadata{
				EXIF: map[string]interface{}{
					"date_time": time.Date(2023, 1, 1, 22, 0, 0, 0, time.UTC), // 10 PM
				},
			},
			expected: []string{"Night", "Winter"}, // Jan is Winter
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tags := processor.suggestTags(tt.meta)
			for _, exp := range tt.expected {
				assert.Contains(t, tags, exp)
			}
		})
	}
}
