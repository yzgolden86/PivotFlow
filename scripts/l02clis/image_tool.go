package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/tidwall/gjson"
)

func imageToolCase(model string) bool {
	return strings.HasSuffix(model, "-image-tool")
}

func imageToolFixture() *image.RGBA {
	fixture := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for row := range 8 {
		for column := range 8 {
			fixture.SetRGBA(column, row, color.RGBA{R: byte(column * 31), G: byte(row * 31), B: 111, A: 255})
		}
	}
	return fixture
}

func writeImageToolFixture(directory string) error {
	var data bytes.Buffer
	if err := png.Encode(&data, imageToolFixture()); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "pf-tool.png"), data.Bytes(), 0o600)
}

func matchesImageFixture(encoded string) bool {
	if len(encoded) > 8192 {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return false
	}
	config, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || config.Width != 8 || config.Height != 8 {
		return false
	}
	actual, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	expected := imageToolFixture()
	for row := range config.Height {
		for column := range config.Width {
			if color.RGBAModel.Convert(actual.At(column, row)) != expected.RGBAAt(column, row) {
				return false
			}
		}
	}
	return true
}

func validImageResult(output gjson.Result) bool {
	if !output.IsArray() || len(output.Array()) != 1 {
		return false
	}
	switch output.Get("0.type").String() {
	case "input_image":
		encoded, ok := strings.CutPrefix(output.Get("0.image_url").String(), "data:image/png;base64,")
		return ok && matchesImageFixture(encoded)
	case "image":
		return output.Get("0.source.type").String() == "base64" && output.Get("0.source.media_type").String() == "image/png" && matchesImageFixture(output.Get("0.source.data").String())
	}
	return false
}
